import AppKit
import ApplicationServices
import Carbon
import Foundation

/// Pure state machine matching `⌘⌃A` (Toggle or Hold-to-talk), tracking
/// swallowed key codes so both `keyDown` and matching `keyUp` are suppressed
/// cleanly without leaking `Cmd+A` Select All into the active app.
public final class HotkeyMatcher {
    public enum ShortcutMode: String, Codable, Equatable {
        case toggle
        case hold
    }

    public enum Decision: Equatable {
        case none
        case startAndSwallow
        case stopAndSwallow
        case toggleAndSwallow
        case swallowOnly
        case stopPassThrough
    }

    public static let targetKeyCode: UInt16 = UInt16(kVK_ANSI_A)

    private let lock = NSLock()
    private var swallowedKeyDown = false

    public init() {}

    public func handleKey(
        keyCode: UInt16,
        isKeyDown: Bool,
        isRepeat: Bool,
        hasCommand: Bool,
        hasControl: Bool,
        hasOption: Bool,
        hasShift: Bool,
        mode: ShortcutMode,
        isRecording: Bool,
        isBusy: Bool
    ) -> Decision {
        lock.lock()
        defer { lock.unlock() }

        guard keyCode == Self.targetKeyCode else {
            return .none
        }

        if isKeyDown {
            if isRepeat {
                return swallowedKeyDown ? .swallowOnly : .none
            }
            guard hasCommand, hasControl, !hasOption, !hasShift else {
                return .none
            }
            swallowedKeyDown = true
            switch mode {
            case .toggle:
                return .toggleAndSwallow
            case .hold:
                if !isRecording && !isBusy {
                    return .startAndSwallow
                }
                return .swallowOnly
            }
        } else {
            let wasSwallowed = swallowedKeyDown
            swallowedKeyDown = false
            if mode == .hold && isRecording {
                return wasSwallowed ? .stopAndSwallow : .stopPassThrough
            }
            return wasSwallowed ? .swallowOnly : .none
        }
    }

    public func handleFlagsChanged(
        hasCommand: Bool,
        hasControl: Bool,
        mode: ShortcutMode,
        isRecording: Bool
    ) -> Decision {
        lock.lock()
        defer { lock.unlock() }

        if mode == .hold && isRecording && (!hasCommand || !hasControl) {
            return .stopPassThrough
        }
        return .none
    }

    public func reset() {
        lock.lock()
        swallowedKeyDown = false
        lock.unlock()
    }
}

/// Installs an active `CGEventTap` on a dedicated run-loop thread so matched
/// hotkeys are swallowed before any app sees them (preventing `Cmd+A` Select
/// All leaks), while also observing real user input for `InputActivity`.
/// Falls back automatically to read-only `NSEvent` monitors if Accessibility
/// is not yet granted, and upgrades once granted.
public final class HotkeyTap {
    public enum Action {
        case toggle
        case start
        case stop
    }

    private let matcher = HotkeyMatcher()
    private let activity: InputActivity
    private let lock = NSLock()

    private var modeProvider: () -> HotkeyMatcher.ShortcutMode = { .toggle }
    private var stateProvider: () -> (recording: Bool, busy: Bool) = { (false, false) }
    private var onAction: ((Action) -> Void)?

    private var tapThread: Thread?
    private var tapRunLoop: CFRunLoop?
    private var eventTap: CFMachPort?
    private var runLoopSource: CFRunLoopSource?
    private var fallbackMonitors: [Any] = []
    private var usingEventTap = false

    public init(activity: InputActivity) {
        self.activity = activity
    }

    deinit {
        stop()
    }

    public func configure(
        modeProvider: @escaping () -> HotkeyMatcher.ShortcutMode,
        stateProvider: @escaping () -> (recording: Bool, busy: Bool),
        onAction: @escaping (Action) -> Void
    ) {
        lock.lock()
        self.modeProvider = modeProvider
        self.stateProvider = stateProvider
        self.onAction = onAction
        lock.unlock()
    }

