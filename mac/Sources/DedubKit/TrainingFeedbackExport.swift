#if DEDUB_EXPERIMENTAL
import Foundation

public struct ReviewedTrainingPair: Codable, Equatable, Sendable {
    public struct ModelMetadata: Codable, Equatable, Sendable {
        public let asrModel: String
        public let cleanupMode: String
        public let cleanupModel: String
        public let cleanupCheckpoint: String
        public let cleanupQuantization: String
        public let fallbackUsed: Bool
        public let rejectReasons: [String]
        public let appVersion: String
        public let buildIdentifier: String

        enum CodingKeys: String, CodingKey {
            case asrModel = "asr_model"
            case cleanupMode = "cleanup_mode"
            case cleanupModel = "cleanup_model"
            case cleanupCheckpoint = "cleanup_checkpoint"
            case cleanupQuantization = "cleanup_quantization"
            case fallbackUsed = "fallback_used"
            case rejectReasons = "reject_reasons"
            case appVersion = "app_version"
            case buildIdentifier = "build_identifier"
        }
    }

    public let schemaVersion: Int
    public let caseID: String
    public let sessionID: String
    public let timestamp: String
    public let language: String
    public let requestedLanguage: String
    public let input: String
    public let deterministicOutput: String
    public let generatedCleanup: String
    public let expectedOutput: String
    public let rating: String
    public let failureCategory: String?
    public let notes: String?
    public let split: String
    public let modelMetadata: ModelMetadata
    public let audioRef: String?

    enum CodingKeys: String, CodingKey {
        case schemaVersion = "schema_version"
        case caseID = "case_id"
        case sessionID = "session_id"
        case timestamp
        case language
        case requestedLanguage = "requested_language"
        case input
        case deterministicOutput = "deterministic_output"
        case generatedCleanup = "generated_cleanup"
        case expectedOutput = "expected_output"
        case rating
        case failureCategory = "failure_category"
        case notes
        case split
        case modelMetadata = "model_metadata"
        case audioRef = "audio_ref"
    }
}

public struct TrainingExportSummary: Equatable, Sendable {
    public let totalDiagnostics: Int
    public let exportedCount: Int
    public let trainCount: Int
    public let evalCount: Int
    public let goodCount: Int
    public let badCorrectedCount: Int
    public let skippedUnreviewedCount: Int
    public let skippedBadWithoutCorrectionCount: Int
    public let audioExportedCount: Int
}

public enum TrainingFeedbackExport {
    public struct BuildResult {
        public let pairs: [ReviewedTrainingPair]
        public let summary: TrainingExportSummary
    }

