import Accelerate
import AVFoundation
import AppKit
import Combine
import CoreGraphics
import DedubKit
import Foundation
import ServiceManagement
import SwiftUI

/// The overlay's state machine (ARCHITECTURE.md §12). The UI renders from
/// state alone; CoreBridge owns every transition:
/// Hidden -> Recording -> Transcribing -> Completed -> Failed -> Hidden.
enum OverlayState: Equatable {
    case hidden
    case recording
    case transcribing
    case completed
    case failed
}

/// Publisher-owned live text: the recording owns its live text and tells its
/// watchers on every change. Dropping the recording tears the subscription
/// down, so no ending can leave stale text on screen.
@MainActor
final class Recording {
    private let subject = PassthroughSubject<String, Never>()
    private var subscription: AnyCancellable?

    init(watch: @escaping @MainActor (String) -> Void) {
        subscription = subject.sink { [watch] text in
            MainActor.assumeIsolated { watch(text) }
        }
    }

    func emit(_ text: String) {
        subject.send(text)
    }
}

private struct CoreCommand: Encodable {
    let type: String
    let sampleRate: Int?
    let pcm: [Float]?
    let words: [String]?
    let languages: [String]?
    let language: String?
    let mode: String?
    let cleanupMode: String?
    let enabled: Bool?
    let diagnostics: Bool?
    let metrics: Bool?

    init(
        type: String,
        sampleRate: Int? = nil,
        pcm: [Float]? = nil,
        words: [String]? = nil,
        languages: [String]? = nil,
        language: String? = nil,
        mode: String? = nil,
        cleanupMode: String? = nil,
        enabled: Bool? = nil,
        diagnostics: Bool? = nil,
        metrics: Bool? = nil
    ) {
        self.type = type
        self.sampleRate = sampleRate
        self.pcm = pcm
        self.words = words
        self.languages = languages
        self.language = language
        self.mode = mode
        self.cleanupMode = cleanupMode
        self.enabled = enabled
        self.diagnostics = diagnostics
        self.metrics = metrics
    }
}

struct CoreHardwareInfo: Decodable {
    let totalRamBytes: UInt64?
    let logicalCpus: Int?
    let perfCpus: Int?
    let tier: String?
    let threads: Int?
    let modelProfile: String?
}

struct CoreCleanupOutcome: Decodable {
    let generatedText: String?
    let deterministicText: String?
    let model: String?
    let latencyMs: Double?
    let validationMs: Double?
    let used: Bool?
    let fallback: Bool?
    let rejectReasons: [String]?
    let error: String?
}

struct CoreBuildInfo: Decodable {
    let version: String?
    let gitCommit: String?
    let gitDirty: String?
    let buildConfig: String?
}

struct CoreSessionMetrics: Decodable {
    let audioSamples: Int?
    let chunkDrainMs: Double?
    let previewJoinMs: Double?
    let assembleMs: Double?
    let postProcessMs: Double?
    let cleanupMode: String?
    let cleanupModel: String?
    let cleanupMs: Double?
    let validationMs: Double?
    let cleanupUsed: Bool?
    let cleanupFallback: Bool?
    let cleanupRejectReasons: [String]?
    let modelSequence: [String]?
}

struct CoreMessage: Decodable {
    let type: String
    let text: String?
    let rawText: String?
    let language: String?
    let lang: String?
    let model: String?
    let cleanupMode: String?
    let smartCleanupAvailable: Bool?
    let smartCleanupModel: String?
    let cleanup: CoreCleanupOutcome?
    let metricsData: CoreSessionMetrics?
    let hardware: CoreHardwareInfo?
    let build: CoreBuildInfo?
    let version: String?
}

private final class NonActivatingOverlayPanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

private struct LanguagePackOption {
    let code: String
    let label: String
}

@MainActor
final class CoreBridge: NSObject, ObservableObject {
    @Published var state: OverlayState = .hidden
    @Published var liveText = ""
    /// 0...1 microphone level from the warm capture session.
    @Published var micLevel = 0.0
    @Published var status = "starting core…"
    @Published private(set) var lastError: String?
    /// True while the menu's "Show overlay" action is peeking.
    @Published var peeking = false
    @Published private(set) var selectedDeviceUID: String?
    @Published private(set) var selectedLanguage: String
    @Published private(set) var allowedLanguages: [String]
    @Published private(set) var modelQualityMode: ModelQualityMode
    @Published private(set) var activeModelName = "Loading…"
    @Published private(set) var hardwareSummary = ""
    @Published private(set) var lastDetectedLanguage = ""
    @Published private(set) var customVocabulary: [String]
    @Published private(set) var shortcutMode: ShortcutMode
    @Published var releaseMicWhenIdle: Bool {
        didSet {
            UserDefaults.standard.set(releaseMicWhenIdle, forKey: Self.releaseMicKey)
            capture.setWarm(!releaseMicWhenIdle)
        }
    }
    @Published var autoPasteEnabled: Bool {
        didSet { UserDefaults.standard.set(autoPasteEnabled, forKey: Self.autoPasteKey) }
    }
    @Published var restoreClipboardEnabled: Bool {
        didSet { UserDefaults.standard.set(restoreClipboardEnabled, forKey: Self.restoreClipboardKey) }
    }
    @Published var stripFillersEnabled: Bool {
        didSet {
            UserDefaults.standard.set(stripFillersEnabled, forKey: Self.stripFillersKey)
            if coreReady {
                send(CoreCommand(type: "fillers", enabled: stripFillersEnabled))
            }
        }
    }
    @Published var cursorHaloEnabled: Bool {
        didSet {
            UserDefaults.standard.set(cursorHaloEnabled, forKey: Self.cursorHaloKey)
            if !cursorHaloEnabled { halo.hide(now: true) }
        }
    }
    @Published var overlayPillEnabled: Bool {
        didSet { UserDefaults.standard.set(overlayPillEnabled, forKey: Self.overlayPillKey) }
    }
    @Published var quietMicBoostEnabled: Bool {
        didSet {
            UserDefaults.standard.set(quietMicBoostEnabled, forKey: Self.quietMicBoostKey)
            capture.setQuietBoost(quietMicBoostEnabled)
        }
    }
    @Published var screenVocabularyEnabled: Bool {
        didSet { UserDefaults.standard.set(screenVocabularyEnabled, forKey: Self.screenVocabKey) }
    }
    @Published private(set) var cleanupEngine: CleanupEngine {
        didSet {
            UserDefaults.standard.set(cleanupEngine.rawValue, forKey: Self.cleanupEngineKey)
            UserDefaults.standard.set(cleanupEngine == .appleIntelligence, forKey: Self.appleCleanupKey)
        }
    }
#if DEDUB_EXPERIMENTAL
    @Published var cleanupDiagnosticsEnabled: Bool {
        didSet {
            UserDefaults.standard.set(cleanupDiagnosticsEnabled, forKey: Self.cleanupDiagnosticsKey)
            if !cleanupDiagnosticsEnabled {
                recordedAudioBuffer.removeAll(keepingCapacity: false)
            }
            if coreReady {
                send(CoreCommand(type: "diagnostics", enabled: cleanupDiagnosticsEnabled))
                send(CoreCommand(type: "hello", diagnostics: cleanupDiagnosticsEnabled, metrics: cleanupDiagnosticsEnabled))
            }
        }
    }
    @Published var audioRetentionPolicy: AudioRetentionPolicy {
        didSet {
            UserDefaults.standard.set(audioRetentionPolicy.rawValue, forKey: Self.audioRetentionKey)
            if audioRetentionPolicy == .off {
                recordedAudioBuffer.removeAll(keepingCapacity: false)
                lastRetainedPCM = nil
            }
        }
    }
    @Published private(set) var diagnosticsBySession: [String: CleanupDiagnosticLog.Entry] = [:]
    @Published private(set) var audioStats: (fileCount: Int, totalBytes: UInt64) = (0, 0)
    @Published var quickFeedbackEnabled: Bool {
        didSet {
            UserDefaults.standard.set(quickFeedbackEnabled, forKey: Self.quickFeedbackKey)
            if !quickFeedbackEnabled {
                dismissQuickFeedback()
            }
            updateOverlayMouseEvents()
        }
    }
    @Published private(set) var quickFeedbackPrompt: QuickFeedbackPrompt?
    @Published var requestedSettingsPane: SettingsPane?
    @Published var requestedHistoryEntryID: UUID?
#endif
    @Published private(set) var smartCleanupAvailable = false
    @Published private(set) var smartCleanupModel = ""
    @Published var learnCorrectionsEnabled: Bool {
        didSet {
            UserDefaults.standard.set(learnCorrectionsEnabled, forKey: Self.learnCorrectionsKey)
            if !learnCorrectionsEnabled {
                correctionWatch.cancel()
            }
        }
    }
    @Published private(set) var availablePacks: [LanguagePackInfo] = PackCatalog.loadAll()
    @Published var evalRunning = false
    @Published var evalOutput = ""
    @Published var evalSummary = ""

    let history = HistoryStore()
    let permissions = PermissionsManager()

