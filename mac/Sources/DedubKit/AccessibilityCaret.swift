import AppKit
import ApplicationServices
import Foundation

/// Reads Accessibility focus, active selection range, surrounding caret text,
/// and secure-field guards from the frontmost macOS control.
public enum AccessibilityCaret {
    public struct SelectionRange: Equatable {
        public let location: Int
        public let length: Int

        public init(location: Int, length: Int) {
            self.location = location
            self.length = length
        }
    }

    public struct FocusSnapshot: Equatable {
        public let pid: pid_t
        public let element: AXUIElement

        public static func == (lhs: FocusSnapshot, rhs: FocusSnapshot) -> Bool {
            lhs.pid == rhs.pid && CFEqual(lhs.element, rhs.element)
        }
    }

    public static func frontmostPID() -> pid_t? {
        NSWorkspace.shared.frontmostApplication?.processIdentifier
    }

    public static func focusedElement(pid: pid_t) -> AXUIElement? {
        guard AXIsProcessTrusted() else { return nil }
        let app = AXUIElementCreateApplication(pid)
        var focusedRef: CFTypeRef?
        let err = AXUIElementCopyAttributeValue(app, kAXFocusedUIElementAttribute as CFString, &focusedRef)
        guard err == .success, let focusedRef, CFGetTypeID(focusedRef) == AXUIElementGetTypeID() else {
            return nil
        }
        return (focusedRef as! AXUIElement)
    }

    public static func captureFocus() -> FocusSnapshot? {
        guard let pid = frontmostPID(), let element = focusedElement(pid: pid) else {
            return nil
        }
        return FocusSnapshot(pid: pid, element: element)
    }

    public static func isFocusedUnchanged(_ snapshot: FocusSnapshot) -> Bool {
        guard let currentPID = frontmostPID(), currentPID == snapshot.pid,
              let currentElement = focusedElement(pid: currentPID)
        else {
            return false
        }
        return CFEqual(snapshot.element, currentElement)
    }

    public static func isSecureField(_ element: AXUIElement) -> Bool {
        let role = copyStringAttribute(element, kAXRoleAttribute as CFString)
        let subrole = copyStringAttribute(element, kAXSubroleAttribute as CFString)
        return role == "AXSecureTextField" || subrole == (kAXSecureTextFieldSubrole as String)
    }

    /// Reads the single character immediately before the caret if Accessibility
    /// exposes an active cursor with zero selection (`length == 0 && location > 0`).
    /// Returns `nil` when text is selected (`length != 0`) so replacements overwrite cleanly.
    public static func charBeforeCaret(pid: pid_t) -> Character? {
        guard let element = focusedElement(pid: pid), !isSecureField(element) else {
            return nil
        }
        guard let range = selectedRange(element), range.length == 0, range.location > 0 else {
            return nil
        }
        if let str = stringForRange(element, location: range.location - 1, length: 1), let ch = str.last {
            return ch
        }
        if let full = copyStringAttribute(element, kAXValueAttribute as CFString) {
            let ns = full as NSString
            if range.location <= ns.length {
                let sub = ns.substring(with: NSRange(location: range.location - 1, length: 1))
                return sub.last
            }
        }
        return nil
    }

    /// Reads up to `limit` characters immediately around the caret for prompt context.
    public static func textAroundCaret(pid: pid_t, limit: Int = 300) -> (before: String, after: String)? {
        guard let element = focusedElement(pid: pid), !isSecureField(element) else {
            return nil
        }
        guard let range = selectedRange(element), range.length <= 2000 else {
            return nil
        }
        let beforeStart = max(0, range.location - limit)
        let beforeLen = range.location - beforeStart
        let totalChars = intAttribute(element, kAXNumberOfCharactersAttribute as CFString) ?? (range.location + range.length)
        let afterStart = range.location + range.length
        let afterLen = max(0, min(limit, totalChars - afterStart))

        let before = beforeLen > 0 ? (stringForRange(element, location: beforeStart, length: beforeLen) ?? "") : ""
        let after = afterLen > 0 ? (stringForRange(element, location: afterStart, length: afterLen) ?? "") : ""
        if before.isEmpty && after.isEmpty {
            return nil
        }
        return (before, after)
    }

    /// Reads the current text value of `element` if non-secure and readable.
    public static func fieldText(_ element: AXUIElement) -> String? {
        guard !isSecureField(element) else { return nil }
        return copyStringAttribute(element, kAXValueAttribute as CFString)
    }

    public static func insertionSelection(_ focus: FocusSnapshot) -> SelectionRange? {
        guard isFocusedUnchanged(focus), !isSecureField(focus.element) else { return nil }
        return selectedRange(focus.element)
    }

    public static func confirmsInsertion(
        _ text: String,
        focus: FocusSnapshot,
        replacing selection: SelectionRange
    ) -> Bool {
        let length = text.utf16.count
        guard length > 0, length <= 512,
              let current = insertionSelection(focus),
              insertionCaretMatches(current, selection: selection, textLength: length)
        else { return false }
        return stringForRange(focus.element, location: selection.location, length: length) == text
    }

    static func insertionCaretMatches(_ current: SelectionRange, selection: SelectionRange, textLength: Int) -> Bool {
        current.length == 0 && current.location >= textLength && current.location - textLength == selection.location
    }

    private static func selectedRange(_ element: AXUIElement) -> SelectionRange? {
        var ref: CFTypeRef?
        let err = AXUIElementCopyAttributeValue(element, kAXSelectedTextRangeAttribute as CFString, &ref)
        guard err == .success, let ref, CFGetTypeID(ref) == AXValueGetTypeID() else {
            return nil
        }
        var cfRange = CFRange(location: 0, length: 0)
        guard AXValueGetValue((ref as! AXValue), .cfRange, &cfRange), cfRange.location >= 0, cfRange.length >= 0 else {
            return nil
        }
        return SelectionRange(location: cfRange.location, length: cfRange.length)
    }

    private static func stringForRange(_ element: AXUIElement, location: Int, length: Int) -> String? {
        var cfRange = CFRange(location: location, length: length)
        guard let param = AXValueCreate(.cfRange, &cfRange) else { return nil }
        var out: CFTypeRef?
        let err = AXUIElementCopyParameterizedAttributeValue(
            element,
            kAXStringForRangeParameterizedAttribute as CFString,
            param,
            &out
        )
        guard err == .success, let str = out as? String else {
            return nil
        }
        return str
    }

    private static func copyStringAttribute(_ element: AXUIElement, _ attr: CFString) -> String? {
        var ref: CFTypeRef?
        guard AXUIElementCopyAttributeValue(element, attr, &ref) == .success else { return nil }
        return ref as? String
    }

    private static func intAttribute(_ element: AXUIElement, _ attr: CFString) -> Int? {
        var ref: CFTypeRef?
        guard AXUIElementCopyAttributeValue(element, attr, &ref) == .success,
              let num = ref as? NSNumber
        else { return nil }
        return num.intValue
    }
}
