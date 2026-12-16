import Foundation

/// Strictly opt-in, local-only JSONL comparison logger recording raw ASR text,
/// generated Smart Cleanup output, validator rejection reasons, and delivered
/// text for user evaluation on this Mac. Never uploads or runs when disabled.
public enum CleanupDiagnosticLog {
    public struct Entry: Codable, Equatable {
        public let schemaVersion: Int
        public let timestamp: String
        public let requestedLanguage: String
        public let detectedLanguage: String
        public let cleanupMode: String
        public let model: String
        public let rawTranscription: String
        public let generatedCleanup: String
        public let deliveredText: String
        public let fallbackUsed: Bool
        public let rejectReasons: [String]
        public let asrMS: Double
        public let cleanupMS: Double
        public let stopToDispatchMS: Double
        public let delivery: String

        public init(
            schemaVersion: Int = 1,
            timestamp: String,
            requestedLanguage: String,
            detectedLanguage: String,
            cleanupMode: String,
            model: String,
            rawTranscription: String,
            generatedCleanup: String,
            deliveredText: String,
            fallbackUsed: Bool,
            rejectReasons: [String],
            asrMS: Double,
            cleanupMS: Double,
            stopToDispatchMS: Double,
            delivery: String
        ) {
            self.schemaVersion = schemaVersion
            self.timestamp = timestamp
            self.requestedLanguage = requestedLanguage
            self.detectedLanguage = detectedLanguage
            self.cleanupMode = cleanupMode
            self.model = model
            self.rawTranscription = rawTranscription
            self.generatedCleanup = generatedCleanup
            self.deliveredText = deliveredText
            self.fallbackUsed = fallbackUsed
            self.rejectReasons = rejectReasons
            self.asrMS = asrMS
            self.cleanupMS = cleanupMS
            self.stopToDispatchMS = stopToDispatchMS
            self.delivery = delivery
        }
    }

    private static let maxBytes: UInt64 = 10 * 1024 * 1024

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

    public static func record(_ entry: Entry, enabled: Bool, overridePath: String? = nil) {
        let envSet = !(ProcessInfo.processInfo.environment["DEDUB_CLEANUP_DIAGNOSTICS_LOG"] ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        guard enabled || envSet || overridePath != nil else { return }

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

    public static func clear(overridePath: String? = nil) {
        let url = resolvedLogURL(overridePath: overridePath)
        try? FileManager.default.removeItem(at: url)
    }
}
