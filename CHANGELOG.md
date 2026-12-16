# Changelog

This file records technical changes in Dedub in plain, direct English: what changed, what was upgraded or removed, how it behaved before, and measured benchmark results with supporting run IDs. Customer-facing release notes live separately in [RELEASE_NOTES.md](RELEASE_NOTES.md), governed by [RELEASE_POLICY.md](RELEASE_POLICY.md).

## How version numbers work

Dedub uses Semantic Versioning (`vMAJOR.MINOR.PATCH`) aligned with `core/go.mod`:

- **MAJOR (`vX.0.0`)**: Breaking changes to the Go core API, stdio protocol, or language pack schema.
- **MINOR (`v0.X.0`)**: New backwards-compatible features or engine milestones.
- **PATCH (`v0.x.Y`)**: Bug fixes, accuracy or latency tuning, and UI or doc polish.

The active version lives in [VERSION](VERSION) and is stamped into every build.

---

## [Unreleased]

### Technical changes (`feature/intelligent-cleanup`, local feedback collection and experimental installation atop `a14d217`, `verified_dirty` pending review)

- **Automatic opt-in local diagnostic telemetry and non-blocking I/O (`smart_cleaner.go`, `observer.go`, `transcriber.go`, `cmd/dedub-core/main.go`, `CleanupDiagnosticLog.swift`, `CoreBridge.swift`, `EXP-044`):**
  - Extended `SmartCleanOutcome` and `SessionMetrics` with `ValidationMS` and conditional `DeterministicText` behind the live `diagnostics` flag (`SetDiagnosticsEnabled`), emitting `build` metadata on `ready` and populating session ID, timestamp, requested/detected languages, ASR model sequence, cleanup model/checkpoint/quantization, raw/deterministic/generated/delivered text, rejection reasons, fallback status, stage timings (`asrMS`, `cleanupMS`, `validationMS`, `totalProcessingMS`), word count, audio duration, version, and build ID.
  - Moved local JSONL persistence and optional WAV writes off `@MainActor` onto a dedicated background utility queue (`recordAsync`, `flush`), and verified live diagnostic toggle suppression (`generatedText`/`deterministicText` omitted when disabled) with `0.06 to 0.11 ms` validation timing on M4 Max.
- **History feedback UI, optional audio retention, and leakage-free export (`SettingsView.swift`, `HistoryStore.swift`, `TrainingFeedbackExport.swift`):**
  - Added optional non-blocking Good/Bad review pills, collapsible raw/deterministic/generated/validator/latency inspection, inline editable intended output, all 12 failure categories, persistence in `~/Library/Application Support/Dedub/diagnostics/cleanup-compare.jsonl` keyed by session ID across restarts, and individual or bulk deletion (`deleteEntry`, `clear`).
  - Added disabled-by-default `AudioRetentionPolicy` (`off`, `on_bad_feedback`, `all_opted_in`) storing local 16 kHz mono WAVs under `diagnostics/audio/<sessionId>.wav` with inline playback, per-clip export approval, individual audio delete, and Clear Audio controls.
  - Added `TrainingFeedbackExport` requiring explicit confirmation before saving local reviewed JSONL pairs, excluding unreviewed rows and uncorrected Bad rows while grouping exact and 3-gram Jaccard (`>= 0.75`) near-duplicates cleanly between train and eval splits. Added `.gitignore` coverage for `diagnostics/`, `exports/`, and local comparison logs.
- **Self-contained `/Applications/DedubExperimental.app` installation (`justfile`, `CoreBridge.swift`, `EXP-044`):**
  - Added `just install-experimental` and one-time read-only preference copy from `dev.dedub.mac` into `dev.dedub.mac.experimental` (preserving `/Applications/Dedub.app`, `history.jsonl`, shortcuts, custom vocabulary, language settings, and `VERSION=v0.10.0`).
  - Paced quick check on installed `/Applications/DedubExperimental.app/Contents/MacOS/dedub-core` (`20261216T110652Z-a14d217-quick-c3d9`) passed `21/21` OK (`0` restarts; `cfg-en` `89.4 ms` / `1.30%`, `cfg-hi` `1,076.9 ms` / `0.00%`, `cfg-hinglish` `408.9 ms` / `1.61%`, `cfg-auto` EN `253.7 ms` `6/6` LID / HI `1,109.2 ms` `3/3` LID); all `19/19` Swift tests, Go tests (`-race` included), `just smoke`, `just eval`, and dataset validations pass.

### Technical changes (`feature/intelligent-cleanup`, Phase 7 experimental integration, committed `a14d217`)

- **Hardened semantic output validator (`cleanup_validator.go`, `cleanup_validator_numbers.go`, `cleanup_validator_semantics.go`, `cleanup_validator_test.go`):**
  - Fixed a numerical-grounding bypass where `hasInventedDigits` skipped validation whenever any number word appeared anywhere in the input (previously allowing hallucinations such as `200 -> 20`, `300 -> 30`, `150 -> 50`, `12s -> 60s`, and `attempts 3 -> 100`), replacing it with multilingual English, Hindi, and Hinglish spoken-number span grounding, Devanagari numeral parsing, non-correction digit-drop checks, and numbered-list exemptions (`1., 2., ...`).
  - Fixed a negation bypass where bare `nahi` in `valCorrOrFSRe`, UTF-8 byte indexing in `containsWholeWord`, missing `नहीं` / `न` / `nahi` tokens in `valStrongNegWords`, and global `hasCorr` bypasses allowed dropped Hindi and Hinglish negations. Added rune-safe word boundaries and clause-local negation polarity matching (`matchingOutputClauseHasNegation`).
  - Added structural preservation checks for multi-question dictations (`hasCompressedQuestions`), conditions and exceptions (`hasDroppedConditionOrException`), dates and deadlines (`hasDroppedDateOrDeadline`), and technical identifiers (`hasCorruptedTechIdentifier`), achieving `0 / 1,306` false rejections across all ground-truth cleanup fixtures (`TestValidateCleanupOutputZeroFalseRejectionsOnGroundTruth`) alongside permanent regression unit tests across English, Hindi, and Hinglish.