    /// Converts diagnostic entries into leakage-separated training/eval pairs.
    /// Strictly filters to explicitly reviewed items, never using generated output
    /// as the ground truth for a Bad item without a user-authored correction.
    public static func buildPairs(
        from entries: [CleanupDiagnosticLog.Entry],
        overrideLogPath: String? = nil,
        externalHoldoutInputs: [String] = []
    ) -> BuildResult {
        struct Candidate {
            let entry: CleanupDiagnosticLog.Entry
            let rating: FeedbackRating
            let expected: String
            let lang: String
            let rawNorm: String
            let shingles: Set<String>
            let audioApproved: Bool
        }

        var candidates: [Candidate] = []
        var skippedUnreviewed = 0
        var skippedBadMissing = 0

        for e in entries {
            guard let rev = e.review, let rating = rev.rating else {
                skippedUnreviewed += 1
                continue
            }
            let corrected = rev.intendedOutput?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let target: String
            switch rating {
            case .good:
                // Rating Good confirms the delivered text, even if a prior Bad draft intent was retained.
                target = e.deliveredText.trimmingCharacters(in: .whitespacesAndNewlines)
            case .bad:
                guard !corrected.isEmpty else {
                    skippedBadMissing += 1
                    continue
                }
                target = corrected
            }
            let raw = e.rawTranscription.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !raw.isEmpty, !target.isEmpty else {
                skippedUnreviewed += 1
                continue
            }
            let lang = normalizeLanguage(e.detectedLanguage.isEmpty ? e.requestedLanguage : e.detectedLanguage)
            let audioOK: Bool = {
                guard rev.audioApprovedForExport == true,
                      let url = CleanupDiagnosticLog.resolveAudioURL(relativePath: e.audioRelativePath, overridePath: overrideLogPath) else {
                    return false
                }
                return FileManager.default.fileExists(atPath: url.path)
            }()
            candidates.append(Candidate(
                entry: e,
                rating: rating,
                expected: target,
                lang: lang,
                rawNorm: normalizeText(raw),
                shingles: wordTrigrams(raw),
                audioApproved: audioOK
            ))
        }

        let externalShingles: [(norm: String, trigrams: Set<String>)] = externalHoldoutInputs
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .map { (normalizeText($0), wordTrigrams($0)) }

        // Group exact duplicates and near-duplicates (Jaccard >= 0.75) per language so
        // related real-world dictations never straddle train and eval splits.
        var parent = Array(0..<candidates.count)
        func find(_ i: Int) -> Int {
            var x = i
            while parent[x] != x {
                parent[x] = parent[parent[x]]
                x = parent[x]
            }
            return x
        }
        func unite(_ a: Int, _ b: Int) {
            let ra = find(a), rb = find(b)
            if ra != rb { parent[rb] = ra }
        }

        for i in 0..<candidates.count {
            for j in (i + 1)..<candidates.count {
                guard candidates[i].lang == candidates[j].lang else { continue }
                if candidates[i].rawNorm == candidates[j].rawNorm ||
                    shingleJaccard(candidates[i].shingles, candidates[j].shingles) >= 0.75 {
                    unite(i, j)
                }
            }
        }

        var clusterSplit: [Int: String] = [:]
        var clusterSeeds: [Int: String] = [:]
        for i in 0..<candidates.count {
            let root = find(i)
            if clusterSeeds[root] == nil || candidates[i].rawNorm < clusterSeeds[root]! {
                clusterSeeds[root] = candidates[i].rawNorm
            }
        }

        let uniqueRoots = Array(clusterSeeds.keys).sorted {
            (clusterSeeds[$0] ?? "") < (clusterSeeds[$1] ?? "")
        }

        for root in uniqueRoots {
            // If any cluster item already overlaps an external holdout dataset, keep it out of train ("eval").
            let members = (0..<candidates.count).filter { find($0) == root }
            let hitsExternalHoldout = members.contains { idx in
                let cand = candidates[idx]
                return externalShingles.contains { ext in
                    ext.norm == cand.rawNorm || shingleJaccard(ext.trigrams, cand.shingles) >= 0.75
                }
            }
            if hitsExternalHoldout {
                clusterSplit[root] = "eval"
            } else if uniqueRoots.count <= 1 {
                clusterSplit[root] = "train"
            } else {
                let h = fnv1a64(clusterSeeds[root] ?? "")
                clusterSplit[root] = (h % 5 == 0) ? "eval" : "train"
            }
        }

        var pairs: [ReviewedTrainingPair] = []
        var trainCount = 0
        var evalCount = 0
        var goodCount = 0
        var badCount = 0
        var audioCount = 0

        for (idx, c) in candidates.enumerated() {
            let split = clusterSplit[find(idx)] ?? "train"
            if split == "eval" { evalCount += 1 } else { trainCount += 1 }
            if c.rating == .good { goodCount += 1 } else { badCount += 1 }
            let e = c.entry
            let parsed = CleanupDiagnosticLog.parseModelParts(e.model)
            let ckpt = e.cleanupCheckpoint.isEmpty ? parsed.checkpoint : e.cleanupCheckpoint
            let quant = e.cleanupQuantization.isEmpty ? parsed.quantization : e.cleanupQuantization
            let audioRef = c.audioApproved ? e.audioRelativePath : nil
            if audioRef != nil { audioCount += 1 }

            let cleanNotes = e.review?.notes?.trimmingCharacters(in: .whitespacesAndNewlines)
            pairs.append(ReviewedTrainingPair(
                schemaVersion: 1,
                caseID: "real-\(e.sessionId)",
                sessionID: e.sessionId,
                timestamp: e.timestamp,
                language: c.lang,
                requestedLanguage: normalizeLanguage(e.requestedLanguage),
                input: e.rawTranscription,
                deterministicOutput: e.deterministicTranscription,
                generatedCleanup: e.generatedCleanup,
                expectedOutput: c.expected,
                rating: c.rating.rawValue,
                failureCategory: c.rating == .bad ? e.review?.failureCategory?.rawValue : nil,
                notes: (cleanNotes?.isEmpty == false) ? cleanNotes : nil,
                split: split,
                modelMetadata: ReviewedTrainingPair.ModelMetadata(
                    asrModel: e.asrModel,
                    cleanupMode: e.cleanupMode,
                    cleanupModel: e.model,
                    cleanupCheckpoint: ckpt,
                    cleanupQuantization: quant,
                    fallbackUsed: e.fallbackUsed,
                    rejectReasons: e.rejectReasons,
                    appVersion: e.appVersion,
                    buildIdentifier: e.buildIdentifier
                ),
                audioRef: audioRef
            ))
        }

        let summary = TrainingExportSummary(
            totalDiagnostics: entries.count,
            exportedCount: pairs.count,
            trainCount: trainCount,
            evalCount: evalCount,
            goodCount: goodCount,
            badCorrectedCount: badCount,
            skippedUnreviewedCount: skippedUnreviewed,
            skippedBadWithoutCorrectionCount: skippedBadMissing,
            audioExportedCount: audioCount
        )
        return BuildResult(pairs: pairs, summary: summary)
    }