    private static let devicePrefKey = "dedub.inputDeviceUID"
    private static let languagePrefKey = "dedub.language"
    private static let autoDefaultMigratedKey = "dedub.autoDefaultMigrated_v070"
    private static let allowedLanguagesPrefKey = "dedub.allowedLanguages"
    private static let modelQualityPrefKey = "dedub.modelQualityMode"
    private static let vocabPrefKey = "dedub.vocabulary"
    private static let shortcutModeKey = "dedub.shortcutMode"
    private static let releaseMicKey = "dedub.releaseMicWhenIdle"
    private static let autoPasteKey = "dedub.autoPaste"
    private static let restoreClipboardKey = "dedub.restoreClipboard"
    private static let stripFillersKey = "dedub.stripFillers"
    private static let cursorHaloKey = "dedub.cursorHalo"
    private static let overlayPillKey = "dedub.overlayPill"
    private static let quietMicBoostKey = "dedub.quietMicBoost"
    private static let screenVocabKey = "dedub.screenVocabulary"
    private static let appleCleanupKey = "dedub.appleCleanup"
    private static let cleanupEngineKey = "dedub.cleanupEngine"
#if DEDUB_EXPERIMENTAL
    private static let cleanupDiagnosticsKey = "dedub.cleanupDiagnostics"
    private static let audioRetentionKey = "dedub.audioRetentionPolicy"
    private static let quickFeedbackKey = "dedub.quickFeedback"
#endif
    private static let learnCorrectionsKey = "dedub.learnCorrections"
    private static let supportedLanguages: [LanguagePackOption] = [
        LanguagePackOption(code: "auto", label: "Auto (Detect)"),
        LanguagePackOption(code: "en", label: "English"),
        LanguagePackOption(code: "es", label: "Español"),
        LanguagePackOption(code: "pt", label: "Português"),
        LanguagePackOption(code: "hi", label: "Hindi"),
        LanguagePackOption(code: "hinglish", label: "Hinglish"),
    ]

    private var process: Process?
    private var stdinHandle: FileHandle?
    private var coreReady = false
    private var coreVersion = ""
    private var coreBuildID = ""
    private var readBuffer = Data()
    private let writeQueue = DispatchQueue(label: "dedub.core.write")
    private let jsonEncoder = JSONEncoder()

    private var recording: Recording?
    private var recordingPeak: Float = 0
    private var recordingSamples = 0
#if DEDUB_EXPERIMENTAL
    private var recordedAudioBuffer: [Float] = []
    private static let maxBufferedAudioSamples = 16_000 * 120 // Cap at 120s float32 (~7.6 MB) when consented
    private var lastRetainedPCM: (sessionId: String, samples: [Float])?
#endif
    private var stateToken = 0
    private var stoppingTail = false
    private var lastSessionVocabulary: [String] = []

    private let inputActivity = InputActivity()
    private lazy var hotkeyTap = HotkeyTap(activity: inputActivity)
    private let correctionWatch = CorrectionWatch()
    private var appFocusObserver: NSObjectProtocol?
    private var overlayPanel: NSPanel?
    private var settingsWindow: NSWindow?
    private var statusItem: NSStatusItem?
    private var toggleMenuItem: NSMenuItem?
    private var statusMenuItem: NSMenuItem?
    private var errorMenuItem: NSMenuItem?
    private var errorHostingView: NSHostingView<MenuErrorBannerView>?
    private var versionMenuItem: NSMenuItem?
    private var permissionsMenuItem: NSMenuItem?
    private var inputMenu: NSMenu?
    private var languageMenu: NSMenu?
    private var cancellables = Set<AnyCancellable>()

    private var outputTask: Task<Void, Never>?
#if DEDUB_EXPERIMENTAL
    private var feedbackDismissWorkItem: DispatchWorkItem?
    private var lastCompletedEntry: DictationEntry?
#endif
    private var pendingTarget: TextInserter.TargetSnapshot?
    private var benchSession: DesktopBenchSession?
    private let capture = AudioCapture()
    private var captureReady = false
    private let halo = CursorHalo()

    override init() {
        let ud = UserDefaults.standard
        if Bundle.main.bundleIdentifier == "dev.dedub.mac.experimental",
           !ud.bool(forKey: "dedub.migratedFromProd_v1"),
           let prod = UserDefaults(suiteName: "dev.dedub.mac") {
            ud.set(true, forKey: "dedub.migratedFromProd_v1")
            let keysToCopy = [
                Self.devicePrefKey,
                Self.languagePrefKey,
                Self.allowedLanguagesPrefKey,
                Self.modelQualityPrefKey,
                Self.vocabPrefKey,
                Self.shortcutModeKey,
                Self.releaseMicKey,
                Self.autoPasteKey,
                Self.restoreClipboardKey,
                Self.stripFillersKey,
                Self.cursorHaloKey,
                Self.overlayPillKey,
                Self.quietMicBoostKey,
                Self.screenVocabKey,
                Self.learnCorrectionsKey,
            ]
            for key in keysToCopy where ud.object(forKey: key) == nil {
                if let val = prod.object(forKey: key) {
                    ud.set(val, forKey: key)
                }
            }
        }
        self.selectedDeviceUID = ud.string(forKey: Self.devicePrefKey)
        let savedAllowed = ud.stringArray(forKey: Self.allowedLanguagesPrefKey) ?? ["en", "hi"]
        let resolvedAllowed = savedAllowed.isEmpty ? ["en"] : savedAllowed
        self.allowedLanguages = resolvedAllowed
        var initialLang = ud.string(forKey: Self.languagePrefKey) ?? "auto"
        if !ud.bool(forKey: Self.autoDefaultMigratedKey) {
            ud.set(true, forKey: Self.autoDefaultMigratedKey)
            if initialLang == "en" && resolvedAllowed.count >= 2 {
                initialLang = "auto"
                ud.set("auto", forKey: Self.languagePrefKey)
            }
        }
        self.selectedLanguage = initialLang
        self.modelQualityMode = ModelQualityMode(rawValue: ud.string(forKey: Self.modelQualityPrefKey) ?? "") ?? .auto
        self.customVocabulary = ud.stringArray(forKey: Self.vocabPrefKey) ?? []
        self.shortcutMode = ShortcutMode(rawValue: ud.string(forKey: Self.shortcutModeKey) ?? "") ?? .toggle
        self.releaseMicWhenIdle = ud.object(forKey: Self.releaseMicKey) as? Bool ?? false
        self.autoPasteEnabled = ud.object(forKey: Self.autoPasteKey) as? Bool ?? true
        self.restoreClipboardEnabled = ud.object(forKey: Self.restoreClipboardKey) as? Bool ?? true
        self.stripFillersEnabled = ud.object(forKey: Self.stripFillersKey) as? Bool ?? true
        self.cursorHaloEnabled = ud.object(forKey: Self.cursorHaloKey) as? Bool ?? true
        self.overlayPillEnabled = ud.object(forKey: Self.overlayPillKey) as? Bool ?? true
        self.quietMicBoostEnabled = ud.object(forKey: Self.quietMicBoostKey) as? Bool ?? false
        self.screenVocabularyEnabled = ud.object(forKey: Self.screenVocabKey) as? Bool ?? true
        if let rawEngine = ud.string(forKey: Self.cleanupEngineKey),
           let parsedEngine = CleanupEngine(rawValue: rawEngine) {
            self.cleanupEngine = parsedEngine
        } else if ud.object(forKey: Self.appleCleanupKey) as? Bool ?? false {
            self.cleanupEngine = .appleIntelligence
        } else {
            self.cleanupEngine = .deterministic
        }
#if DEDUB_EXPERIMENTAL
        self.cleanupDiagnosticsEnabled = ud.object(forKey: Self.cleanupDiagnosticsKey) as? Bool ?? false
        self.audioRetentionPolicy = AudioRetentionPolicy(rawValue: ud.string(forKey: Self.audioRetentionKey) ?? "") ?? .off
        let defaultQuickFeedback = (Bundle.main.bundleIdentifier == "dev.dedub.mac.experimental")
        self.quickFeedbackEnabled = ud.object(forKey: Self.quickFeedbackKey) as? Bool ?? defaultQuickFeedback
#endif
        self.learnCorrectionsEnabled = ud.object(forKey: Self.learnCorrectionsKey) as? Bool ?? true
        super.init()
#if DEDUB_EXPERIMENTAL
        reloadDiagnosticsCache()
#endif
        permissions.objectWillChange
            .sink { [weak self] _ in self?.objectWillChange.send() }
            .store(in: &cancellables)
        permissions.$axTrusted
            .removeDuplicates()
            .sink { [weak self] _ in self?.hotkeyTap.refresh() }
            .store(in: &cancellables)
        appFocusObserver = NSWorkspace.shared.notificationCenter.addObserver(
            forName: NSWorkspace.didActivateApplicationNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                self?.inputActivity.invalidate()
            }
        }
        permissions.onReturnAfterGrant = { [weak self] in
            self?.openSettings()
        }
        permissions.onRestartRequested = { [weak self] in
            self?.restartApp()
        }
        capture.setWarm(!releaseMicWhenIdle)
        capture.setQuietBoost(quietMicBoostEnabled)
        // A closed-pipe write must not kill the app.
        signal(SIGPIPE, SIG_IGN)
        halo.prepare()
        installOverlayPanel()
        installStatusItem()
        installHotKeys()
        ensureRunning()
        setupAudioCapture()
    }

    var listening: Bool { state == .recording }
    var isCoreConnected: Bool { coreReady }
    var activeMicName: String { capture.deviceName }
    var systemDefaultMicName: String { AVCaptureDevice.default(for: .audio)?.localizedName ?? "None" }
    var availableInputDevices: [InputDevice] { InputDevice.all() }

    var appleCleanupAvailable: Bool {
        AppleCleaner.checkAvailability() == .available
    }

    var appleCleanupDescription: String {
        AppleCleaner.checkAvailability().statusMessage
    }

    var smartCleanupEnabled: Bool {
        get { cleanupEngine == .smartLocal }
        set { setCleanupEngine(newValue ? .smartLocal : .deterministic) }
    }

    var appleCleanupEnabled: Bool {
        get { cleanupEngine == .appleIntelligence }
        set { setCleanupEngine(newValue ? .appleIntelligence : .deterministic) }
    }

    var cleanupEnabled: Bool {
        get { cleanupEngine != .off }
        set { setCleanupEngine(newValue ? .deterministic : .off) }
    }

    var coreCleanupModeString: String {
        switch cleanupEngine {
        case .smartLocal: return "smart_local"
        case .off: return "off"
        case .deterministic, .appleIntelligence: return "deterministic"
        }
    }

    var smartCleanupDescription: String {
        if !smartCleanupAvailable {
            return "Offline 2B GGUF model or llama-server not found in bundle"
        }
        let label = smartCleanupModel.isEmpty ? "2B GGUF" : smartCleanupModel
        return "Experimental offline cleanup (\(label)) with semantic validation and fallback"
    }

    func setCleanupEngine(_ engine: CleanupEngine) {
        if engine == .appleIntelligence && !appleCleanupAvailable && cleanupEngine != .appleIntelligence {
            return
        }
        cleanupEngine = engine
        if coreReady {
            send(CoreCommand(type: "cleanup_mode", cleanupMode: coreCleanupModeString))
        }
    }