- **Controlled ASR regression investigation and recovery (`EXP-043`, `benchmarks/policies/non_regression.json`):**
  - Reproduced historical model-efficiency commit `0f1ecda`, cleanup branch base `bab5d93`, and Phase 7 under identical `release` (`117` evals, `3` reps) and `quick --paced` (`21` evals) protocols.
  - Proved the apparent Hindi slowdown (`953.9 ms` at `0f1ecda` vs `2,287.4 ms` in `EXP-042`) was a cross-suite comparison artifact between the 117-eval `release` suite (`0f1ecda` `4f75`: `949.0 ms` HI / `72.8 ms` EN / `373.2 ms` Hinglish) and the 4-clip unpaced `bench-quick` subset (already `2,273.5 ms` HI at `0f1ecda` `48e1`). Under identical `release` runs, Phase 7 `deterministic` (`a9d6`) measured `74.5 ms` EN (`+1.7 ms`), `975.9 ms` HI (`+2.8%`), and `395.9 ms` Hinglish (`+22.7 ms`, `n=9`) with `0.00 pp` NormWER deltas across all languages (`EN 0.90%`, `HI 0.00%`, `Hinglish 1.61%`, `LID 48/48`); under identical `quick --paced`, `0f1ecda` (`29d8`) measured `1,040.0 ms` HI vs Phase 7 `999.9 ms` (`1c3e`).
  - Measured active concurrent `llama-server` GPU/CPU contention (`1c8d` vs idle resident `16f0` on `quick`): simultaneous cleanup inference slowed Hindi ASR `StopP50` by `+15.7%` (`2,231.0 -> 2,580.3 ms`) and Hinglish by `+18.0%` (`388.2 -> 458.2 ms`), validating our strictly sequential post-ASR execution and deferred prewarming design.
  - Added `benchmarks/policies/non_regression.json` and documented permanent non-regression gates in `AGENTS.md`, `QWEN.md`, `GEMINI.md`, and `RELEASE_POLICY.md`.
- **Evidence-based experimental checkpoint selection (`v4b-2b-r16-c900-Q5_K_M`, `EXP-043`):**
  - Evaluated `v4b-2b` (`Q4_K_M`, `Q5_K_M`), `v4c-2b` (`Q5_K_M`), and `v4d-2b` (`Q4_K_M`, `Q5_K_M`) natively through Go `SmartCleaner` and hardened `ValidateCleanupOutput` across `dev` (`157`), `final_eval_v4c` (`120`), `independent_eval` (`240`), and `final_eval_v4` (`300`).
  - Selected `v4b-2b-r16-c900-Q5_K_M.gguf` (`sha256:3924bf1cd04bba87d3c22ad7afb527b76afcf76ebb4fe55dd1e4d1bc84e3d319`) over newer `v4d-2b-r16-c900-Q5_K_M.gguf` (`e1ecc3f5...`): both tied at `81.2%` (`536/660`) delivered acceptance on `POOLED-660`, while `v4b-Q5_K_M` achieved `+3.0 pp` higher pooled self-correction accuracy (`73.0% [168/230]` vs `70.0% [161/230]`, `+10.1 pp` on `final_eval_v4`), `+1.8 pp` higher Hindi accuracy (`84.1%` vs `82.3%`), `25.6%` fewer validator-rejected hallucinations (`29` vs `39`, `invented_digits` `24` vs `33`), faster pooled p50 (`181.3 ms` vs `188.5 ms`), preserved "Monday" on the Wispr Flow launch-delay demo (`en-dev-001`) where `v4d-Q5_K_M` dropped it, and held `0.00%` `quick` (`54bd`) / `1.26%` `release` (`7a0b`) Hindi ASR NormWER (versus `2.90%` / `5.03%` under `v4d-Q5_K_M` in `e2af`/`1f12`). All existing checkpoints remain preserved; production promotion remains held below `>=95%` / `>=98%` gates.
- **Native Go/Swift Smart Cleanup integration, lifecycle fixes, and `DedubExperimental.app` (`smart_cleaner.go`, `transcriber.go`, `cmd/dedub-core/main.go`, `CoreBridge.swift`, `TextInserter.swift`, `SettingsView.swift`, `CleanupDiagnosticLog.swift`, `justfile`):**
  - Added offline `SmartCleaner` (`llama-b13345` `llama-server` with `-c 4096 -np 1 --cache-ram 32 --ctx-checkpoints 2 -ctk q8_0 -ctv q8_0 --spec-type ngram-simple --spec-ngram-simple-size-n 3 --spec-ngram-simple-size-m 16 --flash-attn auto --no-webui`), supporting `deterministic` (preserved default), `smart_local` (opt-in experimental), and `off` (raw ASR), with `CleanupEngine` mutual exclusivity against `AppleCleaner` in Swift.
  - Caught and fixed three integration bugs via end-to-end testing: (1) `cCancel()` called before `cCtx.Err()` check in `transcriber.go` (would zero output), (2) duplicate `cmd.Wait()` deadlock across `startServer` and `terminateLlamaServer` during `Unload`/`Close` (fixed with single `exitDone` watcher and `/dev/null` FDs + `TestSmartCleanerTerminateNoDeadlock`), and (3) cold server startup eating per-request completion timeout in `InferRaw` (fixed by separating a 10 s `readyCtx` from per-request `reqCtx`).
  - Added `TextInserter.captureTarget` snapshot at `stop()` time, opt-in local JSONL diagnostics (`~/Library/Application Support/Dedub/diagnostics/cleanup-compare.jsonl`), and `just bundle-experimental` producing `dist/DedubExperimental.app` (`dev.dedub.mac.experimental`) without touching `/Applications/Dedub.app` or `VERSION=v0.10.0`.
  - Bundled verification on M4 Max (`task-614`, `task-631`): `244.7 ms` warm EN IPC end-to-end (`249.7 ms` p50 / flat `379.3M` cleanup footprint across 20 sessions), `709.5 ms` HI, `515.2 ms` Hinglish, `1,998.1 MiB` unloaded EN idle tree RSS, `3,706.0 MiB` active EN tree RSS, `492.8 ms` cold EN wakeup. All Go (`-race` included) and `18` Swift unit tests, `just smoke`, `just eval`, `just bench-validate`, `just bench-cleanup validate`, and `cancel-probe` (`103.44 ms`, `0` leaked words) pass.