    @discardableResult
    public static func exportJSONL(
        to destinationURL: URL,
        entries: [CleanupDiagnosticLog.Entry]? = nil,
        overrideLogPath: String? = nil,
        externalHoldoutInputs: [String] = [],
        copyApprovedAudio: Bool = true
    ) throws -> TrainingExportSummary {
        let source = entries ?? CleanupDiagnosticLog.loadAll(overridePath: overrideLogPath)
        let built = buildPairs(
            from: source,
            overrideLogPath: overrideLogPath,
            externalHoldoutInputs: externalHoldoutInputs
        )
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        var lines: [String] = []
        for p in built.pairs {
            let data = try encoder.encode(p)
            if let s = String(data: data, encoding: .utf8) {
                lines.append(s)
            }
        }
        let body = lines.joined(separator: "\n") + (lines.isEmpty ? "" : "\n")
        try FileManager.default.createDirectory(at: destinationURL.deletingLastPathComponent(), withIntermediateDirectories: true)
        try Data(body.utf8).write(to: destinationURL, options: .atomic)

        if copyApprovedAudio {
            let exportBase = destinationURL.deletingLastPathComponent()
            for p in built.pairs {
                guard let rel = p.audioRef,
                      let src = CleanupDiagnosticLog.resolveAudioURL(relativePath: rel, overridePath: overrideLogPath),
                      FileManager.default.fileExists(atPath: src.path) else { continue }
                let dst = exportBase.appendingPathComponent(rel)
                if src.standardizedFileURL == dst.standardizedFileURL { continue }
                try? FileManager.default.createDirectory(at: dst.deletingLastPathComponent(), withIntermediateDirectories: true)
                try? FileManager.default.removeItem(at: dst)
                try? FileManager.default.copyItem(at: src, to: dst)
            }
        }
        return built.summary
    }

    private static func normalizeLanguage(_ raw: String) -> String {
        let low = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return low.isEmpty ? "en" : low
    }

    private static func normalizeText(_ s: String) -> String {
        tokenized(s).joined(separator: " ")
    }

    private static func tokenized(_ s: String) -> [String] {
        s.lowercased()
            .components(separatedBy: CharacterSet.alphanumerics.inverted)
            .filter { !$0.isEmpty }
    }

    private static func wordTrigrams(_ s: String) -> Set<String> {
        let toks = tokenized(s)
        guard toks.count >= 3 else {
            return toks.isEmpty ? [] : [toks.joined(separator: "\u{0}")]
        }
        var out = Set<String>()
        for i in 0...(toks.count - 3) {
            out.insert("\(toks[i])\u{0}\(toks[i + 1])\u{0}\(toks[i + 2])")
        }
        return out
    }

    private static func shingleJaccard(_ a: Set<String>, _ b: Set<String>) -> Double {
        guard !a.isEmpty, !b.isEmpty else { return 0 }
        var inter = 0
        for item in a where b.contains(item) {
            inter += 1
        }
        let union = a.count + b.count - inter
        return union == 0 ? 0 : Double(inter) / Double(union)
    }

    private static func fnv1a64(_ s: String) -> UInt64 {
        var h: UInt64 = 14695981039346656037
        for b in s.utf8 {
            h ^= UInt64(b)
            h &*= 1099511628211
        }
        return h
    }
}
#endif