#if DEDUB_EXPERIMENTAL
    func reloadDiagnosticsCache() {
        DispatchQueue.global(qos: .utility).async {
            let entries = CleanupDiagnosticLog.loadAll()
            let stats = CleanupDiagnosticLog.retainedAudioStats()
            var map: [String: CleanupDiagnosticLog.Entry] = [:]
            map.reserveCapacity(entries.count)
            for e in entries {
                map[e.sessionId] = e
            }
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.diagnosticsBySession = map
                self.audioStats = stats
            }
        }
    }

    func diagnosticEntry(for entry: DictationEntry) -> CleanupDiagnosticLog.Entry? {
        let sid = entry.diagnosticSessionId ?? entry.id.uuidString
        return diagnosticsBySession[sid]
    }

    func canAttachPendingAudio(for entry: DictationEntry) -> Bool {
        guard audioRetentionPolicy != .off, let pcm = lastRetainedPCM else { return false }
        let sid = entry.diagnosticSessionId ?? entry.id.uuidString
        return pcm.sessionId == sid && diagnosticsBySession[sid]?.audioRelativePath == nil
    }

    func attachPendingAudio(for entry: DictationEntry) {
        let sid = entry.diagnosticSessionId ?? entry.id.uuidString
        guard let pcm = lastRetainedPCM, pcm.sessionId == sid else { return }
        lastRetainedPCM = nil
        DispatchQueue.global(qos: .utility).async { [weak self] in
            guard let rel = CleanupDiagnosticLog.attachAudio(sessionId: sid, samples: pcm.samples) else { return }
            let stats = CleanupDiagnosticLog.retainedAudioStats()
            DispatchQueue.main.async {
                guard let self else { return }
                self.diagnosticsBySession[sid]?.audioRelativePath = rel
                self.audioStats = stats
            }
        }
    }

    func deleteAudio(for entry: DictationEntry) {
        let sid = entry.diagnosticSessionId ?? entry.id.uuidString
        diagnosticsBySession[sid]?.audioRelativePath = nil
        diagnosticsBySession[sid]?.review?.audioApprovedForExport = false
        DispatchQueue.global(qos: .utility).async { [weak self] in
            CleanupDiagnosticLog.removeAudio(sessionId: sid)
            let stats = CleanupDiagnosticLog.retainedAudioStats()
            DispatchQueue.main.async {
                self?.audioStats = stats
            }
        }
    }

    func saveFeedback(
        for entry: DictationEntry,
        rating: FeedbackRating?,
        intendedOutput: String?,
        category: FeedbackCategory?,
        audioApprovedForExport: Bool?,
        notes: String?
    ) {
        let sid = entry.diagnosticSessionId ?? entry.id.uuidString
        let nowISO = ISO8601DateFormatter().string(from: Date())
        let prior = diagnosticsBySession[sid]?.review
        let cleanedIntent = intendedOutput?.trimmingCharacters(in: .whitespacesAndNewlines)
        let preservedIntent = (cleanedIntent?.isEmpty == false) ? cleanedIntent : prior?.intendedOutput
        let preservedCategory = (rating == .bad) ? (category ?? prior?.failureCategory) : prior?.failureCategory
        let review = FeedbackReview(
            rating: rating,
            intendedOutput: preservedIntent,
            failureCategory: preservedCategory,
            reviewedAt: nowISO,
            audioApprovedForExport: audioApprovedForExport ?? prior?.audioApprovedForExport,
            notes: notes ?? prior?.notes
        )

        var attachPCM: [Float]?
        if rating == .bad && audioRetentionPolicy == .onBadFeedback,
           let pcm = lastRetainedPCM, pcm.sessionId == sid,
           diagnosticsBySession[sid]?.audioRelativePath == nil {
            attachPCM = pcm.samples
            lastRetainedPCM = nil
        }

        if var existing = diagnosticsBySession[sid] {
            existing.review = review
            diagnosticsBySession[sid] = existing
            DispatchQueue.global(qos: .utility).async { [weak self] in
                _ = CleanupDiagnosticLog.updateReview(sessionId: sid, review: review)
                if let samples = attachPCM,
                   let rel = CleanupDiagnosticLog.attachAudio(sessionId: sid, samples: samples) {
                    let stats = CleanupDiagnosticLog.retainedAudioStats()
                    DispatchQueue.main.async {
                        self?.diagnosticsBySession[sid]?.audioRelativePath = rel
                        self?.audioStats = stats
                    }
                }
            }
        } else {
            let synth = CleanupDiagnosticLog.Entry(
                sessionId: sid,
                timestamp: ISO8601DateFormatter().string(from: entry.date),
                requestedLanguage: entry.language,
                detectedLanguage: entry.language,
                asrModel: activeModelName,
                cleanupMode: cleanupEngine.rawValue,
                model: smartCleanupModel,
                rawTranscription: entry.text,
                deterministicTranscription: "",
                generatedCleanup: "",
                deliveredText: entry.text,
                fallbackUsed: false,
                rejectReasons: [],
                asrMS: 0,
                cleanupMS: 0,
                validationMS: 0,
                totalProcessingMS: 0,
                stopToDispatchMS: 0,
                wordCount: entry.text.split(whereSeparator: { $0.isWhitespace }).count,
                audioDurationS: entry.durationSeconds,
                appVersion: (Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String) ?? coreVersion,
                buildIdentifier: coreBuildID.isEmpty ? (Bundle.main.bundleIdentifier ?? "dev.dedub") : coreBuildID,
                delivery: entry.delivery?.rawValue ?? "history",
                review: review
            )
            diagnosticsBySession[sid] = synth
            CleanupDiagnosticLog.recordAsync(synth, enabled: true, audioSamples: attachPCM) { [weak self] saved in
                DispatchQueue.main.async {
                    self?.diagnosticsBySession[saved.sessionId] = saved
                    self?.audioStats = CleanupDiagnosticLog.retainedAudioStats()
                }
            }
        }
    }

    func clearAllDiagnostics() {
        diagnosticsBySession.removeAll()
        audioStats = (0, 0)
        lastRetainedPCM = nil
        DispatchQueue.global(qos: .utility).async {
            CleanupDiagnosticLog.clear()
        }
    }

    func clearAllRetainedAudio() {
        for key in diagnosticsBySession.keys {
            diagnosticsBySession[key]?.audioRelativePath = nil
            diagnosticsBySession[key]?.review?.audioApprovedForExport = false
        }
        audioStats = (0, 0)
        lastRetainedPCM = nil
        DispatchQueue.global(qos: .utility).async {
            CleanupDiagnosticLog.clearAllAudio()
        }
    }

    func previewTrainingExportSummary() -> TrainingExportSummary {
        let entries = Array(diagnosticsBySession.values)
        return TrainingFeedbackExport.buildPairs(from: entries).summary
    }

    @discardableResult
    func exportReviewedTrainingPairs(to destinationURL: URL, copyApprovedAudio: Bool = true) throws -> TrainingExportSummary {
        CleanupDiagnosticLog.flush()
        let entries = CleanupDiagnosticLog.loadAll()
        return try TrainingFeedbackExport.exportJSONL(
            to: destinationURL,
            entries: entries,
            copyApprovedAudio: copyApprovedAudio
        )
    }
