# dedub Architecture

Plain-English guide to how Dedub works today (`v0.10.0`), which models run where, what changed from the initial plan, and current measured accuracy and speed.

---

## 1. What Dedub is today

Dedub is a local-first dictation app built around one shared **Go core** (`dedub-core`, using `sherpa-onnx` C++ via official Go bindings) and a native **macOS Swift/SwiftUI shell** (`Dedub.app`). Every speech model, voice-activity detector, text cleaner, and paste mechanic runs offline on the user's Mac by default.

Long-term goal from initial design: add phone shells (`iOS` Swift and `Android` Kotlin linking the same Go core via `gomobile`) and optional BYO-key cloud turbo fallback for genuinely hard clips. Desktop Mac stability and accuracy ship first.

---

## 2. End-to-end dictation flow (`v0.10.0`)

1. **Hotkey (`HotkeyTap.swift`)**: An active `CGEventTap` intercepts `⌘ ⌃ A` (`Toggle` or `Hold to talk`) and swallows key-down and key-up so browser search bars never receive `Cmd+A` (Select All).
2. **Audio capture (`AudioCapture.swift`)**: Warm 16 kHz mono `AVCaptureSession` keeps a 300 ms preroll buffer (optional `vDSP` quiet-mic boost up to 8x) and streams 1024-frame PCM chunks over stdio JSON-lines to `dedub-core`.
3. **Screen context (`ScreenVocabulary.swift`)**: While recording starts, Dedub sets `AXManualAccessibility = true` once per external app PID (unlocking Helium and Chrome web pages) and reads up to 24 visible proper names, identifiers, and document filenames within 45 ms as temporary `session_vocab`.
4. **Live preview while speaking (`transcriber.go`, `chunks.go`)**:
   - Single-language English runs fast streaming `Zipformer EN 20M` partials in real time (`Begin`, `Stop`, `Cancel`, and `Close` all release the native `OnlineStream` cleanly).
   - `Auto`, Hindi, and Hinglish run lightweight background previews via `Qwen3-0.6B` (and `Parakeet` when English is detected). On `Stop()`, `stopPending()` cancels queued previews ahead of chunk drain and native preview calls recheck cancellation after acquiring `offlineMu` so live previews never block final commit.
   - **Long recordings & pause segmentation (`PauseSegmenter`, `chunks.go`):** Seal natural dictation pauses after 5+ seconds (`dictationPauseSamples = 500 ms`, scaling down past 14s) while enforcing a hard `20s` ceiling (`maxOfflineSeconds = 20`). Adaptive room-floor calibration uses the 3rd percentile (`[-52, -32] dB`) so dense speech without long silent margins still splits cleanly via `FindBestPauseSplit` and `SplitAtPauses`. Queued pause cuts are preserved across Auto, Hindi, and Hinglish tails (`queuedTailPieces`), `?`-boundary seam retries are guarded against crossing language switches, and sub-1s empty Qwen segments never trigger forced Whisper decodes.
   - **Live preview isolation (`decodeLivePreview`):** Keep real-time previews strictly on lightweight models (`Zipformer EN 20M`, `Parakeet`, `Qwen3-0.6B`) and block heavy Whisper Turbo or `1.7B` fallbacks during provisional preview cancellation.
5. **Speech trimming & scaling on Stop (`vad.go`)**:
   - `NormalizeSpeech` scales quiet studio-mic audio up to 12x toward `-6 dBFS` without boosting dead room noise.
   - `Silero VAD` (`silero_vad.onnx`, `0.34` threshold) with adaptive room-floor fallback trims leading/trailing silence (250 ms start, 150 ms end margin) so breathing and silence do not trigger Whisper/Qwen hallucinations.
