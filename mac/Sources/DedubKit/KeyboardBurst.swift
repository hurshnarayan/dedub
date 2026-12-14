import ApplicationServices
import Carbon
import Foundation

/// Builds and posts low-level CoreGraphics keyboard events: Unicode UTF-16
/// burst typing (`<= 20` UTF-16 code units per event, Shift-Return for line
/// breaks) and paced shortcut chords (`Cmd+V`) tagged so our own hotkey tap
/// recognizes synthetic events cleanly.
public enum KeyboardBurst {
    public static let maxUnicodeUnits = 20
    public static let syntheticEventMarker: Int64 = 0x0044_4544_5542
    public static let virtualKeyV: CGKeyCode = 9
    public static let virtualKeyReturn: CGKeyCode = 36

    public enum Stroke: Equatable {
        case text([UInt16])
        case lineBreak
    }

    /// Splits `text` into strokes of at most `maxUnicodeUnits` UTF-16 units
    /// without breaking surrogate pairs. Converts `\r\n`, `\n`, and `\r` into
    /// Shift-Return line breaks so chat/search inputs don't accidentally submit.
    public static func typingStrokes(for text: String) -> [Stroke] {
        var strokes: [Stroke] = []
        var units: [UInt16] = []
        for ch in text {
            if ch == "\r\n" || ch == "\r" || ch == "\n" {
                if !units.isEmpty {
                    strokes.append(.text(units))
                    units.removeAll(keepingCapacity: true)
                }
                strokes.append(.lineBreak)
                continue
            }

            let utf16 = Array(String(ch).utf16)
            if units.count + utf16.count > maxUnicodeUnits {
                strokes.append(.text(units))
                units.removeAll(keepingCapacity: true)
            }
            units.append(contentsOf: utf16)
        }

        if !units.isEmpty {
            strokes.append(.text(units))
        }
        return strokes
    }

    /// Types `text` as synthetic UTF-16 key events without touching clipboard.
    @discardableResult
    public static func typeUnicodeBurst(_ text: String) -> Bool {
        let strokes = typingStrokes(for: text)
        guard !strokes.isEmpty else { return true }
        guard let source = CGEventSource(stateID: .combinedSessionState) else { return false }

        var events: [CGEvent] = []
        events.reserveCapacity(strokes.count * 2)

        for stroke in strokes {
            switch stroke {
            case .text(let units):
                for down in [true, false] {
                    guard let ev = CGEvent(keyboardEventSource: source, virtualKey: 0, keyDown: down) else {
                        return false
                    }
                    ev.flags = []
                    ev.setIntegerValueField(.eventSourceUserData, value: syntheticEventMarker)
                    units.withUnsafeBufferPointer { ptr in
                        if let base = ptr.baseAddress {
                            ev.keyboardSetUnicodeString(stringLength: ptr.count, unicodeString: base)
                        }
                    }
                    events.append(ev)
                }
            case .lineBreak:
                for down in [true, false] {
                    guard let ev = CGEvent(keyboardEventSource: source, virtualKey: virtualKeyReturn, keyDown: down) else {
                        return false
                    }
                    ev.flags = .maskShift
                    ev.setIntegerValueField(.eventSourceUserData, value: syntheticEventMarker)
                    events.append(ev)
                }
            }
        }

        for ev in events {
            ev.post(tap: .cghidEventTap)
        }
        return true
    }

    /// Posts `Cmd + virtualKey` (`down` then `up`) paced by `gap` seconds so
    /// both local apps and remote desktop clients keep modifier state intact.
    @discardableResult
    public static func postCommandPaced(virtualKey: CGKeyCode = virtualKeyV, gap: TimeInterval) -> Bool {
        guard let source = CGEventSource(stateID: .combinedSessionState),
              let keyDown = CGEvent(keyboardEventSource: source, virtualKey: virtualKey, keyDown: true),
              let keyUp = CGEvent(keyboardEventSource: source, virtualKey: virtualKey, keyDown: false)
        else {
            return false
        }
        keyDown.flags = .maskCommand
        keyUp.flags = .maskCommand
        keyDown.setIntegerValueField(.eventSourceUserData, value: syntheticEventMarker)
        keyUp.setIntegerValueField(.eventSourceUserData, value: syntheticEventMarker)

        keyDown.post(tap: .cghidEventTap)
        if gap > 0 {
            Thread.sleep(forTimeInterval: gap)
        }
        keyUp.post(tap: .cghidEventTap)
        return true
    }
}
