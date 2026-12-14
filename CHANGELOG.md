# Changelog

This file records every change in Dedub in plain, direct English so anyone can see what changed, what was upgraded or pulled out, how it behaved before, and the measured accuracy and speed right now.

## How version numbers work

Dedub uses Semantic Versioning (`vMAJOR.MINOR.PATCH`) aligned with `core/go.mod`:

- **MAJOR (`vX.0.0`)**: Breaking changes to the Go core API, stdio protocol, or language pack schema.
- **MINOR (`v0.X.0`)**: New backwards-compatible features or engine milestones.
- **PATCH (`v0.x.Y`)**: Bug fixes, accuracy or latency tuning, and UI or doc polish.

The active version lives in [VERSION](VERSION) and is stamped into every build.

---

## v0.10.0 (2026-12-15)

### What changed, upgraded, or was pulled

- **Split Hindi and Hinglish model routing instead of forcing one model across both (`transcriber.go`)**:
  - **Hindi (`hi`)** stays on **Qwen3-ASR 1.7B INT8** (with `0.6B` fallback on sub-24 GB Macs), which achieved the lowest Hindi error rate (`4.33%` mean WER across 10 Devanagari benchmarks including an 81.56s studio recording) while `Whisper Turbo` struggled on Hindi morphology and `Whisper Small`, `Parakeet v3`, and `Streaming Zipformer` produced high errors or wrong scripts.
  - **Hinglish (`hinglish`)** pulled `Qwen3-1.7B` as the primary model and moved to **Whisper Large v3 Turbo (`auto` language mode)** with **Qwen3-1.7B** automatic fallback on out-of-list language tags (for example Korean on short greetings) or unexpected non-Latin/non-Devanagari scripts. `Qwen3-1.7B` converted English tech terms into phonetic Devanagari (`"API latency"` became `"एपीलेटेंसी"`, `"Kubernetes"` became `"क्यूबरनीट्स"`, `"database migration"` became `"डाटाबेस मिग्रेशन"`), whereas `Whisper Turbo` preserves mixed English tech terms, names, and numbers in clean Latin script inside Hindi sentences.
- **Fixed long-recording truncation and live-preview blocking (`transcriber.go`, `chunks.go`)**:
  - Raised Qwen3 context and output limits (`MaxTotalLen` from `512` to `1024`, `MaxNewTokens` from `128` to `512`) so multi-sentence chunks no longer truncate mid-utterance.
  - Added `22s` max chunk enforcement inside `PauseSegmenter` and `SplitAtQuietMidpoints` (`14s` target, `20s` max) for long offline tails, plus outlier-language chunk re-decoding in `assembleChunked` so mixed-language `Auto` sessions never inject a Romanized Parakeet chunk inside a Hindi transcript.
  - Added `10 ms` (`160` sample) leading silence alignment to Whisper (`decodeWhisperWithCap`) so abrupt-onset Hinglish clips align on clean mel frames (`laptop`, `client`, `zoom call`, `presentation`, `Let me know before 8 PM`), and capped Hinglish Whisper decoding at `22` tokens/sec.
  - Switched non-English `liveSession` previews (`Auto`, `hi`, `hinglish`) to lightweight `Qwen3-0.6B` and `Parakeet` instead of blocking `Stop()` behind heavyweight `1.7B` or `Whisper Turbo` previews, scaled high-tier Apple Silicon inference threads from `5` to `7` (`perfCPUs * 3 / 4` capped at `8` in `hardware.go`), and probed only the first `3.0s` with `0.6B` on long `Auto` utterances.
