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
   - Long recordings pause-chunk after 5+ seconds (`PauseSegmenter`) and enforce a hard `20s` ceiling (`maxOfflineSeconds = 20`) across all offline paths. Queued pause cuts that accumulated while workers were busy are preserved on long Hindi tails (`queuedTailPieces`) instead of re-splitting, `?`-boundary seams are repaired within the 20s cap, and capped (`>= 512`-token) non-provisional Qwen outputs (`qwenTranscript`) are rejected so the Whisper fallback handles the span.
5. **Speech trimming & scaling on Stop (`vad.go`)**:
   - `NormalizeSpeech` scales quiet studio-mic audio up to 12x toward `-6 dBFS` without boosting dead room noise.
   - `Silero VAD` (`silero_vad.onnx`, `0.34` threshold) with adaptive room-floor fallback trims leading/trailing silence (250 ms start, 150 ms end margin) so breathing and silence do not trigger Whisper/Qwen hallucinations.
6. **Model routing & provisioning (`hardware.go`, `transcriber.go`, `justfile`)**: `HardwareProfile.ModelPolicy` is the single source of truth shared between `dedub-core` (`-model-policy` CLI flag + startup `ready` handshake) and `just models` / `just models-quality`: `< 8 GiB` stays `compact`, `8 to 15 GiB` requires explicit `quality` opt-in for Whisper Turbo / Parakeet v3 / Qwen3-0.6B, `16 to 23 GiB` enables `quality` automatically, and `>= 24 GiB` enables `quality-hi` (adding Qwen3-1.7B).
   - The desktop launches the core with the selected language and sends its Auto language list before the `hello` handshake. The core loads Zipformer, the eligible Whisper and Parakeet models, and VAD at startup. With Parakeet available, English leaves both Qwen models unloaded until a fallback needs one. Hindi and Auto prepare their eligible Qwen models at pack setup. Hinglish prepares the small Qwen preview model and loads the large model when needed for fallback if Whisper Turbo is available. European-only Auto prepares Whisper Small language identification at pack setup. Other routes load that recognizer only when they reach its fallback.
   - Native recognizers that have been used remain available for reuse and are released when their model directory changes or the core exits. The offline decoder lock protects a shared padding buffer for Whisper, Qwen, and Parakeet. Whole-clip finalization uses the existing VAD result to skip decoding on rejected audio.
7. **Deterministic cleanup pipeline (`postProcess` in Go)**:
   - Strip Whisper stage tags (`[BLANK_AUDIO]`, `(music)`) and trailing subtitle credits (`StripSubtitleCredits`, `DropSilencePhrase`).
   - Apply spoken formatting (`new line`, `open quote`) and symbols (`hashtag`, `underscore`, `at sign`).
   - Strip fillers (gated strictly to English/Hinglish so valid Hindi is never broken) and resolve stutters, duplicate sentences (`collapseRepeatedClauses`), and spoken self-corrections (`"Tuesday. No wait, Wednesday"`).
   - Inverse text normalization (`itn.go`): numbers, hyphenated compounds (`"twenty-five dollars"` to `"$25"`), percentages, times, versions, file extensions, and 3-token/5-token spoken emails (`"harsh.narayan at hotmail.com"`).
   - Developer terms (`ApplyTechWords`) and `Vocabulary` + `SoundKey` Metaphone phonetic matching (`"Gwynfor"` to `"Qwen4"`, `"Eleven Laps"` to `"ElevenLabs"`, `"cube cuttle"` to `"kubectl"`).
   - Hinglish Romanization (`hinglish.go`, schwa-syncope aware Devanagari to Latin) and Hindi Devanagari normalization (`hindi.go`: feminine plural anusvara, `हूँ` and plural `हैं` agreement, detached BPE suffix joining, purna viram `।`) run cleanly inside `postProcess`, with `ITN`, `ApplyTechWords`, and `ApplyEnglishCasing` running after Romanization in Hinglish mode.
