import AppKit
import ApplicationServices
import AVFoundation
import CoreGraphics
import Foundation

enum PermissionKind: Equatable {
    case microphone
    case accessibility
}

enum PermissionControlState: Equatable {
    case ready
    case needsRequest
    case needsSettings
    case waiting
    case stale
    case needsRestart

    var isReady: Bool { self == .ready }
}

/// Tracks macOS Microphone and Accessibility permissions with full edge-case
/// coverage: preflight vs live AX trust, launch-cached CGEvent post-event
/// restart requirement, waiting/stale TCC recovery, System Settings deep links,
/// and automatic window focus return once granted.
@MainActor
final class PermissionsManager: ObservableObject {
    @Published private(set) var microphone: PermissionControlState = .ready
    @Published private(set) var accessibility: PermissionControlState = .ready
    @Published private(set) var axTrusted: Bool = false
    @Published private(set) var postEventTrusted: Bool = false
    let isAdHocBundle: Bool

    var onReturnAfterGrant: (() -> Void)?
    var onRestartRequested: (() -> Void)?

    private var waitingMicSince: Date?
    private var waitingAxSince: Date?
    private var promptedAxThisRun = false
    private var pollTimer: Timer?
    private var isPolling = false
    private var activeObserver: NSObjectProtocol?

    private static let staleThreshold: TimeInterval = 8.0
    private static let hasSplitAccessibility: Bool = ProcessInfo.processInfo.isOperatingSystemAtLeast(
        OperatingSystemVersion(majorVersion: 27, minorVersion: 3, patchVersion: 0)
    )

    var anyWarning: Bool {
        !microphone.isReady || !accessibility.isReady
    }

