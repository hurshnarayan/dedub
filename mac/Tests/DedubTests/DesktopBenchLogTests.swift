import Foundation
import Testing
@testable import DedubKit

struct DesktopBenchLogTests {
    @Test func disabledByDefaultEmitsNoFiles() {
        #expect(DesktopBenchLog.configuredPath == nil)
        #expect(DesktopBenchLog.beginSession(requestedLanguage: "en") == nil)
    }

    @Test func monotonicStagesComputeExpectedDeltasWithoutPrivateText() throws {
        let tmpDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("dedub-bench-log-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let logURL = tmpDir.appendingPathComponent("desktop_events.jsonl")
        var nowNS: UInt64 = 1_000_000_000 // 1s baseline
        let sess = DesktopBenchSession(
            logPath: logURL.path,
            requestedLanguage: "auto",
            sessionID: "sess-1",
            clockNS: { nowNS }
        )

        sess.markStopRequested()
        nowNS += 80_000_000 // +80ms AudioCapture tail drain
        sess.markCoreStopSent()
        nowNS += 150_000_000 // +150ms dedub-core commit
        sess.markCoreFinalReceived(language: "en", wordCount: 7)
        nowNS += 25_000_000 // +25ms AppleCleaner
        sess.markCleanupDone(used: true)
        nowNS += 120_000_000 // +120ms TextInserter settle/paste
        sess.markInsertionDispatched(delivery: InsertionDelivery.sentUnconfirmed.rawValue)
        nowNS += 40_000_000 // +40ms AX confirmation
        sess.finish(confirmed: true)

        let raw = try String(contentsOf: logURL, encoding: .utf8)
        let lines = raw.split(separator: "\n")
        #expect(lines.count == 1)
        let rec = try JSONDecoder().decode(DesktopBenchSession.EventRecord.self, from: Data(lines[0].utf8))
        #expect(rec.stopDrainMS == 80.0)
        #expect(rec.coreStopToFinalMS == 150.0)
        #expect(rec.appleCleanerUsed == true)
        #expect(rec.appleCleanupMS == 25.0)
        #expect(rec.insertionDispatchMS == 120.0)
        #expect(rec.stopToDispatchMS == 375.0)
        #expect(rec.insertionConfirmed == true)
        #expect(rec.stopToConfirmMS == 415.0)
        #expect(rec.delivery == "sentUnconfirmed")
        #expect(rec.wordCount == 7)
        #expect(!raw.contains("transcript") && !raw.contains("text"))
    }
}