    /// Starts the active `CGEventTap` if Accessibility is trusted, or installs
    /// passive `NSEvent` fallback monitors otherwise. Safe to call repeatedly
    /// (for instance when Accessibility permission is granted mid-session).
    public func refresh() {
        let trusted = AXIsProcessTrusted()
        lock.lock()
        let alreadyActiveTap = usingEventTap && eventTap != nil
        let hasFallback = !fallbackMonitors.isEmpty
        lock.unlock()

        if trusted {
            if alreadyActiveTap {
                if let tap = eventTap {
                    CGEvent.tapEnable(tap: tap, enable: true)
                }
                return
            }
            removeFallbackMonitors()
            if !startEventTap() {
                installFallbackMonitorsIfNeeded()
            }
        } else if !hasFallback {
            installFallbackMonitorsIfNeeded()
        }
    }

    public func stop() {
        lock.lock()
        let rl = tapRunLoop
        let tap = eventTap
        let src = runLoopSource
        tapRunLoop = nil
        eventTap = nil
        runLoopSource = nil
        usingEventTap = false
        lock.unlock()

        if let tap {
            CGEvent.tapEnable(tap: tap, enable: false)
        }
        if let rl, let src {
            CFRunLoopRemoveSource(rl, src, .commonModes)
        }
        if let tap {
            CFMachPortInvalidate(tap)
        }
        if let rl {
            CFRunLoopStop(rl)
        }
        tapThread = nil
        removeFallbackMonitors()
        matcher.reset()
    }

    private func startEventTap() -> Bool {
        let mask: CGEventMask =
            (1 << CGEventType.keyDown.rawValue)
            | (1 << CGEventType.keyUp.rawValue)
            | (1 << CGEventType.flagsChanged.rawValue)
            | (1 << CGEventType.leftMouseDown.rawValue)
            | (1 << CGEventType.rightMouseDown.rawValue)
            | (1 << CGEventType.otherMouseDown.rawValue)

        let userInfo = Unmanaged.passUnretained(self).toOpaque()
        let callback: CGEventTapCallBack = { _, type, event, refcon in
            guard let refcon else { return Unmanaged.passUnretained(event) }
            let owner = Unmanaged<HotkeyTap>.fromOpaque(refcon).takeUnretainedValue()
            return owner.handleTapEvent(type: type, event: event)
        }

        // Annotated session tap sees user shortcuts cleanly and intercepts before Chrome/WebKit responders.
        guard let tap = CGEvent.tapCreate(
            tap: .cgAnnotatedSessionEventTap,
            place: .headInsertEventTap,
            options: .defaultTap,
            eventsOfInterest: mask,
            callback: callback,
            userInfo: userInfo
        ), let source = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, tap, 0) else {
            return false
        }