### Technical changes (`feature/model-efficiency`, final stabilization pass atop `473a50a`, `verified_dirty` pending commit)

- **Restored FP32 streaming Zipformer EN 20M (`transcriber.go`, `justfile`, `EXP-022`):**
  - Switched `newOnline` back from `pickFilePreferInt8` to `pickFile` (FP32 `encoder-epoch-99-avg-1.onnx`, `decoder`, `joiner`) after controlled comparisons (`e5d8`/`eec8` INT8 vs `f600`/`e98e` FP32) proved INT8 increased `cfg-en` streaming `Feed()` user CPU (`45.68 -> 56.47 s`, including `rob-silence-2s` `106.2 -> 174.2 ms`), degraded `en-8k` Stop (`105.6 -> 138.4 ms`) and paced `first_partial_ms` (`855.3 -> 901.3 ms`), and pushed pooled `en` `stop_median_rel_delta` to `+29.8%` (`release-gate-v1=FAIL`) and `cpu_util_delta_pct` to `+37.3` pp (`WARNING`) in `release-e72c`.
  - Updated `just bundle` to retain FP32 streaming ONNX weights and prune `models/streaming/*.int8.onnx` instead (`89,784 KiB` streaming folder, `5,437,344 KiB` / `5.19 GiB` / `5.57 GB` bundled models, `5,485,436 KiB` / `5.23 GiB` / `5.62 GB` total `dist/Dedub.app`, saving `1.01 GiB` vs raw `6.20 GiB` workspace `models/`).
- **Hinglish sole-1.7B residency, deferred Whisper Turbo, and non-blocking `Begin()` wakeup (`transcriber.go`, `native_lifecycle_test.go`, `EXP-023`):**
  - Updated `warmPackModelsWithOptions` (`stopPending` abort checks + per-model `offlineMu` yield), `qwenSaysPureEnglish`, `decodeHinglishClause`, `recoverWhisperDroppedSpeech`, and `decodeLivePreview` so fixed `hinglish` on `>= 24 GiB` hosts uses `Qwen3-1.7B` as the sole Qwen model (loaded before `Parakeet`, eliminating `4`-model residency and `~2.15 GiB` duplicate `0.6B` allocations), defers `Whisper Turbo` (`2.87 GiB`) until a mixed `> 2.2s` clause runs, and keeps an already-loaded `Whisper Turbo` resident until idle unload or pack switch (after catching a `Begin()` reload-thrashing regression in intermediate soak `5e6d`).
- **Final stabilization verification (`release-5f56` vs `3a42d84` `release-4c0d`, `qualify-81cc`, `quick-29dd`, paced `6d60`, `6b9f`, `73f7`, `d156`, `29dd`, `df90`, soak `ef06`, `probe_idle_residency.py`):**
  - **Release suite (`20261215T202352Z-473a50a-release-5f56`, `117/117` matched, `Default Gate: PASS` exit `0`, every latency/accuracy/RSS/CPU metric gate `PASS` under both `default-advisory-v1` and `release-gate-v1`; `release-gate-v1` remains `INCOMPARABLE`/`NOT_RUN` solely on uncommitted provenance and `es`/`pt` `FAIL-004`):** `0.00 pp` NormWER delta across EN (`0.90%`), HI (`0.00%`), and Hinglish (`1.61%`); pooled `en` Stop p50 **`113.4 ms`** (`+1.0%`, `cfg-en` `74.1 ms`, `qualify-81cc` `69.7 ms`); `hi` **`1,006.4 ms`** (`-15.4%`, `cfg-hi` `984.5 ms`); `hinglish` **`390.3 ms`** (**`-36.8%`**, paced `quick-6d60` `393.4 ms`); peak child RSS **`-1,269.6 MiB`**; `cpu_util_delta_pct` **`-4.2%`**; `cancel-probe` passed (`102.56 ms`, `leaked_words=0`); `hist-01` `40/40` and `hist-02` `59/59`.
  - **Resource, soak & wakeup footprints:** `en` (`6b9f`): `922.2 ms` cold (`882.3 ms` `qualify-81cc`), `1,945.6 -> 2,048.0 MiB` active core (`1.90 -> 2.00 GiB`), `493 / 735 MiB` light/deep idle (`67 / 69 ms` post-idle paced); `hi` (`73f7`): `1,677.3 ms` cold, `3,788.8 -> 4,198.4 MiB` active core, `333 / 545 MiB` idle (`1,025 / 1,078 ms` paced); `hinglish` (`d156`, soak `ef06`): `2,296.4 ms` cold, `5,427.2 -> 5,529.6 MiB` active core (**`-35.7%`** vs `473a50a`), 100-session soak **`8,294.4 MiB` flat** (`-1,228.8 MiB` vs `473a50a`, `+1.81 MiB` post-warmup, `userCPU -11.8%`, `leakSuspected=false`), `333 / 301 MiB` idle (**`400 to 990 ms`** post-idle paced Stop, down from `3,021 to 3,063 ms`); `auto [en,hi]` (`29dd`): `1,786.2 ms`, `2,969.6 -> 3,379.2 MiB` active EN, `553 / 557 MiB` idle (`222 / 219 ms` paced); `auto [en,es]` (`df90`, 24 sess): `1,520.5 ms`, `2,457.6 -> 2,867.2 MiB`, `951 / 909 MiB` idle (`237 / 240 ms` paced).

