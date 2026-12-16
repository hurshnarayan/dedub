import Dispatch
import Foundation

/// Privacy-preserving, strictly opt-in desktop timing session for measuring
/// shortcut-release -> CoreAudio drain -> core Stop-to-final -> AppleCleaner ->
/// TextInserter dispatch/confirmation latency. Disabled with zero disk I/O unless
/// `DEDUB_BENCH_EVENTS_LOG` (or an explicit path in unit tests) is configured.
public final class DesktopBenchSession {
    public struct EventRecord: Codable, Equatable {
        public let schemaVersion: Int
        public let sessionID: String
        public let timestamp: String
        public let requestedLanguage: String
        public let detectedLanguage: String
        public let wordCount: Int
        public let stopDrainMS: Double
        public let coreStopToFinalMS: Double
        public let appleCleanerUsed: Bool
        public let appleCleanupMS: Double
        public let cleanupMode: String?
        public let smartCleanupUsed: Bool?
        public let smartCleanupFallback: Bool?
        public let smartCleanupMS: Double?
        public let insertionDispatchMS: Double
        public let stopToDispatchMS: Double
        public let delivery: String
        public let insertionConfirmed: Bool
        public let stopToConfirmMS: Double?
    }

    private let logPath: String
    private let sessionID: String
    private let requestedLanguage: String
    private let clockNS: () -> UInt64

    private var detectedLanguage = ""
    private var wordCount = 0
    private var stopRequestedNS: UInt64?
    private var coreStopSentNS: UInt64?
    private var coreFinalNS: UInt64?
    private var cleanupDoneNS: UInt64?
    private var appleCleanerUsed = false
    private var cleanupMode: String?
    private var smartCleanupUsed: Bool?
    private var smartCleanupFallback: Bool?
    private var smartCleanupMS: Double?
    private var dispatchDoneNS: UInt64?
    private var delivery = ""
    private var flushed = false

    public init(
        logPath: String,
        requestedLanguage: String,
        sessionID: String = UUID().uuidString,
        clockNS: @escaping () -> UInt64 = { DispatchTime.now().uptimeNanoseconds }
    ) {
        self.logPath = logPath
        self.sessionID = sessionID
        self.requestedLanguage = requestedLanguage
        self.clockNS = clockNS
    }

    public func markStopRequested() {
        stopRequestedNS = clockNS()
    }

    public func markCoreStopSent() {
        coreStopSentNS = clockNS()
    }

    public func markCoreFinalReceived(
        language: String,
        wordCount: Int,
        cleanupMode: String? = nil,
        smartCleanupUsed: Bool? = nil,
        smartCleanupFallback: Bool? = nil,
        smartCleanupMS: Double? = nil
    ) {
        coreFinalNS = clockNS()
        self.detectedLanguage = language
        self.wordCount = wordCount
        self.cleanupMode = cleanupMode
        self.smartCleanupUsed = smartCleanupUsed
        self.smartCleanupFallback = smartCleanupFallback
        self.smartCleanupMS = smartCleanupMS
    }

    public func markCleanupDone(used: Bool) {
        cleanupDoneNS = clockNS()
        appleCleanerUsed = used
    }

    public func markInsertionDispatched(delivery: String) {
        dispatchDoneNS = clockNS()
        self.delivery = delivery
    }

    public func finish(confirmed: Bool) {
        guard !flushed else { return }
        flushed = true
        let confirmNS = confirmed ? Optional(clockNS()) : nil
        let rec = buildRecord(confirmNS: confirmNS, confirmed: confirmed)
        writeLine(rec)
    }

    public func buildRecord(confirmNS: UInt64? = nil, confirmed: Bool) -> EventRecord {
        let stopReq = stopRequestedNS ?? coreStopSentNS ?? 0
        let coreSent = coreStopSentNS ?? stopReq
        let coreFinal = coreFinalNS ?? coreSent
        let cleanupDone = cleanupDoneNS ?? coreFinal
        let dispatchDone = dispatchDoneNS ?? cleanupDone

        let stopToConfirmMS: Double?
        if let cNS = confirmNS, cNS >= stopReq, stopReq > 0 {
            stopToConfirmMS = msDelta(stopReq, cNS)
        } else {
            stopToConfirmMS = nil
        }

        return EventRecord(
            schemaVersion: 1,
            sessionID: sessionID,
            timestamp: ISO8601DateFormatter().string(from: Date()),
            requestedLanguage: requestedLanguage,
            detectedLanguage: detectedLanguage,
            wordCount: wordCount,
            stopDrainMS: msDelta(stopReq, coreSent),
            coreStopToFinalMS: msDelta(coreSent, coreFinal),
            appleCleanerUsed: appleCleanerUsed,
            appleCleanupMS: msDelta(coreFinal, cleanupDone),
            cleanupMode: cleanupMode,
            smartCleanupUsed: smartCleanupUsed,
            smartCleanupFallback: smartCleanupFallback,
            smartCleanupMS: smartCleanupMS,
            insertionDispatchMS: msDelta(cleanupDone, dispatchDone),
            stopToDispatchMS: msDelta(stopReq, dispatchDone),
            delivery: delivery,
            insertionConfirmed: confirmed,
            stopToConfirmMS: stopToConfirmMS
        )
    }

    private func msDelta(_ startNS: UInt64, _ endNS: UInt64) -> Double {
        guard startNS > 0, endNS >= startNS else { return 0 }
        let ms = Double(endNS - startNS) / 1_000_000.0
        return (ms * 100.0).rounded() / 100.0
    }

    private func writeLine(_ rec: EventRecord) {
        guard !logPath.isEmpty else { return }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(rec),
              var line = String(data: data, encoding: .utf8) else { return }
        line.append("\n")
        let url = URL(fileURLWithPath: logPath)
        try? FileManager.default.createDirectory(
            at: url.deletingLastPathComponent(),
            withIntermediateDirectories: true
        )
        if FileManager.default.fileExists(atPath: logPath),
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
}

public enum DesktopBenchLog {
    public static var configuredPath: String? {
        guard let raw = ProcessInfo.processInfo.environment["DEDUB_BENCH_EVENTS_LOG"]?
            .trimmingCharacters(in: .whitespacesAndNewlines),
              !raw.isEmpty else {
            return nil
        }
        return raw
    }

    public static func beginSession(requestedLanguage: String) -> DesktopBenchSession? {
        guard let path = configuredPath else { return nil }
        return DesktopBenchSession(logPath: path, requestedLanguage: requestedLanguage)
    }
}
