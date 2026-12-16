import DedubKit
import Foundation

enum ModelQualityMode: String, CaseIterable, Identifiable {
    case auto = "auto"
    case quality = "quality"
    case compact = "compact"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .auto: return "Auto (System)"
        case .quality: return "Best quality"
        case .compact: return "Fast & compact"
        }
    }

    var subtitle: String {
        switch self {
        case .auto: return "Picks the best model for your Mac's memory and cores"
        case .quality: return "Prefer Whisper Turbo and Parakeet v3"
        case .compact: return "Use lightweight Whisper Small for lower memory"
        }
    }
}

struct SpokenLanguageOption: Identifiable, Equatable {
    var id: String { code }
    let code: String
    let name: String
}

enum SpokenLanguageCatalog {
    static let all: [SpokenLanguageOption] = [
        SpokenLanguageOption(code: "en", name: "English"),
        SpokenLanguageOption(code: "hi", name: "Hindi"),
        SpokenLanguageOption(code: "hinglish", name: "Hinglish"),
        SpokenLanguageOption(code: "es", name: "Español"),
        SpokenLanguageOption(code: "pt", name: "Português"),
        SpokenLanguageOption(code: "fr", name: "Français"),
        SpokenLanguageOption(code: "de", name: "Deutsch"),
        SpokenLanguageOption(code: "it", name: "Italiano"),
        SpokenLanguageOption(code: "ja", name: "日本語"),
        SpokenLanguageOption(code: "zh", name: "中文"),
        SpokenLanguageOption(code: "ko", name: "한국어"),
        SpokenLanguageOption(code: "ar", name: "العربية"),
        SpokenLanguageOption(code: "ru", name: "Русский"),
        SpokenLanguageOption(code: "nl", name: "Nederlands"),
        SpokenLanguageOption(code: "pl", name: "Polski"),
        SpokenLanguageOption(code: "tr", name: "Türkçe"),
        SpokenLanguageOption(code: "ta", name: "தமிழ்"),
        SpokenLanguageOption(code: "te", name: "తెలుగు"),
        SpokenLanguageOption(code: "mr", name: "मराठी"),
        SpokenLanguageOption(code: "bn", name: "বাংলা"),
        SpokenLanguageOption(code: "pa", name: "ਪੰਜਾਬੀ"),
        SpokenLanguageOption(code: "gu", name: "ગુજરાતી"),
        SpokenLanguageOption(code: "ur", name: "اردو"),
    ]

    static func name(for code: String) -> String {
        let lower = code.lowercased()
        if lower == "auto" { return "Auto" }
        return all.first(where: { $0.code == lower })?.name ?? code.uppercased()
    }
}

enum CleanupEngine: String, CaseIterable, Identifiable {
    case deterministic = "deterministic"
    case smartLocal = "smart_local"
    case appleIntelligence = "apple_intelligence"
    case off = "off"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .deterministic: return "Standard (Deterministic)"
        case .smartLocal: return "Smart Cleanup (Experimental)"
        case .appleIntelligence: return "Apple Intelligence"
        case .off: return "Off (Raw transcript)"
        }
    }

    var subtitle: String {
        switch self {
        case .deterministic:
            return "Conservative rule-based formatting, ITN, and filler cleanup (default)"
        case .smartLocal:
            return "Offline 2B GGUF model with semantic validation and deterministic fallback"
        case .appleIntelligence:
            return "Built-in macOS on-device polish (English, Spanish, Portuguese only)"
        case .off:
            return "Delivers raw speech recognition output with no cleanup applied"
        }
    }
}

enum ShortcutMode: String, CaseIterable, Identifiable {
    case toggle = "toggle"
    case hold = "hold"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .toggle: return "Toggle"
        case .hold: return "Hold to talk"
        }
    }

    var detail: String {
        switch self {
        case .toggle: return "Press ⌘ ⌃ A to start and press again to stop"
        case .hold: return "Hold ⌘ ⌃ A while speaking and release to finish"
        }
    }
}

struct DictationEntry: Codable, Identifiable, Equatable {
    let id: UUID
    let date: Date
    let language: String
    let durationSeconds: Double
    let text: String
    var pasted: Bool
    var delivery: InsertionDelivery?
#if DEDUB_EXPERIMENTAL
    var diagnosticSessionId: String?
#endif

    var deliveryLabel: String {
        delivery?.historyLabel ?? (pasted ? "Earlier insertion, unverified" : "Earlier clipboard copy")
    }
}