### Technical changes (`feature/model-efficiency`, committed `473a50a`, `verified_clean`)

- **Lazy model residency, INT8 streaming selection, and memory attribution (`transcriber.go`, `hardware.go`, `EXP-019`, `EXP-020`, `EXP-021`):**
  - Replaced eager unconditional loading of `t.offline` (`Whisper Large v3 Turbo`, `2.36 to 2.87 GiB`, `~773 ms` load) with path-validated `t.whisper` (`optionalOfflineModel`) deferred on fixed English, fixed Hindi, European Auto, and Indic Auto whenever primary recognizers are active, while keeping it immediately loadable for Hinglish or missing-primary fallback.
  - Switched `newOnline` to `pickFilePreferInt8`, selecting bundled INT8 `Zipformer EN 20M` over FP32 (`121.9 to 127.7 MiB` vs `212.9 to 217.7 MiB`, `-90 MiB`, `186.7 ms` vs `237.0 ms` load).
  - Updated `warmPackModels()` and `decodeLivePreview()` so fixed Hindi (`>= 24 GiB`) loads only `Qwen3-1.7B` and skips `Qwen3-0.6B` provisional previews when `1.7B` is active (saving `~2.15 GiB`), while Indic Auto loads `Qwen3-0.6B` and defers `Qwen3-1.7B` at startup until Hindi is heard (and retains warm `1.7B` across alternating bilingual turns until idle unload). Fixed a `Hinglish` translation-rescue precedence regression caught by `release-5d4d` (`rob-fail001` `1.82% -> 5.45%` when returning `0.6B`) by ensuring `decodeHinglishClause()` prefers `models.qwenHi` (`1.7B`) on `>= 24 GiB` hosts.
  - Audited Apple Silicon ONNX Runtime execution providers (`EXP-020`: `CoreMLExecutionProvider` was 3.1x to 6.8x slower and 1.8x to 4.3x larger than `CPUExecutionProvider` with `ArmKleidiAI`; `xnnpack` is not built into `libonnxruntime.dylib 1.28.2`) and `Qwen3-0.6B` replacement of `1.7B` on `>= 24 GiB` (`EXP-021`: rejected due to `rob-fail001` `1.82% -> 5.45%` and 81.56s studio Hindi `12.33% -> 13.70%` regressions). Retained `CPUExecutionProvider` (`7` threads) and high-tier `1.7B` accuracy.
- **Tiered idle unloading, macOS memory-pressure relief, `Begin()` background pre-warming, and race fix (`transcriber.go`, `memory_darwin.go`, `memory_other.go`, `native_thread.go`, `cmd/dedub-core/main.go`):**
  - Added hardware-tiered inactivity timers (`IdleUnloadDelays()`: `120s` light / `15m` deep for `>= 24 GiB`, `90s` / `10m` for `16 to 23 GiB`, `45s` / `5m` for `< 16 GiB`), macOS `kern.memorystatus_vm_pressure_level` check on `Stop()`, `idle_unload` stdio protocol command (`"light"` / `"deep"`), `UnloadIdle(deep)` (recycling `nativeThread` and invoking `debug.FreeOSMemory()` to release ONNX Runtime thread-local scratch), and asynchronous `Begin()` pre-warming (`startAsyncWarm()`). Fixed a channel capture race in `native_thread.go` found under `go test -race`.
- **Intentional spoken repetition preservation resolving `FAIL-008` (`cleanup.go`, `transcriber.go`, `cleanup_test.go`, `autolang_audio_test.go`):**
  - Removed unconditional clause/phrase collapsing (`collapseRepeatedClauses()` / `collapsePhraseEchoes()`) from `CleanDisfluencies()` so genuinely spoken multi-chunk repetitions are never collapsed across chunk boundaries.
  - Added `speechTimingEvidence()` and `SuppressAIEchoes(text, samples, tokens, tokenLimit)` per single Whisper/Qwen decode using audio duration, speech-burst count, and decoder token caps (`224` / `512`), plus `recoverWhisperDroppedSpeech()` in `decodeHinglishClause()` (`activeSec >= 2.2`, `bursts >= 2`, `< 1.55` words/sec) rescuing dropped Whisper Turbo repetitions via Qwen3 or 2-second pause re-decoding. Preserves `40/40` on `hist-01-40x` and `59/59` on `hist-02-59x` (up from `1/40` and `1/59` on `3a42d84`).
- **Bundle storage pruning (`justfile`):**
  - Configured `just bundle` to remove `models/*/test_wavs/`, unused FP32 `streaming/*.onnx`, and unused FP32 `whisper/small-{encoder,decoder}.onnx` when `whisper-turbo` is present without touching `models/` on disk, reducing `dist/Dedub.app/Contents/Resources/models` from `6,501,524 KiB` (`6.20 GiB` / `6.66 GB`) to `5,390,200 KiB` (`5.14 GiB` / `5.52 GB`, `-1.06 GiB`; `dist/Dedub.app` total `5,438,272 KiB` / `5.19 GiB` / `5.57 GB`). Verified `dist/Dedub.app/Contents/MacOS/dedub-core` smoke check directly against bundled models and zero remaining FP32/test WAV assets.
