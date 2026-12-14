# Changelog

This file records every change in Dedub in plain, direct English so anyone can see what changed, what was upgraded or pulled out, how it behaved before, and the measured accuracy and speed right now.

## How version numbers work

Dedub uses Semantic Versioning (`vMAJOR.MINOR.PATCH`) aligned with `core/go.mod`:

- **MAJOR (`vX.0.0`)**: Breaking changes to the Go core API, stdio protocol, or language pack schema.
- **MINOR (`v0.X.0`)**: New backwards-compatible features or engine milestones.
- **PATCH (`v0.x.Y`)**: Bug fixes, accuracy or latency tuning, and UI or doc polish.

The active version lives in [VERSION](VERSION) and is stamped into every build.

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
