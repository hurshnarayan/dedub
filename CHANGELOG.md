# Changelog

All notable builds and changes in dedub are recorded here in plain English so anyone can see what each update adds, what bugs were fixed, and how the app behaved before.

## How version numbers work

dedub uses Semantic Versioning (`vMAJOR.MINOR.PATCH`) aligned with Go module rules in `core/go.mod`:

- **MAJOR** (`vX.0.0`): breaking changes to the core API, protocol, or language pack format. Starting at `v2.0.0`, Go module paths also carry a `/vN` suffix.
- **MINOR** (`v0.X.0`): new features or milestones that do not break existing behavior (pre-1.0 feature builds live here).
- **PATCH** (`v0.x.Y`): bug fixes, visual polish, and test or documentation updates.

The active version number lives in [VERSION](VERSION) and is stamped into every build.

---

## v0.5.0 (2026-12-14)

### Added

- **Native Configuration Window (`Settings…`, `⌘,`)**: Built a dark split-sidebar configuration window in SwiftUI (`SettingsView.swift`) matching the five-pane layout:
  - **General**: Shows the `⌘ ⌃ A` shortcut badge, lets you switch **Shortcut mode** (`Toggle` or `Hold to talk`), switch **Speech model / Language pack**, edit **Vocabulary**, pick your **Microphone** with a live signal indicator, toggle **Turn off the mic when not dictating** (stops the warm capture session between dictations), toggle **Launch at login** (`SMAppService`), and expand **Advanced** controls.
  - **Output**: Toggle **Auto-paste into focused app**, **Restore previous clipboard**, and **Remove filler words** (`dedub-core` `fillers` command), edit custom vocabulary, and inspect the commit pipeline.
  - **History**: Persisted local dictation history (`history.jsonl`) with search, language badges, duration, one-click Copy, individual delete, and two-step guarded **Clear All**.
  - **Language Packs**: Lists every YAML language pack manifest, its models, WER threshold, and dictionary terms, with a **Run Eval** button that executes `dedub-eval` right inside the window.
  - **Labs**: Experimental toggles for **Quiet microphone gain boost** (`vDSP` up to 8x), **120fps Metal cursor halo**, and live runtime diagnostics.

### How it was before

- In `v0.4.0`, configuration lived only inside a flat menu bar dropdown with no dedicated window, no persistent dictation history, no hold-to-talk shortcut mode, and no toggle for microphone warm-idle mode or filler-word stripping.

---

## v0.4.0 (2026-12-14, commits `162d528`, `bea3ffe`, `0cb0899`)

### Added

- **Custom Vocabulary Boosting**: dedub now bends transcripts toward your own names, brand spellings, and technical jargon (for example, turning `"stormy seas"` into `"StormySeas"`, `"sherpa onnx"` into `"sherpa-onnx"`, or `"Telphibious"` into `"Talthybius"`). You can add or edit your word list anytime by clicking `Custom Vocabulary…` in the menu bar. It also supports an optional second CTC acoustic pass when a CTC model is placed in `models/ctc/`.
- **Language Packs (`en`, `es`, `pt`, `hi`, `hinglish`)**: Added declarative language pack files (`packs/*.yaml`) with per-language dictionaries (`dicts/*.txt`) and Word Error Rate gates. You can switch your active language pack from `Language Pack` in the menu bar without restarting the app.
- **Automated Quality Gate (`just eval`)**: Added a built-in evaluation tool (`dedub-eval`) and real English audio test fixtures (`tests/en/`). Running `just eval` transcribes real recordings and checks accuracy against each language pack's limit (English currently scores 3.90% Word Error Rate against an 8.00% limit).
- **Version Tracking and Changelog**: Added [VERSION](VERSION), Go build version stamping (`dedub-core -version` and menu bar display), Semantic Versioning rules in the project docs, and this [CHANGELOG.md](CHANGELOG.md).

### How it was before

- In `v0.3.0`, dedub only supported English with no custom dictionary, no language pack switcher, and no automated accuracy test suite (`just eval`).

