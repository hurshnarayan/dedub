import ApplicationServices
import Foundation

/// Confusion pair promoted from a user correction (canonical target term paired
/// with the misheard words that appeared right after pasting).
public struct CorrectionPair: Equatable, Hashable {
    public let term: String
    public let misheard: String

    public init(term: String, misheard: String) {
        self.term = term
        self.misheard = misheard
    }
}

/// Pure Longest-Common-Subsequence word diff learner that inspects user edits
/// inside the most recently pasted dictation span to discover custom names,
/// acronyms, camelCase/code tokens, and mixed alphanumeric identifiers.
public enum CorrectionTerms {
    public static let maxLearned = 5
    public static let maxFieldWords = 400
    public static let maxPhraseWords = 3
    public static let maxMisheardWords = 4
    public static let maxTermChars = 64
    public static let maxChangedPercent = 60
    public static let minChangedWords = 3

    public struct Outcome: Equatable {
        public let terms: [String]
        public let pairs: [CorrectionPair]
    }

    private struct Token {
        let raw: String
        let core: String
        let startOffset: Int // UTF-16 or index order among characters
        let endOffset: Int
    }

    public static func extract(
        baseline: String,
        inserted: String,
        edited: String,
        known: [String]
    ) -> Outcome {
        if edited == baseline {
            return Outcome(terms: [], pairs: [])
        }
        let insertedTrim = inserted.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !insertedTrim.isEmpty else {
            return Outcome(terms: [], pairs: [])
        }

        let baseWords = tokenize(baseline)
        let editedWords = tokenize(edited)
        if baseWords.count > maxFieldWords || editedWords.count > maxFieldWords {
            return Outcome(terms: [], pairs: [])
        }

        guard let insertedSpan = lastWholeOccurrence(of: insertedTrim, in: baseline) else {
            return Outcome(terms: [], pairs: [])
        }

        let spanTokenRange = tokenIndicesCovering(tokens: baseWords, span: insertedSpan, in: baseline)
        guard !spanTokenRange.isEmpty else {
            return Outcome(terms: [], pairs: [])
        }

        let baseCores = baseWords.map(\.core)
        let editedCores = editedWords.map(\.core)
        let hunks = replacementHunks(from: baseCores, to: editedCores)

        // Check rewrite guard: if user rewrote >60% of the pasted words (and >3 words), skip learning.
        var replacedInSpan = 0
        for h in hunks {
            let overlap = h.oldRange.clamped(to: spanTokenRange)
            replacedInSpan += overlap.count
        }
        let spanCount = spanTokenRange.count
        if replacedInSpan > minChangedWords && (replacedInSpan * 100) > (spanCount * maxChangedPercent) {
            return Outcome(terms: [], pairs: [])
        }

        let knownLower = Set(known.map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() })
        var learned: [String] = []
        var pairs: [CorrectionPair] = []
        var seenLower = Set<String>()

        for hunk in hunks {
            // Only read replacement hunks (must replace words that began inside pasted span).
            guard !hunk.oldRange.isEmpty, !hunk.newRange.isEmpty else { continue }
            guard spanTokenRange.contains(hunk.oldRange.lowerBound) else { continue }

            let addedTokens = Array(editedWords[hunk.newRange])
            let oldTokens = Array(baseWords[hunk.oldRange])
            let oldPhrase = oldTokens.map(\.core).joined(separator: " ")

            // Find runs of name-like added tokens up to maxPhraseWords.
            var idx = 0
            while idx < addedTokens.count {
                let absIdx = hunk.newRange.lowerBound + idx
                let tok = addedTokens[idx]
                if isNameLike(tok.core, index: absIdx, tokens: editedWords) {
                    var runEnd = idx + 1
                    while runEnd < addedTokens.count && (runEnd - idx) < maxPhraseWords {
                        let nextAbs = hunk.newRange.lowerBound + runEnd
                        if isNameLike(addedTokens[runEnd].core, index: nextAbs, tokens: editedWords) {
                            runEnd += 1
                        } else {
                            break
                        }
                    }
                    let phrase = addedTokens[idx..<runEnd].map(\.core).joined(separator: " ")
                    let phraseLower = phrase.lowercased()
                    if phrase.count <= maxTermChars,
                       phrase != oldPhrase,
                       !knownLower.contains(phraseLower),
                       !seenLower.contains(phraseLower)
                    {
                        learned.append(phrase)
                        seenLower.insert(phraseLower)
                        if oldTokens.count <= maxMisheardWords && !oldPhrase.isEmpty && oldPhrase.lowercased() != phraseLower {
                            pairs.append(CorrectionPair(term: phrase, misheard: oldPhrase))
                        }
                        if learned.count >= maxLearned {
                            return Outcome(terms: learned, pairs: pairs)
                        }
                    }
                    idx = runEnd
                } else {
                    idx += 1
                }
            }
        }

