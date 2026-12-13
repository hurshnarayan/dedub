import Accelerate
import AVFoundation
import AppKit
import Combine
import Foundation
import SwiftUI

/// The overlay's state machine (ARCHITECTURE.md §12). The UI renders from
/// state alone; CoreBridge owns every transition:
/// Hidden -> Recording -> Transcribing -> Completed -> Failed -> Hidden.
enum OverlayState: Equatable {
    case hidden
    case recording
    case transcribing
    case completed
    case failed
}

/// Publisher-owned live text: the recording owns its live text and tells its
/// watchers on every change. Dropping the recording tears the subscription
/// down, so no ending can leave stale text on screen.
@MainActor
final class Recording {
    private let subject = PassthroughSubject<String, Never>()
    private var subscription: AnyCancellable?

    init(watch: @escaping @MainActor (String) -> Void) {
        subscription = subject.sink { [watch] text in
            MainActor.assumeIsolated { watch(text) }
        }
    }

    func emit(_ text: String) {
        subject.send(text)
    }
}

private struct CoreCommand: Encodable {
    let type: String
    let sampleRate: Int?
    let pcm: [Float]?
    let words: [String]?
    let language: String?

    init(
        type: String,
        sampleRate: Int? = nil,
        pcm: [Float]? = nil,
        words: [String]? = nil,
        language: String? = nil
    ) {
        self.type = type
        self.sampleRate = sampleRate
        self.pcm = pcm
        self.words = words
        self.language = language
    }
}

struct CoreMessage: Decodable {
    let type: String
    let text: String?
    let language: String?
    let version: String?
}

private struct LanguagePackOption {
    let code: String
    let label: String
}

@MainActor
final class CoreBridge: NSObject, ObservableObject {
    @Published var state: OverlayState = .hidden
    @Published var liveText = ""
    /// 0...1 microphone level from the warm capture session.
    @Published var micLevel = 0.0
    @Published var status = "starting core…"
    /// True while the menu's "Show overlay" action is peeking.
    @Published var peeking = false
    @Published private(set) var selectedDeviceUID: String?
    @Published private(set) var selectedLanguage: String
    @Published private(set) var customVocabulary: [String]

    private static let devicePrefKey = "dedub.inputDeviceUID"
    private static let languagePrefKey = "dedub.language"
    private static let vocabPrefKey = "dedub.vocabulary"
    private static let supportedLanguages: [LanguagePackOption] = [
        LanguagePackOption(code: "en", label: "English"),
        LanguagePackOption(code: "es", label: "Español"),
        LanguagePackOption(code: "pt", label: "Português"),
        LanguagePackOption(code: "hi", label: "Hindi"),
        LanguagePackOption(code: "hinglish", label: "Hinglish"),
    ]

    private var process: Process?
    private var stdinHandle: FileHandle?
    private var coreReady = false
    private var coreVersion = ""
    private var readBuffer = Data()
    private let writeQueue = DispatchQueue(label: "dedub.core.write")
    private let jsonEncoder = JSONEncoder()

    private var recording: Recording?
    private var recordingPeak: Float = 0
    private var recordingSamples = 0
    private var stateToken = 0

    private var hotKeyMonitors: [Any] = []
    private var overlayPanel: NSPanel?
    private var statusItem: NSStatusItem?
    private var toggleMenuItem: NSMenuItem?
    private var statusMenuItem: NSMenuItem?
    private var versionMenuItem: NSMenuItem?
    private var inputMenu: NSMenu?
    private var languageMenu: NSMenu?
    private var cancellables = Set<AnyCancellable>()

    private let capture = AudioCapture()
    private var captureReady = false
    private let halo = CursorHalo()

    override init() {
        self.selectedDeviceUID = UserDefaults.standard.string(forKey: Self.devicePrefKey)
        self.selectedLanguage = UserDefaults.standard.string(forKey: Self.languagePrefKey) ?? "en"
        self.customVocabulary = UserDefaults.standard.stringArray(forKey: Self.vocabPrefKey) ?? []
        super.init()
        // A closed-pipe write must not kill the app.
        signal(SIGPIPE, SIG_IGN)
        halo.prepare()
        installOverlayPanel()
        installStatusItem()
        installHotKeys()
        ensureRunning()
        setupAudioCapture()
    }

    var listening: Bool { state == .recording }

