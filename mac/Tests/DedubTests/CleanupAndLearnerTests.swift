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
}
