# dedub Architecture

Plain-English guide to how Dedub works today (`v0.9.1`), which models run where, what changed from the initial plan, and current measured accuracy and speed.

---

## 1. What Dedub is today

Dedub is a local-first dictation app built around one shared **Go core** (`dedub-core`, using `sherpa-onnx` C++ via official Go bindings) and a native **macOS Swift/SwiftUI shell** (`Dedub.app`). Every speech model, voice-activity detector, text cleaner, and paste mechanic runs offline on the user's Mac by default.

Long-term goal from initial design: add phone shells (`iOS` Swift and `Android` Kotlin linking the same Go core via `gomobile`) and optional BYO-key cloud turbo fallback for genuinely hard clips. Desktop Mac stability and accuracy ship first.

---

## 2. End-to-end dictation flow (`v0.9.1`)

1. **Hotkey (`HotkeyTap.swift`)**: An active `CGEventTap` intercepts `⌘ ⌃ A` (`Toggle` or `Hold to talk`) and swallows key-down and key-up so browser search bars never receive `Cmd+A` (Select All).
2. **Audio capture (`AudioCapture.swift`)**: Warm 16 kHz mono `AVCaptureSession` keeps a 300 ms preroll buffer (optional `vDSP` quiet-mic boost up to 8x) and streams 1024-frame PCM chunks over stdio JSON-lines to `dedub-core`.
3. **Screen context (`ScreenVocabulary.swift`)**: While recording starts, Dedub sets `AXManualAccessibility = true` once per external app PID (unlocking Helium and Chrome web pages) and reads up to 24 visible proper names, identifiers, and document filenames within 45 ms as temporary `session_vocab`.
4. **Live preview while speaking (`transcriber.go`)**:
   - Single-language English runs fast streaming `Zipformer EN 20M` partials in real time.
   - `Auto`, Hindi, and Hinglish run background chunked decoding over recent speech so live text stays legible in Devanagari or Hinglish instead of English phonetic gibberish.
   - Long recordings pause-chunk after 5+ seconds (`PauseSegmenter`) with `?`-boundary re-decoding.
5. **Speech trimming & scaling on Stop (`vad.go`)**:
   - `NormalizeSpeech` scales quiet studio-mic audio up to 12x toward `-6 dBFS` without boosting dead room noise.
   - `Silero VAD` (`silero_vad.onnx`, `0.34` threshold) with adaptive room-floor fallback trims leading/trailing silence (250 ms start, 150 ms end margin) so breathing and silence do not trigger Whisper/Qwen hallucinations.
6. **Model routing (`hardware.go`, `transcriber.go`)**: Picks the highest-accuracy, lowest-hallucination local model for each language (see Section 3).
7. **Deterministic cleanup pipeline (`postProcess` in Go)**:
   - Strip Whisper stage tags (`[BLANK_AUDIO]`, `(music)`) and trailing subtitle credits (`StripSubtitleCredits`, `DropSilencePhrase`).
   - Apply spoken formatting (`new line`, `open quote`) and symbols (`hashtag`, `underscore`, `at sign`).
   - Strip fillers (gated strictly to English/Hinglish so valid Hindi is never broken) and resolve stutters, duplicate sentences (`collapseRepeatedClauses`), and spoken self-corrections (`"Tuesday. No wait, Wednesday"`).
   - Inverse text normalization (`itn.go`): numbers, hyphenated compounds (`"twenty-five dollars"` to `"$25"`), percentages, times, versions, file extensions, and 3-token/5-token spoken emails (`"harsh.narayan at hotmail.com"`).
   - Developer terms (`ApplyTechWords`) and `Vocabulary` + `SoundKey` Metaphone phonetic matching (`"Gwynfor"` to `"Qwen4"`, `"Eleven Laps"` to `"ElevenLabs"`, `"cube cuttle"` to `"kubectl"`).
   - Hinglish Romanization (`hinglish.go`, schwa-aware Devanagari to Latin) when in Hinglish mode, plus deterministic English casing repair.
8. **Optional on-device LLM polish (`AppleCleaner.swift`)**:
   - On macOS 26+ when Apple Intelligence is enabled by the user and the active language is supported (`AppleCleaner.supportsLanguage`, excluding `hi` and `hinglish`), `SystemLanguageModel` (`FoundationModels`, strictly offline on-device, never `PrivateCloudComputeLanguageModel`) runs under a 2-second timeout and strict guardrails (rejects replies, dropped negations, or changed numbers).
   - When Apple Intelligence is off or unavailable (or for Hindi/Hinglish), Dedub skips cleanly and uses the deterministic Go pipeline above.