    func toggle() {
        switch state {
        case .hidden, .completed, .failed:
            start()
        case .recording:
            stop()
        case .transcribing:
            // Ignore hotkey while commit pass runs so sessions never overlap.
            break
        }
    }

    func start() {
        let auth = AudioCapture.authorizationStatus()
        if auth == .denied || auth == .restricted {
            failWith("Microphone permission denied")
            return
        }
        if !captureReady {
            configureCapture(deviceUID: selectedDeviceUID)
            guard captureReady else {
                failWith("No microphone available")
                return
            }
        }
        ensureRunning()
        guard process != nil else {
            failWith(status)
            return
        }

        stateToken += 1
        recordingPeak = 0
        recordingSamples = 0
        peeking = false
        liveText = ""
        recording = Recording { [weak self] text in
            self?.liveText = text
        }
        state = .recording
        halo.show(busy: false, hot: false)
        send(CoreCommand(type: "start", sampleRate: AudioCapture.sampleRate, pcm: nil))
        capture.start()
    }

    func stop() {
        guard state == .recording else { return }
        capture.stop()
        recording = nil
        liveText = ""
        stateToken += 1
        state = .transcribing
        halo.show(busy: true, hot: true)
        send(CoreCommand(type: "stop", sampleRate: nil, pcm: nil))
    }

    private func failWith(_ message: String) {
        capture.stop()
        recording = nil
        liveText = ""
        status = message
        stateToken += 1
        state = .failed
        halo.hide(now: true)
        autoHide(after: 1.8, from: .failed, token: stateToken)
    }

    // MARK: - Core process