6. **Model routing & provisioning (`hardware.go`, `transcriber.go`, `justfile`)**: `HardwareProfile.ModelPolicy` is the single source of truth shared between `dedub-core` (`-model-policy` CLI flag + startup `ready` handshake) and `just models` / `just models-quality`: `< 8 GiB` stays `compact`, `8 to 15 GiB` requires explicit `quality` opt-in for Whisper Turbo / Parakeet v3 / Qwen3-0.6B, `16 to 23 GiB` enables `quality` automatically, and `>= 24 GiB` enables `quality-hi` (adding Qwen3-1.7B).
   - The desktop launches the core with the selected language and sends its Auto language list before the `hello` handshake. The core warms Zipformer when the pack can use English streaming, then creates a native stream only when that live path runs. Whisper and VAD are available at startup. Fixed English warms Parakeet and defers Qwen fallbacks. Fixed Hindi warms the eligible Qwen models and defers Parakeet. Hinglish keeps the smaller Qwen preview, Whisper, and the Parakeet fallback warm, with large Qwen deferred when Turbo is available. Auto warms models based on the allowed languages. European-only Auto warms Whisper Small language identification alongside Parakeet and Zipformer, and defers both Qwen models. Other routes load language identification when they reach its fallback. When switching packs or Auto languages, models outside the new route (such as Zipformer on non-English packs, SLID on fixed English or Hindi, and Qwen recognizers on English or European Auto) are safely unloaded once idle.
   - The language identifier owns its native Sherpa recognizer, request stream, and result through the public C API. It copies the language code and frees the native result before returning. Loaded recognizers remain available for reuse until their model directory changes, a pack switch releases them, or the core exits. All offline recognizer and SLID Cgo calls execute on a single OS-pinned worker thread (`nativeThread` via `runtime.LockOSThread`), preventing ONNX Runtime `ArmKleidiAI` from multiplying thread-local scratch buffers across Go scheduler OS threads and releasing that OS thread cleanly on `Close()`. If cancellation arrives during an optional model load, the completed model stays available for a later session and the cancelled preview skips inference. The offline decoder lock also protects a shared padding buffer for Whisper, Qwen, and Parakeet. Whole-clip finalization skips decoding on audio rejected by VAD.
7. **Deterministic cleanup pipeline (`postProcess` in Go)**:
   - Strip Whisper stage tags (`[BLANK_AUDIO]`, `(music)`) and trailing subtitle credits (`StripSubtitleCredits`, `DropSilencePhrase`).
   - Apply spoken formatting (`new line`, `open quote`) and symbols (`hashtag`, `underscore`, `at sign`).
   - Strip fillers (gated strictly to English/Hinglish so valid Hindi is never broken), resolve stutters, bound echo collapsing (`collapsePhraseEchoes`, `n <= 16` words) so repeating multi-sentence dictations are never halved, and protect valid phrasing like `"What I mean is..."` and legitimate `"had had"` constructions during inline self-correction.
   - Inverse text normalization (`itn.go`): numbers, spoken decimals (`"three point five"` to `"3.5"`), hyphenated compounds (`"twenty-five dollars"` to `"$25"`), percentages, times, 2-part/3-part versions (`"v2.1.0"`), code file extensions and domain TLDs (`.tech`, `.dev`, etc.), and 3-token/5-token/7-token spoken emails (`"john.doe@gmail.com"`, `"harsh.narayan at hotmail.com"`).
   - Developer terms (`ApplyTechWords`: expanded ML/infra terms such as `Kubernetes`, `OpenAI`, `ChatGPT`, `PyTorch`, `ONNX`, `GraphQL`, `PostgreSQL`, `SwiftUI`, `gRPC`) and `Vocabulary` + `SoundKey` Metaphone phonetic matching (`"Gwynfor"` to `"Qwen4"`, `"Eleven Laps"` to `"ElevenLabs"`, `"cube cuttle"` to `"kubectl"`).
   - Hinglish Romanization (`hinglish.go`, schwa-syncope aware Devanagari to Latin with labial `m` before `प/फ/ब/भ/म` and heavy-nasal final-syllable schwa preservation like `"sambhav"`, `"parampara"`) and Hindi Devanagari normalization (`hindi.go`: chandrabindu `-ऊँ`/`-ूँ`/`-एँगे`/`ढूँढ*`, `नहीं`, oblique plural anusvara before postpositions, feminine plural `-ें`/`गईं`/`थीं`/`रहीं`/`हुईं`, plural `हैं` agreement, detached BPE suffix joining, purna viram `।`) run segment-by-segment inside `postProcessSegments` so mixed-language utterances are normalized accurately without corrupting neighboring language segments.
8. **Optional on-device LLM polish (`AppleCleaner.swift`)**:
   - On macOS 26+ when Apple Intelligence is enabled by the user and the active language is supported (`AppleCleaner.supportsLanguage`, excluding `hi` and `hinglish`), `SystemLanguageModel` (`FoundationModels`, strictly offline on-device, never `PrivateCloudComputeLanguageModel`) runs under a 2-second timeout and strict guardrails (rejects replies, dropped negations, or changed numbers).
   - When Apple Intelligence is off or unavailable (or for Hindi/Hinglish), Dedub skips cleanly and uses the deterministic Go pipeline above.
