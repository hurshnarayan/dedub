#if DEDUB_EXPERIMENTAL
import Foundation

public enum FeedbackRating: String, Codable, CaseIterable, Sendable {
    case good = "good"
    case bad = "bad"
}

public enum FeedbackCategory: String, Codable, CaseIterable, Identifiable, Sendable {
    case missingContext = "missing_context"
    case incorrectTranscription = "incorrect_transcription"
    case poorGrammar = "poor_grammar"
    case unnaturalSentenceStructure = "unnatural_sentence_structure"
    case hallucination = "hallucination"
    case inventedAnswers = "invented_answers"
    case incorrectNumbersOrDates = "incorrect_numbers_or_dates"
    case nameRecognition = "name_recognition"
    case droppedNegation = "dropped_negation"
    case unresolvedSelfCorrection = "unresolved_self_correction"
    case incorrectLanguageOrScript = "incorrect_language_or_script"
    case other = "other"

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .missingContext: return "Missing context"
        case .incorrectTranscription: return "Incorrect transcription"
        case .poorGrammar: return "Poor grammar"
        case .unnaturalSentenceStructure: return "Unnatural sentence structure"
        case .hallucination: return "Hallucination"
        case .inventedAnswers: return "Invented answers"
        case .incorrectNumbersOrDates: return "Incorrect numbers or dates"
        case .nameRecognition: return "Name recognition"
        case .droppedNegation: return "Dropped negation"
        case .unresolvedSelfCorrection: return "Unresolved self-correction"
        case .incorrectLanguageOrScript: return "Incorrect language or script"
        case .other: return "Other"
        }
    }
}

public enum AudioRetentionPolicy: String, Codable, CaseIterable, Identifiable, Sendable {
    case off = "off"
    case onBadFeedback = "on_bad_feedback"
    case allOptedIn = "all_opted_in"

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .off: return "Off (default)"
        case .onBadFeedback: return "Only when marked Bad"
        case .allOptedIn: return "All diagnostic dictations"
        }
    }

    public var description: String {
        switch self {
        case .off:
            return "No audio recordings are saved to disk"
        case .onBadFeedback:
            return "Holds only the latest dictation briefly in memory and saves a local WAV if you mark it Bad"
        case .allOptedIn:
            return "Saves local 16 kHz WAV audio for every opted-in dictation session so ASR and cleanup mistakes can be separated later"
        }
    }
}

public struct FeedbackReview: Codable, Equatable, Sendable {
    public var rating: FeedbackRating?
    public var intendedOutput: String?
    public var failureCategory: FeedbackCategory?
    public var reviewedAt: String?
    public var audioApprovedForExport: Bool?
    public var notes: String?

    public init(
        rating: FeedbackRating? = nil,
        intendedOutput: String? = nil,
        failureCategory: FeedbackCategory? = nil,
        reviewedAt: String? = nil,
        audioApprovedForExport: Bool? = nil,
        notes: String? = nil
    ) {
        self.rating = rating
        self.intendedOutput = intendedOutput
        self.failureCategory = failureCategory
        self.reviewedAt = reviewedAt
        self.audioApprovedForExport = audioApprovedForExport
        self.notes = notes
    }
}

/// Strictly opt-in, local-only JSONL comparison logger recording raw ASR text,
/// deterministic cleanup, generated Smart Cleanup output, validator rejection reasons,
/// delivered text, optional user reviews, and explicitly consented local WAV references.
/// Never uploads or runs when disabled.
public enum CleanupDiagnosticLog {
    public struct Entry: Codable, Equatable, Sendable {
        public var schemaVersion: Int
        public var sessionId: String
        public var timestamp: String
        public var requestedLanguage: String
        public var detectedLanguage: String
        public var asrModel: String
        public var cleanupMode: String
        public var model: String
        public var cleanupCheckpoint: String
        public var cleanupQuantization: String
        public var rawTranscription: String
        public var deterministicTranscription: String
        public var generatedCleanup: String
        public var deliveredText: String
        public var fallbackUsed: Bool
        public var rejectReasons: [String]
        public var asrMS: Double
        public var cleanupMS: Double
        public var validationMS: Double
        public var totalProcessingMS: Double
        public var stopToDispatchMS: Double
        public var wordCount: Int
        public var audioDurationS: Double
        public var appVersion: String
        public var buildIdentifier: String
        public var delivery: String
        public var audioRelativePath: String?
        public var review: FeedbackReview?