- **Added Hindi Devanagari normalizer and upgraded Hinglish transliteration and cleanup (`hindi.go`, `hinglish.go`, `cleanup.go`)**:
  - Added `NormalizeHindi` to restore missing feminine plural anusvara (`बाते` to `बातें`, `याते` and `यादे` to `यादें`, `राते` to `रातें`), first-person and plural copula nasality (`हूं` to `हूँ`, plural verb `ते है` to `ते हैं`, plural feminine `गई` to `गईं`), detached Qwen3 BPE vowel suffixes (`सोच उंगा` to `सोचूँगा`), and Devanagari purna viram (`।`) punctuation while preserving valid Hindi distributive reduplications (`कभी कभी`, `धीरे धीरे`) in `cleanup.go`.
  - Added Hindi phonological schwa syncope, modern retroflex (`ड़` to `d`), final vowel (`-i` / `-u`) rules, and Devanagari English loanword mappings in `hinglish.go`, added `trimTrailingPartialEcho` in `cleanup.go` (handling multi-byte Devanagari `।` boundaries and discourse-prefix offsets), and reordered `postProcess` so `NormalizeHindi` and `TransliterateDevanagariToHinglish` run before `ITN`, `ApplyTechWords`, and `ApplyEnglishCasing`.

- **Stabilized native lifecycle, bounded chunking, preview cancellation, scoring, hardware policy, and delivery honesty (`transcriber.go`, `chunks.go`, `hardware.go`, `justfile`, `eval/scoring.go`, `InsertionDelivery.swift`)**:
  - Added explicit `cancel` protocol handling and clean EOF stdin shutdown in `CoreBridge.swift` / `dedub-core`, ensured `OnlineStream` release across `Begin`, `Stop`, `Cancel`, and `Close`, serialized Qwen selection and decoding under `offlineMu`, and isolated worker settings snapshots per recording.
  - Enforced a uniform `20s` offline decoder ceiling (`maxOfflineSeconds = 20`) in `PauseSegmenter` and `SplitAtQuietMidpoints`, retained queued pause cuts on long Hindi tails (`queuedTailPieces`) instead of re-splitting into phrases that triggered Qwen 512-token runaway loops, rejected capped (`>= 512`-token) non-provisional Qwen outputs (`qwenTranscript`) so fallback decoding can recover, cancelled pending live previews before chunk drain, and removed a duplicate full-piece Auto Qwen call in the non-1.7B Hinglish branch.
  - Added Unicode-aware scoring (`Strict NFC`, `Normalized NFC`, and `Legacy` counts in `core/internal/eval/scoring.go`) preserving Devanagari vowel signs, nukta, and virama; wired shared `HardwareProfile.ModelPolicy` (`compact`, `quality`, `quality-hi`) through `dedub-core -model-policy` and `just models` / `just models-quality`; and added focus/activity rechecks plus honest `InsertionDelivery` tracking (`sentUnconfirmed` upgraded to `confirmed` only after bounded `AXSelectedTextRange` + `AXStringForRange` verification).

### Measured results right now (M4 Max, 36 GB RAM, 7 threads)

- **Pack evaluation (`just eval`)**:
  - English (`3` clips): **1.30% WER**, **0.23% CER** (`0.00%` on `0.wav` and `8k.wav`).
  - Hindi (`2` clips): **0.00% WER**, **0.00% CER**.
  - Hinglish (`2` clips): **0.00% WER**, **0.00% CER**.
- **Short stabilization replay (`en`, `hi`, `hinglish`, `auto`)**:
  - Preserved exact baseline WER/CER and language ID (`9/9` on `Auto [en,hi]` and `Auto [en,hi,hinglish]`, `6/6` on `Auto [en,es,pt]`) with faster Stop medians: English **152.0 ms** (down from `210.0 ms`), Hindi **905.1 ms** (down from `1,096.8 ms`), Hinglish **992.3 ms** (down from `1,634.8 ms`), and `Auto [en,hi]` **414.4 ms** (down from `502.2 ms`).