        return Outcome(terms: learned, pairs: pairs)
    }

    private struct Hunk {
        let oldRange: Range<Int>
        let newRange: Range<Int>
    }

    private static func replacementHunks(from a: [String], to b: [String]) -> [Hunk] {
        let n = a.count
        let m = b.count
        var dp = Array(repeating: Array(repeating: 0, count: m + 1), count: n + 1)
        if n > 0 && m > 0 {
            for i in stride(from: n - 1, through: 0, by: -1) {
                for j in stride(from: m - 1, through: 0, by: -1) {
                    if a[i] == b[j] {
                        dp[i][j] = 1 + dp[i + 1][j + 1]
                    } else {
                        dp[i][j] = max(dp[i + 1][j], dp[i][j + 1])
                    }
                }
            }
        }

        var hunks: [Hunk] = []
        var i = 0
        var j = 0
        while i < n || j < m {
            if i < n && j < m && a[i] == b[j] {
                i += 1
                j += 1
                continue
            }
            let startI = i
            let startJ = j
            while i < n || j < m {
                if i < n && j < m && a[i] == b[j] {
                    break
                }
                if i < n && (j == m || dp[i + 1][j] >= dp[i][j + 1]) {
                    i += 1
                } else {
                    j += 1
                }
            }
            hunks.append(Hunk(oldRange: startI..<i, newRange: startJ..<j))
        }
        return hunks
    }

    private static func tokenize(_ text: String) -> [Token] {
        var out: [Token] = []
        var i = text.startIndex
        var offset = 0

        func isCJK(_ ch: Character) -> Bool {
            ch.unicodeScalars.contains {
                (0x4E00...0x9FFF).contains($0.value) || (0x3400...0x4DBF).contains($0.value) || (0x3040...0x30FF).contains($0.value)
            }
        }

        while i < text.endIndex {
            while i < text.endIndex && text[i].isWhitespace {
                i = text.index(after: i)
                offset += 1
            }
            if i >= text.endIndex { break }

            let startIdx = i
            let startOff = offset
            if isCJK(text[i]) {
                i = text.index(after: i)
                offset += 1
            } else {
                while i < text.endIndex && !text[i].isWhitespace && !isCJK(text[i]) {
                    i = text.index(after: i)
                    offset += 1
                }
            }
            let raw = String(text[startIdx..<i])
            let core = stripEdgePunct(raw)
            if !core.isEmpty {
                out.append(Token(raw: raw, core: core, startOffset: startOff, endOffset: offset))
            }
        }
        return out
    }

    private static func stripEdgePunct(_ s: String) -> String {
        var scalars = Array(s.unicodeScalars)
        while let first = scalars.first, !CharacterSet.alphanumerics.contains(first) {
            scalars.removeFirst()
        }
        while let last = scalars.last, !CharacterSet.alphanumerics.contains(last) {
            scalars.removeLast()
        }
        return String(String.UnicodeScalarView(scalars))
    }

    private static func lastWholeOccurrence(of needle: String, in haystack: String) -> Range<Int>? {
        let hayChars = Array(haystack)
        let needleChars = Array(needle)
        guard !needleChars.isEmpty, hayChars.count >= needleChars.count else { return nil }

        for start in stride(from: hayChars.count - needleChars.count, through: 0, by: -1) {
            if Array(hayChars[start..<(start + needleChars.count)]) != needleChars {
                continue
            }
            let beforeOK = start == 0 || !(hayChars[start - 1].isLetter || hayChars[start - 1].isNumber)
            let afterIdx = start + needleChars.count
            let afterOK = afterIdx == hayChars.count || !(hayChars[afterIdx].isLetter || hayChars[afterIdx].isNumber)
            if beforeOK && afterOK {
                return start..<afterIdx
            }
        }
        return nil
    }

    private static func tokenIndicesCovering(tokens: [Token], span: Range<Int>, in _: String) -> Range<Int> {
        var firstIdx: Int?
        var lastIdx: Int?
        for (idx, tok) in tokens.enumerated() {
            if tok.endOffset > span.lowerBound && tok.startOffset < span.upperBound {
                if firstIdx == nil { firstIdx = idx }
                lastIdx = idx
            }
        }
        guard let firstIdx, let lastIdx else { return 0..<0 }
        return firstIdx..<(lastIdx + 1)
    }

    private static func isNameLike(_ word: String, index: Int, tokens: [Token]) -> Bool {
        let letters = word.filter(\.isLetter)
        guard letters.count >= 2 else { return false }

        let beforeApostrophe = word.split(separator: "'").first.map(String.init) ?? word
        if beforeApostrophe.lowercased() == "i" {
            return false
        }

        let hasDigit = word.contains(where: \.isNumber)
        let allUpper = letters.allSatisfy(\.isUppercase)
        let internalUpper = letters.dropFirst().contains(where: \.isUppercase)
        if allUpper || internalUpper || hasDigit {
            return true
        }

        // Plain Capitalized word counts when NOT starting a sentence.
        guard let first = word.first, first.isUppercase else {
            return false
        }
        return !startsSentence(at: index, tokens: tokens)
    }

    private static func startsSentence(at index: Int, tokens: [Token]) -> Bool {
        if index <= 0 { return true }
        let prev = tokens[index - 1].raw
        let stripped = prev.trimmingCharacters(in: CharacterSet(charactersIn: "'\"”’)]}）】【」』》"))
        return stripped.hasSuffix(".") || stripped.hasSuffix("?") || stripped.hasSuffix("!") || stripped.hasSuffix(":")
    }
}