---

## v0.3.0 (2026-12-14, commit `a3cd860`)

### Added

- **Auto-Paste into Any App**: Finished transcripts are now copied and automatically pasted (`Cmd+V`) directly into whichever app you are typing in, then your previous clipboard contents are restored half a second later. If Accessibility permission has not been granted yet, macOS prompts once and keeps the text on your clipboard so nothing is lost.
- **120fps Metal Cursor Halo and Pill Jewel**: Replaced the plain dot inside the bottom pill with a live 120fps Metal shader animation showing glowing counter-rotating hexagons both around your mouse cursor and inside the pill. It pulses cool blue with your voice volume while listening, and spins faster in warm orange-red with shock rings while transcribing.
- **Warm Audio Capture and Input Device Picker**: Replaced the basic `AVAudioEngine` listener with a warm 16 kHz mono `AVCaptureSession` that keeps a 300ms preroll buffer so your very first word is never cut off. Added an `Input Device` submenu in the menu bar so you can choose a physical microphone (such as `RØDE NT1 5th Gen`) directly.
- **Cleaner Transcripts**: Added 400ms of silent padding at the end of recordings so final words are not cut short, and automatic filler-word removal (stripping `"um"`, `"uh"`, `"er"`, `"hmm"`, and similar pauses cleanly).

### Fixed

- **Listening / Transcribing Loop**: Holding down `⌘⌃A` previously fired macOS key-repeat events that toggled recording on and off dozens of times per second, trapping the pill in a loop and wiping out audio. Key repeats are now ignored, and pressing the hotkey while transcribing no longer starts an overlapping session.
- **Silent Microphone Confusion**: When macOS defaulted to a silent virtual audio device (like `RØDE Connect System` loopback), the app captured all zeros and simply said `"Nothing heard"`. It now warns `"No audio from <device name>"` so you know immediately to switch devices.
- **Menu Bar and Floating Overlay**: Replaced non-working SwiftUI menu buttons and a hidden layer-0 window with a reliable AppKit menu bar icon and a floating click-through `NSPanel` at the bottom of the screen.
- **Core Binary Launch Path**: Fixed `justfile` (`justfile_directory()` instead of `justfile()`) and pre-warmed the speech engine at launch instead of waiting for your first keypress.

### How it was before

- In `v0.2.0`, the Mac app only showed transcribed text inside a small pill, did not paste text into other apps, could lose audio on multi-channel or virtual default devices, looped when holding `⌘⌃A`, and had no Metal hexagon animation.

---

## v0.2.0 (2026-12-13, commit `b799537`)

### Added

- **Real Local Two-Pass Speech Engine**: Replaced the placeholder echo engine with real offline speech recognition powered by `sherpa-onnx`. A lightweight streaming model (Zipformer EN 20M) shows live words as you speak, and a high-accuracy model (Whisper small) refines the final transcript when you stop.
- **Automatic Resampling and Endpointing**: Audio from any sample rate is resampled to 16 kHz mono, with automatic pause detection at 1.2s and 2.4s of silence and a 15-second utterance cap.
- **End-to-End Smoke Test (`just smoke`)**: Added `scripts/smoke.py` to test startup, live streaming, final transcription, tiny-audio safety, and health ping from the terminal.

### Fixed

- **Tiny-Audio Crash**: Very short recordings (under 128 samples, observed crashing at 64 samples) previously caused a segmentation fault in Whisper's encoder. Added a `minCommitSamples = 128` guard that cleanly returns empty text for accidental micro-taps.

### How it was before

- In `v0.1.0`, the Go core was a stub that returned fake canned text instead of real speech recognition.

---

## v0.1.0 (2026-12-13, commit `711b866`)

### Added

- **Initial Project Scaffold**: Created the project layout, architecture blueprint (`ARCHITECTURE.md`), product pitch (`PITCH.md`), competitor research (`competitors.csv`), build tooling (`justfile`, `mise.toml`), Go stdio server stub (`core/`), and initial SwiftUI Mac app shell (`mac/`).