- **Long-Hindi and long-Hinglish verification**:
  - 81.56s studio Hindi recording (`.testvoices/hindi-test1.wav`): unpaced Stop-to-final improved from regressed **27.84 s** Forced Hindi / **27.58 s** Auto (and pre-stabilization **16.36 to 17.96 s** / **18.90 to 18.97 s**) down to **14.03 s** Forced Hindi / **14.78 s** Auto traced (**16.48 s** / **16.27 s** un-instrumented production `./dedub-core`), and real-time paced Stop-to-final improved to **1.10 s** (first partial **2.31 s**, vs baseline **1.97 s**), with **13.19%** Unicode-normalized WER (**3.49%** CER, **2.83%** legacy WER) and **zero** Qwen 512-token warnings.
  - Synthetic long controls: `45.6 s` Hindi **9.90 s** (`9/177` edits, vs `13.50 s` baseline), `92.4 s` Hindi **22.31 s** (`45/381` edits with 0 warnings, vs `32.86 s` and `272/381` edits with `max_total_len` truncation), `70.1 s` varied Hinglish **11.26 s** (`61/211` edits, matching baseline), and `90.8 s` varied Hinglish **12.52 s** (`95/274` edits, matching baseline).
- **1,200-session memory stability (`memory-classify`, `vmmap -summary`, `GODEBUG=gctrace=1`)**:
  - Process RSS stabilized at **9,554.8 MiB** (`+79.2 MiB` warmup from iter 0 to 500, then `+0.27 MiB` across 700 additional sessions and 10s idle), `DefaultMallocZone` allocation count froze at `2,614,063` from iter 500 through 1200 and idle (8.7 GiB model weights and ONNX Runtime residency, `0%` fragmentation), live Go heap stayed at `1 MB` across 415 GCs, and goroutine count stayed `1`.
- **Previous `v0.10.0` suite benchmarks (same M4 Max)**:
  - `15`-clip English (`Parakeet TDT 0.6b v3`): **6.14% WER**, **2.62% CER**, **116 ms** median, **907 ms** p95, **0.036** RTF.
  - `Auto (en,hi)` (`9` clips): **100.00%** word accuracy, **9/9** LID, **657 ms** average latency.
  - `10`-clip Hindi (`Qwen3-ASR 1.7B`): **4.33% WER**, **1.32% CER**, **1,094 ms** median (**1,404 ms** short p95).
  - `21`-clip Hinglish (`Whisper Large v3 Turbo` + `Qwen3-1.7B` fallback): **9.15% WER**, **3.62% CER**, **1,392 ms** median, **2,501 ms** p95, **0.456** RTF.

### How it behaved before (`v0.9.1` and pre-stabilization `v0.10.0`)

- On the 81.56s Hindi clip, `v0.9.1` scored **39.73% WER** (`36.62% CER`) because `MaxNewTokens: 128` and `MaxTotalLen: 512` truncated output mid-poem, `Auto` could inject a Romanized Parakeet chunk mid-Hindi (`22.60%` intermediate WER before outlier re-decoding), and `testvoices` short-clip Hindi median was slower under 5 threads and blocking `1.7B` live previews.
- During initial `20s` chunk-bounding before queued pause cuts were preserved on long Hindi tails, shifting the 81.56s clip's second live cut pushed a `19.72 s` offline tail piece into a 512-token Qwen runaway loop, raising unpaced Stop-to-final to **27.84 s** Forced Hindi / **27.58 s** Auto.
- On the 21-clip Hinglish suite, `v0.9.1` scored **35.91% WER** (`17.41% CER`) at `1252 ms` median (`0.378` RTF) because `Qwen3-1.7B` mangled embedded English tech terms into Devanagari and `hinglish.go` emitted archaic schwa and `ee`/`oo` spellings without phonological syncope.

---

## v0.9.1 (2026-12-14)

### What changed, upgraded, or was pulled

