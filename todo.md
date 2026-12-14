# dedub: Implementation Plan (v0.10.0)

Status legend: `[ ]` pending, `[~]` in progress, `[x]` completed

## 0. Setup & Test Harness
- [x] Extract reusable Swift core library (`DedubKit`) and add `DedubTests` (`swift-testing`) target in `mac/Package.swift` + wire into `just test`.

## 1. Input, Hotkey Swallowing & Bulletproof Pasting (`mac/Sources/Dedub/`)
- [x] **A1. Swallowing hotkey tap (`HotkeyTap.swift` + `CoreBridge.swift`)**: `CGEvent.tapCreate` active tap swallows `⌘⌃A` (stops `Cmd+A` Select All leaks), auto-reenables on timeout, falls back cleanly when AX untrusted, updates `InputActivity`.
- [x] **A2. Chromium 155+ / Helium Direct Burst Typing (`ChromiumDetector.swift` + `TextInserter.swift`)**: Detects Chromium `>= 155` (covers `Helium 159.0.8154.58`), types direct UTF-16 `CGEvent` bursts + `Shift+Return` newlines.
- [x] **A3. App-Aware Shortcut Pacing, Modifier Gate & Settle (`ShortcutPacer.swift` + `PasteSettleGate.swift` + `TextInserter.swift`)**: Clean modifier wait (no `Cmd+Ctrl+V` bleed), `3ms`/`15ms` pacing, `100ms` settle gate.
- [x] **A4. Accessibility Caret Context, Smart Spacing & Continuation (`AccessibilityCaret.swift` + `TextContinuation.swift`)**: `AXSelectedTextRange` smart spacing (`length == 0`), secure field guard, `Continuation` across uninterrupted dictations.
- [x] **Swift tests (`InsertionAndHotkeyTests.swift`)**: 7/7 tests passing via `just test`.

## 2. Engine Auto-Language Reliability & Real Audio Tests (`core/internal/engine/`, `tests/`)
- [x] Fix `transcriber.go` `Auto` (`["en", "hi"]`) English-to-Hindi misinference + adversarial real-audio test suite (`tests/auto/`, `tests/hi/`, `autolang_audio_test.go`, `just eval`).

## 3. Text Filtration, Spoken Formatting, Casing, Phonetic Match & Safety (`core/internal/engine/`)
- [x] **B1. Spoken formatting & symbols (`spoken_format.go`)**: `"new line"`, `"new paragraph"`, `"line break"`, `"open quote"`/`"close quote"`/`"quote...unquote"`, `"hashtag"`, `"hash sign"`, `"at sign"`, `"underscore"`, `"hyphen"`, `"slash"`, `"comma"`, `"semicolon"`, `"colon"`.
- [x] **B2. English-only filler gate & deterministic casing repair (`filler.go`, `casing.go`)**.
- [x] **B3. Phonetic matcher upgrade (`vocab.go`)**: folded proper-name skeleton matching (`foldedNameKey`).
- [x] **B4-Go. Post-cleanup Safety Kernel (`safety.go`)**: `IsSurfaceLocked`, `IsProtectedNegation`, `ValidateCleanupEdit`.
- [x] **Go unit tests**: `spoken_format_test.go`, `casing_test.go`, `filler_test.go`, `vocab_test.go`, `safety_test.go`.

## 4. On-Device Apple Intelligence Cleanup & Self-Learning Watch (`mac/Sources/Dedub/`)
- [x] **B4-Swift. Apple Intelligence Cleanup (`AppleCleaner.swift`)** + `Labs` toggle (`SettingsView.swift`).
- [x] **A5. Auto Correction Watcher (`CorrectionLearner.swift`)** + `Labs` toggle (`SettingsView.swift`) + `CleanupAndLearnerTests.swift`.

