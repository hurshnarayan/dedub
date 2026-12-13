import AppKit
import ApplicationServices
import Foundation

/// Reads uncommon identifiers, capitalized names, acronyms, and active document
/// names visible in the focused application window so speech recognition boosts
/// them for the current dictation without saving anything to disk.
enum ScreenVocabulary {
    static let maxTerms = 24
    private static let minChars = 3
    private static let maxChars = 32
    private static let minAcronymChars = 2
    private static let maxAcronymChars = 6
    private static let maxNodes = 250
    private static let maxValueChars = 4096
    private static let maxTextTotal = 24_000
    private static let readBudgetSeconds: TimeInterval = 0.025

    private static let uiStoplist: Set<String> = [
        "recent", "sidebar", "settings", "search", "home", "file", "edit",
        "view", "window", "help", "new", "open", "save", "close", "share",
        "more", "today", "info", "debug", "error", "warn", "todo", "fixme",
        "note", "trace", "cancel", "done", "apply", "reset", "clear", "copy",
        "paste", "delete", "back", "next", "general", "output", "history",
        "languages", "labs", "discover", "enabled", "status", "ready",
    ]

    private static let shortStopwords: Set<String> = [
        "this", "that", "with", "from", "your", "have", "just", "some", "what",
        "when", "will", "here", "then", "them", "they", "were", "been", "also",
        "only", "very", "into", "make", "like", "time", "back", "work", "such",
        "even", "most", "good", "true", "false", "null", "none", "self", "void",
        "want", "need", "used", "using", "line", "page", "menu", "icon",
    ]

    private static let unitSuffixes: Set<String> = [
        "fps", "khz", "mhz", "ghz", "px", "kb", "mb", "gb", "tb", "ms", "hz",
        "db", "kw", "cm", "mm", "km", "kg", "mg", "ml", "ns", "us", "ps",
        "s", "x", "p", "m", "g", "h", "w", "v", "k", "b",
    ]

    /// Reads the focused external window synchronously under a tight 25ms wall
    /// budget. Safe to call on a background queue.
    static func captureFocusedWindow(known: [String]) -> [String] {
        guard AXIsProcessTrusted() else { return [] }
        guard let front = NSWorkspace.shared.frontmostApplication else { return [] }
        let ownPID = ProcessInfo.processInfo.processIdentifier
        guard front.processIdentifier != ownPID else { return [] }

        let appElement = AXUIElementCreateApplication(front.processIdentifier)
        let deadline = Date().addingTimeInterval(readBudgetSeconds)

        var docNames: [String] = []
        var chunks: [String] = []
        var totalChars = 0

        let appendText: (String) -> Void = { s in
            let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, totalChars < maxTextTotal else { return }
            let slice = trimmed.count > maxValueChars ? String(trimmed.prefix(maxValueChars)) : trimmed
            chunks.append(slice)
            totalChars += slice.count
        }

        if let appTitle = axString(appElement, kAXTitleAttribute as CFString) {
            appendText(appTitle)
        }

        var rootWindow: AXUIElement?
        if let win = axElement(appElement, kAXFocusedWindowAttribute as CFString) {
            rootWindow = win
            if let doc = axString(win, kAXDocumentAttribute as CFString),
               let name = documentBasename(doc) {
                docNames.append(name)
            }
            if let title = axString(win, kAXTitleAttribute as CFString) {
                appendText(title)
            }
        }

        if let focused = axElement(appElement, kAXFocusedUIElementAttribute as CFString) {
            if let val = axString(focused, kAXValueAttribute as CFString) {
                appendText(val)
            }
            if let title = axString(focused, kAXTitleAttribute as CFString) {
                appendText(title)
            }
        }

        if let win = rootWindow {
            var queue: [AXUIElement] = [win]
            var visited = 0
            while !queue.isEmpty && visited < maxNodes && Date() < deadline && totalChars < maxTextTotal {
                let node = queue.removeFirst()
                visited += 1
                if let val = axString(node, kAXValueAttribute as CFString) {
                    appendText(val)
                }
                if let title = axString(node, kAXTitleAttribute as CFString) {
                    appendText(title)
                }
                if let desc = axString(node, kAXDescriptionAttribute as CFString) {
                    appendText(desc)
                }
                if let children = axChildren(node) {
                    for child in children.prefix(32) {
                        if queue.count + visited < maxNodes {
                            queue.append(child)
                        }
                    }
                }
            }
        }

        let body = chunks.joined(separator: "\n")
        return extract(documents: docNames, text: body, known: known)
    }