struct LanguagePackInfo: Identifiable, Equatable {
    var id: String { language }
    let language: String
    let displayName: String
    let streamingModel: String
    let finalModel: String
    let boostingDict: String
    let werThreshold: Double
    let dictWords: [String]

    var friendlySummary: String {
        switch language.lowercased() {
        case "auto": return "Automatically detects from your chosen spoken languages"
        case "en": return "Live preview while speaking with high-accuracy English finish"
        case "es": return "Offline Spanish dictation"
        case "pt": return "Offline Portuguese dictation"
        case "hi": return "Offline Hindi dictation"
        case "hinglish": return "Mixed Hindi and English in the same sentence"
        default: return "Offline speech pack"
        }
    }

    var accuracyGoalLabel: String {
        let pct = Int((1.0 - werThreshold) * 100)
        return "Target \(pct)%+ accuracy"
    }
}

enum TextPreview {
    private static let fillers = ["um", "uh", "uhm", "er", "erm", "ah", "hmm", "mm"]

    /// Live preview of filler removal and custom vocabulary spelling for Output's "Try it" box.
    static func apply(_ input: String, stripFillers: Bool, vocabulary: [String]) -> String {
        var out = input
        if stripFillers {
            for word in fillers {
                let pattern = "(?i)(^|\\s)" + NSRegularExpression.escapedPattern(for: word) + "[,\\.]?(?=\\s|$)"
                if let re = try? NSRegularExpression(pattern: pattern) {
                    out = re.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: "$1")
                }
            }
            out = out.replacingOccurrences(of: "\\s{2,}", with: " ", options: .regularExpression)
                .trimmingCharacters(in: .whitespacesAndNewlines)
        }
        for term in vocabulary.sorted(by: { $0.count > $1.count }) {
            let chars = term.filter { !$0.isWhitespace && $0 != "-" }
                .map { NSRegularExpression.escapedPattern(for: String($0)) }
            guard !chars.isEmpty else { continue }
            let pattern = "(?<![\\p{L}\\p{N}])" + chars.joined(separator: "[\\s\\-]?") + "(?![\\p{L}\\p{N}])"
            if let re = try? NSRegularExpression(pattern: pattern, options: .caseInsensitive) {
                let escaped = NSRegularExpression.escapedTemplate(for: term)
                out = re.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: escaped)
            }
        }
        return out
    }
}

@MainActor
final class HistoryStore: ObservableObject {
    @Published private(set) var entries: [DictationEntry] = []

    private let fileURL: URL

    init() {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? FileManager.default.homeDirectoryForCurrentUser
        let dir = base.appendingPathComponent("dedub", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        self.fileURL = dir.appendingPathComponent("history.jsonl")
        load()
    }

    func append(_ entry: DictationEntry) {
        entries.insert(entry, at: 0)
        if entries.count > 250 {
            entries = Array(entries.prefix(250))
        }
        persistAll()
    }

    func delete(id: UUID) {
#if DEDUB_EXPERIMENTAL
        if let match = entries.first(where: { $0.id == id }) {
            let sid = match.diagnosticSessionId ?? id.uuidString
            CleanupDiagnosticLog.deleteEntry(sessionId: sid)
        }
#endif
        entries.removeAll { $0.id == id }
        persistAll()
    }

    func confirmInsertion(id: UUID) {
        guard let index = entries.firstIndex(where: { $0.id == id }),
              entries[index].delivery == .sentUnconfirmed
        else { return }
        entries[index].delivery = .confirmed
        entries[index].pasted = true
        persistAll()
    }

    func clear() {
        entries.removeAll()
        try? FileManager.default.removeItem(at: fileURL)
    }

    private func load() {
        guard let data = try? Data(contentsOf: fileURL),
              let text = String(data: data, encoding: .utf8) else { return }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        var loaded: [DictationEntry] = []
        for line in text.split(separator: "\n") {
            guard let item = try? decoder.decode(DictationEntry.self, from: Data(line.utf8)) else { continue }
            loaded.append(item)
        }
        entries = loaded.reversed()
    }

    private func persistAll() {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        let lines = entries.reversed().compactMap { entry -> String? in
            guard let data = try? encoder.encode(entry) else { return nil }
            return String(data: data, encoding: .utf8)
        }
        let body = lines.joined(separator: "\n") + (lines.isEmpty ? "" : "\n")
        try? body.write(to: fileURL, atomically: true, encoding: .utf8)
    }
}

enum PackCatalog {
    static func loadAll() -> [LanguagePackInfo] {
        var candidates: [String] = []
        if let resPacks = Bundle.main.resourceURL?.appendingPathComponent("packs").path {
            candidates.append(resPacks)
        }
        candidates.append(contentsOf: ["packs", "../packs"])
        guard let dir = candidates.first(where: { FileManager.default.fileExists(atPath: $0) }) else {
            return defaults
        }
        let root = URL(fileURLWithPath: dir).deletingLastPathComponent().path
        guard let files = try? FileManager.default.contentsOfDirectory(atPath: dir) else {
            return defaults
        }
        var parsed: [LanguagePackInfo] = []
        for file in files where file.hasSuffix(".yaml") {
            let full = (dir as NSString).appendingPathComponent(file)
            if let info = parsePack(at: full, root: root) {
                parsed.append(info)
            }
        }
        if parsed.isEmpty { return defaults }
        return parsed.sorted { a, b in
            if a.language == "en" { return true }
            if b.language == "en" { return false }
            return a.language < b.language
        }
    }

