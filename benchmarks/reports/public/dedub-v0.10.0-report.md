# Dedub v0.10.0 Public Benchmark & Engineering Report

Generated: 2026-12-15T06:36:41Z | Methodology: `methodology-v1` | Scoring: `scoring-v2.1`

- **Hardware tested:** mac16_9-high-36gb (36 GiB unified memory, 14 logical CPUs)
- **Verified baseline run:** `20261215T055620Z-bcd9bff-release-b3ff`
- **Privacy guarantee:** Local-first execution with zero network uploads or telemetry. Verified clean of private transcripts, hashes, paths, and identifiers.

## 1. Measured Accuracy & Latency (Core Stop-to-Final)

| Configuration | Language | Pacing | Metric | Evals (Unique) | Norm Error | Norm CER | Core Stop p50 | Wall RTF |
|---|---|---|---|---:|---:|---:|---:|---:|
| `cfg-auto-en_hi-auto-unpaced` | en | unpaced | WER | 33 (11) | 0.90% | 0.16% | 381.4 ms | 0.099 |
| `cfg-auto-en_hi-auto-unpaced` | hi | unpaced | WER | 21 (5) | 7.55% | 6.41% | 880.6 ms | 0.330 |
| `cfg-en-auto-unpaced` | en | unpaced | WER | 33 (11) | 0.90% | 0.16% | 75.3 ms | 0.041 |
| `cfg-hi-auto-unpaced` | hi | unpaced | WER | 21 (5) | 0.00% | 0.00% | 1171.8 ms | 0.255 |
| `cfg-hinglish-auto-unpaced` | hinglish | unpaced | WER | 9 (3) | 0.00% | 0.00% | 948.7 ms | 0.482 |

## 2. Resource Efficiency & Footprint

- Cold start: `4950.0 ms`
- Loaded RSS (`after_load`): `9239.5 MiB`
- Physical footprint (`vmmap -summary`): `8908.8 MiB`
- Quiet idle CPU (`2s` post-load): `0.02%`
- Storage: `dedub-core` binary `5.26 MiB`, model catalog `6.13 GiB`

### Unavailable Metrics

- GPU and Neural Engine utilization (requires privileged powermetrics)
- Energy and battery impact in Watts (requires privileged powermetrics)
- Physical 8 GiB and 16 GiB MacBook Air / Mac mini hardware qualification
- Interactive GUI end-to-end insertion timing when app UI telemetry is not enabled

## 3. Historical Release Trajectory

| Version | Run ID | Type | Provenance | Evals (Unique) | Notes |
|---|---|---|---|---:|---|
| v0.10.0 | `20261214T230751Z-8cb5741-quick-9524` | execution | `verified_dirty` | 48 (13) | Phase |
| v0.10.0 | `20261215T055620Z-bcd9bff-release-b3ff` | execution | `verified_clean` | 117 (18) | release workflow evaluation |
| v0.10.0 | `20261215T055449Z-bcd9bff-quick-d88b` | execution | `verified_clean` | 63 (18) | Clean committed bcd9bff authoritative quick baseline |
| v0.10.0 | `20261214T232526Z-ef4b5da-quick-3145` | execution | `verified_dirty` | 48 (13) | Phase 2 traced quick run |
| v0.10.0 | `20261214T231921Z-ef4b5da-quick-3a61` | execution | `verified_dirty` | 48 (13) | Clean Phase 1 committed baseline (ef4b5da) |
| v0.10.0-stabilization | `hist-v0.10.0-queued-fix-private-hi-paced` | imported_historical | `imported_stabilization_artifact` | 1 (1) | 81.56s studio Hindi recording (real-time paced) on traced queued-fix build; imported from resume-queued-paced.jsonl |
| v0.10.0-stabilization | `hist-v0.10.0-queued-fix-long-hinglish` | imported_historical | `imported_stabilization_artifact` | 4 (4) | Synthetic 70s/90s Hinglish long-check controls; isolate.py scored using legacy normalization |
| v0.10.0-stabilization | `hist-v0.10.0-queued-fix-long-controls` | imported_historical | `imported_stabilization_artifact` | 3 (3) | Synthetic long Hindi/Hinglish controls (45s/90s/60s); isolate.py scored using legacy normalization |
| v0.10.0-stabilization | `hist-v0.10.0-prod-private-hi-unpaced` | imported_historical | `imported_stabilization_artifact` | 2 (2) | 81.56s studio Hindi recording (unpaced) on uninstrumented production dedub-core; imported from resume-prod-private-hi.jsonl |
| v0.10.0-stabilization | `hist-v0.10.0-baseline-short` | imported_historical | `imported_stabilization_artifact` | 35 (35) | Pre-stabilization baseline snapshot (72e5993 + working tree before stabilization edits); imported from baseline-accuracy-scored.jsonl |
| v0.10.0-stabilization | `hist-v0.10.0-queued-fix-private-hi-unpaced` | imported_historical | `imported_stabilization_artifact` | 2 (2) | 81.56s studio Hindi recording (unpaced) on traced queued-fix build; imported from resume-queued-unpaced.jsonl |
| v0.10.0-stabilization | `hist-v0.10.0-queued-fix-short` | imported_historical | `imported_stabilization_artifact` | 35 (35) | Stabilized queued-fix traced build; imported from resume-queued-short-scored.jsonl |
| v0.9.0 | `hist-v0.9.0-aggregate-report` | imported_historical | `historical_report_no_raw_artifacts` | 25 (25) | Historical report imported from CHANGELOG.md v0.9.0 (aggregate only; raw per-recording JSONL artifacts unavailable). Pack eval: EN 1.30% WER (0.23% CER), HI 0.00%, Hinglish 0.00%. 25-clip e2e: Auto 100.00% at 733 ms avg; overall 92.75% match at 781 ms avg. |
| v0.9.1 | `hist-v0.9.1-aggregate-report` | imported_historical | `historical_report_no_raw_artifacts` | 25 (25) | Historical report imported from CHANGELOG.md v0.9.1 (aggregate only; raw per-recording JSONL artifacts unavailable). Pack eval: EN 1.30% WER (0.23% CER), HI 0.00%, Hinglish 0.00%. 25-clip e2e: Auto 9/9 LID (785 ms avg), EN 250 ms avg (93.86% match), HI 1261 ms avg (94.18% match), overall 612 ms avg (93.12% match). |

## 4. Known Limitations & Open Targets

- [HIGH] FAIL-001: Whisper Turbo auto-mode drops opening 3.5s Hinglish phrase before 16s English speech
- [MEDIUM] FAIL-002: Upstream sherpa-onnx v2.0.4 Go wrapper comments out SLID result C-free call
- [HIGH] FAIL-003: Long Hinglish controls exhibit 28.9% to 34.7% WER on 70s-90s composite recordings
- [LOW] FAIL-004: Spanish/Portuguese pack audio fixtures absent and desktop live insertion unverified interactively
- [HIGH] FAIL-006: Unresolved 10-session Hinglish RSS growth (+1,450 MiB across iter 1 to iter 10)
- [HIGH] FAIL-007: Intra-recording English-to-Hindi code-switch fixture hits 40.00% WER under Auto mode
- Measured figures reflect Mac Studio M4 Max (36 GiB unified memory); lower-memory physical Macs are not yet tested.
- Short fixture packs contain small sample counts (16 pack-core + 5 robustness-core clips) and do not represent broad real-world WER across dialects.
