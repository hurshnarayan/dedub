import Carbon
import Foundation
import Testing
@testable import DedubKit

@Suite("Insertion and Hotkey Mechanics")
struct InsertionAndHotkeyTests {
    @Test("ChromiumDetector catches 155+ including Helium 159 and skips <=154")
    func chromiumDetectorVersionsAndCaching() throws {
        let tmp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmp) }

        func makeApp(_ name: String, frameworkName: String, version: String) throws -> URL {
            let app = tmp.appendingPathComponent(name, isDirectory: true)
            let verDir = app
                .appendingPathComponent("Contents/Frameworks/\(frameworkName)/Versions/\(version)", isDirectory: true)
            try FileManager.default.createDirectory(at: verDir, withIntermediateDirectories: true)
            return app
        }

        let chrome154 = try makeApp("OldChrome.app", frameworkName: "Google Chrome Framework.framework", version: "154.0.1.2")
        let helium156 = try makeApp("Helium156.app", frameworkName: "Helium Framework.framework", version: "156.0.8078.48")
        let helium159 = try makeApp("Helium159.app", frameworkName: "Helium Framework.framework", version: "159.0.8154.58")
        let native = tmp.appendingPathComponent("Safari.app", isDirectory: true)
        try FileManager.default.createDirectory(at: native, withIntermediateDirectories: true)

        #expect(ChromiumDetector.parseMajorVersion("Current") == nil)
        #expect(ChromiumDetector.parseMajorVersion("159.0.8154.58") == 159)

        let detector = ChromiumDetector()
        #expect(detector.requiresBurstTyping(pid: 100, bundleURL: chrome154) == false)
        #expect(detector.requiresBurstTyping(pid: 101, bundleURL: helium156) == true)
        #expect(detector.requiresBurstTyping(pid: 102, bundleURL: helium159) == true)
        #expect(detector.requiresBurstTyping(pid: 103, bundleURL: native) == false)
        #expect(detector.requiresBurstTyping(pid: 104, bundleURL: nil) == false)
    }

    @Test("ShortcutPacer gives local apps 3ms/2ms and remote/VM clients 15ms")
    func shortcutPacerLocalVsRemoteAndUnknown() {
        #expect(ShortcutPacer.shortcutGap(bundleID: "com.apple.TextEdit") == ShortcutPacer.localGap)
        #expect(ShortcutPacer.shortcutGap(bundleID: "net.imput.helium") == ShortcutPacer.localGap)
        #expect(ShortcutPacer.returnGap(bundleID: "com.mitchellh.ghostty") == ShortcutPacer.localReturnGap)

        for remote in [
            "com.microsoft.rdc.macos",
            "COM.MICROSOFT.WINDOWSAPP",
            "com.apple.ScreenSharing",
            "com.vmware.horizon",
            "com.parallels.desktop.console",
            "com.citrix.receiver.icaviewer.mac",
            "com.teamviewer.TeamViewer",
        ] {
            #expect(ShortcutPacer.isRemoteControlClient(remote))
            #expect(ShortcutPacer.shortcutGap(bundleID: remote) == ShortcutPacer.remoteGap)
            #expect(ShortcutPacer.returnGap(bundleID: remote) == ShortcutPacer.remoteGap)
        }

        #expect(ShortcutPacer.shortcutGap(bundleID: nil) == ShortcutPacer.remoteGap)
        #expect(ShortcutPacer.shortcutGap(bundleID: "") == ShortcutPacer.remoteGap)
    }

    @Test("PasteSettleGate waits only for remainder of 100ms back-to-back window")
    func pasteSettleGateTiming() {
        let gate = PasteSettleGate(window: 0.100)
        #expect(gate.waitIfNeeded(now: Date(), sleep: { _ in Issue.record("Lone paste must not sleep") }) == 0)

        let t0 = Date(timeIntervalSince1970: 1000)
        gate.posted(at: t0)

        var slept: TimeInterval = 0
        let waited = gate.waitIfNeeded(now: t0.addingTimeInterval(0.030)) { slept = $0 }
        #expect(abs(waited - 0.070) < 0.0001)
        #expect(abs(slept - 0.070) < 0.0001)

        #expect(gate.waitIfNeeded(now: t0.addingTimeInterval(0.100), sleep: { _ in Issue.record("Expired paste must not sleep") }) == 0)
    }

    @Test("SmartSpacing separates words and punctuation without corrupting emails or CJK")
    func smartSpacingRules() {
        #expect(SmartSpacing.needsLeadingSpace(after: "a", before: "world") == true)
        #expect(SmartSpacing.needsLeadingSpace(after: ".", before: "Next") == true)
        #expect(SmartSpacing.needsLeadingSpace(after: " ", before: "world") == false)
        #expect(SmartSpacing.needsLeadingSpace(after: "(", before: "world") == false)
        #expect(SmartSpacing.needsLeadingSpace(after: "@", before: "user") == false)
        #expect(SmartSpacing.needsLeadingSpace(after: "a", before: ", world") == false)
        #expect(SmartSpacing.needsLeadingSpace(after: "a", before: " world") == false)
        #expect(SmartSpacing.needsLeadingSpace(after: "看", before: "这个问题") == false)
        #expect(SmartSpacing.needsLeadingSpace(after: "看", before: "PR") == true)
        #expect(SmartSpacing.needsLeadingSpace(after: "R", before: "一下") == true)
    }

    @Test("Continuation joins dictations seamlessly and resets on user activity")
    func continuationJoinsWhenActivityRevisionUnchanged() {
        let activity = InputActivity()
        let cont = TextContinuation()

        let r1 = activity.revision
        cont.record(revision: r1, joinable: true, inserted: "Hello")
        #expect(cont.join(revision: r1, joinable: true, next: "And thanks") == " and thanks")
        #expect(cont.join(revision: r1, joinable: true, next: "Harsh") == " Harsh")

        cont.record(revision: r1, joinable: true, inserted: "Hello.")
        #expect(cont.join(revision: r1, joinable: true, next: "how are you") == " How are you")

        let r2 = activity.invalidate()
        #expect(cont.join(revision: r2, joinable: true, next: "next sentence") == nil)
    }

    @Test("KeyboardBurst splits >20 UTF-16 chunks safely and emits Shift-Return breaks")
    func keyboardBurstSplitsUTF16SafelyAndConvertsNewlines() {
        let long = String(repeating: "a", count: 45)
        let strokes = KeyboardBurst.typingStrokes(for: long)
        #expect(strokes.count == 3)
        if case let .text(first) = strokes[0] {
            #expect(first.count == 20)
        } else {
            Issue.record("Expected text stroke")
        }

        let mixed = "नमस्ते\r\nNext line\n🚀"
        let mixedStrokes = KeyboardBurst.typingStrokes(for: mixed)
        #expect(mixedStrokes.filter { $0 == .lineBreak }.count == 2)
        if case let .text(lastUnits) = mixedStrokes.last {
            #expect(String(utf16CodeUnits: lastUnits, count: lastUnits.count) == "🚀")
        } else {
            Issue.record("Expected trailing emoji stroke")
        }
    }

    @Test("HotkeyMatcher swallows matched Cmd+Ctrl+A edges and ignores bare Cmd+A")
    func hotkeyMatcherSwallowsBothEdgesAndRejectsBareCmdA() {
        let matcher = HotkeyMatcher()
        let keyA = HotkeyMatcher.targetKeyCode

        // Bare Cmd+A (Select All) must never match or be swallowed.
        #expect(
            matcher.handleKey(
                keyCode: keyA, isKeyDown: true, isRepeat: false,
                hasCommand: true, hasControl: false, hasOption: false, hasShift: false,
                mode: .toggle, isRecording: false, isBusy: false
            ) == .none
        )

        #expect(
            matcher.handleKey(
                keyCode: keyA, isKeyDown: true, isRepeat: false,
                hasCommand: true, hasControl: true, hasOption: false, hasShift: false,
                mode: .toggle, isRecording: false, isBusy: false
            ) == .toggleAndSwallow
        )
        #expect(
            matcher.handleKey(
                keyCode: keyA, isKeyDown: true, isRepeat: true,
                hasCommand: true, hasControl: true, hasOption: false, hasShift: false,
                mode: .toggle, isRecording: true, isBusy: false
            ) == .swallowOnly
        )
        #expect(
            matcher.handleKey(
                keyCode: keyA, isKeyDown: false, isRepeat: false,
                hasCommand: true, hasControl: false, hasOption: false, hasShift: false,
                mode: .toggle, isRecording: true, isBusy: false
            ) == .swallowOnly
        )

        #expect(
            matcher.handleKey(
                keyCode: keyA, isKeyDown: true, isRepeat: false,
                hasCommand: true, hasControl: true, hasOption: false, hasShift: false,
                mode: .hold, isRecording: false, isBusy: false
            ) == .startAndSwallow
        )
        #expect(
            matcher.handleFlagsChanged(hasCommand: true, hasControl: false, mode: .hold, isRecording: true) == .stopPassThrough
        )
    }
}