/// Observes the pasted Accessibility text field briefly after insertion (`100ms`
/// polling up to 5 minutes, stopping immediately on focus change or superseding
/// paste) to auto-learn manual vocabulary edits.
public final class CorrectionWatch {
    private var watchTask: Task<Void, Never>?
    private var generation: UInt64 = 0

    public init() {}

    public func cancel() {
        generation &+= 1
        watchTask?.cancel()
        watchTask = nil
    }

    public func watch(
        inserted: String,
        focus: AccessibilityCaret.FocusSnapshot?,
        knownVocabulary: @escaping () -> [String],
        isEnabled: @escaping () -> Bool,
        onLearn: @escaping (CorrectionTerms.Outcome) -> Void
    ) {
        cancel()
        guard let focus, isEnabled(), !inserted.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return
        }
        generation &+= 1
        let gen = generation

        watchTask = Task { @MainActor [weak self] in
            // Wait for Cmd-V / burst typing to settle into the target control (up to 1.0s landing retry).
            var baseline: String?
            for _ in 0..<10 {
                if Task.isCancelled || self?.generation != gen || !isEnabled() { return }
                try? await Task.sleep(nanoseconds: 100_000_000)
                guard AccessibilityCaret.isFocusedUnchanged(focus) else { return }
                if let text = AccessibilityCaret.fieldText(focus.element),
                   text.contains(inserted.trimmingCharacters(in: .whitespacesAndNewlines))
                {
                    baseline = text
                    break
                }
            }
            guard let baseline else { return }
            var latestText = baseline

            // Poll at 100ms up to 5 minutes until focus leaves or field empties.
            let maxTicks = 5 * 60 * 10
            for _ in 0..<maxTicks {
                if Task.isCancelled || self?.generation != gen || !isEnabled() { break }
                try? await Task.sleep(nanoseconds: 100_000_000)
                guard AccessibilityCaret.isFocusedUnchanged(focus),
                      let current = AccessibilityCaret.fieldText(focus.element),
                      !current.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                else {
                    break
                }
                latestText = current
            }

            guard isEnabled(), self?.generation == gen, latestText != baseline else { return }
            let outcome = CorrectionTerms.extract(
                baseline: baseline,
                inserted: inserted,
                edited: latestText,
                known: knownVocabulary()
            )
            if !outcome.terms.isEmpty {
                onLearn(outcome)
            }
        }
    }
}