9. **Safe insertion & learning (`TextInserter.swift`, `InsertionDelivery.swift`, `CorrectionLearner.swift`)**:
   - Before posting, Dedub rechecks that the target PID, Accessibility focus element, and `InputActivity` revision are unchanged.
   - On Chromium `>= 155` (including Helium `159`), types UTF-16 `CGEvent` keyboard bursts (`Shift+Return` newlines) directly without racing the clipboard.
   - Everywhere else, paces clipboard copy, `⌘V` (`3 ms` local / `15 ms` VM), `100 ms` settle gate, and clipboard restore after verifying modifiers are released.
   - Records honest delivery state (`InsertionDelivery`: `sentUnconfirmed`, `confirmed`, `clipboard`, `failed`), only upgrading `sentUnconfirmed` to `confirmed` in `HistoryStore` when bounded Accessibility range verification (`AXSelectedTextRange` + `AXStringForRange` up to 512 UTF-16 code units) observes the inserted text at the caret. Uses `AXSelectedTextRange` for smart leading spacing and continuous sentence joining, then watches manual edits for ~12s after paste to auto-learn new proper names into Custom Vocabulary.

---

## 3. Model router and measured benchmarks (`v0.10.0`, committed `3a42d84` `verified_clean`)

All timing and accuracy numbers below were measured on committed `3a42d84` (`verified_clean`) on Apple M4 Max (36 GB RAM, 7 CPU threads, macOS 26.5.1) across `just eval`, `release-4c0d` (117 evaluations matched against `b8744c2` `release-e9d1`), `robustness-core`, and language-specific stress tests:

| Role / Language | Active Model & Routing | Model pulled or bypassed | Why this path wins | Measured Accuracy & Speed |
|---|---|---|---|---|
| **English (`en`) & 25 European langs** | **Parakeet TDT 0.6b v3** (`int8`), online `Zipformer` stream for live partials | Pulled `Qwen3-0.6B` as primary EN in `v0.9.1`; guarded `tryParakeetChecked` empty `<1s` tails so fixed EN never loads `Qwen3-0.6B` | Acoustic transducer (`nemo_transducer`); cannot invent answers or leak non-Latin scripts; fastest offline engine | `just eval`: **1.30% WER** (`0.23% CER`). `release-4c0d`: **0.90% NormWER** (`0.16% CER`), fixed `en` **70.9 ms** Stop p50 (overall **112.3 ms**), **0.036** RTF |
| **Hindi (`hi`)** | **Qwen3-ASR 1.7B** (`int8`, `MaxTotalLen=1024`, `MaxNewTokens=512`, `0.6B` fallback `<24 GiB`) | Evaluated `Qwen3-0.6B` (`13.70%` raw on 81.56s) and compact `Whisper Small` (`51.28%` NormWER on `pack-core`), retaining `1.7B` (`EXP-018`) | Highest Devanagari accuracy across short phrases and 81.56s studio dictation, paired with `hindi.go` nasal/chandrabindu/agreement rules | `just eval` / `release-4c0d`: **0.00% NormWER**. 81.56s private studio Hindi: **11.64% raw -> 8.90% final NormWER** (`13/146` edits), **930.6 ms** paced core stop (**13.64 s** unpaced); paced `robustness-core` (`7ac5`): **1,507.9 ms** Stop p50 (`0.00%` WER) |
| **Hinglish (`hinglish`)** | Clause-split **Whisper Large v3 Turbo** + **Parakeet** pure-English clause routing (`hasLikelyEnglishWord` guarded `<2s`) + **Qwen3-1.7B** `<2.2s` Devanagari / anti-translation rescue | Eliminated monolithic multi-sentence Turbo chunks (`FAIL-003`) and skipped Turbo Korean/translation drift on `<2.2s` Devanagari clauses (`EXP-016`) | Keeps embedded English terms clean, routes pure-English turns to Parakeet, prevents Hindi-to-English translations, and preserves opening/mixed turns | `just eval`: **0.00% NormWER**. `release-4c0d`: **617.7 ms** Stop p50 (**-31.9%** vs `b8744c2` `906.4 ms`), **1.61%** NormWER (US/UK `dishonored` spelling delta only). Reconstructed 70.07s/90.80s `FAIL-003` varied controls: **0** Hinglish errors (`2.07%`/`1.62%` US orthography delta); paced `rob-fail001` (`3db6`): **496.6 ms** |
| **Auto language detection (`Auto`)** | Multi-window **Qwen3-ASR 0.6B** + `FindBestPauseSplit` + `decodeMixedMultilingual` + sticky `1.7B` Hindi continuity (`EXP-015`, `EXP-017`) | Removed dominant-chunk lock (`FAIL-007`), prefix-only 3s lock (`FAIL-001`), redundant multi-chunk `0.6B` Hindi probes, and sub-1s empty Whisper hallucinations | Captures opening Hinglish and intra-recording EN-HI switches without losing minority segments, while skipping repeated `0.6B` probes once sustained Hindi is confirmed | `release-4c0d` Auto `en`: **0.90% WER** (`377.7 ms`), Auto `hi`: **0.00% WER** (improved from `7.55%` Auto / `3.77%` overall in `b8744c2`), `0` routing/missing-speech errors. `rob-fail001` (`1cc6`): **1.82% WER** (`3,552.2 ms`, `LID 1/1`), `rob-en-hi-switch`: **0.00% WER** (`2,057.0 ms` in `4c0d`, `LID 1/1`), `rob-hi-long-40s`: **0.00% WER** (`7,869.4 ms` in `4c0d`, `-417.0 ms`) |
| **Fallback / Compact Macs (<16 GB)** | **Whisper Small** (or **Whisper Turbo** + **Qwen3-0.6B** on 8 to 23 GB) | Kept for sub-16 GB RAM hosts | Broad language coverage when large models are absent | Simulated compact on M4 Max (`qualify-af43`): **836.42 ms** cold start, **1,536.0 MiB** footprint, **2.70%** EN WER |
| **Live English preview** | **Streaming Zipformer EN 20M** | Kept exclusively for single-language EN partials | Tiny footprint, `<500 ms` partial text while speaking | ~50 to 100 MB RAM |
| **Voice Activity Detection** | **Silero VAD** + DC energy fallback + `SplitAtQuietMidpoints` | N/A | Prevents room noise hallucinations and keeps long chunks inside `20s` decoder windows | `sileroThreshold = 0.34`, `150 ms` trailing margin |

