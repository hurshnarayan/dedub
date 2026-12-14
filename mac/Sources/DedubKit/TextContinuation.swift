import Foundation

/// Tracks user input activity (typing, clicking, window focus switches) via a
/// monotonically increasing revision. Back-to-back dictations share spacing and
/// sentence capitalization only while this revision remains unchanged.
public final class InputActivity {
    private let lock = NSLock()
    private var currentRevision: UInt64 = 0

    public init() {}

    public var revision: UInt64 {
        lock.lock()
        let rev = currentRevision
        lock.unlock()
        return rev
    }

    @discardableResult
    public func invalidate() -> UInt64 {
        lock.lock()
        currentRevision &+= 1
        let rev = currentRevision
        lock.unlock()
        return rev
    }
}

/// Shared spacing rules used both before pasting after an existing caret character
/// and when joining consecutive uninterrupted dictations.
public enum SmartSpacing {
    private static let leadingSentenceOpeners: Set<Character> = ["(", "[", "{", "“"]
    private static let leadingSentenceClosers: Set<Character> = [",", ".", "?", "!", ";", ":", ")", "]", "}", "”"]
    private static let trailingJoinPunctuation: Set<Character> = [".", ",", ";", ":", "!", "?", "…", ")", "]", "}", "”", "’", "»"]

    /// Whether inserting `text` right after `previous` needs a separating space.
    public static func needsLeadingSpace(after previous: Character, before text: String) -> Bool {
        guard let first = text.first else { return false }
        if first.isWhitespace || leadingSentenceClosers.contains(first) {
            return false
        }
        if let cjk = cjkJoinSpace(after: previous, before: first) {
            return cjk
        }
        return previous.isLetter || previous.isNumber || trailingJoinPunctuation.contains(previous)
    }

    /// Whether joining two consecutive dictations needs a space between `previous` and `first`.
    public static func needsJoinSpace(after previous: Character, before first: Character) -> Bool {
        if previous.isWhitespace || first.isWhitespace || leadingSentenceOpeners.contains(previous) || leadingSentenceClosers.contains(first) {
            return false
        }
        if let cjk = cjkJoinSpace(after: previous, before: first) {
            return cjk
        }
        return true
    }

    private static func isCJK(_ ch: Character) -> Bool {
        for scalar in ch.unicodeScalars {
            let v = scalar.value
            if (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0x3040...0x30FF).contains(v) {
                return true
            }
        }
        return false
    }

    private static func cjkJoinSpace(after previous: Character, before first: Character) -> Bool? {
        let prevCJK = isCJK(previous)
        let firstCJK = isCJK(first)
        if prevCJK && firstCJK {
            return false
        }
        if prevCJK || firstCJK {
            if "。、，！？：；）」』】》".contains(previous) || "。、，！？：；）」』】》".contains(first) {
                return false
            }
            return true
        }
        return nil
    }
}

/// Joins consecutive dictations into one natural sentence while `InputActivity`
/// revision stays untouched, inserting spacing and adjusting initial casing.
public final class TextContinuation {
    private struct Inserted {
        let revision: UInt64
        let text: String
    }

    private var previous: Inserted?

    private static let sentenceContinuers: Set<String> = [
        "a", "an", "and", "as", "because", "but", "for", "if",
        "nor", "or", "so", "the", "then", "though", "to", "when", "while", "yet",
    ]

    private static let trailingWrappers = CharacterSet(charactersIn: "'\"”’)]}）】【」』》")
    private static let terminalMarks: Set<Character> = [".", "?", "!", "。", "？", "！", "；", "："]

    public init() {}

    public func join(revision: UInt64, joinable: Bool, next: String) -> String? {
        guard joinable, let previous, previous.revision == revision else {
            return nil
        }
        return Self.joinTexts(previous: previous.text, next: next)
    }

    public func record(revision: UInt64, joinable: Bool, inserted: String) {
        previous = joinable ? Inserted(revision: revision, text: inserted) : nil
    }

    public func clear() {
        previous = nil
    }

    public static func joinTexts(previous: String, next: String) -> String {
        let sentenceStart = endsSentence(previous)
        var adjusted = setInitialCase(next, uppercase: sentenceStart)
        if let prevChar = previous.last, let firstChar = adjusted.first,
           SmartSpacing.needsJoinSpace(after: prevChar, before: firstChar)
        {
            adjusted.insert(" ", at: adjusted.startIndex)
        }
        return adjusted
    }

    public static func endsSentence(_ text: String) -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        var s = trimmed[...]
        while let last = s.last, last.unicodeScalars.allSatisfy({ trailingWrappers.contains($0) }) {
            s = s.dropLast()
        }
        guard let last = s.last else { return true }
        return terminalMarks.contains(last)
    }

    public static func setInitialCase(_ text: String, uppercase: Bool) -> String {
        guard let alphaIdx = text.firstIndex(where: { $0.isLetter }) else {
            return text
        }
        let ch = text[alphaIdx]
        let nextIdx = text.index(after: alphaIdx)
        if uppercase && ch.isLowercase {
            return String(text[..<alphaIdx]) + String(ch).uppercased() + String(text[nextIdx...])
        }
        if !uppercase && ch.isUppercase && isContinuationWord(text[alphaIdx...]) {
            return String(text[..<alphaIdx]) + String(ch).lowercased() + String(text[nextIdx...])
        }
        return text
    }

    private static func isContinuationWord(_ slice: Substring) -> Bool {
        let word = slice.prefix(while: { $0.isLetter || $0 == "'" })
        return sentenceContinuers.contains(word.lowercased())
    }
}