- **Pulled Qwen3-ASR 0.6B from primary English decoding and moved English back to Parakeet TDT v3 (`transcriber.go`)**: Qwen3-ASR is a generative language model decoder, so when the start of a clip or a quiet pause clipped a question (for example, "What is the probability of getting this right?"), it could autocomplete the sentence ("The probability of getting this right is 100%."). Parakeet TDT v3 is a non-generative acoustic transducer and cannot invent words that were not spoken. Qwen3-ASR 0.6B now runs in `Auto` strictly as a fast English-vs-Hindi script classifier before routing English and European speech to Parakeet TDT v3.
- **Kept Qwen3-ASR 1.7B INT8 on Hindi and Hinglish**: Hindi and Hinglish decode through Qwen3-ASR 1.7B (with 0.6B as fallback on sub-24 GB machines), giving Hindi proper-noun and vowel accuracy without hurting English latency.
- **Added universal Unicode script gate and sentence echo cleanup (`transcriber.go`, `cleanup.go`)**: Blocked and stripped stray Thai, Korean Hangul, Chinese Han, Japanese Kana, Arabic, Cyrillic, and disallowed Indic scripts when the user's configured languages are `English` and `Hindi`. Added `collapseRepeatedClauses` so consecutive duplicate sentences collapse without breaking abbreviations like `"9:30 A.M."`.
- **Upgraded Chromium/Helium screen vocabulary and SoundKey proper-noun matching (`ScreenVocabulary.swift`, `vocab.go`, `AppleCleaner.swift`, `itn.go`, `vad.go`)**: Enabled `AXManualAccessibility` on external apps so `Words on screen` can read web page content inside Helium and Chrome, ported Metaphone `SoundKey` matching with digit sound expansion (`"Gwynfor"` to `"Qwen4"`, `"Eleven Laps"` to `"ElevenLabs"`, `"cube cuttle"` to `"kubectl"`), forwarded active vocabulary terms into Apple Intelligence cleanup, tightened post-speech VAD trailing margin from 350 ms to 150 ms, and joined 3-token spoken emails (`"harsh.narayan at hotmail.com"`).
- **Fixed Accessibility permission popup loop and stuck "Restart Dedub" banner (`PermissionsManager.swift`)**: On macOS versions below 27.3 (such as macOS 26.5.1), `CGPreflightPostEventAccess()` stays stuck at `false` for the whole session even after you turn Accessibility on. Dedub now reads live `AXIsProcessTrusted()` on macOS 26.x instead of holding the banner on "Restart Dedub", stops opening System Settings behind Apple's modal dialog on the first click, and runs `tccutil reset` only when a grant stays stale past 8 seconds instead of on every `Allow` click.

### Measured results right now (M4 Max, 36 GB RAM, 5 threads)

- **Pack evaluation (`just eval`)**:
  - English (`3` clips): **1.30% WER**, **0.23% CER** (`0.00%` on `0.wav` and `8k.wav`, `2.08%` UK/US `"dishonoured"` vs `"dishonored"` on `1.wav`).
  - Hindi (`2` clips): **0.00% WER**, **0.00% CER**.
  - Hinglish (`2` clips): **0.00% WER**, **0.00% CER**.
  - Spanish and Portuguese: skipped (0 WAV fixtures on disk).
- **End-to-end 25-clip benchmark (`dedub-core`)**:
  - `Auto (English + Hindi)` (`9` clips): **100.00% word accuracy**, **9/9 language ID**, **785 ms** average latency.
  - English (`15` clips): **250 ms** average latency (down from 579 ms in `v0.9.0`), **93.86%** strict token match (up from 93.25%).
  - Hindi (`7` clips): **1261 ms** average latency, **94.18%** strict match.
  - Overall (`25` clips): **612 ms** average latency (down from 796 ms in `v0.9.0`), **93.12%** strict match.

### How it behaved before (`v0.9.0`)

- Toggling Accessibility on macOS 26.5.1 left Apple's popup stranded and held Dedub on `Restart Dedub`, English ran through Qwen3-0.6B at 579 ms avg with occasional sentence completions (`"is 100%."`), Chromium `Words on screen` missed web page text, `"Qwen4"`/`"ElevenLabs"` failed phonetic recovery, and stray Thai/Korean characters could leak into Hindi `Auto` output.

---

## v0.9.0 (2026-12-14)

### What changed, upgraded, or was pulled

