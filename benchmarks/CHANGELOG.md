# Benchmark Infrastructure Changelog

## 2026-12-15 (Phase 1: Reliable Foundation)

- Established `schema-v1`, `methodology-v1`, and `scoring-v2` (Unicode NFC Strict/Normalized/Legacy with exact Levenshtein S/I/D decomposition and reference-coverage alignment).
- Created `benchmarks/` directory layout separating tracked sanitized registries/summaries from gitignored private artifacts (`benchmarks/local/`).
- Built `core/internal/bench` and `core/cmd/dedub-bench` with real `dedub-core` stdio execution, build-time provenance verification, crash-safe JSONL persistence, exclusive run locking, interrupted-run recovery, matched comparisons, typed allowlisted exports, and stabilization artifact import.