- **Authoritative `verified_clean` measurements on committed `473a50a` vs `3a42d84` (`release-4c0d`) on 36 GiB M4 Max (`macOS 26.5.1`):**
  - **Release suite (`20261215T192828Z-473a50a-release-e72c`, `117/117` matched, `Default Gate: WARNING` exit `0`, paired `resources-c883`, `qualify-bf3f`, `release-gate-v1=FAIL` on `es`/`pt` `NOT_RUN` and pooled `en` `stop_median_rel_delta +29.8%` vs `< +25%`):**
    - Accuracy: `0.00 pp` NormWER delta across all languages (`en` `0.90%`, `hi` `0.00%`, `hinglish` `1.61%`), `0` crashes/timeouts/script errors/meaning alterations/truncations/missing-speech/routing errors, `12/12` silence checks (`0` hallucinations), `cancel-probe` passed (`109.44 ms`, `leaked_words=0`), `fresh_resource_stability=PASS`, `clean_provenance=PASS`, quick `e5d8` (`21/21`), paced `eec8` (`14/14`, `0.00%` WER, `cfg-en 116.3 ms`, `cfg-hi 787.2 ms`, `cfg-hinglish 639.4 ms`).
    - Latency: fixed `en` Stop p50 held at `76.7 ms` (`70.9 ms` baseline) and Auto EN dropped `383.8 -> 246.5 ms`, while pooled `en` shifted `112.3 -> 145.7 ms` (`+29.8%`, `release-gate-v1=FAIL`) from `+26 to 33 ms` longer `en-0`/`en-8k` streaming finish; overall `hi` Stop p50 improved `-17.1%` (`1,189.9 -> 986.3 ms`; `cfg-hi` `980.8 ms`); `hinglish` improved `-1.2%` (`617.7 -> 610.0 ms`).
    - CPU & RSS telemetry: `cpu_util_delta_pct` moved from `+45.8` pp (`FAIL` in dirty `5d4d`) to `+37.3` pp (`WARNING` in clean `e72c`, `< +40%` fail). `regression.go` computes unweighted mean percentage points (`713.70% -> 750.97%`, `+5.22%` relative), whereas median `cpu_util_pct` fell (`690.53% -> 689.03%`, `-1.50` pp), wall-weighted CPU fell (`693.78% -> 687.40%`, `-6.38` pp), Hindi user CPU fell `-6.4%` (`291.00 -> 272.35 s`), and total CPU time across 117 runs changed `+0.25%` (`823.95 -> 826.05 s`), with `+10.79 s` user CPU concentrated in `cfg-en` streaming `Feed()` under INT8 Zipformer (including `rob-silence-2s` `105.8 -> 180.4 ms` prior to offline decode). Power/wattage (`powermetrics`) was unavailable without root. Peak child RSS delta was `+95.9 MiB` (`PASS`).
  - **Launch-pack & 100-session `verified_clean` footprints (`473a50a`):** `en` (`f257`): `843.0 ms` cold (`-52.9%` vs `e40c`), `1,843.2 -> 1,945.6 MiB` core active (`1.90 GiB` / `2.04 GB`, `-44.1%`); `hi` (`9aee`): `1,674.7 ms` (`-55.5%` vs `5dda`), `3,788.8 -> 4,198.4 MiB` (`4.10 GiB`, `-41.4%`); `hinglish` (`2f81`): `2,520.5 ms`, `4,300.8 -> 8,601.6 MiB` (`100-session` `07fa` flat `9,523.2 MiB`, `+1.41 MiB` post-warmup, `leakSuspected=false`); `auto [en,hi]` (`22d1`): `1,750.1 ms` (`-60.2%` vs `d5e2`), `2,969.6 -> 3,379.2 MiB` active EN (`-59.8%`); `auto [en,es]` 24-session (`1afe`): `1,435.3 ms` (`-39.1%` vs `f2e8`), `2,560.0 -> 2,867.2 MiB` (`-30.0%`). Physical qual `qualify-bf3f`: `848.0 ms`, `1,843.2 MiB`, `0.02%` idle CPU; simulated compact: `775.2 ms`, `1,331.2 MiB`.
  - **Idle/post-idle recovery & Hinglish 3s trace (`473a50a`):** Light/deep core footprints dropped to `448 / 40 MiB` (`en`, `66 / 68 ms` post-idle paced Stop), `332 / 542 MiB` (`hi`, `1,023 / 1,027 ms`), `334 / 357 MiB` (`hinglish`, `3,063 / 3,021 ms`), `552 / 452 MiB` (`auto [en,hi]`, `227 / 227 ms`), and `906 / 794 MiB` (`auto_euro`, `230 / 219 ms`) with `0.01% to 0.03%` idle CPU. `SessionMetrics` trace on `1.53s` `code-switch-01.wav` confirmed the `~3.04 to 3.08 s` Hinglish post-idle Stop combines `772 to 790 ms` remaining `Begin()` reload of `Parakeet + Whisper Turbo + 0.6B` (`~2.48 s` total > `1.53 s` clip) plus synchronous `~1.64 s` cold load of `Qwen3-1.7B` inside `Stop()` when all 4 models become resident (`8,396.8 to 8,806.4 MiB`). Physical 8/16 GiB Macs and interactive GUI timing remain unverified.

### Technical changes (`feature/transcription-optimization`, committed `3a42d84`, `verified_clean`)

