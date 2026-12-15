# Dedub Benchmark Schemas (`schema_version: 1`)

Version: `schema-v1` (2026-12-15)

All JSON/JSONL records include `schema_version` for forward compatibility. Additive fields preserve backward compatibility; breaking schema changes increment `schema_version`.

## 1. Authoritative Files per Run (`benchmarks/local/runs/<run-id>/`)

- `run.json`: Run metadata, build provenance, hardware snapshot, dataset references, resolved configurations, process restart log, and artifact pointers.
- `checkpoint.json`: Atomic reconciliation index tracking completed `(recording_id, config_id, repetition)` keys for resume.
- `results.jsonl`: Append-only, line-flushed per-recording results (with `duration_s`, `latency_ms`, `resources`, optional `extra_metrics`, `tokenization_unit`, `error_metric_label`, and script/silence fields). Authoritative source for all derived reports and resumes.
- `traces.jsonl` (optional, `--trace`): Per-chunk and per-stage execution timeline events emitted when `hello.trace` is enabled.
- `resources.json` (in `resources` runs): Repeated-session checkpoints (`after_load`, `after_load_idle_2s`, `after_warmup`, `session`, `after_idle`), idle CPU %, Go `MemStats`, `vmmap -summary` footprint/allocations, swap/pressure, storage footprint, `binary_sha256` provenance, and explicit `metric_sources` (`measured` / `unavailable`).
- `release-report.md` (in `release` runs): Private local release report generated inside `benchmarks/local/runs/<run-id>/` so tracked trees remain clean during evaluation.
- `summary.json` / `summary.csv`: Derived corpus-level and grouped metrics (including `duration_buckets`, `tokenization_unit`, `error_metric_label`, and `cancel_probe_passed`) regenerated via `AggregateRunFromFile` without retaining all full records in memory.

## 2. Tracked Sanitized Release Summaries (`benchmarks/releases/<version>/<run-id>/`)

Generated exclusively from typed allowlisted Go structs (`SanitizedRunSummary`, `SanitizedGroupSummary`):

- `summary.json` / `summary.csv`: Grouped accuracy, LID, latency, duration buckets, and resource summaries with zero private text, zero private hashes, and zero local paths. Historical `imported_historical` summaries (`v0.9.0`, `v0.9.1`, `v0.10.0-stabilization`) are explicitly labeled with provenance status.

## 3. Tracked Registries, Policies, Failures, Experiments & Reports (`benchmarks/`)

- `models.json`: Authoritative model catalog (ID, family, revision, quantization, disk size, file SHA-256s, roles, eligibility, decision history, known limitations).
- `hardware.csv`: Physical Mac hardware tiers and simulated policy definitions (`hardware_id,kind,machine_model,chip,logical_cpus,perf_cpus,eff_cpus,gpu_cores,unified_ram_gib,macos_version,notes`).
- `datasets/registry.csv`: Public tracked dataset catalog (`dataset_id,revision,partition,visibility,manifest_path,manifest_sha256,recording_count,created_at,notes`). Private/external manifests live separately under `benchmarks/local/datasets/registry.csv`.
- `datasets/manifests/*.jsonl`: Per-recording dataset manifest entries (`recording_id`, checksums, audio properties, BCP-47 `language`, `expected_output_script`, optional `tokenization_strategy`, `origin`, `partition`, metadata).
- `policies/default.json` & `policies/release.json`: Configurable regression gate thresholds, required languages, `language_overrides`, `require_clean_provenance`, `require_cancel_probe`, `require_silence_check`, `require_fresh_resources`, `max_missing_speech_failures`, `max_routing_failures`, and `max_group_norm_wer_pct`.
- `failures/FAIL-*.json` & `failures/index.csv`: Significant tracked defects (`open`/`resolved`, suspected vs confirmed cause, regression fixtures).
- `experiments/EXP-*.json` & `experiments/index.csv`: Accepted, rejected, and deferred optimization records.
- `reports/public/` & `reports/internal/`: Sanitized Markdown and JSON reports verified through `VerifyReportPrivacy`.
- `OVERVIEW.md`: Compact auto-generated snapshot for context-efficient agent orientation.
- `benchmarks/local/qualifications/*.json` & opt-in `desktop_events.jsonl`: Private local qualification snapshots and interactive Swift timing events.