---

## 4. RAM & model disk/memory budget (macOS)

Models live under `models/` (loaded according to host RAM in `hardware.go`):

- **Compact tier (`< 8 GB` RAM or Fast mode):** Streaming Zipformer + Whisper Small (~600 to 900 MB total RAM).
- **Medium tier (`8 to 23 GB` RAM):** Streaming Zipformer + Whisper Turbo + Parakeet TDT v3 + Qwen3-ASR 0.6B (~2.6 GB models resident).
- **High tier (`>= 24 GB` RAM, M4 Max 36 GB):** Also loads Qwen3-ASR 1.7B INT8 (`2.4 GB` external `.data` weights) for Hindi/Hinglish alongside Parakeet v3 and Qwen3-0.6B (~4.8 GB total resident, well within 24 to 36 GB RAM).

These estimates describe model loading. The resource suite also measures the process footprint, which includes native runtime allocations. On the 36 GiB M4 Max, fixed-English startup footprint fell from 8,908.8 MiB on clean `b861c5a` to 3,276.8 MiB (1,658.0 ms startup) at 0.01% to 0.02% idle CPU. Pinning offline and SLID Cgo calls onto a single OS thread (`nativeThread`), deferring Qwen3-0.6B in European Auto, and unloading unused models on pack switches reduced mixed-language release peak RSS by 1,886.8 MiB (`13,423.48 MiB` to `11,536.7 MiB` in `release-f9ea` vs `release-b573`), cut European Auto `[en, es]` startup from `5,563.9 ms` / `8,908.8 MiB` to `2,249.8 ms` / `3,788.8 MiB` (`4,096.0 MiB` flat across 24 sessions), and bounded 400 full-audio varied Hinglish sessions to a flat `9,216.0 MiB` physical footprint (`+2.53 MiB` post-warmup RSS growth vs `12,992.3 MiB` on `007cda1`). The compact-policy qualification on this host is simulated (`1,433.6 MiB` footprint, `831.8 ms` cold start). See [EXP-008](benchmarks/experiments/EXP-008.json), [EXP-009](benchmarks/experiments/EXP-009.json), [EXP-012](benchmarks/experiments/EXP-012.json), [EXP-013](benchmarks/experiments/EXP-013.json), and [EXP-014](benchmarks/experiments/EXP-014.json).

---

## 5. Planned next (`ARCHITECTURE` backlog)

- Multi-platform mobile shells (`iOS` Swift, `Android` Kotlin) linking `core/` statically via `gomobile`.
- Optional local open-weight tiny LLM cleanup model (for Hindi, Hinglish, and Macs with Apple Intelligence turned off).
- Hard-clip confidence detector with optional user-supplied cloud turbo fallback.
- Dedicated test WAV fixtures for `packs/es.yaml` and `packs/pt.yaml` (currently skipped in `just eval`).