#endif

    func deleteDictationEntry(_ entry: DictationEntry) {
#if DEDUB_EXPERIMENTAL
        let sid = entry.diagnosticSessionId ?? entry.id.uuidString
        diagnosticsBySession.removeValue(forKey: sid)
        if lastRetainedPCM?.sessionId == sid {
            lastRetainedPCM = nil
        }
#endif
        history.delete(id: entry.id)
#if DEDUB_EXPERIMENTAL
        DispatchQueue.global(qos: .utility).async { [weak self] in
            let stats = CleanupDiagnosticLog.retainedAudioStats()
            DispatchQueue.main.async {
                self?.audioStats = stats
            }
        }
#endif
    }

    func cancelDictation() {
#if DEDUB_EXPERIMENTAL
        dismissQuickFeedback()
#endif
        outputTask?.cancel()
        outputTask = nil
        pendingTarget = nil
        benchSession = nil
        stoppingTail = false
        if state == .recording || state == .transcribing {
            send(CoreCommand(type: "cancel"))
        }
        capture.stop()
        recording = nil
        liveText = ""
        stateToken += 1
        state = .hidden
        halo.hide(now: true)
    }

    func toggle() {
        switch state {
        case .hidden, .completed, .failed:
            start()
        case .recording:
            stop()
        case .transcribing:
            // Ignore hotkey while commit pass runs so sessions never overlap.
            break
        }
    }

    func start() {
#if DEDUB_EXPERIMENTAL
        dismissQuickFeedback()
#endif
        let auth = AudioCapture.authorizationStatus()
        if auth == .denied || auth == .restricted {
            permissions.refresh()
            failWith("Microphone access off; allow in Settings")
            openSettings()
            return
        }
        if !captureReady {
            configureCapture(deviceUID: selectedDeviceUID)
            guard captureReady else {
                failWith("No microphone available")
                return
            }
        }
        ensureRunning()
        guard process != nil else {
            failWith(status)
            return
        }

        outputTask?.cancel()
        outputTask = nil
        pendingTarget = nil
        stateToken += 1
        stoppingTail = false
        lastError = nil
        recordingPeak = 0
        recordingSamples = 0
#if DEDUB_EXPERIMENTAL
        recordedAudioBuffer.removeAll(keepingCapacity: false)
        lastRetainedPCM = nil
#endif
        peeking = false
        liveText = ""
        lastSessionVocabulary = []
        benchSession = DesktopBenchLog.beginSession(requestedLanguage: selectedLanguage)
        recording = Recording { [weak self] text in
            self?.liveText = text
        }
        state = .recording
        if cursorHaloEnabled {
            halo.show(busy: false, hot: false)
        }
        send(CoreCommand(type: "start", sampleRate: AudioCapture.sampleRate, pcm: nil))
        capture.start()

        if screenVocabularyEnabled {
            let token = stateToken
            let known = customVocabulary
            DispatchQueue.global(qos: .userInitiated).async { [weak self] in
                let terms = ScreenVocabulary.captureFocusedWindow(known: known)
                guard !terms.isEmpty else { return }
                DispatchQueue.main.async {
                    guard let self, self.state == .recording, self.stateToken == token else { return }
                    self.lastSessionVocabulary = terms
                    self.send(CoreCommand(type: "session_vocab", words: terms))
                }
            }
        }
    }

    func stop() {
        guard state == .recording, !stoppingTail else { return }
        stoppingTail = true
        pendingTarget = TextInserter.captureTarget(activity: inputActivity)
        benchSession?.markStopRequested()
        let token = stateToken
        if cursorHaloEnabled {
            halo.show(busy: true, hot: true)
        }
        // Keep capture alive briefly so trailing syllables after key release
        // finish draining through CoreAudio before the commit pass runs.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) { [weak self] in
            guard let self, self.state == .recording, self.stateToken == token else { return }
            self.stoppingTail = false
            self.capture.stop()
            self.recording = nil
            self.liveText = ""
            self.stateToken += 1
            self.state = .transcribing
            self.benchSession?.markCoreStopSent()
            self.send(CoreCommand(type: "stop", sampleRate: nil, pcm: nil))
        }
    }

    private func failWith(_ message: String) {
#if DEDUB_EXPERIMENTAL
        dismissQuickFeedback()
#endif
        outputTask?.cancel()
        benchSession = nil
        if state == .recording || state == .transcribing {
            send(CoreCommand(type: "cancel"))
        }
        stoppingTail = false
        capture.stop()
        recording = nil
        liveText = ""
        lastError = message
        if !coreReady {
            status = message
        }
        stateToken += 1
        state = .failed
        halo.hide(now: true)
        autoHide(after: 1.8, from: .failed, token: stateToken)
    }

    // MARK: - Core process

    private func ensureRunning() {
        guard process == nil else { return }
        guard let path = Self.findCoreBinary() else {
            lastError = "Speech core binary missing; run `just run` or `just install`."
            status = "core binary missing"
            return
        }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: path)
        p.arguments = (Self.coreArguments() ?? []) + ["-pack", selectedLanguage]
        let stdin = Pipe()
        let stdout = Pipe()
        p.standardInput = stdin
        p.standardOutput = stdout
        p.terminationHandler = { [weak self] exited in
            DispatchQueue.main.async {
                guard let self, self.process === exited else { return }
                self.status = "core exited"
                self.process = nil
                self.stdinHandle = nil
                self.coreReady = false
                if self.state == .recording || self.state == .transcribing {
                    self.failWith("core exited")
                }
            }
        }
        stdout.fileHandleForReading.readabilityHandler = { [weak self, weak p] handle in
            let data = handle.availableData
            guard !data.isEmpty else { return }
            DispatchQueue.main.async { [weak self, weak p] in
                guard let self, let p, self.process === p else { return }
                self.consume(data)
            }
        }
        do {
            try p.run()
            process = p
            stdinHandle = stdin.fileHandleForWriting
            readBuffer.removeAll(keepingCapacity: true)
            coreReady = false
            lastError = nil
            status = "loading models…"
            send(CoreCommand(type: "allowed_languages", languages: allowedLanguages))
#if DEDUB_EXPERIMENTAL
            send(CoreCommand(
                type: "hello",
                mode: modelQualityMode.rawValue,
                cleanupMode: coreCleanupModeString,
                diagnostics: cleanupDiagnosticsEnabled,
                metrics: cleanupDiagnosticsEnabled
            ))
#else
            send(CoreCommand(
                type: "hello",
                mode: modelQualityMode.rawValue,
                cleanupMode: coreCleanupModeString
            ))
#endif
        } catch {
            lastError = "Failed to start core: \(error.localizedDescription)"
            status = "core failed to start"
        }
    }

    private static func findCoreBinary() -> String? {
        if let env = ProcessInfo.processInfo.environment["DEDUB_CORE"],
           FileManager.default.isExecutableFile(atPath: env) {
            return env
        }
        if let bundled = Bundle.main.executableURL?
            .deletingLastPathComponent()
            .appendingPathComponent("dedub-core").path,
           FileManager.default.isExecutableFile(atPath: bundled) {
            return bundled
        }
        let candidates = ["dedub-core", "../dedub-core"]
        for c in candidates where FileManager.default.isExecutableFile(atPath: c) {
            let url = URL(
                fileURLWithPath: c,
                relativeTo: URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
            )
            return url.standardizedFileURL.path
        }
        return nil
    }

    private static func coreArguments() -> [String]? {
        var args: [String] = []
        if let resURL = Bundle.main.resourceURL {
            let resModels = resURL.appendingPathComponent("models").path
            let resPacks = resURL.appendingPathComponent("packs").path
            if FileManager.default.fileExists(atPath: resModels) {
                args += ["-models", resModels]
            }
            if FileManager.default.fileExists(atPath: resPacks) {
                args += ["-packs", resPacks]
            }
        }
        if !args.contains("-models") {
            if let m = ["models", "../models"].first(where: { FileManager.default.fileExists(atPath: $0) }) {
                args += ["-models", m]
            }
        }
        if !args.contains("-packs") {
            if let p = ["packs", "../packs"].first(where: { FileManager.default.fileExists(atPath: $0) }) {
                args += ["-packs", p]
            }
        }
        return args.isEmpty ? nil : args
    }

    private func send(_ command: CoreCommand) {
        guard let handle = stdinHandle else { return }
        guard var line = try? jsonEncoder.encode(command) else { return }
        line.append(0x0a)
        writeQueue.async {
            try? handle.write(contentsOf: line)
        }
    }

    private func consume(_ data: Data) {
        readBuffer.append(data)
        while let nl = readBuffer.firstIndex(of: 0x0a) {
            let line = readBuffer[readBuffer.startIndex..<nl]
            readBuffer = Data(readBuffer[readBuffer.index(after: nl)...])
            guard let m = try? JSONDecoder().decode(CoreMessage.self, from: Data(line)) else {
                continue
            }
            switch m.type {
            case "ready":
                let wasReady = coreReady
                coreReady = true
                lastError = nil
                if let v = m.version, !v.isEmpty { coreVersion = v }
                if let bi = m.build {
                    let bundleID = Bundle.main.bundleIdentifier ?? "dev.dedub"
                    let commitShort = String((bi.gitCommit ?? "").prefix(7))
                    let dirtySuffix = (bi.gitDirty == "true") ? "-dirty" : ""
                    coreBuildID = commitShort.isEmpty ? bundleID : "\(bundleID)#\(commitShort)\(dirtySuffix)"
                }
                if let mod = m.model, !mod.isEmpty { activeModelName = mod }
                if let avail = m.smartCleanupAvailable { smartCleanupAvailable = avail }
                if let sm = m.smartCleanupModel { smartCleanupModel = sm }
                if let hw = m.hardware {
                    let gb = hw.totalRamBytes.map { Int(round(Double($0) / 1_073_741_824.0)) } ?? 0
                    let tier = hw.tier ?? "auto"
                    let threads = hw.threads ?? 2
                    hardwareSummary = gb > 0
                        ? "\(gb) GB RAM · \(tier) tier · \(threads) threads"
                        : "\(tier) tier · \(threads) threads"
                }
                let active = m.language ?? selectedLanguage
                status = "Ready"
                if !wasReady {
                    send(CoreCommand(type: "allowed_languages", languages: allowedLanguages))
                    if modelQualityMode != .auto {
                        send(CoreCommand(type: "model_quality", mode: modelQualityMode.rawValue))
                    }
                    if selectedLanguage != active {
                        send(CoreCommand(type: "pack", language: selectedLanguage))
                    }
                    if !customVocabulary.isEmpty {
                        send(CoreCommand(type: "vocab", words: customVocabulary))
                    }
                    send(CoreCommand(type: "fillers", enabled: stripFillersEnabled))
                    send(CoreCommand(type: "cleanup_mode", cleanupMode: coreCleanupModeString))
#if DEDUB_EXPERIMENTAL
                    send(CoreCommand(type: "diagnostics", enabled: cleanupDiagnosticsEnabled))
#endif
                }
            case "partial":
                guard state == .recording else { continue }
                if let lang = m.lang, !lang.isEmpty {
                    lastDetectedLanguage = lang
                }
                recording?.emit(m.text ?? "")
            case "final":
                guard state == .transcribing else { continue }
                if let lang = m.lang, !lang.isEmpty {
                    lastDetectedLanguage = lang
                }
                let entryLanguage = (selectedLanguage == "auto" && !lastDetectedLanguage.isEmpty)
                    ? lastDetectedLanguage
                    : selectedLanguage
                let text = (m.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let targetSnap = pendingTarget
                pendingTarget = nil
                if text.isEmpty && (recordingSamples == 0 || recordingPeak < 0.00005) {
                    failWith("No audio from \(capture.deviceName)")
                } else {
                    recording = nil
                    lastError = nil
                    let duration = Double(recordingSamples) / Double(AudioCapture.sampleRate)
                    let tokenSnapshot = stateToken
                    let benchSnap = benchSession
                    benchSession = nil
                    let smartUsed = m.cleanup?.used ?? false
                    let smartFallback = m.cleanup?.fallback ?? false
                    let smartMS = m.cleanup?.latencyMs
                    if let benchSnap {
                        let wc = text.split(whereSeparator: { $0.isWhitespace }).count
                        benchSnap.markCoreFinalReceived(
                            language: entryLanguage,
                            wordCount: wc,
                            cleanupMode: cleanupEngine.rawValue,
                            smartCleanupUsed: smartUsed,
                            smartCleanupFallback: smartFallback,
                            smartCleanupMS: smartMS
                        )
                    }
                    let shouldAppleClean = !text.isEmpty && cleanupEngine == .appleIntelligence &&
                        AppleCleaner.supportsLanguage(entryLanguage) && AppleCleaner.checkAvailability() == .available
                    let vocabContext = customVocabulary + lastSessionVocabulary
#if DEDUB_EXPERIMENTAL
                    let rawTranscript = m.rawText ?? text
                    let deterministicTranscript = m.cleanup?.deterministicText ?? (cleanupEngine == .deterministic ? text : "")
                    let generatedCleanup = m.cleanup?.generatedText ?? (shouldAppleClean ? "" : text)
                    let rejectReasons = m.cleanup?.rejectReasons ?? []
                    let cleanupModeSnap = cleanupEngine.rawValue
                    let diagEnabledSnap = cleanupDiagnosticsEnabled
                    let audioPolicySnap = audioRetentionPolicy
                    let reqLangSnap = selectedLanguage
                    let modelSnap: String = {
                        if shouldAppleClean { return "apple-foundation-models" }
                        if cleanupEngine == .smartLocal { return m.cleanup?.model ?? smartCleanupModel }
                        if cleanupEngine == .deterministic { return "go-deterministic" }
                        return "off"
                    }()
                    let asrModelSnap: String = {
                        if let seq = m.metricsData?.modelSequence, !seq.isEmpty {
                            return seq.joined(separator: " + ")
                        }
                        return activeModelName
                    }()
                    let asrMSSnap = (m.metricsData?.chunkDrainMs ?? 0) + (m.metricsData?.previewJoinMs ?? 0) + (m.metricsData?.assembleMs ?? 0)
                    let coreCleanMSSnap = m.cleanup?.latencyMs ?? m.metricsData?.cleanupMs ?? 0
                    let validationMSSnap = m.cleanup?.validationMs ?? m.metricsData?.validationMs ?? 0
                    let appVersionSnap = (Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String)
                        ?? (coreVersion.isEmpty ? "unknown" : coreVersion)
                    let buildIDSnap = coreBuildID.isEmpty ? (Bundle.main.bundleIdentifier ?? "dev.dedub") : coreBuildID
                    let audioSamplesSnap: [Float]? = {
                        guard diagEnabledSnap && audioPolicySnap != .off && !self.recordedAudioBuffer.isEmpty else {
                            return nil
                        }
                        return self.recordedAudioBuffer
                    }()
                    self.recordedAudioBuffer.removeAll(keepingCapacity: false)
                    let sessionUUID = UUID()
                    let sessionIDString = sessionUUID.uuidString
#else
                    let sessionUUID = UUID()
#endif
                    outputTask = Task { @MainActor [weak self] in
#if DEDUB_EXPERIMENTAL
                        let appleStart = DispatchTime.now().uptimeNanoseconds
#endif
                        let cleaned = shouldAppleClean
                            ? await AppleCleaner.cleanIfAvailable(text, language: entryLanguage, vocabulary: vocabContext)
                            : text
#if DEDUB_EXPERIMENTAL
                        let appleMS = shouldAppleClean
                            ? Double(DispatchTime.now().uptimeNanoseconds - appleStart) / 1_000_000.0
                            : 0
#endif
                        benchSnap?.markCleanupDone(used: shouldAppleClean)
                        guard let self, self.stateToken == tokenSnapshot, !Task.isCancelled else { return }
                        let delivery = await self.finalizeDictationOutput(
                            cleaned,
                            entryID: sessionUUID,
                            language: entryLanguage,
                            duration: duration,
                            expectedTarget: targetSnap,
                            bench: benchSnap
                        )
#if DEDUB_EXPERIMENTAL
                        if diagEnabledSnap {
                            let finalGenerated = shouldAppleClean ? cleaned : generatedCleanup
                            let totalCleanupMS = shouldAppleClean ? appleMS : coreCleanMSSnap
                            let totalMS = asrMSSnap + totalCleanupMS + validationMSSnap
                            let wc = cleaned.split(whereSeparator: { $0.isWhitespace }).count
                            let diagEntry = CleanupDiagnosticLog.Entry(
                                sessionId: sessionIDString,
                                timestamp: ISO8601DateFormatter().string(from: Date()),
                                requestedLanguage: reqLangSnap,
                                detectedLanguage: entryLanguage,
                                asrModel: asrModelSnap,
                                cleanupMode: cleanupModeSnap,
                                model: modelSnap,
                                rawTranscription: rawTranscript,
                                deterministicTranscription: deterministicTranscript,
                                generatedCleanup: finalGenerated,
                                deliveredText: cleaned,
                                fallbackUsed: shouldAppleClean ? (cleaned == text && text != cleaned) : smartFallback,
                                rejectReasons: rejectReasons,
                                asrMS: (asrMSSnap * 100.0).rounded() / 100.0,
                                cleanupMS: (totalCleanupMS * 100.0).rounded() / 100.0,
                                validationMS: (validationMSSnap * 100.0).rounded() / 100.0,
                                totalProcessingMS: (totalMS * 100.0).rounded() / 100.0,
                                stopToDispatchMS: totalMS.rounded(),
                                wordCount: wc,
                                audioDurationS: (duration * 100.0).rounded() / 100.0,
                                appVersion: appVersionSnap,
                                buildIdentifier: buildIDSnap,
                                delivery: delivery.rawValue
                            )
                            self.diagnosticsBySession[sessionIDString] = diagEntry
                            if audioPolicySnap == .onBadFeedback, let pcm = audioSamplesSnap {
                                self.lastRetainedPCM = (sessionIDString, pcm)
                            }
                            let persistSamples = (audioPolicySnap == .allOptedIn) ? audioSamplesSnap : nil
                            CleanupDiagnosticLog.recordAsync(
                                diagEntry,
                                enabled: diagEnabledSnap,
                                audioSamples: persistSamples
                            ) { [weak self] saved in
                                DispatchQueue.main.async {
                                    self?.diagnosticsBySession[saved.sessionId] = saved
                                    self?.audioStats = CleanupDiagnosticLog.retainedAudioStats()
                                }
                            }
                        }
#else
                        _ = delivery
#endif
                    }
                }
            case "error":
                failWith(m.text ?? "error")
            default:
                break
            }
        }
    }

    private func autoHide(after seconds: Double, from expected: OverlayState, token: Int) {
        DispatchQueue.main.asyncAfter(deadline: .now() + seconds) { [weak self] in
            guard let self, self.state == expected, self.stateToken == token else { return }
            self.state = .hidden
            self.peeking = false
            self.liveText = ""
        }
    }

    // MARK: - Audio

    private func setupAudioCapture() {
        capture.onLevel = { [weak self] level in
            DispatchQueue.main.async {
                guard let self else { return }
                if self.state == .recording || self.peeking {
                    self.micLevel = level
                    self.halo.setLevel(level)
                }
            }
        }
        capture.onSamples = { [weak self] chunk in
            var chunkPeak: Float = 0
            vDSP_maxmgv(chunk, 1, &chunkPeak, vDSP_Length(chunk.count))
            DispatchQueue.main.async {
                guard let self, self.state == .recording else { return }
                self.recordingPeak = max(self.recordingPeak, chunkPeak)
                self.recordingSamples += chunk.count
#if DEDUB_EXPERIMENTAL
                if self.cleanupDiagnosticsEnabled && self.audioRetentionPolicy != .off &&
                    self.recordedAudioBuffer.count < Self.maxBufferedAudioSamples {
                    let room = Self.maxBufferedAudioSamples - self.recordedAudioBuffer.count
                    self.recordedAudioBuffer.append(contentsOf: chunk.prefix(room))
                }
#endif
                self.send(CoreCommand(type: "audio", sampleRate: nil, pcm: chunk))
            }
        }

        AudioCapture.requestPermission { [weak self] granted in
            DispatchQueue.main.async {
                guard let self else { return }
                if granted {
                    self.configureCapture(deviceUID: self.selectedDeviceUID)
                } else {
                    self.status = "microphone permission denied"
                }
            }
        }
    }

    private func configureCapture(deviceUID: String?) {
        do {
            try capture.configure(deviceUID: deviceUID)
            captureReady = true
        } catch {
            captureReady = false
            status = error.localizedDescription
        }
    }

    func selectInputDevice(uid: String?) {
        selectedDeviceUID = uid
        if let uid {
            UserDefaults.standard.set(uid, forKey: Self.devicePrefKey)
        } else {
            UserDefaults.standard.removeObject(forKey: Self.devicePrefKey)
        }
        configureCapture(deviceUID: uid)
    }

    // MARK: - Overlay panel

    private func installOverlayPanel() {
        let hosting = NSHostingView(rootView: OverlayView().environmentObject(self))
        let frame = NSRect(x: 0, y: 0, width: 600, height: 84)
        hosting.frame = frame
        let panel = NonActivatingOverlayPanel(
            contentRect: frame,
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        panel.contentView = hosting
        panel.level = .floating
        panel.backgroundColor = .clear
        panel.isOpaque = false
        panel.hasShadow = false
        panel.ignoresMouseEvents = true
        panel.collectionBehavior = [.canJoinAllSpaces, .stationary, .fullScreenAuxiliary]
        panel.hidesOnDeactivate = false
        if let screen = NSScreen.main ?? NSScreen.screens.first {
            let vf = screen.visibleFrame
            panel.setFrame(
                NSRect(
                    x: vf.midX - frame.width / 2,
                    y: vf.minY + 96,
                    width: frame.width,
                    height: frame.height
                ),
                display: true
            )
        }
        panel.orderFrontRegardless()
        overlayPanel = panel
        updateOverlayMouseEvents()
    }

    private func updateOverlayMouseEvents() {
#if DEDUB_EXPERIMENTAL
        let interactive = QuickFeedbackVisibility.isInteractiveFeedbackActive(
            quickFeedbackEnabled: quickFeedbackEnabled,
            hasFeedbackPrompt: quickFeedbackPrompt != nil
        )
        overlayPanel?.ignoresMouseEvents = !interactive
#else
        overlayPanel?.ignoresMouseEvents = true
#endif
    }

#if DEDUB_EXPERIMENTAL
    private func repositionOverlayOnActiveScreen() {
        guard let panel = overlayPanel,
              let screen = NSScreen.main ?? NSScreen.screens.first else { return }
        let vf = screen.visibleFrame
        panel.setFrame(
            NSRect(
                x: vf.midX - panel.frame.width / 2,
                y: vf.minY + 96,
                width: panel.frame.width,
                height: panel.frame.height
            ),
            display: true
        )
        panel.orderFrontRegardless()
    }

    private func presentQuickFeedback(for entry: DictationEntry) {
        lastCompletedEntry = entry
        guard quickFeedbackEnabled else { return }
        feedbackDismissWorkItem?.cancel()
        quickFeedbackPrompt = QuickFeedbackPrompt(sessionID: entry.id, previewText: entry.text, ratedBad: false)
        repositionOverlayOnActiveScreen()
        updateOverlayMouseEvents()
        scheduleQuickFeedbackDismiss(after: 5.0, sessionID: entry.id)
    }

    private func scheduleQuickFeedbackDismiss(after seconds: Double, sessionID: UUID) {
        feedbackDismissWorkItem?.cancel()
        let item = DispatchWorkItem { [weak self] in
            guard let self, self.quickFeedbackPrompt?.sessionID == sessionID else { return }
            self.dismissQuickFeedback()
        }
        feedbackDismissWorkItem = item
        DispatchQueue.main.asyncAfter(deadline: .now() + seconds, execute: item)
    }

    func dismissQuickFeedback() {
        feedbackDismissWorkItem?.cancel()
        feedbackDismissWorkItem = nil
        quickFeedbackPrompt = nil
        updateOverlayMouseEvents()
        if state == .completed {
            state = .hidden
            peeking = false
            liveText = ""
        }
    }

    func submitQuickFeedbackGood() {
        guard let prompt = quickFeedbackPrompt,
              let entry = history.entries.first(where: { $0.id == prompt.sessionID }) ?? lastCompletedEntry else {
            dismissQuickFeedback()
            return
        }
        saveFeedback(
            for: entry,
            rating: .good,
            intendedOutput: nil,
            category: nil,
            audioApprovedForExport: nil,
            notes: nil
        )
        dismissQuickFeedback()
    }

    func submitQuickFeedbackBad() {
        guard var prompt = quickFeedbackPrompt,
              let entry = history.entries.first(where: { $0.id == prompt.sessionID }) ?? lastCompletedEntry else {
            dismissQuickFeedback()
            return
        }
        saveFeedback(
            for: entry,
            rating: .bad,
            intendedOutput: nil,
            category: nil,
            audioApprovedForExport: nil,
            notes: nil
        )
        prompt.ratedBad = true
        quickFeedbackPrompt = prompt
        scheduleQuickFeedbackDismiss(after: 4.5, sessionID: prompt.sessionID)
    }

    func openCorrectionForQuickFeedback() {
        guard let prompt = quickFeedbackPrompt else { return }
        let targetID = prompt.sessionID
        dismissQuickFeedback()
        requestedHistoryEntryID = targetID
        requestedSettingsPane = .history
        openSettings()
    }
#endif

    func showOverlay() {
        guard let panel = overlayPanel else { return }
        if let screen = settingsWindow?.screen ?? NSScreen.main ?? NSScreen.screens.first {
            let vf = screen.visibleFrame
            panel.setFrame(
                NSRect(
                    x: vf.midX - panel.frame.width / 2,
                    y: vf.minY + 96,
                    width: panel.frame.width,
                    height: panel.frame.height
                ),
                display: true
            )
        }
        panel.orderFrontRegardless()
        guard state == .hidden else { return }
        peeking = true
        if cursorHaloEnabled {
            halo.show(busy: false, hot: false)
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.8) { [weak self] in
            guard let self else { return }
            if self.state == .hidden {
                self.peeking = false
                self.halo.hide()
            }
        }
    }

    // MARK: - Settings window

    @objc @MainActor func openSettings() {
        NSApp.setActivationPolicy(.regular)
        permissions.setWatching(true)
        if let win = settingsWindow {
            win.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
            return
        }
        let hosting = NSHostingView(rootView: SettingsView().environmentObject(self))
        let win = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 920, height: 600),
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        win.title = "Dedub"
        win.titleVisibility = .hidden
        win.titlebarAppearsTransparent = true
        win.backgroundColor = NSColor(red: 0.051, green: 0.051, blue: 0.059, alpha: 1.0)
        win.minSize = NSSize(width: 760, height: 500)
        win.isReleasedWhenClosed = false
        win.contentView = hosting
        win.delegate = self
        win.center()
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        settingsWindow = win
    }

    // MARK: - Status item

    var displayVersion: String {
        if !coreVersion.isEmpty { return coreVersion }
        if let env = ProcessInfo.processInfo.environment["DEDUB_VERSION"], !env.isEmpty {
            return env
        }
        if let resVersion = Bundle.main.resourceURL?.appendingPathComponent("VERSION").path,
           let text = try? String(contentsOfFile: resVersion, encoding: .utf8) {
            let v = text.trimmingCharacters(in: .whitespacesAndNewlines)
            if !v.isEmpty { return v }
        }
        if let infoV = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String,
           !infoV.isEmpty {
            return infoV.hasPrefix("v") ? infoV : "v\(infoV)"
        }
        for path in ["VERSION", "../VERSION"] {
            if let text = try? String(contentsOfFile: path, encoding: .utf8) {
                let v = text.trimmingCharacters(in: .whitespacesAndNewlines)
                if !v.isEmpty { return v }
            }
        }
        return "v0.10.0"
    }

    private var menuBarIdleImage: NSImage? {
        let image = Bundle.main.image(forResource: "menubarTemplate")
            ?? Bundle.module.image(forResource: "menubarTemplate")
        guard let image else {
            return nil
        }
        image.isTemplate = true
        image.size = NSSize(width: 22, height: 18)
        return image
    }

    private func menuIcon(_ symbolName: String) -> NSImage? {
        let config = NSImage.SymbolConfiguration(pointSize: 13, weight: .regular)
        let img = NSImage(systemSymbolName: symbolName, accessibilityDescription: nil)?
            .withSymbolConfiguration(config)
        img?.isTemplate = true
        return img
    }

    private func installStatusItem() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        item.button?.image = menuBarIdleImage
            ?? NSImage(systemSymbolName: "mic", accessibilityDescription: "Dedub")
        let menu = NSMenu()
        menu.delegate = self

        let headerItem = NSMenuItem(title: "Dedub \(displayVersion)", action: nil, keyEquivalent: "")
        headerItem.isEnabled = false
        if let logo = menuBarIdleImage?.copy() as? NSImage {
            logo.size = NSSize(width: 18, height: 15)
            headerItem.image = logo
        } else {
            headerItem.image = menuIcon("waveform")
        }
        versionMenuItem = headerItem
        menu.addItem(headerItem)

        let permItem = NSMenuItem(
            title: "Permissions needed…",
            action: #selector(openSettings),
            keyEquivalent: ""
        )
        permItem.target = self
        permItem.image = menuIcon("exclamationmark.triangle")
        permItem.isHidden = !permissions.anyWarning
        permissionsMenuItem = permItem
        menu.addItem(permItem)

        menu.addItem(.separator())

        let toggleItem = NSMenuItem(
            title: "Start dictation",
            action: #selector(menuToggle),
            keyEquivalent: ""
        )
        toggleItem.target = self
        toggleItem.image = menuIcon("mic")
        toggleMenuItem = toggleItem
        menu.addItem(toggleItem)

        let overlayItem = NSMenuItem(
            title: "Show overlay",
            action: #selector(menuShowOverlay),
            keyEquivalent: ""
        )
        overlayItem.target = self
        overlayItem.image = menuIcon("capsule")
        menu.addItem(overlayItem)

        menu.addItem(.separator())

        let inputParent = NSMenuItem(title: "Input Device", action: nil, keyEquivalent: "")
        inputParent.image = menuIcon("waveform.path")
        let sub = NSMenu()
        inputParent.submenu = sub
        inputMenu = sub
        menu.addItem(inputParent)

        let langParent = NSMenuItem(title: "Language Pack", action: nil, keyEquivalent: "")
        langParent.image = menuIcon("globe")
        let langSub = NSMenu()
        langParent.submenu = langSub
        languageMenu = langSub
        menu.addItem(langParent)

        let vocabItem = NSMenuItem(
            title: "Custom Vocabulary…",
            action: #selector(menuEditVocabulary),
            keyEquivalent: ""
        )
        vocabItem.target = self
        vocabItem.image = menuIcon("character.book.closed")
        menu.addItem(vocabItem)

        let settingsItem = NSMenuItem(
            title: "Settings…",
            action: #selector(openSettings),
            keyEquivalent: ","
        )
        settingsItem.target = self
        settingsItem.image = menuIcon("gearshape")
        menu.addItem(settingsItem)

        menu.addItem(.separator())

        let errItem = NSMenuItem(title: "", action: #selector(openSettings), keyEquivalent: "")
        errItem.target = self
        let errHost = NSHostingView(rootView: MenuErrorBannerView(message: "") { [weak self] in
            self?.statusItem?.menu?.cancelTracking()
            self?.openSettings()
        })
        errHost.frame = NSRect(x: 0, y: 0, width: 252, height: 1)
        errItem.view = errHost
        errItem.isHidden = true
        errorHostingView = errHost
        errorMenuItem = errItem
        menu.addItem(errItem)

        let infoItem = NSMenuItem(title: status, action: nil, keyEquivalent: "")
        infoItem.isEnabled = false
        infoItem.image = menuIcon("checkmark.circle")
        statusMenuItem = infoItem
        menu.addItem(infoItem)

        let hintItem = NSMenuItem(title: "Shortcut · ⌘ ⌃ A", action: nil, keyEquivalent: "")
        hintItem.isEnabled = false
        hintItem.image = menuIcon("keyboard")
        menu.addItem(hintItem)

        menu.addItem(.separator())

        let quitItem = NSMenuItem(
            title: "Quit Dedub",
            action: #selector(menuQuit),
            keyEquivalent: "q"
        )
        quitItem.target = self
        quitItem.image = menuIcon("power")
        menu.addItem(quitItem)

        item.menu = menu
        statusItem = item

        $state
            .receive(on: DispatchQueue.main)
            .sink { [weak self] state in self?.updateStatusIcon(for: state) }
            .store(in: &cancellables)
    }

    private func updateStatusIcon(for state: OverlayState) {
        if state == .hidden, let idle = menuBarIdleImage {
            statusItem?.button?.image = idle
            return
        }
        let name: String
        switch state {
        case .recording: name = "mic.fill"
        case .transcribing: name = "ellipsis.circle"
        case .completed: name = "checkmark.circle"
        case .failed: name = "mic.slash"
        case .hidden: name = "mic"
        }
        statusItem?.button?.image = NSImage(
            systemSymbolName: name,
            accessibilityDescription: "Dedub"
        )
    }

    private func rebuildInputMenu() {
        guard let inputMenu else { return }
        inputMenu.removeAllItems()

        let defaultName = AVCaptureDevice.default(for: .audio)?.localizedName ?? "None"
        let sysItem = NSMenuItem(
            title: "System Default (\(defaultName))",
            action: #selector(menuSelectDevice(_:)),
            keyEquivalent: ""
        )
        sysItem.target = self
        sysItem.representedObject = nil
        sysItem.state = selectedDeviceUID == nil ? .on : .off
        inputMenu.addItem(sysItem)

        let devices = InputDevice.all()
        if !devices.isEmpty {
            inputMenu.addItem(.separator())
            for dev in devices {
                let item = NSMenuItem(
                    title: dev.name,
                    action: #selector(menuSelectDevice(_:)),
                    keyEquivalent: ""
                )
                item.target = self
                item.representedObject = dev.uid
                item.state = selectedDeviceUID == dev.uid ? .on : .off
                inputMenu.addItem(item)
            }
        }
    }

    @discardableResult
    private func finalizeDictationOutput(
        _ text: String,
        entryID: UUID = UUID(),
        language: String,
        duration: Double,
        expectedTarget: TextInserter.TargetSnapshot? = nil,
        bench: DesktopBenchSession? = nil
    ) async -> InsertionDelivery {
        guard !text.isEmpty else {
            bench?.finish(confirmed: false)
            completeOutput("")
            return .failed
        }
        let id = entryID
        let date = Date()
        let delivery: InsertionDelivery
        let dispatched: TextInserter.Outcome?
        if autoPasteEnabled {
            let outcome = await TextInserter.insertWithOutcome(
                text,
                restoreClipboard: restoreClipboardEnabled,
                activity: inputActivity,
                expectedTarget: expectedTarget
            )
            dispatched = outcome
            delivery = outcome.delivery
        } else {
            dispatched = nil
            delivery = TextInserter.copy(text)
        }
        bench?.markInsertionDispatched(delivery: delivery.rawValue)
        guard !Task.isCancelled else { return delivery }

        var dictEntry = DictationEntry(
            id: id, date: date, language: language, durationSeconds: duration,
            text: text, pasted: false, delivery: delivery
        )
#if DEDUB_EXPERIMENTAL
        if cleanupDiagnosticsEnabled {
            dictEntry.diagnosticSessionId = id.uuidString
        }
#endif
        history.append(dictEntry)
        switch delivery {
        case .clipboard:
            permissions.refresh()
            completeOutput(text + " (copied to clipboard)")
        case .failed:
            permissions.refresh()
            completeOutput(text + " (saved in History)")
        case .confirmed, .sentUnconfirmed:
            completeOutput(text)
        }
#if DEDUB_EXPERIMENTAL
        presentQuickFeedback(for: dictEntry)
#endif
        correctionWatch.cancel()
        guard let dispatched, dispatched.delivery == .sentUnconfirmed else {
            bench?.finish(confirmed: delivery == .confirmed)
            return delivery
        }
        if learnCorrectionsEnabled {
            correctionWatch.watch(
                inserted: dispatched.insertedText,
                focus: dispatched.focus,
                knownVocabulary: { [weak self] in self?.customVocabulary ?? [] },
                isEnabled: { [weak self] in self?.learnCorrectionsEnabled ?? false }
            ) { [weak self] learned in
                guard let self, !learned.terms.isEmpty else { return }
                let existingLower = Set(self.customVocabulary.map { $0.lowercased() })
                let additions = learned.terms.filter { !existingLower.contains($0.lowercased()) }
                if !additions.isEmpty {
                    self.updateVocabulary(self.customVocabulary + additions)
                }
            }
        }
        let confirmed = await TextInserter.confirm(dispatched, activity: inputActivity)
        bench?.finish(confirmed: confirmed)
        if confirmed {
            history.confirmInsertion(id: id)
        }
        return delivery
    }

    private func completeOutput(_ text: String) {
        liveText = text
        stateToken += 1
        state = .completed
        halo.hide()
#if DEDUB_EXPERIMENTAL
        if !quickFeedbackEnabled || text.isEmpty {
            autoHide(after: 0.9, from: .completed, token: stateToken)
        }
#else
        autoHide(after: 0.9, from: .completed, token: stateToken)
#endif
    }

    func shutdown() {
        outputTask?.cancel()
        permissions.setWatching(false)
        correctionWatch.cancel()
        hotkeyTap.stop()
        if let appFocusObserver {
            NSWorkspace.shared.notificationCenter.removeObserver(appFocusObserver)
            self.appFocusObserver = nil
        }
        capture.stop()
        capture.setWarm(false)
#if DEDUB_EXPERIMENTAL
        CleanupDiagnosticLog.flush()
#endif
        if let handle = stdinHandle {
            // EOF lets the core join workers and destroy native resources.
            writeQueue.async { try? handle.close() }
        }
        stdinHandle = nil
        coreReady = false
        process = nil
    }

    @MainActor func restartApp() {
        let appURL = Bundle.main.bundleURL.pathExtension == "app"
            ? Bundle.main.bundleURL
            : Bundle.main.executableURL
        let env = ProcessInfo.processInfo.environment
        shutdown()

        if let url = appURL {
            if url.pathExtension == "app" {
                let cfg = NSWorkspace.OpenConfiguration()
                cfg.createsNewApplicationInstance = true
                cfg.environment = env
                NSWorkspace.shared.openApplication(at: url, configuration: cfg) { _, _ in
                    DispatchQueue.main.async { NSApp.terminate(nil) }
                }
                return
            }
            let proc = Process()
            proc.executableURL = url
            proc.environment = env
            try? proc.run()
        }
        NSApp.terminate(nil)
    }

    @objc @MainActor private func menuToggle() { toggle() }
    @objc @MainActor private func menuShowOverlay() { showOverlay() }
    @objc @MainActor private func menuQuit() { NSApplication.shared.terminate(nil) }

    @objc @MainActor private func menuSelectDevice(_ sender: NSMenuItem) {
        let uid = sender.representedObject as? String
        selectInputDevice(uid: uid)
    }

    @objc @MainActor private func menuSelectLanguage(_ sender: NSMenuItem) {
        guard let code = sender.representedObject as? String else { return }
        selectLanguage(code)
    }

    @objc @MainActor private func menuEditVocabulary() {
        NSApp.activate(ignoringOtherApps: true)
        let alert = NSAlert()
        alert.messageText = "Custom Vocabulary"
        alert.informativeText = "Enter names, jargon, or exact spellings (one per line or comma-separated)."
        alert.addButton(withTitle: "Save")
        alert.addButton(withTitle: "Cancel")

        let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: 320, height: 120))
        scroll.hasVerticalScroller = true
        scroll.borderType = .bezelBorder
        let textView = NSTextView(frame: NSRect(x: 0, y: 0, width: 320, height: 120))
        textView.font = .systemFont(ofSize: 13)
        textView.string = customVocabulary.joined(separator: "\n")
        scroll.documentView = textView
        alert.accessoryView = scroll

        if alert.runModal() == .alertFirstButtonReturn {
            let parsed = textView.string
                .components(separatedBy: CharacterSet(charactersIn: "\n,"))
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
            updateVocabulary(parsed)
        }
    }

    func selectLanguage(_ code: String) {
        selectedLanguage = code
        if code != "auto" {
            lastDetectedLanguage = ""
        }
        UserDefaults.standard.set(code, forKey: Self.languagePrefKey)
        if process != nil {
            status = "switching pack…"
            send(CoreCommand(type: "pack", language: code))
        }
    }

    var allowedLanguagesSummary: String {
        if allowedLanguages.isEmpty {
            return "All languages"
        }
        let names = allowedLanguages.map { SpokenLanguageCatalog.name(for: $0) }
        if names.count <= 2 {
            return names.joined(separator: ", ")
        }
        return "\(names[0]), \(names[1]) +\(names.count - 2)"
    }

    func toggleAllowedLanguage(_ code: String) {
        let lower = code.lowercased()
        var next = allowedLanguages
        if let idx = next.firstIndex(of: lower) {
            // Always keep at least one spoken language in Auto mode.
            if next.count > 1 {
                next.remove(at: idx)
            }
        } else {
            next.append(lower)
        }
        allowedLanguages = next
        UserDefaults.standard.set(next, forKey: Self.allowedLanguagesPrefKey)
        if coreReady {
            send(CoreCommand(type: "allowed_languages", languages: next))
        }
        if next.count >= 2 && selectedLanguage != "auto" {
            selectLanguage("auto")
        }
    }

    func setModelQualityMode(_ mode: ModelQualityMode) {
        modelQualityMode = mode
        UserDefaults.standard.set(mode.rawValue, forKey: Self.modelQualityPrefKey)
        if coreReady {
            status = "switching model…"
            send(CoreCommand(type: "model_quality", mode: mode.rawValue))
        }
    }

    func updateVocabulary(_ words: [String]) {
        customVocabulary = words
        UserDefaults.standard.set(words, forKey: Self.vocabPrefKey)
        if coreReady {
            send(CoreCommand(type: "vocab", words: words))
        }
    }

    func setShortcutMode(_ mode: ShortcutMode) {
        shortcutMode = mode
        UserDefaults.standard.set(mode.rawValue, forKey: Self.shortcutModeKey)
    }

    func setReleaseMicWhenIdle(_ enabled: Bool) {
        releaseMicWhenIdle = enabled
        UserDefaults.standard.set(enabled, forKey: Self.releaseMicKey)
        capture.setWarm(!enabled)
    }

    func setAutoPasteEnabled(_ enabled: Bool) {
        autoPasteEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.autoPasteKey)
    }

    func setRestoreClipboardEnabled(_ enabled: Bool) {
        restoreClipboardEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.restoreClipboardKey)
    }

    func setStripFillersEnabled(_ enabled: Bool) {
        stripFillersEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.stripFillersKey)
        if coreReady {
            send(CoreCommand(type: "fillers", enabled: enabled))
        }
    }

    func setCursorHaloEnabled(_ enabled: Bool) {
        cursorHaloEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.cursorHaloKey)
        if !enabled {
            halo.hide(now: true)
        }
    }

    func setOverlayPillEnabled(_ enabled: Bool) {
        overlayPillEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.overlayPillKey)
    }

    func setQuietMicBoostEnabled(_ enabled: Bool) {
        quietMicBoostEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.quietMicBoostKey)
        capture.setQuietBoost(enabled)
    }

    func runEval() {
        guard !evalRunning else { return }
        evalRunning = true
        evalSummary = "Checking accuracy against audio samples…"
        evalOutput = evalSummary
        DispatchQueue.global(qos: .userInitiated).async {
            let coreDir = FileManager.default.fileExists(atPath: "core/go.mod")
                ? "core"
                : (FileManager.default.fileExists(atPath: "../core/go.mod") ? "../core" : nil)
            guard let coreDir else {
                DispatchQueue.main.async {
                    self.evalRunning = false
                    self.evalSummary = "Eval requires launching from the Dedub source repository."
                    self.evalOutput = self.evalSummary
                }
                return
            }
            let p = Process()
            p.currentDirectoryURL = URL(fileURLWithPath: coreDir)
            p.executableURL = URL(fileURLWithPath: "/usr/bin/env")
            p.arguments = ["go", "run", "./cmd/dedub-eval", "-packs", "../packs", "-models", "../models"]
            let pipe = Pipe()
            p.standardOutput = pipe
            p.standardError = pipe
            var text = ""
            var statusCode: Int32 = 0
            do {
                try p.run()
                let data = pipe.fileHandleForReading.readDataToEndOfFile()
                p.waitUntilExit()
                statusCode = p.terminationStatus
                text = String(decoding: data, as: UTF8.self)
                if statusCode != 0 && text.isEmpty {
                    text = "Accuracy check exited with status \(statusCode)"
                }
            } catch {
                statusCode = 1
                text = "Could not run accuracy check: \(error.localizedDescription)"
            }
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.evalSummary = Self.summarizeEval(text, exitCode: statusCode)
                self.evalOutput = text.trimmingCharacters(in: .whitespacesAndNewlines)
                self.evalRunning = false
            }
        }
    }

    private static func summarizeEval(_ raw: String, exitCode: Int32) -> String {
        let lines = raw.components(separatedBy: .newlines)
        let passed = lines.filter { $0.hasPrefix("PASS ") }
        let failed = lines.filter { $0.hasPrefix("FAIL ") }
        if !failed.isEmpty {
            return "Accuracy check found \(failed.count) language(s) below target."
        }
        if let first = passed.first,
           let werRange = first.range(of: "WER="),
           let pctEnd = first[werRange.upperBound...].firstIndex(of: "%"),
           let wer = Double(first[werRange.upperBound..<pctEnd]) {
            let accuracy = String(format: "%.1f%%", max(0, 100.0 - wer))
            return "Passed \(passed.count) language check (\(accuracy) word accuracy)."
        }
        return exitCode == 0 ? "Accuracy check finished." : "Accuracy check failed."
    }

    private func rebuildLanguageMenu() {
        guard let languageMenu else { return }
        languageMenu.removeAllItems()
        for opt in Self.supportedLanguages {
            let item = NSMenuItem(
                title: "\(opt.label) (\(opt.code))",
                action: #selector(menuSelectLanguage(_:)),
                keyEquivalent: ""
            )
            item.target = self
            item.representedObject = opt.code
            item.state = selectedLanguage == opt.code ? .on : .off
            languageMenu.addItem(item)
        }
    }

    // MARK: - Hotkey

    private func installHotKeys() {
        hotkeyTap.configure(
            modeProvider: { [weak self] in
                guard let self else { return .toggle }
                return self.shortcutMode == .hold ? .hold : .toggle
            },
            stateProvider: { [weak self] in
                guard let self else { return (false, false) }
                return (self.state == .recording, self.state == .transcribing)
            },
            onAction: { [weak self] action in
                DispatchQueue.main.async {
                    guard let self else { return }
                    switch action {
                    case .toggle:
                        self.toggle()
                    case .start:
                        if self.state != .recording && self.state != .transcribing {
                            self.start()
                        }
                    case .stop:
                        if self.state == .recording {
                            self.stop()
                        }
                    }
                }
            }
        )
        hotkeyTap.refresh()
    }
}

