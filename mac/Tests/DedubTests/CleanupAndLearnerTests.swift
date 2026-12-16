import Foundation
import Testing
@testable import DedubKit

@Suite("Cleanup Guard and Correction Learning")
struct CleanupAndLearnerTests {
    @Test("AppleCleaner excludes unsupported Hindi and Hinglish while guarding numbers")
    func appleCleanerLanguageGuard() {
        #expect(!AppleCleaner.supportsLanguage("hi"))
        #expect(!AppleCleaner.supportsLanguage("hi-IN"))
        #expect(!AppleCleaner.supportsLanguage("hinglish"))
        #expect(AppleCleaner.supportsLanguage("auto"))
        #expect(AppleCleanupGuard.isNumbersOnly("123.45"))
        #expect(!AppleCleanupGuard.isNumbersOnly("Send 123 dollars"))
    }

    @Test("AppleCleanupGuard tidies quotes and whitespace cleanly")
    func appleGuardTidyQuotesAndWhitespace() {
        let orig = "  hello world\n"
        let cleaned = AppleCleanupGuard.tidy(answer: "\"Hello world.\"", original: orig)
        #expect(cleaned == "  Hello world.\n")

        // Keep quotes when speaker explicitly dictated quotes.
        let quotedOrig = "\"hello world\""
        let cleanedQuoted = AppleCleanupGuard.tidy(answer: "\"Hello world.\"", original: quotedOrig)
        #expect(cleanedQuoted == "\"Hello world.\"")
    }