## 5. Final Verification & Release Prep (`v0.8.0`)
- [x] Full verification passed: `just test` (Go 8.477s + 11 Swift tests), `just smoke`, `just eval` (`en` WER=1.30%, `hi` WER=0.00%, `hinglish` WER=0.00%), `just bundle`, `just install`, `codesign --verify --deep --strict /Applications/Dedub.app`, live launch running (`Dedub`).
- [x] Updated `VERSION` (`v0.8.0`), `core/internal/version/version.go`, `CoreBridge.swift`, `CHANGELOG.md`, `todo.md`, and `progress.md`.
- [x] Added `Qwen3-ASR 0.6B` ONNX (`justfile` `models-quality`, `hardware.go`, `transcriber.go`), Arabic/Urdu script guard (`hasUnexpectedArabic`), `Hinglish` Devanagari-to-Roman transliterator (`hinglish.go`), `ITN` (`itn.go`), and cross-language `CleanDisfluencies` (`cleanup.go`).

## 6. Accuracy Benchmarking, Dual Qwen3 Routing & Cleanup Polish (`v0.9.0`)
- [x] Benchmarked `Parakeet v3`, `Whisper Large v3 Turbo`, `Qwen3-ASR 0.6B int8`, and `Qwen3-ASR 1.7B int8` across 25 English, Hindi, Hinglish, and hard conversational clips.
- [x] Wired language-routed `Qwen3-ASR 0.6B` (English) + `Qwen3-ASR 1.7B` (Hindi/Hinglish/Auto-Hindi on 24 GB+ Macs) + `160`-sample mel frame alignment + `<asr_text>` strip + hyphenated ITN + cross-pause self-corrections + `'ऑ'` Hinglish vowel + `AppleCleaner.supportsLanguage` locale guard.
- [x] Verified `just test`, `just smoke`, `just eval` (`en` WER=1.30%, `hi` WER=0.00%, `hinglish` WER=0.00%), `AUTO` (`100.00%` on 9 `tests/auto/` clips), `just install`, and codesign verification.

## 7. Permission Popups, Non-Hallucinating EN Routing, Universal Script Gate & Proper Nouns (`v0.9.1`)
- [x] Fixed `PermissionsManager.swift` (`AXIsProcessTrusted()` ready on macOS < 27.3 without stuck `Restart Dedub`, no stacked system modal + System Settings, no blind `tccutil reset`).
- [x] Added Chromium/Helium `AXManualAccessibility` in `ScreenVocabulary.swift`, `SoundKey` Metaphone/digit/compound matching in `vocab.go`, and vocabulary forwarding to `AppleCleaner`.
- [x] Switched `en` and `Auto`-Latin decodes back to acoustic `Parakeet TDT v3` (fixing LLM `"is 100%."` completions), added full Unicode script gate (`Thai`/`Hangul`/`CJK`/`Arabic`/`Cyrillic`) + clause echo collapse + 3-token ITN email.
- [x] Run final `just test`, `just smoke`, `just eval`, 25-clip e2e benchmark, and `just install` for `v0.9.1`.

## 8. Hindi/Hinglish Split Routing, Stabilization & Verification (`v0.10.0`)
- [x] Split Hindi (`Qwen3-ASR 1.7B`) and Hinglish (`Whisper Large v3 Turbo` auto with `Qwen3-1.7B` fallback), added `hindi.go` Devanagari normalizer and phonological schwa syncope in `hinglish.go`.
- [x] Fixed native stream lifetime (`Begin`, `Stop`, `Cancel`, `Close`), worker settings snapshots, `offlineMu` serialization across selection and decode, and EOF stdin shutdown.
- [x] Bounded offline decoder inputs to `20s`, retained queued pause cuts on long Hindi tails (`queuedTailPieces`), rejected capped (`>= 512`-token) non-provisional Qwen outputs, and cancelled pending previews ahead of chunk drain.
- [x] Added Unicode-aware scoring (`Strict NFC`, `Normalized NFC`, `Legacy` in `eval/scoring.go`), `ModelPolicy` provisioning via `-model-policy` in `justfile`, and honest `InsertionDelivery` tracking with bounded AX range confirmation.
- [x] Verified long-Hindi latency fix (unpaced `private-hi` down from `27.84 s` to `14.03 s` traced / `16.48 s` production; paced `1.10 s` Stop-to-final; zero 512-token warnings), 1,200-session memory stability (`9,554.8 MiB` plateau, zero leak), and full `just test`, `just smoke`, `just eval`, and staged bundle checks.
