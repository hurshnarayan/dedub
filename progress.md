# dedub — progress

> Read this first when resuming work (along with `Agents.md`, `Qwen.md`, `Gemini.md`).
> Last updated: 2026-12-14.

## Completed steps

- [x] Market research & positioning — dedub as a reverse-engineered Wispr Flow clone; direct competitors: superwhisper, Freeflow, Blip; UI references: Hex (TS/Rust webview), raymarch-transcribe (Swift). Deliverables: `competitors.csv`, `PITCH.md`.
- [x] `ARCHITECTURE.md` — 12-section technical blueprint: Go core (Engine / StreamingRouter / LanguagePack / HardClipDetector), two-pass streaming (Zipformer partials <500ms + best-model commit), runtime table, RAM budget, language packs as test-first data, eval harness, open decisions, and §12 Mac shell + stdio JSON-lines protocol.
- [x] Scaffold `core/` — Go module `dedub/core`; `dedub-core` stdio JSON-lines server (hello/start/audio/stop/ping) with a stub transcriber. Builds clean; `just smoke` passes.
- [x] Scaffold `mac/` — SwiftUI menu-bar app (`DedubApp`) + floating overlay (`OverlayView`) + `CoreBridge` (@MainActor) that spawns the Go core, taps the mic via AVAudioEngine (1024-frame chunks), and speaks JSON-lines over stdio. Builds; app launches and stays alive.
- [x] Build tooling — `justfile` (core/app/run/smoke/clean) per project rules; `mise.toml` pins Go; `.gitignore` for build outputs.
- [x] Git — repo initialized on `main`; origin set to https://github.com/hurshnarayan/dedub.git. Initial scaffold pushed as `711b866`; engine milestone pushed as `b799537`.
- [x] Real engine wiring — `core/internal/engine/transcriber.go` replaces the stub: loads both sherpa-onnx recognizers (streaming Zipformer EN for live partials, Whisper small for the commit pass), `Feed()` resamples to 16kHz, decodes streaming with endpoint rules (1.2s/2.4s trailing silence, 15s utterance cap), `Stop()` runs the Whisper commit pass guarded by `minCommitSamples = 128` (64 samples segfaulted the encoder). `just smoke` passes end-to-end: ready → live partials → final text → tiny-audio guard returns empty → pong. Swift app builds and launches with the real engine (`just app` ✓, `just run` ✓).
- [x] Engine wins from the study — trailing-silence padding (~400 ms of zeros appended before the commit pass, so the last word never clips), filler-word removal (`StripFillers()` at commit, Go port of Hex's `filler_words.rs`, all 6 filler test functions pass), and deduplicated `partial` emissions in `dedub-core`.
- [x] Mac desktop shell, Metal halo, and text insertion — fixed AppKit `NSStatusItem` menu, floating click-through `NSPanel`, `⌘⌃A` hotkey (`!event.isARepeat` + `.transcribing` lockout), `justfile` `DEDUB_CORE` path (`justfile_directory()`), warm 16 kHz mono `AVCaptureSession` with 300ms preroll and `Input Device` selector (`AudioCapture.swift`), 120fps Metal counter-rotating hexagon cursor halo and pill jewel (`CursorHalo.swift`, `OverlayView.swift`), and clipboard-restoring simulated `Cmd+V` insertion (`TextInserter.swift`).
- [x] Vocabulary boosting, language packs, and eval harness — `core/internal/engine/vocab.go` (spelling/spacing/hyphen normalization + phonetic/fuzzy recovery + optional `models/ctc/` acoustic pass), `core/internal/packs/` + `packs/{en,es,pt,hi,hinglish}.yaml` + `dicts/*.txt`, `core/internal/eval/` + `core/cmd/dedub-eval` (`just eval` runs `tests/en/` at 3.90% WER vs 8.00% threshold), and `Language Pack` + `Custom Vocabulary…` menus in `CoreBridge.swift` wired to `dedub-core` `pack` / `vocab` protocol commands.
- [x] Versioning and changelog — `VERSION` (`v0.4.0` -> `v0.5.0`), `core/internal/version/version.go` injected via `-ldflags` in `justfile`, `-version` flags + `"version"` field in `ready` handshake (shown as `Dedub v0.5.0` header and status line in the menu bar context menu), plain-English `CHANGELOG.md` covering `v0.1.0` (`711b866`) through `v0.5.0`, and SemVer + `core/go.mod` `/vN` rules added identically to `Agents.md`, `Qwen.md`, and `Gemini.md`.
- [x] SwiftUI Configuration Window (`v0.5.0`) — built `mac/Sources/Dedub/SettingsView.swift` and `HistoryStore.swift` matching the dark split-sidebar layout (`General`, `Output`, `History`, `Language Packs`, `Labs`): `⌘ ⌃ A` Toggle / Hold-to-talk shortcut mode, Language & Speech model switcher, inline Vocabulary sheet, CoreAudio Microphone picker, warm/idle mic toggle (`AudioCapture.setWarm`), Launch at login (`SMAppService`), Auto-paste & clipboard restore toggles, `Remove filler words` wired to `dedub-core` `fillers` command, persisted JSONL dictation history with search & two-step Clear, `Run Eval` UI runner, and Labs quiet-mic boost (`vDSP` up to 8x).
- [x] Engine & Screen-Context upgrades (`v0.6.0`, `core/internal/engine/` + `mac/`):
  - `hallucinations.go`: suffix-only `StripSubtitleCredits()` and VAD-gated `DropSilencePhrase()` (`"Thank you."`, `"Okay."`, `"You"`, etc.).
  - `techwords.go`: `ApplyTechWords()` joining spelled-out acronyms (`"a p i"` -> `"API"`), spoken pairs (`"mac os"` -> `"macOS"`), and dev brand casing cleanly.
  - `vad.go` + `silero_vad.onnx` in `justfile`: Silero VAD (`0.4` threshold, `160ms` min speech) with adaptive 20 ms DC-removed noise-floor fallback (`SpeechFrames`), `DigitalSilence()` short-circuit, and `TrimWhisperEdges()` (`350ms` margins).
  - `chunks.go` + `transcriber.go`: background `PauseSegmenter` (`>=5s` min piece, `650ms`/`480ms` pauses, up to 2 in-flight chunks) plus `SeamWindows()` `?`-seam re-decoding across boundaries and temporary `session_vocab` merging.
  - `ScreenVocabulary.swift` + `CoreBridge.swift` + `SettingsView.swift`: `Labs > Words on screen` AX reader (`25ms` budget, top 24 document/identifier terms) wired into `session_vocab` at dictation start. Bumped `VERSION` and `CHANGELOG.md` to `v0.6.0`.
- [x] Accessibility & Microphone Permissions UX (`v0.6.1`, `PermissionsManager.swift` + `SettingsView.swift` + `CoreBridge.swift` + `DedubApp.swift`):
  - Full permission state machine tracking `Microphone` (`AVCaptureDevice`) and `Accessibility` (`AXIsProcessTrusted()` + launch-cached `CGPreflightPostEventAccess()`).
  - Handles `.needsRequest`, `.needsSettings` (opens `Privacy_Microphone` / `Privacy_Accessibility`), `.waiting` (pulsing dot + auto-bring-window-forward on grant), `.stale` (after 8s still untrusted -> safe bundled `tccutil` reset + re-prompt), and `.needsRestart` (`Restart Dedub` relauncher cleaning up child `dedub-core`).
  - Top-of-General `Permissions needed` section, inline `Allow` / `Restart Dedub` notices on `Words on screen` (`Labs`) and `Paste into the active app` (`Output`), plus clickable menu bar `Permissions needed…` indicator. Bumped `VERSION` and `CHANGELOG.md` to `v0.6.1`.

## Reference research notes (.refs, one file at a time, 6 files read)

- `.refs/hex/src/rune_hud/classic.rs`: capsule lifecycle driven by spring fields
  (opacity/scale) initialized via `Spring::at()`, never plain animation.
  Constants: `HIDDEN_SCALE=0.82`, `PROCESSING_MORPH_DURATION=250ms`,
  `COMPLETED_VISIBLE_DURATION=240ms`, `RECORDING_FLASH_HALF_LIFE=280ms`,
  `CAPSULE_WIDTH=56`. Events jump fields (`opacity.jump(0)`, `scale.jump(HIDDEN_SCALE)`)
  then springs carry them to target. Maps to: entrance spring from 0.82 scale,
  completion flash half-life ~280ms.
- `.refs/hex/src/rune_hud/spring.rs`: frame-rate independent spring physics
  (`Spec(duration, bounce)`); SwiftUI mapping is `spring(duration:bounce:)`.
  Confirms overlay entrance/flash should use `.spring(duration:bounce:)`, not
  `.easeInOut`.
- `.refs/hex/src/rune_hud/dot_scope.rs`: the indicator is a braided oscilloscope
  dot field whose width/opacity/scale/softness/cool/fail are all Spring fields
  with a `Processing` mode enum (Sweep/Flow/Pulse). Takeaway: the dot is
  state-driven (recording vs processing vs done), not a static pulsing circle.
- `.refs/hex/src/rune_ui/live_text.rs`: overlay plate pre-warmed at
  `SIZE=(560, 44)` so first show is instant. Takeaway: create the NSPanel once
  at launch (already done) and size content to fit a 560x44 plate.
- `.refs/raymarch-transcribe-master/.../Capture.swift`: warm audio capture with
  a preroll buffer, vDSP normalization, and silence detection before start.
  Takeaway: our AVAudioEngine tap is already warm; preroll is optional polish.
- `.refs/raymarch/Sources/Raymarch/CursorHalo.swift`: Metal-shader glowing
  hexagon at the cursor, `show(busy:)`/`hide()` API, fade-in 0.08s scaling from
  1.4x, fade-out 0.25s, two counter-rotating hexagons, blue->red on busy,
  120fps. Takeaway: the jewel must animate scale+color on state change with a
  short fade-in, not sit static behind a Capsule.

- [x] Verified `sherpa-onnx` capabilities on Apple M4 Max (36 GB RAM, 14 cores): `SpokenLanguageIdentification` loads in 944ms and detects language on a 2s clip in 177ms; `cpu` with 6 threads decodes `whisper-small` in 591ms (int8) / 642ms (fp32) vs 779ms on 2 threads, while `coreml` EP is ~4x slower (2.4s-2.6s) due to dynamic decoder fallback.
- [x] Hardware tiering, `Auto` + `My languages` inference, Hindi/Hinglish Whisper Turbo routing, and live partial upgrades (`v0.7.0`):
  - `core/internal/engine/hardware.go` + `justfile`: detects RAM & perf cores (`Apple M4 Max`: 36 GB RAM, 14 cores -> `high` tier, 5 threads), downloads `models/whisper-turbo` + `models/parakeet` automatically on 16GB+ Macs, and adds `model_quality` (`auto`, `quality`, `compact`).
  - `core/internal/engine/autolang.go`: ported Hex's `auto_languages.rs` into `AutoLanguageTracker` with `allowed_languages` (`My languages` 2-3 spoken languages), Indic neighbor mapping (`ur`/`pa`/`ne`/`mr`/`bn`/`gu`/etc. -> `hi`), `AllParakeetEuropean`, and `lastPicked` short-clip fallback.
  - `core/internal/engine/vad.go` + `transcriber.go` + `hallucinations.go`: added `NormalizeSpeech` (scales quiet studio-mic audio up to 12x toward -6 dBFS without boosting room silence) and gentler Silero VAD (`0.30` threshold / `0.10s` min speech), `StripStageTags()` (`(singing in foreign language)`, `[BLANK_AUDIO]`), `max_tokens_per_second=40` on Whisper streams, `decodeAutoConstrained` (routes mixed non-European sets like `["en", "hi"]` through `Whisper Large v3 Turbo` auto-detect with `SLID` cross-check, then promotes detected European languages like `"en"` through `Parakeet TDT 0.6b v3` for 1.30% WER English accuracy), `hasUnexpectedCyrillic` guard, and `liveSession` strong-model live tail decoding.
  - `mac/Sources/Dedub/` (`HistoryStore.swift`, `CoreBridge.swift`, `SettingsView.swift`): added 80ms post-release audio tail drain in `stop()`, `Auto (Detect)`, one-time `v0.7.0` `en`->`auto` migration when 2+ languages are configured, auto-switch to `Auto` when editing `My languages`, inline `Use Auto` warning when `Language != Auto`, `My languages` multi-select popover + `Languages` grid, `Speech model` selector, and `Labs > Status` model/hardware readout.
  - Bumped `VERSION`, `core/internal/version/version.go`, `CoreBridge.swift` fallback, and `CHANGELOG.md` to `v0.7.0`. Verified `just test`, `just smoke`, `just eval` (WER **1.30%**, CER **0.23%**), real Hindi/Hinglish/Indian-English tests, `just install` (`/Applications/Dedub.app`), `codesign --verify --deep --strict`, and live launch.

- [x] `v0.8.0` Input reliability, Auto EN/HI fix, spoken formatting/symbols, casing polish, safety guards, Apple Intelligence cleanup, and auto-learning corrections:
  - `mac/Package.swift` + `mac/Sources/DedubKit/` + `mac/Tests/DedubTests/` + `justfile`: extracted `DedubKit` library target + `swift-testing` (`DedubTests`, 11 tests) run by `just test`; ported active `CGEventTapCreate` hotkey swallowing (`HotkeyTap.swift`), Chromium `>= 155` detection including `Helium 159.0.8154.58` (`ChromiumDetector.swift`), UTF-16 `CGEvent` burst typing + `Shift+Return` (`KeyboardBurst.swift`), modifier-release wait & `3ms`/`15ms` pacing (`ShortcutPacer.swift`), `100ms` `PasteSettleGate`, `AXSelectedTextRange` smart spacing (`AccessibilityCaret.swift`), uninterrupted dictation `TextContinuation`, optional macOS 26 `FoundationModels` cleanup (`AppleCleaner.swift`), and `AXFocusedUIElement` edit learning (`CorrectionLearner.swift`) wired into `CoreBridge.swift`, `TextInserter.swift`, and `SettingsView.swift`.
  - `core/internal/engine/`: wired **Qwen3-ASR 0.6B int8** (`justfile` `models-quality`, `hardware.go`, `transcriber.go`) alongside `Parakeet v3` and `Whisper Turbo` for multilingual `Auto` (`["en", "hi"]`), `hi`, and `hinglish`; fixed Urdu/Arabic script leak (`hasUnexpectedArabic` + forced target-language re-decode on remaps), rebuilt `Hinglish` (`hinglish.go` schwa-aware Devanagari-to-Hinglish Romanizer), added `itn.go` (cardinal numbers/units/currencies/times/dev ITN), `cleanup.go` (echo collapse, cross-language stutter removal, spoken self-correction resolution), `spoken_format.go`, English+Hinglish `filler.go`, `casing.go`, `vocab.go` folded proper-name keys + Unicode combining-mark `splitPunct` fix, and `safety.go` invariants. Added `tests/auto/` (9 EN+HI clips), `tests/hi/` (2 clips), `tests/hinglish/` (2 clips), and comprehensive unit suites.
  - Bumped `VERSION`, `core/internal/version/version.go`, `CoreBridge.swift`, `CHANGELOG.md`, and `todo.md` to `v0.8.0`. Verified `just test` (Go + 11 Swift tests), `just smoke`, `just eval` (`en` WER=1.30%, `hi` WER=0.00%, `hinglish` WER=0.00%), `just install` (`/Applications/Dedub.app`), `codesign --verify --deep --strict`, and live launch.

- [x] `v0.9.0` Dual-model Qwen3-ASR 0.6B/1.7B language routing, benchmarked accuracy tuning, ITN/cleanup/Hinglish fixes, and Apple Intelligence locale guard:
  - Benchmarked `Parakeet TDT 0.6b v3`, `Whisper Large v3 Turbo`, `Qwen3-ASR 0.6B int8`, and `Qwen3-ASR 1.7B int8` across 25 English, Indian English, Hindi, Hinglish, and hard conversational clips. Verified that `Qwen3-ASR 0.6B` beats `Parakeet v3` (`Postgres` vs `PostGuz`, `@hotmail.com`) and avoids `1.7B` INT8 empty English drops (`h3_en_email`), while `Qwen3-ASR 1.7B` leads on pure Hindi (`97.20%+` raw / `100.00%` pack eval, fixing `पार्क`, `लेखा`, `हूँ`, `डिनर`).
  - `core/internal/engine/hardware.go` + `transcriber.go` + `justfile`: added `ResolveQwen3HiDir` (`models/qwen3-asr-1.7b` for 24 GB+ Macs in auto mode or explicit quality mode, downloaded in `just models-quality` with external `.data` verification), routed `en` to `Qwen3-0.6B` (with `Parakeet` fallback) and `hi`/`hinglish` (plus `Auto` Devanagari upgrades) to `Qwen3-1.7B`, stripped leaked `language ...<asr_text>` prefixes, removed global `hotwords` prompt biasing (verified detrimental to unrelated words), and added 10 ms (`160`-sample) leading silence padding to eliminate abrupt-onset boundary artifacts (`instruments,`).
  - `core/internal/engine/itn.go`, `cleanup.go`, `hinglish.go`: added hyphenated compound number support (`twenty-five dollars` to `$25`, `three hundred forty-two` to `342`), cross-pause and `I mean` chained self-correction cleanup, and `'ऑ'`/`'ऍ'`/`'ऎ'` Devanagari independent vowels in `hinglish.go`.
  - `mac/Sources/DedubKit/AppleCleaner.swift` + `CoreBridge.swift`: added `supportsLanguage(_:)` using `SystemLanguageModel.default.supportsLocale` (verified Hindi `hi-IN` returns `false`), keeping `AppleCleaner` strictly on supported languages while leaving `hi` and `hinglish` untouched.
  - Bumped `VERSION`, `core/internal/version/version.go`, `CoreBridge.swift`, `CHANGELOG.md`, `todo.md`, and `progress.md` to `v0.9.0`. Verified `just test` (Go + 12 Swift tests), `just smoke`, `just eval` (`en` WER=1.30%, `hi` WER=0.00%, `hinglish` WER=0.00%), `AUTO` (`100.00%` on `tests/auto/`), `just install` (`/Applications/Dedub.app`), `codesign --verify --deep --strict`, and live launch.

- [x] `v0.9.1` Permissions UX fix, Parakeet EN non-hallucinating routing, universal script gate (Thai/Hangul/CJK), SoundKey proper-noun recovery, and Helium `AXManualAccessibility`:
  - `mac/Sources/Dedub/PermissionsManager.swift`: matched macOS < 27.3 split-accessibility guard so live `AXIsProcessTrusted() == true` clears warnings to `.ready` without getting stuck on `.needsRestart` (`CGPreflightPostEventAccess()` caches at launch on macOS 26.5.1); stopped stacking Apple's modal prompt behind System Settings and restricted `tccutil reset` strictly to `.stale` recovery.
  - `mac/Sources/Dedub/ScreenVocabulary.swift` + `AppleCleaner.swift` + `CoreBridge.swift`: enabled `AXManualAccessibility` once per external PID to unlock Helium/Chromium `AXWebArea` DOM text (`maxNodes=600`, `45ms` budget, `AXVisibleCharacterRange` slicing), and forwarded active custom/screen vocabulary terms into `AppleCleaner`.
  - `core/internal/engine/vocab.go`: added Metaphone `SoundKey` consonant matching (`metaphoneConsonants`, `voicedFold`, digit-to-word phonetic expansion) recovering alphanumeric names (`"Gwynfor"` to `"Qwen4"`), CamelCase compounds (`"Eleven Laps"` to `"ElevenLabs"`, `"cube cuttle"` to `"kubectl"`), and English proper names (`"Jeff"` to `"Geoff"`).
  - `core/internal/engine/transcriber.go`, `cleanup.go`, `vad.go`, `itn.go`: routed English (both explicit `en` and `Auto` Latin detours) through **Parakeet TDT v3** (preventing generative Qwen3 sentence completions like `"is 100%."`) while keeping Qwen3 script ID (`100%` EN vs HI separation) and **Qwen3-1.7B** for Hindi/Hinglish; added full Unicode script allowlist (`Thai`, `Hangul`, `Han`, `Kana`, `Arabic`, `Cyrillic`, Indic) + `stripDisallowedScriptTokens`, consecutive sentence echo collapse (`collapseRepeatedClauses` preserving `"A.M."`/`"p.m."`), 150 ms VAD trailing edge margin, and 3-token spoken email joining (`"harsh.narayan at hotmail.com"`).
  - Bumped `VERSION`, `core/internal/version/version.go`, `CoreBridge.swift`, `CHANGELOG.md`, `todo.md`, and `progress.md` to `v0.9.1`.

## Current step

- Verifying and installing `v0.9.1` (`just test`, `just smoke`, `just eval`, 25-clip e2e benchmark, `just install`, codesign verify, live launch).

## Next step

- Hard-clip detector + cloud turbo fallback (or local tiny-MLX LLM Pro cleanup pass for multilingual Hinglish semantic polish) per `ARCHITECTURE.md` sections 2 and 4.
- Phone shells (`gomobile` static-lib linking) after desktop core + packs stabilize.
- Reference names stay out of source code; they live only in rule/doc files (`Qwen.md`, `Gemini.md`, `Agents.md`, `progress.md`, `todo.md`, and positioning docs).

## Blockers / pending decisions

- Cloud turbo default provider (Groq-class?) and BYO-key UX — undecided (ARCHITECTURE.md §11).
- Phone shells (gomobile static-lib linking) come after the Mac app is polished.