- **Speech preservation and Auto mixed-language routing resolving `FAIL-001` and `FAIL-007` (`transcriber.go`, `chunks.go`, `EXP-015`):**
  - Removed session-level and chunk-level dominant-language locking in `Auto` (`Stop`, `assembleChunkedSegments`, `decodeChunkTailAuto`, `decodeWholeAutoSegmentsWithHint`) so English-to-Hindi and Hinglish-to-English transitions stay preserved in `[]langSegment`.
  - Replaced 3.0s prefix-only probing in `decodeQwenAutoSegments` with multi-window head/tail (and midpoint for `>=12s` European segments) language-switch detection, `FindBestPauseSplit` pause splitting (backed by a 3rd-percentile `computeQuietFrameThreshold` noise floor clamped to `[-52, -32] dB`), `decodeMixedMultilingual` fallback for continuous unpaused switches, `acceptQwenHiResult` Devanagari validation (stopping `hasScriptMismatch` from discarding valid `1.7B` code-switched output), Arabic-script `0.6B` recovery to `1.7B`, same-language guards on `SeamWindows` `?` retries, `verifyHindiOutlierChunk` Devanagari verification, and `tryParakeetChecked` (`bool ran`) so clean empty `<1s` fixed-English tails never spill into `Qwen3-0.6B` or `Whisper Turbo` (cutting `cfg-en` `en-1` Stop p50 from `819.6 ms` in `e9d1` to `311.8 ms` in `4c0d`).
  - Blocked `decodeQwenAutoSegments` from forcing `Whisper Turbo (language="hi")` onto sub-1s empty segments where `Qwen3-0.6B` and `1.7B` already heard zero speech, fixing the `en-1` Auto trailing-fade Devanagari hallucination (`झाल`).
- **Hinglish clause accuracy resolving `FAIL-003` (`transcriber.go`, `hinglish.go`, `cleanup.go`, `EXP-016`):**
  - Split `>5s` Hinglish chunks at `>=280ms` pauses (`SplitAtPauses`, capped at `8s`) via `decodeHinglish`, routing pure-English clauses to `Parakeet` (guarded on `<2s` segments by `hasLikelyEnglishWord` to avoid misrouting short non-English syllables), routing `<2.2s` Devanagari clauses directly to `Qwen3-1.7B` (eliminating Whisper Korean-drift loops), rescuing Whisper Hindi-to-English translations via `1.7B`, preserving pause cuts via `queuedTailPieces` on Hinglish tails, fixing labial `m` before `प/फ/ब/भ/म` plus heavy-nasal final-syllable schwa (`sambhav`, `parampara`), and bounding `collapsePhraseEchoes` to `n <= 16` words.
- **Hindi accuracy, inference latency, and post-processing safety (`hindi.go`, `cleanup.go`, `itn.go`, `techwords.go`, `chunks.go`, `transcriber.go`, `EXP-017`, `EXP-018`):**
  - Tuned `PauseSegmenter` (`dictationPauseSamples = 500ms`, retaining `dictationLongPieceSamples = 14s`), isolated `decodeLivePreview` strictly to fast preview models (`Zipformer`, `Parakeet`, `Qwen3-0.6B`), and added sustained Hindi continuity (`preferHiDirect`) so multi-chunk `Auto` Hindi skips redundant `0.6B` pre-probes after chunk 0.
  - Added lexical Hindi chandrabindu/anusvara restoration (`-ऊँ`/`-ूँ`, `-एँगे`, `ढूँढ*`, `नहीं`, oblique plural `-ओं`/`-ाओं` before postpositions, feminine plural `थीं`/`हुईं`/`रहीं`), protected valid phrases like `"What I mean is..."` and `"had had"`, expanded ITN (`3`-part versions, spoken decimals, `.tech`/`.dev`/`.me`/`.xyz`/`.info`/`.gg` TLDs, `7`-token dotted emails), and expanded ML/infra `builtinTechTerms`/`spokenTechPairs`.
  - Audited `threads=4,7,8,10` and `Qwen3-0.6B` vs `1.7B` vs compact `Whisper Small` (`EXP-018`): retained `threads=7` and `Qwen3-1.7B` to preserve acoustic fidelity (`11.64%` raw vs `13.70%` `0.6B` vs `51.28%` `compact`), stable RSS, and `b8744c2` comparability.
- **Verified `verified_clean` (`3a42d84`) results vs `b8744c2` (`20261215T150441Z-b8744c2-release-e9d1`) on 36 GiB M4 Max (`macOS 26.5.1`):**
  - Matched 3-rep release workflow (`20261215T171650Z-3a42d84-release-4c0d`, `117` evals, `COMPARABLE`, `default-advisory-v1=WARNING` exit `0`, `release-gate-v1=NOT_RUN` exit `5` solely on `es`/`pt` coverage; `clean_provenance=PASS`, `fresh_resource_stability=PASS`, `0` crashes, `0` script errors, `0` missing-speech errors, `0` language-routing errors, `0` meaning alterations):
    - **Hindi overall (`42` evals):** NormWER improved `3.77% -> 0.00%` (`-3.77 pp`, `3` fixed, `0` regressed). Overall HI Stop p50 shifted `958.8 -> 1,189.9 ms` (`+24.1%`) specifically because recovered `rob-en-hi-switch` now runs `Qwen3-1.7B` (`2,057.0 ms`, `0.00%` WER) instead of failing on `Parakeet` (`509.6 ms`, `40.00%` WER), while `rob-hi-long-40s` in `Auto` dropped `8,286.4 -> 7,869.4 ms` (`-417.0 ms`), `pack-core` `fb1c` reached `571.9 ms`, paced `robustness-core` (`7ac5`) finalized at `1,507.9 ms` (`0.00%` WER), and 81.56s studio Hindi achieved `11.64% raw -> 8.90% final NormWER` (`13/146` edits) at `930.6 ms` core stop when paced (`13,639.1 ms` unpaced).
    - **Hinglish (`9` evals):** Stop p50 improved `906.4 -> 617.7 ms` (`-31.9%`, `WallRTF 0.462 -> 0.311`); `1.61%` WER reflects solely `1/55` Parakeet US spelling `"dishonored"` vs LibriSpeech UK `"DISHONOURED"` on `rob-fail001-hinglish-en` (`0` acoustic errors; `code-switch-01` & `02` stayed `0.00%` and dropped `-288.6 ms` / `-347.6 ms`). On reconstructed `FAIL-003` varied controls, Hinglish/Hindi turns had `0` errors (`hist-03` 70.07s: `2.07%` Romanized NormWER = `4/193` `dishonored`/`forever` edits; `hist-04` 90.80s: `1.62%` = `4/247`; historical mixed Devanagari ref fell `28.91%/34.67%` to `21.76%/24.29%`); paced `rob-fail001` (`3db6`) finalized in `496.6 ms`.
    - **Auto `robustness-core` `[en,hi,hinglish]` (`20261215T171919Z-3a42d84-targeted-1cc6` vs `f32c`):** `rob-fail001-hinglish-en` `14.55% -> 1.82%` WER (`5,689.3 -> 3,552.2 ms`, LID `1/1`); `rob-en-hi-switch` `40.00% -> 0.00%` WER (`2,057.0 ms`, LID `1/1`); `rob-hi-long-40s` `0.00%` (`5,396.4 ms` HI p50, LID `2/2`).
    - **English (`66` evals):** NormWER held `0.90% -> 0.90%` (`+0.00 pp`, Stop p50 `112.9 -> 112.3 ms`, `-0.6%`; fixed `en` `70.9 ms`, Wall RTF `0.036`, `just eval` `1.30%`, paced `0893` `92.1 ms`).
    - **CPU, RSS & stability (`qualify-af43`, `resources-4f8f`, `e40c`/`5dda`/`8965`/`d5e2`, `1129`, `f2e8`):** Peak release child RSS dropped `-564.0 MiB` vs `e9d1`; total CPU utilization delta `+8.1%` came from `-22.9%` less CPU on `cfg-en` and `-15.6%` less CPU on `cfg-hinglish` paired with `+34.2 s` on `cfg-auto-en_hi` for real Hindi recovery on `rob-en-hi-switch` and EN tail checks. EN startup measured `1,654.29 ms` / `3,276.8 MiB` (`0.02%` idle CPU); 100 full-audio Hinglish sessions (`1129`) held flat `8,704.0 MiB` footprint (`+0.77 MiB` post-warmup, `8.71 KiB/session`, `leak_suspected=false`); 24 European Auto `[en,es]` sessions (`f2e8`) held flat `4,096.0 MiB` (`2,358.85 ms` cold start, `0.01%` idle CPU, `leak_suspected=false`).