extension CoreBridge: NSWindowDelegate {
    func windowWillClose(_ notification: Notification) {
        if let win = notification.object as? NSWindow, win == settingsWindow {
            permissions.setWatching(false)
        }
    }
}

extension CoreBridge: NSMenuDelegate {
    func menuNeedsUpdate(_ menu: NSMenu) {
        versionMenuItem?.title = "Dedub \(displayVersion)"
        permissions.refresh()
        permissionsMenuItem?.isHidden = !permissions.anyWarning
        if permissions.accessibility == .needsRestart {
            permissionsMenuItem?.title = "Restart Dedub to finish Accessibility…"
        } else {
            permissionsMenuItem?.title = "Permissions needed…"
        }
        if let toggleItem = toggleMenuItem {
            switch state {
            case .recording:
                toggleItem.title = "Stop dictation"
                toggleItem.image = menuIcon("stop.circle.fill")
                toggleItem.isEnabled = true
            case .transcribing:
                toggleItem.title = "Transcribing…"
                toggleItem.image = menuIcon("ellipsis.circle")
                toggleItem.isEnabled = false
            default:
                toggleItem.title = "Start dictation"
                toggleItem.image = menuIcon("mic")
                toggleItem.isEnabled = true
            }
        }
        let langLabel: String
        if selectedLanguage == "auto" {
            if !lastDetectedLanguage.isEmpty {
                langLabel = "Auto (\(SpokenLanguageCatalog.name(for: lastDetectedLanguage)))"
            } else {
                langLabel = "Auto"
            }
        } else {
            langLabel = Self.supportedLanguages.first(where: { $0.code == selectedLanguage })?.label
                ?? selectedLanguage
        }
        if let err = lastError, !err.isEmpty {
            let view = MenuErrorBannerView(message: err) { [weak self] in
                self?.statusItem?.menu?.cancelTracking()
                self?.openSettings()
            }
            if let host = errorHostingView {
                host.rootView = view
                let size = host.fittingSize
                host.frame = NSRect(x: 0, y: 0, width: 252, height: max(size.height, 30))
            }
            errorMenuItem?.isHidden = false
        } else {
            errorMenuItem?.isHidden = true
        }
        statusMenuItem?.title = coreReady
            ? "\(status) · \(langLabel)"
            : status
        statusMenuItem?.image = menuIcon(
            lastError != nil ? "exclamationmark.triangle" : (coreReady ? "checkmark.circle" : "ellipsis.circle")
        )
        rebuildInputMenu()
        rebuildLanguageMenu()
    }
}

private struct MenuErrorBannerView: View {
    let message: String
    let onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            HStack(alignment: .top, spacing: 8) {
                Circle()
                    .fill(Color.orange.opacity(0.9))
                    .frame(width: 6, height: 6)
                    .padding(.top, 5)
                Text(message)
                    .font(.system(size: 11.5))
                    .foregroundStyle(Color.white.opacity(0.9))
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .background(
                RoundedRectangle(cornerRadius: 7, style: .continuous)
                    .fill(Color.orange.opacity(0.11))
                    .overlay(
                        RoundedRectangle(cornerRadius: 7, style: .continuous)
                            .strokeBorder(Color.orange.opacity(0.28), lineWidth: 0.5)
                    )
            )
            .padding(.horizontal, 10)
            .padding(.vertical, 3)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}