9. **Safe insertion & learning (`TextInserter.swift`, `CorrectionLearner.swift`)**:
   - On Chromium `>= 155` (including Helium `159`), types UTF-16 `CGEvent` keyboard bursts (`Shift+Return` newlines) directly without racing the clipboard.
   - Everywhere else, paces clipboard copy, `⌘V` (`3 ms` local / `15 ms` VM), `100 ms` settle gate, and clipboard restore after verifying modifiers are released.
   - Uses `AXSelectedTextRange` for smart leading spacing and continuous sentence joining, then watches manual edits for ~12s after paste to auto-learn new proper names into Custom Vocabulary.

---

## 3. Model router and measured benchmarks (`v0.9.1`)

All timing and accuracy numbers below were measured on Apple M4 Max (36 GB RAM, 5 CPU threads) across our 25-clip test set and `just eval` packs:

| Role / Language | Active Model (`v0.9.1`) | Model pulled or bypassed | Why this model wins here | Measured Accuracy & Speed |
|---|---|---|---|---|
| **English (`en`) & 25 European langs** | **Parakeet TDT 0.6b v3** (`int8`) | Pulled `Qwen3-0.6B` as primary EN in `v0.9.1` | Acoustic transducer (`nemo_transducer`); cannot autocomplete questions (`"is 100%."`) or leak non-Latin scripts; 5x faster | `just eval`: **1.30% WER** (`0.23% CER`). 15-clip EN avg latency: **250 ms** (vs **579 ms** under Qwen3 in `v0.9.0`) |
| **Hindi (`hi`) & Hinglish** | **Qwen3-ASR 1.7B** (`int8`, 24 GB+ RAM) / `0.6B` fallback | Replaced `Whisper Turbo` (`75.21%` raw HI, Korean drift) | Captures Indian English loanwords (`डिनर`, `ऑफिस`), proper names (`लेखा`), and Devanagari vowels cleanly; protected by universal script gate (strips stray Thai/Hangul/CJK) | `just eval`: **0.00% WER / CER** on both `hi` and `hinglish`. 6-clip HI raw accuracy: **97.20%** (**100%** on `h4_hi_long`) |
| **Auto language detection (`Auto`)** | **Qwen3-ASR 0.6B** script classifier, then routes to **Parakeet** (EN/Euro) or **Qwen3-1.7B** (HI/Hinglish) | Bypassed `whisper-small` SLID when `Auto` mixes Euro + Indic (SLID misread Indian-English as Hindi) | Qwen3-0.6B separates Indian-accented English from Hindi reliably, then hands English to fast acoustic Parakeet and Hindi to Qwen3-1.7B | `tests/auto/` (`9` EN+HI clips): **100.00% word accuracy**, **9/9 language ID**, **785 ms** avg latency |
| **Fallback / Compact Macs (<16 GB)** | **Whisper Small** (or **Whisper Large v3 Turbo** on 16 GB+) | Still kept for rare non-Parakeet/non-Qwen languages | Broad language coverage when high-RAM models are off or unavailable | Tested; constrained by `AutoLanguageTracker` and script guards |
| **Live English preview** | **Streaming Zipformer EN 20M** | Kept exclusively for single-language EN partials | Tiny footprint, `<500 ms` partial text while speaking | ~50 to 100 MB RAM |
| **Voice Activity Detection** | **Silero VAD** + DC energy fallback | N/A | Prevents room noise from hitting decoders | `sileroThreshold = 0.34`, `150 ms` trailing margin |

---

## 4. RAM & model disk/memory budget (macOS)

Models live under `models/` (loaded according to host RAM in `hardware.go`):

- **Compact tier (`< 8 GB` RAM or Fast mode):** Streaming Zipformer + Whisper Small (~600 to 900 MB total RAM).
- **Medium tier (`8 to 23 GB` RAM):** Streaming Zipformer + Whisper Turbo + Parakeet TDT v3 + Qwen3-ASR 0.6B (~2.6 GB models resident).
- **High tier (`>= 24 GB` RAM, M4 Max 36 GB):** Also loads Qwen3-ASR 1.7B INT8 (`2.4 GB` external `.data` weights) for Hindi/Hinglish alongside Parakeet v3 and Qwen3-0.6B (~4.8 GB total resident, well within 24 to 36 GB RAM).

---

## 5. Planned next (`ARCHITECTURE` backlog)

- Multi-platform mobile shells (`iOS` Swift, `Android` Kotlin) linking `core/` statically via `gomobile`.
- Optional local open-weight tiny LLM cleanup model (for Hindi, Hinglish, and Macs with Apple Intelligence turned off).
- Hard-clip confidence detector with optional user-supplied cloud turbo fallback.
- Dedicated test WAV fixtures for `packs/es.yaml` and `packs/pt.yaml` (currently skipped in `just eval`).