    static func extract(documents: [String], text: String, known: [String]) -> [String] {
        let knownSet = Set(known.map { $0.lowercased() })

        struct Candidate {
            var term: String
            var count: Int
            var tier: Int
            var first: Int
        }

        var slots: [String: Int] = [:]
        var list: [Candidate] = []
        var order = 0

        // Tier 0: document/filename tokens get top priority.
        for doc in documents {
            for tok in tokenize(doc) {
                guard acceptToken(tok, known: knownSet) else { continue }
                let key = tok.lowercased()
                if let idx = slots[key] {
                    list[idx].count += 1
                    list[idx].tier = 0
                } else {
                    slots[key] = list.count
                    list.append(Candidate(term: tok, count: 2, tier: 0, first: order))
                    order += 1
                }
            }
        }

        // Tier 1: uncommon terms, identifiers, acronyms, and capitalized names in window text.
        for tok in tokenize(text) {
            guard acceptToken(tok, known: knownSet) else { continue }
            guard looksLikeTerm(tok) else { continue }
            let key = tok.lowercased()
            if let idx = slots[key] {
                list[idx].count += 1
            } else {
                slots[key] = list.count
                list.append(Candidate(term: tok, count: 1, tier: 1, first: order))
                order += 1
            }
        }

        list.sort { a, b in
            if a.tier != b.tier { return a.tier < b.tier }
            if a.count != b.count { return a.count > b.count }
            return a.first < b.first
        }

        return Array(list.prefix(maxTerms).map(\.term))
    }

    static func documentBasename(_ raw: String) -> String? {
        let trimmed = raw.split(whereSeparator: { $0 == "?" || $0 == "#" }).first.map(String.init)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !trimmed.isEmpty else { return nil }
        let pathOnly: String
        if trimmed.lowercased().hasPrefix("file://"), let url = URL(string: trimmed) {
            pathOnly = url.path
        } else {
            pathOnly = trimmed
        }
        let base = URL(fileURLWithPath: pathOnly).lastPathComponent
        let cleaned = (base.removingPercentEncoding ?? base).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleaned.isEmpty, cleaned != ".", cleaned != "..", cleaned.count <= 128,
              cleaned.unicodeScalars.contains(where: { CharacterSet.letters.contains($0) }) else {
            return nil
        }
        return cleaned
    }

    private static func tokenize(_ text: String) -> [String] {
        var out: [String] = []
        var cur = ""
        for ch in text {
            if ch.isLetter || ch.isNumber || ch == "_" || ch == "-" {
                cur.append(ch)
            } else if !cur.isEmpty {
                let cleaned = cur.trimmingCharacters(in: CharacterSet(charactersIn: "-_"))
                if !cleaned.isEmpty { out.append(cleaned) }
                cur.removeAll(keepingCapacity: true)
            }
        }
        if !cur.isEmpty {
            let cleaned = cur.trimmingCharacters(in: CharacterSet(charactersIn: "-_"))
            if !cleaned.isEmpty { out.append(cleaned) }
        }
        return out
    }

    private static func isAcronym(_ token: String) -> Bool {
        let len = token.count
        guard len >= minAcronymChars && len <= maxAcronymChars else { return false }
        return token.unicodeScalars.allSatisfy { CharacterSet.uppercaseLetters.contains($0) }
    }

    private static func isUnitMeasurement(_ token: String) -> Bool {
        guard let first = token.unicodeScalars.first, CharacterSet.decimalDigits.contains(first) else {
            return false
        }
        let letters = token.drop(while: { $0.isNumber || $0 == "." }).lowercased()
        return !letters.isEmpty && unitSuffixes.contains(letters)
    }

    private static func acceptToken(_ token: String, known: Set<String>) -> Bool {
        let lower = token.lowercased()
        if known.contains(lower) || uiStoplist.contains(lower) || isUnitMeasurement(token) {
            return false
        }
        let len = token.count
        let minLen = isAcronym(token) ? minAcronymChars : minChars
        guard len >= minLen && len <= maxChars else { return false }
        if len <= 4 && shortStopwords.contains(lower) && !isAcronym(token) {
            return false
        }
        return token.unicodeScalars.contains(where: { CharacterSet.letters.contains($0) })
    }

    private static func looksLikeTerm(_ token: String) -> Bool {
        if isAcronym(token) {
            return true
        }
        // Internal separator or digit mixed with letters (sherpa_onnx, v0_5, qwen3).
        if token.contains("_") || token.contains("-") {
            return true
        }
        let hasDigit = token.unicodeScalars.contains(where: { CharacterSet.decimalDigits.contains($0) })
        if hasDigit {
            return true
        }
        // CamelCase / PascalCase / internal uppercase (CoreBridge, GitHub, iOS).
        let scalars = Array(token.unicodeScalars)
        for i in 1..<scalars.count {
            if CharacterSet.uppercaseLetters.contains(scalars[i]) &&
               CharacterSet.lowercaseLetters.contains(scalars[i - 1]) {
                return true
            }
        }
        // Starts uppercase proper noun/identifier.
        if let first = scalars.first, CharacterSet.uppercaseLetters.contains(first) {
            return true
        }
        return false
    }

    private static func axElement(_ root: AXUIElement, _ attr: CFString) -> AXUIElement? {
        var value: AnyObject?
        guard AXUIElementCopyAttributeValue(root, attr, &value) == .success,
              let el = value else {
            return nil
        }
        return (el as! AXUIElement)
    }

    private static func axString(_ root: AXUIElement, _ attr: CFString) -> String? {
        var value: AnyObject?
        guard AXUIElementCopyAttributeValue(root, attr, &value) == .success,
              let str = value as? String else {
            return nil
        }
        return str
    }

    private static func axChildren(_ root: AXUIElement) -> [AXUIElement]? {
        var value: AnyObject?
        guard AXUIElementCopyAttributeValue(root, kAXChildrenAttribute as CFString, &value) == .success,
              let arr = value as? [AXUIElement] else {
            return nil
        }
        return arr
    }
}
