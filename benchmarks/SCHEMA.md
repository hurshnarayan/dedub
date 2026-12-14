# Dedub Benchmark Schemas (`schema_version: 1`)

Version: `schema-v1` (2026-12-15)

All JSON/JSONL records include `schema_version` for forward compatibility. Additive fields preserve backward compatibility; breaking schema changes increment `schema_version`.

## 1. Authoritative Files per Run (`benchmarks/local/runs/<run-id>/`)

- `run.json`: Run metadata, build provenance, hardware snapshot, dataset references, resolved configurations, process restart log, and artifact pointers.
- `checkpoint.json`: Atomic reconciliation index tracking completed `(recording_id, config_id, repetition)` keys for resume.
- `results.jsonl`: Append-only, line-flushed per-recording results. Authoritative source for all derived reports and resumes.
- `summary.json` / `summary.csv`: Derived corpus-level and grouped metrics regenerated deterministically from `run.json` and `results.jsonl`.

## 2. Tracked Sanitized Release Summaries (`benchmarks/releases/<version>/<run-id>/`)

Generated exclusively from typed allowlisted Go structs (`SanitizedRunSummary`, `SanitizedGroupSummary`):

- `run.json`: Sanitized provenance, hardware class (no hostnames/serials), public dataset IDs/revisions, resolved non-private configuration summaries, and aggregate status.
- `summary.json` / `summary.csv`: Grouped accuracy, LID, latency, and resource summaries with zero private text, zero private hashes, and zero local paths.

## 3. Tracked Registries (`benchmarks/`)

- `models.json`: Authoritative model catalog (ID, family, revision, quantization, disk size, file SHA-256s, roles, eligibility, decision history, known limitations).
- `hardware.csv`: Physical Mac hardware tiers and simulated policy definitions (`hardware_id,kind,machine_model,chip,logical_cpus,perf_cpus,eff_cpus,gpu_cores,unified_ram_gib,macos_version,notes`).
- `datasets/registry.csv`: Dataset catalog (`dataset_id,revision,partition,visibility,manifest_path,manifest_sha256,recording_count,created_at,notes`).
- `datasets/manifests/*.jsonl`: Per-recording dataset manifest entries (`recording_id`, checksums, audio properties, language/script expectations, origin, partition, metadata).
- `releases/index.csv`: Master index of sanitized baseline, release, and imported historical records.