- **Added Qwen3-ASR 1.7B INT8 for Hindi and Hinglish on 24 GB+ Macs (`hardware.go`, `transcriber.go`, `justfile`)**: Downloaded and wired `chinayin/sherpa-onnx-qwen3-asr-1.7B-int8` alongside `Qwen3-ASR 0.6B` so Hindi and Hinglish upgrade automatically to the 1.7B model.
- **Pulled global Qwen3 prompt hotwords and fixed frame-0 onset artifacts (`transcriber.go`)**: Removed global pack hotword injection (which bent `"Asap"` to `"ASP"` and `"पार्क"` to `"पार्ट"`), stripped leaked `<asr_text>` prefixes, and added 10 ms (`160`-sample) leading silence padding to eliminate `"instruments,"` frame-0 artifacts.
- **Upgraded ITN, self-correction cleanup, Hinglish vowels, and Apple Intelligence locale gating (`itn.go`, `cleanup.go`, `hinglish.go`, `AppleCleaner.swift`)**: Added hyphenated number conversion (`"twenty-five dollars"` to `"$25"`), cross-pause and `"I mean"` self-correction resolution, Devanagari `'ऑ'`/`'ऍ'`/`'ऎ'` support, and `AppleCleaner.supportsLanguage(_:)` so macOS Apple Intelligence skips Hindi and Hinglish (`supportsLocale("hi-IN")` is `false` on macOS 26).

### Measured results right now

- `just eval`: English **1.30% WER** (**0.23% CER**), Hindi **0.00% WER**, Hinglish **0.00% WER**.
- 25-clip e2e benchmark: `Auto` (`9` clips) hit **100.00%** at **733 ms** avg latency; overall `25` clips **92.75%** at **781 ms** avg latency.
- Verified on M4 Max: `SystemLanguageModel.default` runs 100% offline (`PrivateCloudComputeLanguageModel` is never used), but requires Apple Intelligence enabled in macOS System Settings and does not support Hindi.

### How it behaved before (`v0.8.0`)

- Hindi used only Qwen3-0.6B (missing words like `"लेखा"` and `"पार्क"`), English was already routed away from Parakeet toward Qwen3-0.6B briefly here, hyphenated ITN numbers were skipped, and `AppleCleaner` had no Hindi language guard.

---

## v0.8.0 (2026-12-14, commit `03e3dec`)

### What changed, upgraded, or was pulled

- **Added Qwen3-ASR 0.6B INT8 (`hardware.go`, `transcriber.go`, `justfile`)**: Added multilingual `Qwen3-ASR 0.6B INT8` via `sherpa-onnx` to fix Arabic/Urdu script leakage (`"تم کیسے ہو"`) and Spanish drift on Hindi and Indian-English audio.
- **Added full text cleanup pipeline (`itn.go`, `cleanup.go`, `spoken_format.go`, `casing.go`, `filler.go`, `hinglish.go`, `safety.go`, `vocab.go`)**: Added inverse text normalization, stutter/echo cleanup, spoken commands (`"new line"`, `"hashtag"`), English/Hinglish filler gating, deterministic casing, folded proper-name keys, Hinglish Romanizer, and safety checks protecting negations, URLs, and numbers.
- **Upgraded hotkey tap, browser typing, pasting, and smart learning (`DedubKit`, `AppleCleaner.swift`, `CorrectionLearner.swift`)**: Replaced passive shortcut monitor with active `CGEventTap` swallowing (`⌘⌃A` never triggers `Cmd+A`), added Chromium `>= 155` / Helium direct UTF-16 key typing bypassing clipboard races, added smart spacing/continuation (`AXSelectedTextRange`), optional on-device macOS 26 Apple Intelligence cleanup, and automatic vocabulary learning from manual user edits.

### Measured results right now

- `just eval`: English **1.30% WER** (`0.23% CER`), Hindi **0.00% WER**, Hinglish **0.00% WER**.

### How it behaved before (`v0.7.0`)