        public init(
            schemaVersion: Int = 2,
            sessionId: String = UUID().uuidString,
            timestamp: String,
            requestedLanguage: String,
            detectedLanguage: String,
            asrModel: String = "",
            cleanupMode: String,
            model: String,
            cleanupCheckpoint: String? = nil,
            cleanupQuantization: String? = nil,
            rawTranscription: String,
            deterministicTranscription: String = "",
            generatedCleanup: String,
            deliveredText: String,
            fallbackUsed: Bool,
            rejectReasons: [String],
            asrMS: Double,
            cleanupMS: Double,
            validationMS: Double = 0,
            totalProcessingMS: Double? = nil,
            stopToDispatchMS: Double,
            wordCount: Int = 0,
            audioDurationS: Double = 0,
            appVersion: String = "",
            buildIdentifier: String = "",
            delivery: String,
            audioRelativePath: String? = nil,
            review: FeedbackReview? = nil
        ) {
            let parsed = CleanupDiagnosticLog.parseModelParts(model)
            self.schemaVersion = schemaVersion
            self.sessionId = sessionId
            self.timestamp = timestamp
            self.requestedLanguage = requestedLanguage
            self.detectedLanguage = detectedLanguage
            self.asrModel = asrModel
            self.cleanupMode = cleanupMode
            self.model = model
            self.cleanupCheckpoint = cleanupCheckpoint ?? parsed.checkpoint
            self.cleanupQuantization = cleanupQuantization ?? parsed.quantization
            self.rawTranscription = rawTranscription
            self.deterministicTranscription = deterministicTranscription
            self.generatedCleanup = generatedCleanup
            self.deliveredText = deliveredText
            self.fallbackUsed = fallbackUsed
            self.rejectReasons = rejectReasons
            self.asrMS = asrMS
            self.cleanupMS = cleanupMS
            self.validationMS = validationMS
            self.totalProcessingMS = totalProcessingMS ?? stopToDispatchMS
            self.stopToDispatchMS = stopToDispatchMS
            self.wordCount = wordCount
            self.audioDurationS = audioDurationS
            self.appVersion = appVersion
            self.buildIdentifier = buildIdentifier
            self.delivery = delivery
            self.audioRelativePath = audioRelativePath
            self.review = review
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            let schema = try c.decodeIfPresent(Int.self, forKey: .schemaVersion) ?? 1
            let ts = try c.decodeIfPresent(String.self, forKey: .timestamp) ?? ""
            let req = try c.decodeIfPresent(String.self, forKey: .requestedLanguage) ?? ""
            let det = try c.decodeIfPresent(String.self, forKey: .detectedLanguage) ?? ""
            let mod = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
            let parsed = CleanupDiagnosticLog.parseModelParts(mod)
            let stopDispatch = try c.decodeIfPresent(Double.self, forKey: .stopToDispatchMS) ?? 0
            let delivered = try c.decodeIfPresent(String.self, forKey: .deliveredText) ?? ""
            let fallbackSid = try c.decodeIfPresent(String.self, forKey: .sessionId) ?? ts

            self.schemaVersion = schema
            self.sessionId = fallbackSid.isEmpty ? UUID().uuidString : fallbackSid
            self.timestamp = ts
            self.requestedLanguage = req
            self.detectedLanguage = det
            self.asrModel = try c.decodeIfPresent(String.self, forKey: .asrModel) ?? ""
            self.cleanupMode = try c.decodeIfPresent(String.self, forKey: .cleanupMode) ?? ""
            self.model = mod
            self.cleanupCheckpoint = try c.decodeIfPresent(String.self, forKey: .cleanupCheckpoint) ?? parsed.checkpoint
            self.cleanupQuantization = try c.decodeIfPresent(String.self, forKey: .cleanupQuantization) ?? parsed.quantization
            self.rawTranscription = try c.decodeIfPresent(String.self, forKey: .rawTranscription) ?? ""
            self.deterministicTranscription = try c.decodeIfPresent(String.self, forKey: .deterministicTranscription) ?? ""
            self.generatedCleanup = try c.decodeIfPresent(String.self, forKey: .generatedCleanup) ?? ""
            self.deliveredText = delivered
            self.fallbackUsed = try c.decodeIfPresent(Bool.self, forKey: .fallbackUsed) ?? false
            self.rejectReasons = try c.decodeIfPresent([String].self, forKey: .rejectReasons) ?? []
            self.asrMS = try c.decodeIfPresent(Double.self, forKey: .asrMS) ?? 0
            self.cleanupMS = try c.decodeIfPresent(Double.self, forKey: .cleanupMS) ?? 0
            self.validationMS = try c.decodeIfPresent(Double.self, forKey: .validationMS) ?? 0
            self.totalProcessingMS = try c.decodeIfPresent(Double.self, forKey: .totalProcessingMS) ?? stopDispatch
            self.stopToDispatchMS = stopDispatch
            let computedWC = delivered.split(whereSeparator: { $0.isWhitespace }).count
            self.wordCount = try c.decodeIfPresent(Int.self, forKey: .wordCount) ?? computedWC
            self.audioDurationS = try c.decodeIfPresent(Double.self, forKey: .audioDurationS) ?? 0
            self.appVersion = try c.decodeIfPresent(String.self, forKey: .appVersion) ?? ""
            self.buildIdentifier = try c.decodeIfPresent(String.self, forKey: .buildIdentifier) ?? ""
            self.delivery = try c.decodeIfPresent(String.self, forKey: .delivery) ?? ""
            self.audioRelativePath = try c.decodeIfPresent(String.self, forKey: .audioRelativePath)
            self.review = try c.decodeIfPresent(FeedbackReview.self, forKey: .review)
        }
    }