    init() {
        self.isAdHocBundle = Self.checkIsAdHocBundle()
        refresh()
        activeObserver = NotificationCenter.default.addObserver(
            forName: NSApplication.didBecomeActiveNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                self?.refresh()
            }
        }
    }

    deinit {
        pollTimer?.invalidate()
        if let activeObserver {
            NotificationCenter.default.removeObserver(activeObserver)
        }
    }

    func setWatching(_ watching: Bool) {
        isPolling = watching
        if watching {
            refresh()
            guard pollTimer == nil else { return }
            let timer = Timer(timeInterval: 0.45, repeats: true) { [weak self] _ in
                Task { @MainActor in
                    self?.refresh()
                }
            }
            RunLoop.main.add(timer, forMode: .common)
            pollTimer = timer
        } else {
            pollTimer?.invalidate()
            pollTimer = nil
        }
    }

    func refresh() {
        let now = Date()

        // 1. Microphone
        let micStatus = AVCaptureDevice.authorizationStatus(for: .audio)
        switch micStatus {
        case .authorized:
            let wasWaitingMic = waitingMicSince != nil
            waitingMicSince = nil
            microphone = .ready
            if wasWaitingMic {
                onReturnAfterGrant?()
            }
        case .notDetermined:
            if let started = waitingMicSince {
                microphone = now.timeIntervalSince(started) >= Self.staleThreshold ? .stale : .waiting
            } else {
                microphone = .needsRequest
            }
        case .denied, .restricted:
            if let started = waitingMicSince {
                microphone = now.timeIntervalSince(started) >= Self.staleThreshold ? .stale : .waiting
            } else {
                microphone = .needsSettings
            }
        @unknown default:
            microphone = .needsSettings
        }

        // 2. Accessibility (AX tree read; CGPreflightPostEventAccess is only
        // required separately on macOS 27.3+ split Accessibility and otherwise
        // keeps its stale launch-time answer until app restart).
        let axNow = AXIsProcessTrusted()
        let postNow = CGPreflightPostEventAccess()
        axTrusted = axNow
        postEventTrusted = postNow

        if axNow && (!Self.hasSplitAccessibility || postNow) {
            let wasWaitingAx = waitingAxSince != nil
            waitingAxSince = nil
            accessibility = .ready
            if wasWaitingAx {
                onReturnAfterGrant?()
            }
        } else if axNow && Self.hasSplitAccessibility && !postNow {
            let wasWaitingAx = waitingAxSince != nil
            waitingAxSince = nil
            accessibility = .needsRestart
            if wasWaitingAx {
                onReturnAfterGrant?()
            }
        } else if let started = waitingAxSince {
            accessibility = now.timeIntervalSince(started) >= Self.staleThreshold ? .stale : .waiting
        } else {
            accessibility = .needsSettings
        }
    }

    func request(_ kind: PermissionKind) {
        switch kind {
        case .microphone:
            requestMicrophone()
        case .accessibility:
            requestAccessibility()
        }
    }

    func requestMicrophone() {
        let auth = AVCaptureDevice.authorizationStatus(for: .audio)
        if auth == .notDetermined {
            AVCaptureDevice.requestAccess(for: .audio) { [weak self] granted in
                DispatchQueue.main.async {
                    guard let self else { return }
                    if !granted {
                        self.waitingMicSince = Date()
                    }
                    self.refresh()
                }
            }
            return
        }
        waitingMicSince = Date()
        openPrivacyPane(anchor: "Privacy_Microphone")
        refresh()
    }

    func requestAccessibility() {
        if accessibility == .needsRestart {
            onRestartRequested?()
            return
        }

        // Only reset a stale TCC row after waiting failed (e.g., an older ad-hoc
        // CDHash row stuck toggled ON in System Settings), never blindly on the
        // first Allow click.
        if accessibility == .stale {
            clearStaleBundledAccessibilityEntryIfSafe()
            promptedAxThisRun = false
        }

        waitingAxSince = Date()
        setWatching(true)

        // Never open System Settings behind Apple's modal prompt at the same time:
        // on first prompt let Apple's dialog's own "Open System Settings" button
        // take the user there (so the dialog dismisses cleanly on click); on
        // subsequent clicks, open the Privacy pane directly.
        if !promptedAxThisRun {
            promptedAxThisRun = true
            let opts = [kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String: true] as CFDictionary
            _ = AXIsProcessTrustedWithOptions(opts)
            if Self.hasSplitAccessibility {
                _ = CGRequestPostEventAccess()
            }
        } else {
            if Self.hasSplitAccessibility {
                _ = CGRequestPostEventAccess()
            }
            openPrivacyPane(anchor: "Privacy_Accessibility")
        }
        refresh()
    }

    private func clearStaleBundledAccessibilityEntryIfSafe() {
        guard Bundle.main.bundleURL.pathExtension == "app",
              let bundleID = Bundle.main.bundleIdentifier,
              !bundleID.isEmpty,
              !bundleID.contains("Terminal"),
              !bundleID.contains("iTerm"),
              !bundleID.contains("apple.dt.Xcode") else {
            return
        }
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: "/usr/bin/tccutil")
        proc.arguments = ["reset", "Accessibility", bundleID]
        try? proc.run()
        proc.waitUntilExit()
    }

    private static func checkIsAdHocBundle() -> Bool {
        guard Bundle.main.bundleURL.pathExtension == "app",
              let execPath = Bundle.main.executableURL?.path else {
            return false
        }
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: "/usr/bin/codesign")
        proc.arguments = ["-dv", execPath]
        let pipe = Pipe()
        proc.standardError = pipe
        proc.standardOutput = Pipe()
        do {
            try proc.run()
            proc.waitUntilExit()
            let info = String(decoding: pipe.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
            return info.contains("Signature=adhoc")
        } catch {
            return false
        }
    }

    private func openPrivacyPane(anchor: String) {
        let primary = URL(string: "x-apple.systempreferences:com.apple.preference.security?\(anchor)")
        let fallback = URL(string: "x-apple.systempreferences:com.apple.preference.security")
        if let primary, NSWorkspace.shared.open(primary) {
            return
        }
        if let fallback {
            NSWorkspace.shared.open(fallback)
        }
    }
}