### Technical changes (`feature/resource-optimization`, `007cda1` and `b8744c2`)

- **Language-aware startup residency and desktop handshake ordering (`CoreBridge.swift`, `core/cmd/dedub-core/main.go`, `transcriber.go`, `EXP-008`):**
  - Updated `CoreBridge.ensureRunning()` to launch `dedub-core` with `-pack <selectedLanguage>` and send `allowed_languages` before `hello`, so `NewWithQualityAndThreads` warms only models required for the active configuration.
  - Deferred Qwen3 (`0.6B` and `1.7B`) when fixed English loads with Parakeet available; warmed `0.6B` + `1.7B` for Hindi (deferring Parakeet) and Indic Auto; warmed `0.6B` + Parakeet + Whisper Turbo for Hinglish (deferring `1.7B` when Turbo is active; `EXP-013` rejected deferring Hinglish Parakeet due to a `670 ms` first-fallback penalty vs `44.2 ms` warm); deferred `Streaming Zipformer EN 20M` (`t.online`) whenever the active pack cannot use English streaming; and deferred both `Qwen3-0.6B` and `Qwen3-1.7B` in European-only Auto (`AllParakeetEuropean(allowed)` with Parakeet loaded), prioritizing Parakeet in `decodeLivePreview()`.
- **Single OS-pinned native executor resolving `FAIL-006` (`native_thread.go`, `transcriber.go`, `EXP-014`):**
  - Allocation stack traces (`20261215T111534Z-007cda1-resources-7006` and `4865`) proved Go Cgo scheduling rotated across 7 to 10 OS threads, causing ONNX Runtime `ArmKleidiAI` (`MlasGemvBatch`, `MlasGemmBatch`, `MlasDynamicQGemmBatch`) to allocate unfreed `thread_local` scratch buffers of roughly `311 MiB` per thread under Whisper Turbo (`3,111 MiB` across 10 threads) and `174 MiB` per thread under Whisper Small SLID (`1,213 MiB` across 7 threads).
  - Added `nativeThread` (`runtime.LockOSThread()`) to execute all offline recognizer (`whisper`, `parakeet`, `qwen3`, `qwen3Hi`, `ctc`) and SLID Cgo calls on one dedicated OS thread that terminates cleanly on `Close()`.
- **Direct native SLID ownership resolving `FAIL-002` (`slid_native.go`, `transcriber.go`, `EXP-012`):**
  - Replaced the `sherpa-onnx-go v2.0.4` `SpokenLanguageIdentification.Compute` path (which omitted `SherpaOnnxDestroySpokenLanguageIdentificationResult`) with direct Cgo handle, stream, and result ownership via the existing Sherpa C API, eliminating 27 retained result/string allocations per 27 SLID calls (`resources-ba87` vs `resources-4865`).
- **Safe model unloading, cancellation guards, and audio-path buffer reuse (`transcriber.go`, `EXP-009`, `EXP-014`):**
  - Safely unload `t.online` when idle (`chunks == nil && stream == nil`) on non-English routes, unload `t.slid` on fixed English or Hindi, and unload `t.qwen3Hi` / `t.qwen3` when switching to fixed English or European Auto with Parakeet available (`TestReconfigureModelsWithPendingPreview`).
  - Added `optionalOfflineModel` (`offlineMu`-owned) with cancellation rechecks before and after initialization so cancelled previews drop stale inference while preserving loaded recognizers for subsequent sessions (`TestCancelledOptionalModelLoadKeepsRecognizerForNextSession`), reused `Transcriber.offlineAudio` padding slice (`TestPaddedOfflineAudioClearsPreviousSamples`), and reused the whole-clip VAD decision to skip redundant silence decoding.