    private static let maxBytes: UInt64 = 16 * 1024 * 1024
    private static let ioQueue = DispatchQueue(label: "dev.dedub.diagnostics", qos: .utility)

    public static func parseModelParts(_ model: String) -> (checkpoint: String, quantization: String) {
        let trimmed = model.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return ("", "") }
        if trimmed == "apple-foundation-models" {
            return (trimmed, "system")
        }
        if trimmed == "go-deterministic" || trimmed == "off" {
            return (trimmed, "rules")
        }
        let quantSuffixes = ["Q4_K_M", "Q4_K_S", "Q5_K_M", "Q5_K_S", "Q6_K", "Q8_0", "F16", "Q4_0"]
        for q in quantSuffixes {
            let needle = "-" + q
            if trimmed.hasSuffix(needle) {
                let ckpt = String(trimmed.dropLast(needle.count))
                return (ckpt, q)
            }
        }
        return (trimmed, "")
    }

    public static var defaultLogURL: URL {
        let appSupport = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory())
        return appSupport
            .appendingPathComponent("Dedub", isDirectory: true)
            .appendingPathComponent("diagnostics", isDirectory: true)
            .appendingPathComponent("cleanup-compare.jsonl", isDirectory: false)
    }

    public static func resolvedLogURL(overridePath: String? = nil) -> URL {
        if let overridePath, !overridePath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return URL(fileURLWithPath: overridePath)
        }
        if let env = ProcessInfo.processInfo.environment["DEDUB_CLEANUP_DIAGNOSTICS_LOG"]?
            .trimmingCharacters(in: .whitespacesAndNewlines),
           !env.isEmpty {
            return URL(fileURLWithPath: env)
        }
        return defaultLogURL
    }

    public static func audioDirectoryURL(overridePath: String? = nil) -> URL {
        resolvedLogURL(overridePath: overridePath)
            .deletingLastPathComponent()
            .appendingPathComponent("audio", isDirectory: true)
    }

    public static func resolveAudioURL(relativePath: String?, overridePath: String? = nil) -> URL? {
        guard let rel = relativePath?.trimmingCharacters(in: .whitespacesAndNewlines), !rel.isEmpty else {
            return nil
        }
        let baseDir = resolvedLogURL(overridePath: overridePath).deletingLastPathComponent()
        let url = baseDir.appendingPathComponent(rel).standardizedFileURL
        guard url.path.hasPrefix(baseDir.standardizedFileURL.path + "/") else { return nil }
        return url
    }

    private static func isCollectionActive(enabled: Bool, overridePath: String?) -> Bool {
        let envSet = !(ProcessInfo.processInfo.environment["DEDUB_CLEANUP_DIAGNOSTICS_LOG"] ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return enabled || envSet || overridePath != nil
    }

    /// Synchronous append preserved for direct callers and unit tests.
    public static func record(_ entry: Entry, enabled: Bool, overridePath: String? = nil) {
        guard isCollectionActive(enabled: enabled, overridePath: overridePath) else { return }
        ioQueue.sync {
            writeEntryLocked(entry, overridePath: overridePath)
        }
    }

    /// Non-blocking diagnostic write used by the live dictation pipeline so disk I/O
    /// never delays text insertion or overlay updates.
    public static func recordAsync(
        _ entry: Entry,
        enabled: Bool,
        audioSamples: [Float]? = nil,
        overridePath: String? = nil,
        completion: ((Entry) -> Void)? = nil
    ) {
        guard isCollectionActive(enabled: enabled, overridePath: overridePath) else { return }
        ioQueue.async {
            var enriched = entry
            if let samples = audioSamples, !samples.isEmpty, enriched.audioRelativePath == nil {
                enriched.audioRelativePath = saveAudioLocked(samples: samples, sessionId: enriched.sessionId, overridePath: overridePath)
            }
            writeEntryLocked(enriched, overridePath: overridePath)
            if let completion {
                DispatchQueue.main.async { completion(enriched) }
            }
        }
    }

    /// Waits for any queued background diagnostic/audio writes to finish.
    public static func flush() {
        ioQueue.sync {}
    }

    public static func loadAll(overridePath: String? = nil) -> [Entry] {
        ioQueue.sync {
            loadAllLocked(overridePath: overridePath)
        }
    }

    @discardableResult
    public static func updateReview(sessionId: String, review: FeedbackReview, overridePath: String? = nil) -> Bool {
        ioQueue.sync {
            var entries = loadAllLocked(overridePath: overridePath)
            guard let idx = entries.firstIndex(where: { $0.sessionId == sessionId }) else { return false }
            entries[idx].review = review
            return rewriteAllLocked(entries, overridePath: overridePath)
        }
    }

    @discardableResult
    public static func attachAudio(sessionId: String, samples: [Float], overridePath: String? = nil) -> String? {
        guard !samples.isEmpty else { return nil }
        return ioQueue.sync {
            guard let rel = saveAudioLocked(samples: samples, sessionId: sessionId, overridePath: overridePath) else {
                return nil
            }
            var entries = loadAllLocked(overridePath: overridePath)
            if let idx = entries.firstIndex(where: { $0.sessionId == sessionId }) {
                entries[idx].audioRelativePath = rel
                _ = rewriteAllLocked(entries, overridePath: overridePath)
            }
            return rel
        }
    }

    public static func removeAudio(sessionId: String, overridePath: String? = nil) {
        ioQueue.sync {
            var entries = loadAllLocked(overridePath: overridePath)
            if let idx = entries.firstIndex(where: { $0.sessionId == sessionId }),
               let url = resolveAudioURL(relativePath: entries[idx].audioRelativePath, overridePath: overridePath) {
                try? FileManager.default.removeItem(at: url)
                entries[idx].audioRelativePath = nil
                entries[idx].review?.audioApprovedForExport = false
                _ = rewriteAllLocked(entries, overridePath: overridePath)
            } else {
                let candidate = audioDirectoryURL(overridePath: overridePath).appendingPathComponent("\(sessionId).wav")
                try? FileManager.default.removeItem(at: candidate)
            }
        }
    }

    public static func deleteEntry(sessionId: String, overridePath: String? = nil) {
        ioQueue.sync {
            var entries = loadAllLocked(overridePath: overridePath)
            for e in entries where e.sessionId == sessionId {
                if let url = resolveAudioURL(relativePath: e.audioRelativePath, overridePath: overridePath) {
                    try? FileManager.default.removeItem(at: url)
                }
            }
            entries.removeAll { $0.sessionId == sessionId }
            _ = rewriteAllLocked(entries, overridePath: overridePath)
        }
    }

    public static func clearAllAudio(overridePath: String? = nil) {
        ioQueue.sync {
            let dir = audioDirectoryURL(overridePath: overridePath)
            try? FileManager.default.removeItem(at: dir)
            var entries = loadAllLocked(overridePath: overridePath)
            var changed = false
            for idx in entries.indices where entries[idx].audioRelativePath != nil {
                entries[idx].audioRelativePath = nil
                entries[idx].review?.audioApprovedForExport = false
                changed = true
            }
            if changed {
                _ = rewriteAllLocked(entries, overridePath: overridePath)
            }
        }
    }

    public static func clear(overridePath: String? = nil) {
        ioQueue.sync {
            let url = resolvedLogURL(overridePath: overridePath)
            try? FileManager.default.removeItem(at: url)
            let rotated = url.deletingPathExtension().appendingPathExtension("prev.jsonl")
            try? FileManager.default.removeItem(at: rotated)
            try? FileManager.default.removeItem(at: audioDirectoryURL(overridePath: overridePath))
        }
    }

    public static func retainedAudioStats(overridePath: String? = nil) -> (fileCount: Int, totalBytes: UInt64) {
        ioQueue.sync {
            let dir = audioDirectoryURL(overridePath: overridePath)
            guard let files = try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: [.fileSizeKey], options: .skipsHiddenFiles) else {
                return (0, 0)
            }
            var count = 0
            var bytes: UInt64 = 0
            for f in files where f.pathExtension.lowercased() == "wav" {
                count += 1
                if let vals = try? f.resourceValues(forKeys: [.fileSizeKey]), let sz = vals.fileSize {
                    bytes += UInt64(max(0, sz))
                }
            }
            return (count, bytes)
        }
    }

    // MARK: - Locked I/O helpers

    private static func writeEntryLocked(_ entry: Entry, overridePath: String?) {
        let url = resolvedLogURL(overridePath: overridePath)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(entry),
              var line = String(data: data, encoding: .utf8) else { return }
        line.append("\n")

        try? FileManager.default.createDirectory(
            at: url.deletingLastPathComponent(),
            withIntermediateDirectories: true
        )
        if let attrs = try? FileManager.default.attributesOfItem(atPath: url.path),
           let size = attrs[.size] as? UInt64,
           size >= maxBytes {
            let rotated = url.deletingPathExtension().appendingPathExtension("prev.jsonl")
            try? FileManager.default.removeItem(at: rotated)
            try? FileManager.default.moveItem(at: url, to: rotated)
        }
        if FileManager.default.fileExists(atPath: url.path),
           let fh = try? FileHandle(forWritingTo: url) {
            _ = try? fh.seekToEnd()
            if let bytes = line.data(using: .utf8) {
                try? fh.write(contentsOf: bytes)
            }
            try? fh.close()
        } else if let bytes = line.data(using: .utf8) {
            try? bytes.write(to: url, options: .atomic)
        }
    }

    private static func loadAllLocked(overridePath: String?) -> [Entry] {
        let url = resolvedLogURL(overridePath: overridePath)
        guard let data = try? Data(contentsOf: url),
              let content = String(data: data, encoding: .utf8) else { return [] }
        let decoder = JSONDecoder()
        var out: [Entry] = []
        for line in content.split(separator: "\n") {
            let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, let item = try? decoder.decode(Entry.self, from: Data(trimmed.utf8)) else {
                continue
            }
            out.append(item)
        }
        return out
    }

    private static func rewriteAllLocked(_ entries: [Entry], overridePath: String?) -> Bool {
        let url = resolvedLogURL(overridePath: overridePath)
        if entries.isEmpty {
            try? FileManager.default.removeItem(at: url)
            return true
        }
        try? FileManager.default.createDirectory(
            at: url.deletingLastPathComponent(),
            withIntermediateDirectories: true
        )
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let payload = entries.compactMap { e -> String? in
            guard let data = try? encoder.encode(e) else { return nil }
            return String(data: data, encoding: .utf8)
        }.joined(separator: "\n") + "\n"
        do {
            try Data(payload.utf8).write(to: url, options: .atomic)
            return true
        } catch {
            return false
        }
    }

    private static func saveAudioLocked(samples: [Float], sessionId: String, overridePath: String?) -> String? {
        let safeID = sessionId.replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "..", with: "_")
        guard !safeID.isEmpty, !samples.isEmpty else { return nil }
        let dir = audioDirectoryURL(overridePath: overridePath)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let filename = "\(safeID).wav"
        let dst = dir.appendingPathComponent(filename, isDirectory: false)
        guard writeWAV16kMono(samples: samples, to: dst) else { return nil }
        return "audio/\(filename)"
    }

    public static func writeWAV16kMono(samples: [Float], to url: URL, sampleRate: UInt32 = 16_000) -> Bool {
        let dataBytes = UInt32(samples.count * 2)
        var data = Data(capacity: 44 + Int(dataBytes))
        func appendLE<T: FixedWidthInteger>(_ val: T) {
            var le = val.littleEndian
            withUnsafeBytes(of: &le) { data.append(contentsOf: $0) }
        }
        data.append(contentsOf: "RIFF".utf8)
        appendLE(UInt32(36) + dataBytes)
        data.append(contentsOf: "WAVEfmt ".utf8)
        appendLE(UInt32(16))       // PCM header size
        appendLE(UInt16(1))        // PCM format
        appendLE(UInt16(1))        // mono
        appendLE(sampleRate)       // 16000 Hz
        appendLE(sampleRate * 2)   // byte rate
        appendLE(UInt16(2))        // block align
        appendLE(UInt16(16))       // bits per sample
        data.append(contentsOf: "data".utf8)
        appendLE(dataBytes)
        for s in samples {
            let clamped = max(-1.0 as Float, min(1.0 as Float, s))
            let scaled = Int16((clamped * 32767.0).rounded())
            appendLE(scaled)
        }
        do {
            try data.write(to: url, options: .atomic)
            return true
        } catch {
            return false
        }
    }
}
#endif
