# Benchmark Infrastructure Changelog

## 2026-12-15 (Pre-Merge Integration Cleanup)

- Standardized root agent instruction filenames to uppercase (`AGENTS.md`, `GEMINI.md`, `QWEN.md`) alongside `CLAUDE.md` via safe two-step Git renames and synchronized references so case-sensitive coding-agent loaders discover project rules reliably.
- Versioned scoring methodology to `scoring-v2.1` (`eval`, `bench`, `SCHEMA.md`, `METHODOLOGY.md`) to distinguish conventional whitespace `WER` from non-space character-cluster error rate (`CCER`) and `MixedER`, while preserving comparability with `scoring-v2` strictly when evaluated records use whitespace tokenization and marking cluster/mixed mismatches `INCOMPARABLE`.
- Fixed `QualifyHardware` persistence (`resources.go`) to create `benchmarks/local/qualifications/` before writing atomically and propagate write errors instead of discarding them.
- Tightened `release.json` and `RunReleaseWorkflow` so release gates detect existing missing-speech failures, language-routing failures, and absolute group error ceilings (`> 12.0%`), execute a fresh paired `RunResourceStability` check verified by matching `verified_clean` binary SHA-256 provenance, and keep tracked report publication separate (`just bench-publish-reports`) so evaluation does not dirty clean builds.

## 2026-12-15 (Phase 4: Reporting, Release Integration & Permanent Rules)

- Hardened silence analysis (`analysis.go`, `runner.go`) so empty silence output never produces false `language_routing_failure` warnings while continuing to catch speech hallucinations on silence.
- Added strict release regression policy (`benchmarks/policies/release.json`), `require_clean_provenance`, `require_cancel_probe`, `require_silence_check`, and missing-latency insufficiency reporting so release gates cannot pass without complete comparable evidence.
- Audited and refactored language, script, model, dataset, and metric extensibility: added `auto_script` / `char_cluster` tokenization for non-space-delimited scripts (CJK, Thai, Lao, Khmer, Myanmar), dynamic manifest language discovery, BCP-47 tag matching, table-driven Unicode script validation, extensible `Models`/`ExtraMetrics`, and JSON `language_overrides`.
- Added sanitized public reports (`benchmarks/reports/public/`), internal release reports (`benchmarks/reports/internal/`), automated `VerifyReportPrivacy`, `just bench-release`, `ImportHistoricalReleases` (`v0.9.0`, `v0.9.1`), and empirical 10,000-record heap profiling (`TestScalabilityMemoryProfile`).
- Logged unresolved findings `FAIL-006` (Hinglish 10-session RSS growth), `FAIL-007` (40% EN-HI switch WER), and `EXP-007` (simulated compact footprint vs accuracy baseline), consolidated root agent rules (`CLAUDE.md`, `AGENTS.md`, `GEMINI.md`, `QWEN.md`), and published [benchmarks/README.md](README.md).

## 2026-12-15 (Phase 3: Rigorous Expanded Evaluation)

- Added constant-memory streaming manifest reads (`StreamManifest`), periodic key checkpointing (`WriteCheckpointKeys`), `AggregateRunFromFile`, external dataset onboarding (`--dataset-root`, `register-dataset`), and deterministic `--shard K/N`, `--seed`, `--limit`, `--duration-bucket`, and `--origin` filters.
- Created `robustness-core@v1` fixtures under `tests/robustness/` (digital silence, synthetic room noise, `FAIL-001` composite Hinglish opening switch, EN-HI switch, >35s long Hindi stress) and live `cancel-probe` leak testing.
- Added repetition deduplication, 1,000-resample paired bootstrap 95% confidence intervals (`n >= 20`), exact McNemar binomial tests (discordant `>= 6`), and strict blocking of un-waived `LIMITED_COMPARABILITY` runs.
- Added benchmark-only `--threads` / `--no-strip-fillers` overrides gated behind `metrics`/`trace`, 2-second quiet idle CPU monitoring, multi-mode `resources --mode all`, `just bench-qualify`, and opt-in `DEDUB_BENCH_EVENTS_LOG` Swift desktop telemetry + `desktop-probe`.

## 2026-12-15 (Phase 2: Automated Engineering Analysis)

- Added opt-in per-chunk/per-stage execution traces (`traces.jsonl`), repeated-session stability & allocator runner (`bench-resources` with `Getrusage`, Go heap, and `vmmap -summary`), deterministic failure/meaning classifier (`analysis.go`), `failures/FAIL-001`..`FAIL-005`, `experiments/EXP-001`..`EXP-006`, configurable regression gates (`policies/default.json`), `bench-query`, and auto-generated `OVERVIEW.md`.

## 2026-12-15 (Phase 1: Reliable Foundation)

- Established `schema-v1`, `methodology-v1`, and `scoring-v2` (Unicode NFC Strict/Normalized/Legacy with exact Levenshtein S/I/D decomposition and reference-coverage alignment).
- Created `benchmarks/` directory layout separating tracked sanitized registries/summaries from gitignored private artifacts (`benchmarks/local/`).
- Built `core/internal/bench` and `core/cmd/dedub-bench` with real `dedub-core` stdio execution, build-time provenance verification, crash-safe JSONL persistence, exclusive run locking, interrupted-run recovery, matched comparisons, typed allowlisted exports, and stabilization artifact import.