8. **Optional on-device LLM polish (`AppleCleaner.swift`)**:
   - On macOS 26+ when Apple Intelligence is enabled by the user and the active language is supported (`AppleCleaner.supportsLanguage`, excluding `hi` and `hinglish`), `SystemLanguageModel` (`FoundationModels`, strictly offline on-device, never `PrivateCloudComputeLanguageModel`) runs under a 2-second timeout and strict guardrails (rejects replies, dropped negations, or changed numbers).
   - When Apple Intelligence is off or unavailable (or for Hindi/Hinglish), Dedub skips cleanly and uses the deterministic Go pipeline above.
9. **Safe insertion & learning (`TextInserter.swift`, `InsertionDelivery.swift`, `CorrectionLearner.swift`)**:
   - Before posting, Dedub rechecks that the target PID, Accessibility focus element, and `InputActivity` revision are unchanged.
   - On Chromium `>= 155` (including Helium `159`), types UTF-16 `CGEvent` keyboard bursts (`Shift+Return` newlines) directly without racing the clipboard.
   - Everywhere else, paces clipboard copy, `⌘V` (`3 ms` local / `15 ms` VM), `100 ms` settle gate, and clipboard restore after verifying modifiers are released.
   - Records honest delivery state (`InsertionDelivery`: `sentUnconfirmed`, `confirmed`, `clipboard`, `failed`), only upgrading `sentUnconfirmed` to `confirmed` in `HistoryStore` when bounded Accessibility range verification (`AXSelectedTextRange` + `AXStringForRange` up to 512 UTF-16 code units) observes the inserted text at the caret. Uses `AXSelectedTextRange` for smart leading spacing and continuous sentence joining, then watches manual edits for ~12s after paste to auto-learn new proper names into Custom Vocabulary.

---

## 3. Model router and measured benchmarks (`v0.10.0`)

All timing and accuracy numbers below were measured on Apple M4 Max (36 GB RAM, 7 CPU threads) across our English, Hindi, and Hinglish evaluation suites plus `just eval` packs:

| Role / Language | Active Model (`v0.10.0`) | Model pulled or bypassed | Why this model wins here | Measured Accuracy & Speed |
|---|---|---|---|---|
| **English (`en`) & 25 European langs** | **Parakeet TDT 0.6b v3** (`int8`) | Pulled `Qwen3-0.6B` as primary EN in `v0.9.1` | Acoustic transducer (`nemo_transducer`); cannot autocomplete questions or leak non-Latin scripts; fastest offline model | `just eval`: **1.30% WER** (`0.23% CER`). `15`-clip EN: **6.14% WER**, **2.62% CER**, **116 ms** median (**907 ms** p95), **0.036** RTF |
| **Hindi (`hi`)** | **Qwen3-ASR 1.7B** (`int8`, `MaxTotalLen=1024`, `MaxNewTokens=512`, `0.6B` fallback `<24 GiB`) | Beat `Whisper Turbo` (`12.33%` long / `14.12%` short WER), `Qwen3-0.6B` (`8.90%` long / `8.09%` short WER), `Whisper Small`, `Parakeet`, and `Streaming` | Highest Devanagari accuracy across short commands (`3.52%` WER) and 81.56s continuous speech (`13.19%` Unicode-normalized / `2.83%` legacy WER), clean Indian proper nouns, paired with `hindi.go` normalization | `just eval`: **0.00% WER / CER**. `10`-clip HI: **4.33% WER**, **1.32% CER**, **1094 ms** median (**1404 ms** short p95). 81.56s studio Hindi: **1.10 s** paced / **14.03 s** traced (**16.48 s** prod) unpaced Stop-to-final |
| **Hinglish (`hinglish`)** | **Whisper Large v3 Turbo** (`int8`, `auto` lang, `10 ms` leading pad, `22` tok/s cap) with **Qwen3-1.7B** script/lang fallback | Pulled `Qwen3-1.7B` primary Hinglish from `v0.9.1` (dropped WER from `35.91%` to `9.15%`) | Preserves embedded English technical words (`Kubernetes`, `API latency`, `production deploy`), names, and digits verbatim inside Hindi syntax while Qwen3 fallback catches short-clip Korean drift | `just eval`: **0.00% WER / CER**. `21`-clip Hinglish: **9.15% WER**, **3.62% CER**, **1392 ms** median (**2501 ms** p95), **0.456** RTF |
| **Auto language detection (`Auto`)** | **Qwen3-ASR 0.6B** (`3.0s` prefix probe on `>3.5s` clips), routing to **Parakeet** (EN/Euro) or **Qwen3-1.7B** (HI) | Bypassed `whisper-small` SLID on EN+Indic pairs and skipped double `0.6B` decode past chunk 0 | Separates Indian-accented English from Hindi reliably, then commits once on the winning engine without outlier Roman/Hindi mixing | `tests/auto/` (`9` EN+HI clips): **100.00% accuracy**, **9/9** lang ID, **657 ms** avg latency. `10`-clip Auto HI: **4.19% WER**, **1600 ms** median |
| **Fallback / Compact Macs (<16 GB)** | **Whisper Small** (or **Whisper Turbo** + **Qwen3-0.6B** on 8 to 23 GB) | Kept for sub-16 GB RAM hosts | Broad language coverage when large models are absent | Guarded by `AutoLanguageTracker` and script validators |
| **Live English preview** | **Streaming Zipformer EN 20M** | Kept exclusively for single-language EN partials | Tiny footprint, `<500 ms` partial text while speaking | ~50 to 100 MB RAM |
| **Voice Activity Detection** | **Silero VAD** + DC energy fallback + `SplitAtQuietMidpoints` | N/A | Prevents room noise hallucinations and keeps long chunks inside `20s` decoder windows | `sileroThreshold = 0.34`, `150 ms` trailing margin |