    private func ensureRunning() {
        guard process == nil else { return }
        guard let path = Self.findCoreBinary() else {
            status = "core binary not found; run `just run`"
            return
        }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: path)
        let stdin = Pipe()
        let stdout = Pipe()
        p.standardInput = stdin
        p.standardOutput = stdout
        p.terminationHandler = { [weak self] _ in
            DispatchQueue.main.async {
                guard let self else { return }
                self.status = "core exited"
                self.process = nil
                self.stdinHandle = nil
                self.coreReady = false
                if self.state == .recording || self.state == .transcribing {
                    self.failWith("core exited")
                }
            }
        }
        stdout.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            guard !data.isEmpty else { return }
            DispatchQueue.main.async { self?.consume(data) }
        }
        do {
            try p.run()
            process = p
            stdinHandle = stdin.fileHandleForWriting
            coreReady = false
            status = "loading models…"
            send(CoreCommand(type: "hello", sampleRate: nil, pcm: nil))
        } catch {
            status = "failed to start core: \(error.localizedDescription)"
        }
    }

    private static func findCoreBinary() -> String? {
        if let env = ProcessInfo.processInfo.environment["DEDUB_CORE"],
           FileManager.default.isExecutableFile(atPath: env) {
            return env
        }
        let candidates = ["dedub-core", "../dedub-core"]
        for c in candidates where FileManager.default.isExecutableFile(atPath: c) {
            let url = URL(
                fileURLWithPath: c,
                relativeTo: URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
            )
            return url.standardizedFileURL.path
        }
        return nil
    }

    private func send(_ command: CoreCommand) {
        guard let handle = stdinHandle else { return }
        guard var line = try? jsonEncoder.encode(command) else { return }
        line.append(0x0a)
        writeQueue.async {
            try? handle.write(contentsOf: line)
        }
    }

    private func consume(_ data: Data) {
        readBuffer.append(data)
        while let nl = readBuffer.firstIndex(of: 0x0a) {
            let line = readBuffer[readBuffer.startIndex..<nl]
            readBuffer = Data(readBuffer[readBuffer.index(after: nl)...])
            guard let m = try? JSONDecoder().decode(CoreMessage.self, from: Data(line)) else {
                continue
            }
            switch m.type {
            case "ready":
                let wasReady = coreReady
                coreReady = true
                if let v = m.version, !v.isEmpty { coreVersion = v }
                let active = m.language ?? selectedLanguage
                status = coreVersion.isEmpty ? "connected (\(active))" : "\(coreVersion) · \(active)"
                if !wasReady {
                    if selectedLanguage != active {
                        send(CoreCommand(type: "pack", language: selectedLanguage))
                    }
                    if !customVocabulary.isEmpty {
                        send(CoreCommand(type: "vocab", words: customVocabulary))
                    }
                }
            case "partial":
                guard state == .recording else { continue }
                recording?.emit(m.text ?? "")
            case "final":
                guard state == .transcribing else { continue }
                let text = (m.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if text.isEmpty && (recordingSamples == 0 || recordingPeak < 0.00005) {
                    failWith("No audio from \(capture.deviceName)")
                } else {
                    recording = nil
                    if !text.isEmpty {
                        let pasted = TextInserter.insert(text)
                        liveText = pasted ? text : "\(text) (copied, allow Accessibility to paste)"
                    } else {
                        liveText = ""
                    }
                    stateToken += 1
                    state = .completed
                    halo.hide()
                    autoHide(after: 0.9, from: .completed, token: stateToken)
                }
            case "error":
                failWith(m.text ?? "error")
            default:
                break
            }
        }
    }

    private func autoHide(after seconds: Double, from expected: OverlayState, token: Int) {
        DispatchQueue.main.asyncAfter(deadline: .now() + seconds) { [weak self] in
            guard let self, self.state == expected, self.stateToken == token else { return }
            self.state = .hidden
            self.peeking = false
            self.liveText = ""
        }
    }

    // MARK: - Audio

    private func setupAudioCapture() {
        capture.onLevel = { [weak self] level in
            DispatchQueue.main.async {
                guard let self else { return }
                if self.state == .recording || self.peeking {
                    self.micLevel = level
                    self.halo.setLevel(level)
                }
            }
        }
        capture.onSamples = { [weak self] chunk in
            var chunkPeak: Float = 0
            vDSP_maxmgv(chunk, 1, &chunkPeak, vDSP_Length(chunk.count))
            DispatchQueue.main.async {
                guard let self, self.state == .recording else { return }
                self.recordingPeak = max(self.recordingPeak, chunkPeak)
                self.recordingSamples += chunk.count
                self.send(CoreCommand(type: "audio", sampleRate: nil, pcm: chunk))
            }
        }

        AudioCapture.requestPermission { [weak self] granted in
            DispatchQueue.main.async {
                guard let self else { return }
                if granted {
                    self.configureCapture(deviceUID: self.selectedDeviceUID)
                } else {
                    self.status = "microphone permission denied"
                }
            }
        }
    }

    private func configureCapture(deviceUID: String?) {
        do {
            try capture.configure(deviceUID: deviceUID)
            captureReady = true
        } catch {
            captureReady = false
            status = error.localizedDescription
        }
    }

    func selectInputDevice(uid: String?) {
        selectedDeviceUID = uid
        if let uid {
            UserDefaults.standard.set(uid, forKey: Self.devicePrefKey)
        } else {
            UserDefaults.standard.removeObject(forKey: Self.devicePrefKey)
        }
        configureCapture(deviceUID: uid)
    }

    // MARK: - Overlay panel

    private func installOverlayPanel() {
        let hosting = NSHostingView(rootView: OverlayView().environmentObject(self))
        let frame = NSRect(x: 0, y: 0, width: 600, height: 84)
        hosting.frame = frame
        let panel = NSPanel(
            contentRect: frame,
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        panel.contentView = hosting
        panel.level = .floating
        panel.backgroundColor = .clear
        panel.isOpaque = false
        panel.hasShadow = false
        panel.ignoresMouseEvents = true
        panel.collectionBehavior = [.canJoinAllSpaces, .stationary, .fullScreenAuxiliary]
        panel.hidesOnDeactivate = false
        if let screen = NSScreen.main {
            let vf = screen.visibleFrame
            panel.setFrame(
                NSRect(
                    x: vf.midX - frame.width / 2,
                    y: vf.minY + 96,
                    width: frame.width,
                    height: frame.height
                ),
                display: true
            )
        }
        panel.orderFrontRegardless()
        overlayPanel = panel
    }

    func showOverlay() {
        guard let panel = overlayPanel else { return }
        if let screen = NSScreen.main {
            let vf = screen.visibleFrame
            panel.setFrame(
                NSRect(
                    x: vf.midX - panel.frame.width / 2,
                    y: vf.minY + 96,
                    width: panel.frame.width,
                    height: panel.frame.height
                ),
                display: true
            )
        }
        panel.orderFrontRegardless()
        guard state == .hidden else { return }
        peeking = true
        halo.show(busy: false, hot: false)
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.8) { [weak self] in
            guard let self else { return }
            if self.state == .hidden {
                self.peeking = false
                self.halo.hide()
            }
        }
    }

    // MARK: - Status item

    private var displayVersion: String {
        if !coreVersion.isEmpty { return coreVersion }
        if let env = ProcessInfo.processInfo.environment["DEDUB_VERSION"], !env.isEmpty {
            return env
        }
        for path in ["VERSION", "../VERSION"] {
            if let text = try? String(contentsOfFile: path, encoding: .utf8) {
                let v = text.trimmingCharacters(in: .whitespacesAndNewlines)
                if !v.isEmpty { return v }
            }
        }
        return "v0.4.0"
    }

    private func installStatusItem() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        item.button?.image = NSImage(systemSymbolName: "mic", accessibilityDescription: "Dedub")
        let menu = NSMenu()
        menu.delegate = self

        let headerItem = NSMenuItem(title: "Dedub \(displayVersion)", action: nil, keyEquivalent: "")
        headerItem.isEnabled = false
        versionMenuItem = headerItem
        menu.addItem(headerItem)
        menu.addItem(.separator())

        let toggleItem = NSMenuItem(
            title: "Start dictation",
            action: #selector(menuToggle),
            keyEquivalent: ""
        )
        toggleItem.target = self
        toggleMenuItem = toggleItem
        menu.addItem(toggleItem)

        let overlayItem = NSMenuItem(
            title: "Show overlay",
            action: #selector(menuShowOverlay),
            keyEquivalent: ""
        )
        overlayItem.target = self
        menu.addItem(overlayItem)

        let inputParent = NSMenuItem(title: "Input Device", action: nil, keyEquivalent: "")
        let sub = NSMenu()
        inputParent.submenu = sub
        inputMenu = sub
        menu.addItem(inputParent)

        let langParent = NSMenuItem(title: "Language Pack", action: nil, keyEquivalent: "")
        let langSub = NSMenu()
        langParent.submenu = langSub
        languageMenu = langSub
        menu.addItem(langParent)

        let vocabItem = NSMenuItem(
            title: "Custom Vocabulary…",
            action: #selector(menuEditVocabulary),
            keyEquivalent: ""
        )
        vocabItem.target = self
        menu.addItem(vocabItem)

        menu.addItem(.separator())

        let infoItem = NSMenuItem(title: status, action: nil, keyEquivalent: "")
        infoItem.isEnabled = false
        statusMenuItem = infoItem
        menu.addItem(infoItem)

        let hintItem = NSMenuItem(title: "Hotkey: ⌘ ⌃ A", action: nil, keyEquivalent: "")
        hintItem.isEnabled = false
        menu.addItem(hintItem)

        menu.addItem(.separator())

        let quitItem = NSMenuItem(
            title: "Quit Dedub",
            action: #selector(menuQuit),
            keyEquivalent: "q"
        )
        quitItem.target = self
        menu.addItem(quitItem)

        item.menu = menu
        statusItem = item

        $state
            .receive(on: DispatchQueue.main)
            .sink { [weak self] state in self?.updateStatusIcon(for: state) }
            .store(in: &cancellables)
    }

    private func updateStatusIcon(for state: OverlayState) {
        let name: String
        switch state {
        case .recording: name = "mic.fill"
        case .transcribing: name = "ellipsis.circle"
        case .completed: name = "checkmark.circle"
        case .failed: name = "mic.slash"
        case .hidden: name = "mic"
        }
        statusItem?.button?.image = NSImage(
            systemSymbolName: name,
            accessibilityDescription: "Dedub"
        )
    }

    private func rebuildInputMenu() {
        guard let inputMenu else { return }
        inputMenu.removeAllItems()

        let defaultName = AVCaptureDevice.default(for: .audio)?.localizedName ?? "None"
        let sysItem = NSMenuItem(
            title: "System Default (\(defaultName))",
            action: #selector(menuSelectDevice(_:)),
            keyEquivalent: ""
        )
        sysItem.target = self
        sysItem.representedObject = nil
        sysItem.state = selectedDeviceUID == nil ? .on : .off
        inputMenu.addItem(sysItem)

        let devices = InputDevice.all()
        if !devices.isEmpty {
            inputMenu.addItem(.separator())
            for dev in devices {
                let item = NSMenuItem(
                    title: dev.name,
                    action: #selector(menuSelectDevice(_:)),
                    keyEquivalent: ""
                )
                item.target = self
                item.representedObject = dev.uid
                item.state = selectedDeviceUID == dev.uid ? .on : .off
                inputMenu.addItem(item)
            }
        }
    }

    @objc @MainActor private func menuToggle() { toggle() }
    @objc @MainActor private func menuShowOverlay() { showOverlay() }
    @objc @MainActor private func menuQuit() { NSApplication.shared.terminate(nil) }

    @objc @MainActor private func menuSelectDevice(_ sender: NSMenuItem) {
        let uid = sender.representedObject as? String
        selectInputDevice(uid: uid)
    }

    @objc @MainActor private func menuSelectLanguage(_ sender: NSMenuItem) {
        guard let code = sender.representedObject as? String else { return }
        selectLanguage(code)
    }

    @objc @MainActor private func menuEditVocabulary() {
        NSApp.activate(ignoringOtherApps: true)
        let alert = NSAlert()
        alert.messageText = "Custom Vocabulary"
        alert.informativeText = "Enter names, jargon, or exact spellings (one per line or comma-separated)."
        alert.addButton(withTitle: "Save")
        alert.addButton(withTitle: "Cancel")

        let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: 320, height: 120))
        scroll.hasVerticalScroller = true
        scroll.borderType = .bezelBorder
        let textView = NSTextView(frame: NSRect(x: 0, y: 0, width: 320, height: 120))
        textView.font = .systemFont(ofSize: 13)
        textView.string = customVocabulary.joined(separator: "\n")
        scroll.documentView = textView
        alert.accessoryView = scroll

        if alert.runModal() == .alertFirstButtonReturn {
            let parsed = textView.string
                .components(separatedBy: CharacterSet(charactersIn: "\n,"))
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
            updateVocabulary(parsed)
        }
    }

    func selectLanguage(_ code: String) {
        selectedLanguage = code
        UserDefaults.standard.set(code, forKey: Self.languagePrefKey)
        if process != nil {
            status = "switching pack…"
            send(CoreCommand(type: "pack", language: code))
        }
    }

    func updateVocabulary(_ words: [String]) {
        customVocabulary = words
        UserDefaults.standard.set(words, forKey: Self.vocabPrefKey)
        if coreReady {
            send(CoreCommand(type: "vocab", words: words))
        }
    }

    private func rebuildLanguageMenu() {
        guard let languageMenu else { return }
        languageMenu.removeAllItems()
        for opt in Self.supportedLanguages {
            let item = NSMenuItem(
                title: "\(opt.label) (\(opt.code))",
                action: #selector(menuSelectLanguage(_:)),
                keyEquivalent: ""
            )
            item.target = self
            item.representedObject = opt.code
            item.state = selectedLanguage == opt.code ? .on : .off
            languageMenu.addItem(item)
        }
    }

    // MARK: - Hotkey

    private func installHotKeys() {
        let global = NSEvent.addGlobalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated { self?.handleKeyDown(event) }
        }
        let local = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated { self?.handleKeyDown(event) }
            return event
        }
        hotKeyMonitors = [global, local].compactMap { $0 }
    }

    private func handleKeyDown(_ event: NSEvent) {
        guard !event.isARepeat else { return }
        guard event.charactersIgnoringModifiers?.lowercased() == "a" else { return }
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        guard flags.contains(.command),
              flags.contains(.control),
              !flags.contains(.option),
              !flags.contains(.shift) else { return }
        toggle()
    }
}

extension CoreBridge: NSMenuDelegate {
    func menuNeedsUpdate(_ menu: NSMenu) {
        versionMenuItem?.title = "Dedub \(displayVersion)"
        if let toggleItem = toggleMenuItem {
            switch state {
            case .recording:
                toggleItem.title = "Stop dictation"
                toggleItem.isEnabled = true
            case .transcribing:
                toggleItem.title = "Transcribing…"
                toggleItem.isEnabled = false
            default:
                toggleItem.title = "Start dictation"
                toggleItem.isEnabled = true
            }
        }
        statusMenuItem?.title = "\(status) · \(capture.deviceName)"
        rebuildInputMenu()
        rebuildLanguageMenu()
    }
}