    private static func parsePack(at path: String, root: String) -> LanguagePackInfo? {
        guard let raw = try? String(contentsOfFile: path, encoding: .utf8) else { return nil }
        var language = ""
        var displayName = ""
        var streaming = ""
        var finalModel = ""
        var dictPath = ""
        var wer = 0.12

        for line in raw.components(separatedBy: .newlines) {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty || trimmed.hasPrefix("#") || trimmed.hasPrefix("-") { continue }
            guard let colon = trimmed.firstIndex(of: ":") else { continue }
            let key = trimmed[..<colon].trimmingCharacters(in: .whitespaces)
            var val = trimmed[trimmed.index(after: colon)...].trimmingCharacters(in: .whitespaces)
            if let hash = val.firstIndex(of: "#") {
                val = String(val[..<hash]).trimmingCharacters(in: .whitespaces)
            }
            val = val.trimmingCharacters(in: CharacterSet(charactersIn: "\"'"))
            switch key {
            case "language": language = val
            case "display_name": displayName = val
            case "streaming_model": streaming = val
            case "final_model": finalModel = val
            case "boosting_dict": dictPath = val
            case "wer_threshold": wer = Double(val) ?? wer
            default: break
            }
        }
        guard !language.isEmpty else { return nil }
        var words: [String] = []
        if !dictPath.isEmpty {
            let fullDict = dictPath.hasPrefix("/") ? dictPath : (root as NSString).appendingPathComponent(dictPath)
            if let dictRaw = try? String(contentsOfFile: fullDict, encoding: .utf8) {
                words = dictRaw.components(separatedBy: .newlines).compactMap { line in
                    let noComment = line.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
                    let w = noComment.trimmingCharacters(in: .whitespacesAndNewlines)
                    return w.isEmpty ? nil : w
                }
            }
        }
        return LanguagePackInfo(
            language: language,
            displayName: displayName.isEmpty ? language.uppercased() : displayName,
            streamingModel: streaming,
            finalModel: finalModel,
            boostingDict: dictPath,
            werThreshold: wer,
            dictWords: words
        )
    }

    private static let defaults: [LanguagePackInfo] = [
        LanguagePackInfo(language: "en", displayName: "English", streamingModel: "streaming-zipformer-en-20M", finalModel: "whisper-small", boostingDict: "dicts/en.txt", werThreshold: 0.08, dictWords: []),
        LanguagePackInfo(language: "es", displayName: "Español", streamingModel: "streaming-zipformer-en-20M", finalModel: "whisper-small", boostingDict: "dicts/es.txt", werThreshold: 0.08, dictWords: []),
        LanguagePackInfo(language: "pt", displayName: "Português", streamingModel: "streaming-zipformer-en-20M", finalModel: "whisper-small", boostingDict: "dicts/pt.txt", werThreshold: 0.08, dictWords: []),
        LanguagePackInfo(language: "hi", displayName: "Hindi", streamingModel: "whisper-small-chunked", finalModel: "whisper-small", boostingDict: "dicts/hi.txt", werThreshold: 0.12, dictWords: []),
        LanguagePackInfo(language: "hinglish", displayName: "Hinglish", streamingModel: "whisper-small-chunked", finalModel: "whisper-small", boostingDict: "dicts/hinglish.txt", werThreshold: 0.12, dictWords: []),
    ]
}