- `⌘⌃A` could leak `Cmd+A` Select All in browser search bars, `Cmd+V` could drop in Helium 159, Hindi/Hinglish defaulted to Whisper Turbo without Arabic/Urdu guards or Devanagari-to-Hinglish Romanization, and there was no ITN, spoken formatting, or correction learning.

---

## v0.7.0 (2026-12-14)

### What changed, upgraded, or was pulled

- **Added Whisper Large v3 Turbo and Parakeet TDT 0.6b v3 on 16 GB+ Macs (`hardware.go`, `transcriber.go`, `justfile`)**: Upgraded away from Whisper Small alone to hardware-scaled multi-threading plus Turbo and Parakeet v3, adding **Auto (Detect)** language mode and **My languages** (pick 2 to 3 languages) plus live background previews for non-English speech.

### How it behaved before (`v0.6.1`)

- Every Mac ran Whisper Small on 2 threads, Settings had no `Auto` or `My languages` constraints, and live partials ran only the English 20M streaming model on non-English speech.

---

## v0.6.1 (2026-12-14, commit `dab7160` and `4af7e9b`)

### What changed

- Added `PermissionsManager.swift` for Microphone and Accessibility tracking, Settings warning banner (`Permissions needed`), inline callouts, and frosted glass UI polish.

### How it behaved before (`v0.6.0`)

- Missing Accessibility permission silently disabled auto-paste and screen vocabulary with no in-app recovery card.

---

## v0.6.0 (2026-12-14, commits `6e4a18a`..`0821b8b`)

### What changed

- Added `silero_vad.onnx` voice activity detection, `DropSilencePhrase`, `StripSubtitleCredits`, background `PauseSegmenter` with `?`-seam repair, `ApplyTechWords`, and `Words on screen` contextual vocabulary (`<= 24` terms).

### How it behaved before (`v0.5.0`)

- Silent recordings could emit subtitle hallucinations like `"Thank you."`, long dictations decoded in one blocking pass at stop, and screen context was ignored.

---

## v0.5.0 (2026-12-14, commit `166b3a5`)

### What changed

- Built native SwiftUI Settings window (`General`, `Output`, `History`, `Language Packs`, `Labs`), persistent JSONL history, hold-to-talk shortcut mode, quiet mic boost (`vDSP`), and UI `Run Eval` runner.

### How it behaved before (`v0.4.0`)

- Controls existed only in a basic menu bar dropdown with no history or Settings window.

---

## v0.4.0 (2026-12-14, commits `162d528`..`0cb0899`)

### What changed

- Added `Vocabulary` fuzzy/CTC boosting, declarative YAML language packs (`en`, `es`, `pt`, `hi`, `hinglish`), `just eval` (`dedub-eval` scoring **3.90% WER** on English), and `VERSION` + `CHANGELOG.md`.

### How it behaved before (`v0.3.0`)

- Only hardcoded English existed with no custom vocabulary or automated WER tests.

---

## v0.3.0 (2026-12-14, commit `a3cd860`)

### What changed

- Added simulated `Cmd+V` auto-paste with clipboard restore, warm 16 kHz `AVCaptureSession` mic capture, device picker, 120 fps Metal cursor halo overlay, trailing-silence padding, and filler removal.

### How it behaved before (`v0.2.0`)

- Transcripts stayed inside the floating pill with no auto-paste, holding the shortcut triggered key-repeat loops, and muted virtual audio devices showed confusing empty messages.

---

## v0.2.0 (2026-12-13, commit `b799537`)

### What changed

- Replaced stub echo engine with offline `sherpa-onnx` two-pass transcription (`Zipformer EN 20M` live + `Whisper Small` commit), `minCommitSamples = 128` crash guard, and `just smoke`.

### How it behaved before (`v0.1.0`)

- The Go core was a stub returning canned sample text.

---

## v0.1.0 (2026-12-13, commit `711b866`)

### What changed

- Initial scaffold: `ARCHITECTURE.md`, `AGENTS.md`/`QWEN.md`/`GEMINI.md`, `justfile`, Go stdio server stub (`core/`), and initial SwiftUI Mac app (`mac/`).