---

## 4. RAM & model disk/memory budget (macOS)

Models live under `models/` (loaded according to host RAM in `hardware.go`):

- **Compact tier (`< 8 GB` RAM or Fast mode):** Streaming Zipformer + Whisper Small (~600 to 900 MB total RAM).
- **Medium tier (`8 to 23 GB` RAM):** Streaming Zipformer + Whisper Turbo + Parakeet TDT v3 + Qwen3-ASR 0.6B (~2.6 GB models resident).
- **High tier (`>= 24 GB` RAM, M4 Max 36 GB):** Also loads Qwen3-ASR 1.7B INT8 (`2.4 GB` external `.data` weights) for Hindi/Hinglish alongside Parakeet v3 and Qwen3-0.6B (~4.8 GB total resident, well within 24 to 36 GB RAM).

These estimates describe model loading. The resource suite also measures the process footprint, which includes native runtime allocations. On the 36 GiB M4 Max, fixed-English startup footprint fell from 8,908.8 MiB on clean `b861c5a` to 3,276.8 MiB on the resource candidate. Startup fell from 4,992.52 ms to 1,767.46 ms, and idle CPU was 0.02% in both qualifications. The English stability fixture reaches the Qwen fallback, so its warmed footprint is higher. Hindi and English/Hindi Auto still need both Qwen models, and peak RSS over the full mixed-language release suite remained around 13.6 GiB. The compact-policy qualification on this host is simulated. See [EXP-008](benchmarks/experiments/EXP-008.json) for the matched runs and [EXP-009](benchmarks/experiments/EXP-009.json) for the audio-path experiment.

---

## 5. Planned next (`ARCHITECTURE` backlog)

- Multi-platform mobile shells (`iOS` Swift, `Android` Kotlin) linking `core/` statically via `gomobile`.
- Optional local open-weight tiny LLM cleanup model (for Hindi, Hinglish, and Macs with Apple Intelligence turned off).
- Hard-clip confidence detector with optional user-supplied cloud turbo fallback.
- Dedicated test WAV fixtures for `packs/es.yaml` and `packs/pt.yaml` (currently skipped in `just eval`).