- **Benchmarking and observability additions (`dedub-bench`, `resources.go`, `runner.go`, `regression.go`, `schema.go`):**
  - Added `--launch-pack`, repeatable `--audio`, `--full-audio`, `--allocation-stacks` (`MallocStackLogging=lite` + `malloc_history`), `first_stop_to_final_ms`, `first_model_calls`, and strict gate exclusion for allocation-instrumented resource runs.

### Verified `verified_clean` measurements vs `v0.10.0` (`b861c5a`) on 36 GiB M4 Max (14 CPUs, macOS 26.5.1)

- **English hardware qualification (`20261215T064740Z-b861c5a-qualify-5ad2` -> `20261215T150703Z-b8744c2-qualify-4335`):**
  - Physical tier: cold start `4,992.5 ms -> 1,701.1 ms` (`-65.9%`), physical footprint `8,908.8 MiB -> 3,276.8 MiB` (`-63.2%`), idle CPU `0.02% -> 0.01%`, EN Norm WER `0.90%`, EN Stop p50 `76.7 ms`.
  - Simulated compact tier (`simulated_policy`, non-equivalent to physical 8 GiB hardware): `865.5 ms` cold start, `1,536.0 MiB` footprint, `0.01%` idle CPU, `2.70%` EN Norm WER, `374.4 ms` EN Stop p50.
- **Launch-pack checks (`verified_clean` `b8744c2`):**
  - English (`579f` -> `1524`, 10 sess): `5,406.3 ms -> 1,634.8 ms`, footprint `8,908.8 -> 3,174.4 MiB` (`postWarmup=+0.00 MiB`, `leakSuspected=false`).
  - Hindi (`99c5` -> `ecae`, 10 sess): `4,482.0 ms -> 3,469.8 ms` (`-22.6%`), footprint `8,294.4 -> 6,860.8 MiB` (`-17.3%`, `postWarmup=+0.00 MiB`, `leakSuspected=false`).
  - Hinglish (`30cc` -> `5f21`, 10 sess): `2,793.7 ms -> 2,603.9 ms`, footprint `4,300.8 -> 4,198.4 MiB` (`postWarmup=+0.00 MiB`, `leakSuspected=false`).
  - Auto `[en, hi]` (`6301` -> `daba`, 10 sess): `4,431.0 ms -> 4,268.7 ms`, footprint `8,294.4 -> 8,089.6 MiB` (`postWarmup=+0.00 MiB`, `leakSuspected=false`).
  - European Auto `[en, es]` (`6f77` -> `6878`, 24 sess): `5,563.9 ms -> 2,301.9 ms` (`-58.6%`), footprint `8,908.8 -> 3,891.2 MiB` (`-56.3%`, flat `4,198.4 MiB` s1–24, `postWarmup=+0.78 MiB`, `leakSuspected=false`).
- **Extended Hinglish stability (varied full-audio sessions):**
  - 400-session soak (`007cda1-resources-8ff4` -> `007cda1-resources-f473`): physical footprint plateaued flat at `9,216.0 MiB` from session 10 through 400 and idle (down `3,174.4 MiB` from `12,390.4 MiB` at session 400 in `8ff4`), `postWarmup=+2.53 MiB` (`6.65 KiB/session`), `sysCPU` `-62.8%`, `leakSuspected=false`.
  - Clean-source 100-session soak (`20261215T151050Z-b8744c2-resources-0ab7`): flat `9,216.0 MiB` footprint s10–100 and idle, `postWarmup=+2.84 MiB`, `leakSuspected=false`.
- **Release suite (`20261215T064503Z-b861c5a-release-1c83` -> `20261215T150441Z-b8744c2-release-e9d1`, paired `resources-c251`):**
  - `117/117` matched evaluations (`COMPARABLE`), `0.00 pp` WER delta (`en` `0.90%`, `hi` `3.77%`, `hinglish` `0.00%`), `0/12` silence false transcriptions, `cancel_probe` PASS.
  - Core Stop-to-final p50: `en` `108.7 -> 112.9 ms` (`+3.9%`, `cfg-en` `71.4 ms`), `hi` `1,073.7 -> 958.8 ms` (`-10.7%`), `hinglish` `924.6 -> 906.4 ms` (`-2.0%`).
  - Peak RSS (`childMaxRSS`): `13,805.8 -> 11,397.3 MiB` (`-2,408.5 MiB` / `-17.4%`).
  - Default Advisory Gate: **PASS** (exit `0`). Strict Release Gate passes `fresh_resource_stability`, `clean_provenance`, accuracy, latency, RSS, CPU, silence, and cancel checks; retains pre-existing `FAIL-007` (`rob-en-hi-switch`) and missing `es`/`pt` coverage (`FAIL-004`).
- **Quick & paced (`b8744c2`):** `quick-36ec` (`21/21` matched `1504`), paced `quick-ce8c` (`14/14` matched `a61f`, `0.00%` WER).
- **Tests:** `go test ./...`, `go test -race -count=1 ./...`, `swift test` (`17` tests), `just smoke`, `just eval` (`en` `1.30%`, `hi` `0.00%`, `hinglish` `0.00%`), `just bench-validate`, and focused lifecycle tests (Hinglish Parakeet fallback `44.2 ms` first / `43.7 ms` repeat) all passed.

### Rejected experiments & remaining limitations

- Rejected: `EXP-010` (4 vs 7 threads on M4 Max), `EXP-011` (INT8-only Whisper Small), `EXP-013` (deferring Hinglish Parakeet fallback).
- Limitations: Physical 8 GiB / 16 GiB Macs, Linux/Windows native builds, interactive desktop insertion latency, and `es`/`pt` audio coverage remain untested; switching from Hindi to English unloads `Qwen3-1.7B` until Hindi is needed again; `FAIL-001`, `FAIL-003`, `FAIL-004`, and `FAIL-007` remain open.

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