    @Test("AppleCleanupGuard rejects replies, altered negations, and altered numbers")
    func appleGuardRejectionRules() {
        #expect(
            AppleCleanupGuard.rejectionReason(
                original: "What is for dinner today?",
                cleaned: "What is for dinner today?"
            ) == nil
        )
        #expect(
            AppleCleanupGuard.rejectionReason(
                original: "What is for dinner today?",
                cleaned: "Sure, let me suggest tacos for dinner today."
            ) != nil
        )
        #expect(
            AppleCleanupGuard.rejectionReason(
                original: "Do not deploy on Friday.",
                cleaned: "Deploy on Friday."
            ) != nil
        )
        #expect(
            AppleCleanupGuard.rejectionReason(
                original: "Pay 420 dollars at 3 pm.",
                cleaned: "Pay 450 dollars at 3 pm."
            ) != nil
        )
        #expect(
            AppleCleanupGuard.rejectionReason(
                original: "Short phrase",
                cleaned: String(repeating: "very verbose added commentary ", count: 5)
            ) != nil
        )
    }

    @Test("CorrectionTerms learns names, acronyms, and compounds while ignoring sentence-start caps")
    func correctionTermsExtraction() {
        let base = "Please message raunak chowdhuri about dedub kit tomorrow."
        let edited = "Please message Raunak Chowdhuri about DedubKit tomorrow."
        let out = CorrectionTerms.extract(
            baseline: base,
            inserted: base,
            edited: edited,
            known: []
        )
        #expect(out.terms == ["Raunak Chowdhuri", "DedubKit"])
        #expect(out.pairs.contains(CorrectionPair(term: "DedubKit", misheard: "dedub kit")))

        // Capitalizing the first word of a sentence teaches nothing.
        let sentenceStart = CorrectionTerms.extract(
            baseline: "hello world",
            inserted: "hello world",
            edited: "Hello world",
            known: []
        )
        #expect(sentenceStart.terms.isEmpty)

        // Heavy rewrite (>60% changed words and >3 words) learns nothing.
        let heavyRewrite = CorrectionTerms.extract(
            baseline: "one two three four five six",
            inserted: "one two three four five six",
            edited: "Alpha Beta Gamma Delta Epsilon Zeta",
            known: []
        )
        #expect(heavyRewrite.terms.isEmpty)
    }

    @Test("CorrectionTerms handles acronyms, digits, skips I contractions and already-known terms")
    func correctionTermsEdgeCases() {
        let base = "we should really test g p t four while i m waiting for acme in staging today."
        let edited = "we should really test GPT4 while I'm waiting for ACME in staging today."
        let out = CorrectionTerms.extract(
            baseline: base,
            inserted: base,
            edited: edited,
            known: ["ACME"]
        )
        #expect(out.terms == ["GPT4"])
        #expect(!out.terms.contains("I'm"))
        #expect(!out.terms.contains("ACME"))
    }

    #if DEDUB_EXPERIMENTAL
    @Test("CleanupDiagnosticLog stays silent when disabled and writes local JSONL when opted in")
    func cleanupDiagnosticLogOptInOnly() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("dedub-diag-test-\(UUID().uuidString)", isDirectory: true)
        let logURL = dir.appendingPathComponent("cleanup-compare.jsonl")
        defer { try? FileManager.default.removeItem(at: dir) }

        let entry = CleanupDiagnosticLog.Entry(
            timestamp: "2026-12-16T00:00:00Z",
            requestedLanguage: "auto",
            detectedLanguage: "hinglish",
            cleanupMode: "smart_local",
            model: "v4d-2b-r16-c900-Q5_K_M",
            rawTranscription: "um latency do sau ms ke andar rahe",
            generatedCleanup: "Latency 20 ms ke andar rahe.",
            deliveredText: "Latency 200 ms ke andar rahe.",
            fallbackUsed: true,
            rejectReasons: ["invented_digits"],
            asrMS: 112.0,
            cleanupMS: 145.0,
            stopToDispatchMS: 265.0,
            delivery: "confirmed"
        )

        // Disabled mode with no overridePath writes nothing.
        CleanupDiagnosticLog.record(entry, enabled: false)
        #expect(!FileManager.default.fileExists(atPath: logURL.path))

        // Enabled with explicit test path records JSONL cleanly.
        CleanupDiagnosticLog.record(entry, enabled: true, overridePath: logURL.path)
        let contents = try String(contentsOf: logURL, encoding: .utf8)
        #expect(contents.contains("v4d-2b-r16-c900-Q5_K_M"))
        #expect(contents.contains("invented_digits"))

        CleanupDiagnosticLog.clear(overridePath: logURL.path)
        #expect(!FileManager.default.fileExists(atPath: logURL.path))
    }

    @Test("Diagnostic feedback reviews persist, attach consented WAV, and export leakage-free training pairs")
    func diagnosticReviewsAudioAndTrainingExport() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("dedub-feedback-test-\(UUID().uuidString)", isDirectory: true)
        let logURL = dir.appendingPathComponent("cleanup-compare.jsonl")
        let exportURL = dir.appendingPathComponent("export/v5-reviewed.jsonl")
        defer { try? FileManager.default.removeItem(at: dir) }

        #expect(AudioRetentionPolicy.off.rawValue == "off")
        #expect(FeedbackCategory.allCases.count == 12)

        let parts = CleanupDiagnosticLog.parseModelParts("v4b-2b-r16-c900-Q5_K_M")
        #expect(parts.checkpoint == "v4b-2b-r16-c900")
        #expect(parts.quantization == "Q5_K_M")

        // 1. Good entry (EN) -> preserved in export using deliveredText.
        let goodEntry = CleanupDiagnosticLog.Entry(
            sessionId: "sess-good-1",
            timestamp: "2026-12-16T11:00:00Z",
            requestedLanguage: "auto",
            detectedLanguage: "en",
            asrModel: "parakeet",
            cleanupMode: "smart_local",
            model: "v4b-2b-r16-c900-Q5_K_M",
            rawTranscription: "um can we meet tomorrow at three pm",
            deterministicTranscription: "Can we meet tomorrow at 3 PM?",
            generatedCleanup: "Can we meet tomorrow at 3 PM?",
            deliveredText: "Can we meet tomorrow at 3 PM?",
            fallbackUsed: false,
            rejectReasons: [],
            asrMS: 74.2,
            cleanupMS: 141.5,
            validationMS: 0.4,
            totalProcessingMS: 216.1,
            stopToDispatchMS: 216.1,
            wordCount: 7,
            audioDurationS: 2.5,
            appVersion: "v0.10.0",
            buildIdentifier: "dev.dedub.mac.experimental#a14d217",
            delivery: "confirmed"
        )

        // 2. Bad entry with user correction & consented WAV (Hinglish).
        let badFixed = CleanupDiagnosticLog.Entry(
            sessionId: "sess-bad-fixed-2",
            timestamp: "2026-12-16T11:01:00Z",
            requestedLanguage: "hinglish",
            detectedLanguage: "hinglish",
            asrModel: "whisper-turbo + qwen3-asr-1.7b",
            cleanupMode: "smart_local",
            model: "v4b-2b-r16-c900-Q5_K_M",
            rawTranscription: "bhai latency do sau ms ke andar rakhna",
            deterministicTranscription: "Bhai latency 200 ms ke andar rakhna.",
            generatedCleanup: "Bhai, latency 20 ms ke andar rakhna.",
            deliveredText: "Bhai latency 200 ms ke andar rakhna.",
            fallbackUsed: true,
            rejectReasons: ["invented_digits"],
            asrMS: 380.0,
            cleanupMS: 165.0,
            validationMS: 0.6,
            totalProcessingMS: 545.6,
            stopToDispatchMS: 545.6,
            wordCount: 7,
            audioDurationS: 3.1,
            appVersion: "v0.10.0",
            buildIdentifier: "dev.dedub.mac.experimental#a14d217",
            delivery: "confirmed"
        )

        // 3. Unreviewed entry (must NOT be exported).
        let unreviewed = CleanupDiagnosticLog.Entry(
            sessionId: "sess-unreviewed-3",
            timestamp: "2026-12-16T11:02:00Z",
            requestedLanguage: "hi",
            detectedLanguage: "hi",
            asrModel: "qwen3-asr-1.7b",
            cleanupMode: "smart_local",
            model: "v4b-2b-r16-c900-Q5_K_M",
            rawTranscription: "आज मीटिंग पाँच बजे नहीं होगी।",
            deterministicTranscription: "आज मीटिंग पाँच बजे नहीं होगी।",
            generatedCleanup: "आज मीटिंग 5 बजे नहीं होगी।",
            deliveredText: "आज मीटिंग 5 बजे नहीं होगी।",
            fallbackUsed: false,
            rejectReasons: [],
            asrMS: 950.0,
            cleanupMS: 170.0,
            validationMS: 0.5,
            totalProcessingMS: 1120.5,
            stopToDispatchMS: 1120.5,
            wordCount: 6,
            audioDurationS: 2.8,
            appVersion: "v0.10.0",
            buildIdentifier: "dev.dedub.mac.experimental#a14d217",
            delivery: "confirmed"
        )

        // 4. Bad entry without user correction (must NEVER export generated text as ground truth).
        let badUncorrected = CleanupDiagnosticLog.Entry(
            sessionId: "sess-bad-uncorrected-4",
            timestamp: "2026-12-16T11:03:00Z",
            requestedLanguage: "en",
            detectedLanguage: "en",
            asrModel: "parakeet",
            cleanupMode: "smart_local",
            model: "v4b-2b-r16-c900-Q5_K_M",
            rawTranscription: "set retry count to three",
            generatedCleanup: "Set retry count to 100.",
            deliveredText: "set retry count to three",
            fallbackUsed: true,
            rejectReasons: ["invented_digits"],
            asrMS: 70.0,
            cleanupMS: 120.0,
            stopToDispatchMS: 190.0,
            delivery: "confirmed"
        )

        CleanupDiagnosticLog.record(goodEntry, enabled: true, overridePath: logURL.path)
        CleanupDiagnosticLog.record(badFixed, enabled: true, overridePath: logURL.path)
        CleanupDiagnosticLog.record(unreviewed, enabled: true, overridePath: logURL.path)
        CleanupDiagnosticLog.record(badUncorrected, enabled: true, overridePath: logURL.path)

        // Attach audio only to badFixed and verify WAV header + path association.
        let samplePCM = [Float](repeating: 0.05, count: 1600)
        let relAudio = CleanupDiagnosticLog.attachAudio(sessionId: "sess-bad-fixed-2", samples: samplePCM, overridePath: logURL.path)
        #expect(relAudio == "audio/sess-bad-fixed-2.wav")
        if let wavURL = CleanupDiagnosticLog.resolveAudioURL(relativePath: relAudio, overridePath: logURL.path) {
            let wavData = try Data(contentsOf: wavURL)
            #expect(wavData.count == 44 + 1600 * 2)
            #expect(String(data: wavData.prefix(4), encoding: .utf8) == "RIFF")
        }

        // Persist reviews (simulating app History reviews).
        #expect(CleanupDiagnosticLog.updateReview(
            sessionId: "sess-good-1",
            review: FeedbackReview(rating: .good, reviewedAt: "2026-12-16T11:05:00Z"),
            overridePath: logURL.path
        ))
        #expect(CleanupDiagnosticLog.updateReview(
            sessionId: "sess-bad-fixed-2",
            review: FeedbackReview(
                rating: .bad,
                intendedOutput: "Bhai, latency 200 ms ke andar rakhna.",
                failureCategory: .incorrectNumbersOrDates,
                reviewedAt: "2026-12-16T11:06:00Z",
                audioApprovedForExport: true
            ),
            overridePath: logURL.path
        ))
        #expect(CleanupDiagnosticLog.updateReview(
            sessionId: "sess-bad-uncorrected-4",
            review: FeedbackReview(rating: .bad, failureCategory: .incorrectNumbersOrDates),
            overridePath: logURL.path
        ))

        // Reload and verify persistence.
        let reloaded = CleanupDiagnosticLog.loadAll(overridePath: logURL.path)
        #expect(reloaded.count == 4)
        #expect(reloaded.first(where: { $0.sessionId == "sess-bad-fixed-2" })?.review?.failureCategory == .incorrectNumbersOrDates)

        // Export reviewed pairs and check leakage / exclusion invariants.
        let summary = try TrainingFeedbackExport.exportJSONL(
            to: exportURL,
            entries: reloaded,
            overrideLogPath: logURL.path,
            externalHoldoutInputs: ["can we meet tomorrow at three pm"],
            copyApprovedAudio: true
        )
        #expect(summary.totalDiagnostics == 4)
        #expect(summary.exportedCount == 2)
        #expect(summary.goodCount == 1)
        #expect(summary.badCorrectedCount == 1)
        #expect(summary.skippedUnreviewedCount == 1)
        #expect(summary.skippedBadWithoutCorrectionCount == 1)
        #expect(summary.audioExportedCount == 1)

        let exportedText = try String(contentsOf: exportURL, encoding: .utf8)
        #expect(exportedText.contains("Bhai, latency 200 ms ke andar rakhna."))
        #expect(!exportedText.contains("sess-unreviewed-3"))
        #expect(!exportedText.contains("Set retry count to 100."))
        #expect(FileManager.default.fileExists(atPath: exportURL.deletingLastPathComponent().appendingPathComponent("audio/sess-bad-fixed-2.wav").path))

        // Good entry matched external holdout input so exporter keeps it in eval, never train.
        let exportedLines = exportedText.split(separator: "\n").compactMap {
            try? JSONDecoder().decode(ReviewedTrainingPair.self, from: Data($0.utf8))
        }
        #expect(exportedLines.first(where: { $0.sessionID == "sess-good-1" })?.split == "eval")

        // Switching a previously corrected Bad entry to Good keeps draft data untouched in storage
        // while exporting deliveredText as expected output.
        #expect(CleanupDiagnosticLog.updateReview(
            sessionId: "sess-bad-fixed-2",
            review: FeedbackReview(
                rating: .good,
                intendedOutput: "Bhai, latency 200 ms ke andar rakhna.",
                failureCategory: .incorrectNumbersOrDates,
                reviewedAt: "2026-12-16T11:07:00Z",
                audioApprovedForExport: true
            ),
            overridePath: logURL.path
        ))
        let switchedBuild = TrainingFeedbackExport.buildPairs(
            from: CleanupDiagnosticLog.loadAll(overridePath: logURL.path),
            overrideLogPath: logURL.path
        )
        let switchedPair = switchedBuild.pairs.first(where: { $0.sessionID == "sess-bad-fixed-2" })
        #expect(switchedPair?.rating == "good")
        #expect(switchedPair?.expectedOutput == "Bhai latency 200 ms ke andar rakhna.")
        #expect(switchedPair?.failureCategory == nil)

        // Delete one entry removes its diagnostic record and audio WAV cleanly.
        CleanupDiagnosticLog.deleteEntry(sessionId: "sess-bad-fixed-2", overridePath: logURL.path)
        #expect(CleanupDiagnosticLog.loadAll(overridePath: logURL.path).count == 3)
        #expect(CleanupDiagnosticLog.retainedAudioStats(overridePath: logURL.path).fileCount == 0)
    }

    @Test("Quick feedback pill ignores disabled recording overlay preference and only accepts clicks when active")
    func quickFeedbackVisibilityIndependentOfRecordingOverlay() {
        // Recording overlay off, idle -> hidden & click-through.
        #expect(!QuickFeedbackVisibility.isOverlayVisible(
            overlayPillEnabled: false,
            isDictationActiveOrPeeking: false,
            quickFeedbackEnabled: true,
            hasFeedbackPrompt: false
        ))
        // Recording overlay off, dictation finished -> feedback pill visible & clickable.
        #expect(QuickFeedbackVisibility.isOverlayVisible(
            overlayPillEnabled: false,
            isDictationActiveOrPeeking: false,
            quickFeedbackEnabled: true,
            hasFeedbackPrompt: true
        ))
        #expect(QuickFeedbackVisibility.isInteractiveFeedbackActive(
            quickFeedbackEnabled: true,
            hasFeedbackPrompt: true
        ))
        // Recording overlay on during recording -> visible, but click-through until feedback prompt appears.
        #expect(QuickFeedbackVisibility.isOverlayVisible(
            overlayPillEnabled: true,
            isDictationActiveOrPeeking: true,
            quickFeedbackEnabled: true,
            hasFeedbackPrompt: false
        ))
        #expect(!QuickFeedbackVisibility.isInteractiveFeedbackActive(
            quickFeedbackEnabled: true,
            hasFeedbackPrompt: false
        ))
        // Quick feedback explicitly disabled -> does not appear after dictation when recording overlay is off.
        #expect(!QuickFeedbackVisibility.isOverlayVisible(
            overlayPillEnabled: false,
            isDictationActiveOrPeeking: false,
            quickFeedbackEnabled: false,
            hasFeedbackPrompt: true
        ))
    }
    #else
    @Test("Stable production build excludes experimental training and feedback APIs")
    func stableBuildExcludesExperimentalFeatures() {
        #expect(NSClassFromString("DedubKit.CleanupDiagnosticLog") == nil)
        #expect(AppleCleanupGuard.isNumbersOnly("42"))
    }
    #endif
}