        let readySem = DispatchSemaphore(value: 0)
        let thread = Thread { [weak self] in
            let rl = CFRunLoopGetCurrent()
            CFRunLoopAddSource(rl, source, .commonModes)
            CGEvent.tapEnable(tap: tap, enable: true)

            if let self {
                self.lock.lock()
                self.tapRunLoop = rl
                self.eventTap = tap
                self.runLoopSource = source
                self.usingEventTap = true
                self.lock.unlock()
            }
            readySem.signal()
            CFRunLoopRun()
        }
        thread.name = "dev.dedub.hotkey-tap"
        thread.qualityOfService = .userInteractive
        tapThread = thread
        thread.start()
        readySem.wait()
        return true
    }

    private func handleTapEvent(type: CGEventType, event: CGEvent) -> Unmanaged<CGEvent>? {
        if type == .tapDisabledByTimeout || type == .tapDisabledByUserInput {
            lock.lock()
            let tap = eventTap
            lock.unlock()
            if let tap {
                CGEvent.tapEnable(tap: tap, enable: true)
            }
            return Unmanaged.passUnretained(event)
        }

        if event.getIntegerValueField(.eventSourceUserData) == KeyboardBurst.syntheticEventMarker {
            return Unmanaged.passUnretained(event)
        }

        switch type {
        case .leftMouseDown, .rightMouseDown, .otherMouseDown:
            activity.invalidate()
            return Unmanaged.passUnretained(event)

        case .flagsChanged:
            let flags = event.flags
            let mode = modeProvider()
            let state = stateProvider()
            let decision = matcher.handleFlagsChanged(
                hasCommand: flags.contains(.maskCommand),
                hasControl: flags.contains(.maskControl),
                mode: mode,
                isRecording: state.recording
            )
            if decision == .stopPassThrough {
                dispatch(.stop)
            }
            return Unmanaged.passUnretained(event)

        case .keyDown, .keyUp:
            let isDown = type == .keyDown
            let keyCode = UInt16(event.getIntegerValueField(.keyboardEventKeycode))
            let isRepeat = event.getIntegerValueField(.keyboardEventAutorepeat) != 0
            let flags = event.flags
            let mode = modeProvider()
            let state = stateProvider()

            let decision = matcher.handleKey(
                keyCode: keyCode,
                isKeyDown: isDown,
                isRepeat: isRepeat,
                hasCommand: flags.contains(.maskCommand),
                hasControl: flags.contains(.maskControl),
                hasOption: flags.contains(.maskAlternate),
                hasShift: flags.contains(.maskShift),
                mode: mode,
                isRecording: state.recording,
                isBusy: state.busy
            )

            switch decision {
            case .toggleAndSwallow:
                dispatch(.toggle)
                return nil
            case .startAndSwallow:
                dispatch(.start)
                return nil
            case .stopAndSwallow:
                dispatch(.stop)
                return nil
            case .swallowOnly:
                return nil
            case .stopPassThrough:
                dispatch(.stop)
                return Unmanaged.passUnretained(event)
            case .none:
                if isDown && !isRepeat {
                    activity.invalidate()
                }
                return Unmanaged.passUnretained(event)
            }

        default:
            return Unmanaged.passUnretained(event)
        }
    }

    private func installFallbackMonitorsIfNeeded() {
        let install = { [weak self] in
            guard let self else { return }
            self.lock.lock()
            let empty = self.fallbackMonitors.isEmpty
            self.lock.unlock()
            guard empty else { return }

            let mask: NSEvent.EventTypeMask = [.keyDown, .keyUp, .flagsChanged, .leftMouseDown, .rightMouseDown]
            let global = NSEvent.addGlobalMonitorForEvents(matching: mask) { [weak self] ev in
                self?.handleFallbackNSEvent(ev)
            }
            let local = NSEvent.addLocalMonitorForEvents(matching: mask) { [weak self] ev in
                self?.handleFallbackNSEvent(ev)
                return ev
            }
            self.lock.lock()
            self.fallbackMonitors = [global, local].compactMap { $0 }
            self.lock.unlock()
        }
        if Thread.isMainThread {
            install()
        } else {
            DispatchQueue.main.async(execute: install)
        }
    }

    private func removeFallbackMonitors() {
        let remove = { [weak self] in
            guard let self else { return }
            self.lock.lock()
            let monitors = self.fallbackMonitors
            self.fallbackMonitors.removeAll()
            self.lock.unlock()
            for mon in monitors {
                NSEvent.removeMonitor(mon)
            }
        }
        if Thread.isMainThread {
            remove()
        } else {
            DispatchQueue.main.async(execute: remove)
        }
    }

    private func handleFallbackNSEvent(_ event: NSEvent) {
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let mode = modeProvider()
        let state = stateProvider()

        switch event.type {
        case .leftMouseDown, .rightMouseDown:
            activity.invalidate()
        case .keyDown, .keyUp:
            let decision = matcher.handleKey(
                keyCode: event.keyCode,
                isKeyDown: event.type == .keyDown,
                isRepeat: event.isARepeat,
                hasCommand: flags.contains(.command),
                hasControl: flags.contains(.control),
                hasOption: flags.contains(.option),
                hasShift: flags.contains(.shift),
                mode: mode,
                isRecording: state.recording,
                isBusy: state.busy
            )
            switch decision {
            case .toggleAndSwallow: dispatch(.toggle)
            case .startAndSwallow: dispatch(.start)
            case .stopAndSwallow, .stopPassThrough: dispatch(.stop)
            case .swallowOnly: break
            case .none:
                if event.type == .keyDown && !event.isARepeat {
                    activity.invalidate()
                }
            }
        case .flagsChanged:
            let decision = matcher.handleFlagsChanged(
                hasCommand: flags.contains(.command),
                hasControl: flags.contains(.control),
                mode: mode,
                isRecording: state.recording
            )
            if decision == .stopPassThrough {
                dispatch(.stop)
            }
        default:
            break
        }
    }

    private func dispatch(_ action: Action) {
        lock.lock()
        let handler = onAction
        lock.unlock()
        guard let handler else { return }
        if Thread.isMainThread {
            handler(action)
        } else {
            DispatchQueue.main.async {
                handler(action)
            }
        }
    }
}
