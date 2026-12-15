# Dedub Internal Engineering & Release Report: `20261214T232526Z-ef4b5da-quick-3145` (v0.10.0)

- **Generated:** 2026-12-15T05:37:50Z
- **Provenance:** status=`verified_dirty`, commit=`ef4b5da`, dirty=`true`, build_kind=`production_core`
- **Hardware:** `mac16_9-high-36gb` (physical, 36 GiB RAM, 14 CPUs, macOS 26.5.1)
- **Execution Policy:** pacing=`unpaced`, instrumentation=`trace`, reps=3

## 1. Candidate Summary & Duration Buckets

| Config | Language | Evals (Unique) | Norm WER | Norm CER | Stop p50 | Wall p50 | Wall RTF |
|---|---|---:|---:|---:|---:|---:|---:|
| `cfg-auto-en_hi-auto-unpaced` | en | 18 (6) | 0.00% | 0.00% | 234.0 ms | 236.2 ms | 0.131 |
| `cfg-auto-en_hi-auto-unpaced` | hi | 9 (3) | 0.00% | 0.00% | 808.2 ms | 810.5 ms | 0.387 |
| `cfg-en-auto-unpaced` | en | 9 (3) | 1.30% | 0.23% | 153.5 ms | 259.4 ms | 0.044 |
| `cfg-hi-auto-unpaced` | hi | 6 (2) | 0.00% | 0.00% | 829.3 ms | 833.2 ms | 0.252 |
| `cfg-hinglish-auto-unpaced` | hinglish | 6 (2) | 0.00% | 0.00% | 831.1 ms | 832.5 ms | 0.588 |

| Duration Bucket | Evals (Unique) | Norm WER | Norm CER | Stop p50 | Wall RTF |
|---|---:|---:|---:|---:|---:|
| `1_5s` | 42 (11) | 0.00% | 0.00% | 449.5 ms | 0.262 |
| `5_15s` | 3 (1) | 0.00% | 0.00% | 153.5 ms | 0.037 |
| `15_30s` | 3 (1) | 2.08% | 0.40% | 752.5 ms | 0.062 |

## 2. Paired Comparison & Regression Gate Evaluations

# Benchmark Comparison: `20261214T231921Z-ef4b5da-quick-3a61` vs `20261214T232526Z-ef4b5da-quick-3145`

- Comparability: **LIMITED_COMPARABILITY**
- Comparability notes: instrumentation level differs (metrics vs trace)
- Matched evaluations: 48 (baseline unmatched: 0, candidate unmatched: 0)
- Failure count delta: +0

| Language | Matched (Indep) | Base Norm WER | Cand Norm WER | Delta (pp) | 95% CI / McNemar p | Improved / Regressed / Same | Base Stop p50 | Cand Stop p50 |
|---|---:|---:|---:|---:|---|---|---:|---:|
| en | 27 (9) | 0.90% | 0.90% | +0.00 pp | n=9 (<20) | 0 / 0 / 27 | 237.5 ms | 227.5 ms |
| hi | 15 (5) | 0.00% | 0.00% | +0.00 pp | n=5 (<20) | 0 / 0 / 15 | 831.2 ms | 808.2 ms |
| hinglish | 6 (2) | 0.00% | 0.00% | +0.00 pp | n=2 (<20) | 0 / 0 / 6 | 921.0 ms | 831.1 ms |

# Regression Gate Report (default-advisory-v1)

- Baseline: `20261214T231921Z-ef4b5da-quick-3a61`
- Candidate: `20261214T232526Z-ef4b5da-quick-3145`
- Overall Status: **INCOMPARABLE** (exit code `4`)

| Gate | Scope | Status | Observed | Limit |
|---|---|---|---|---|
| crashes_and_failures | all | **PASS** | 0 | <= 0 |
| timeouts | all | **PASS** | 0 | <= 0 |
| script_errors | all | **PASS** | 0 | <= 0 |
| meaning_alterations | all | **PASS** | 0 | <= 0 |
| token_truncations | all | **PASS** | 0 | <= 0 |
| comparability | all | **INCOMPARABLE** | LIMITED_COMPARABILITY |  |

- **comparability** details: instrumentation level differs (metrics vs trace); pass --allow-limited-comparability --justification "..." to inspect deltas under WARNING

# Regression Gate Report (release-gate-v1)

- Baseline: `20261214T231921Z-ef4b5da-quick-3a61`
- Candidate: `20261214T232526Z-ef4b5da-quick-3145`
- Overall Status: **INCOMPARABLE** (exit code `4`)

| Gate | Scope | Status | Observed | Limit |
|---|---|---|---|---|
| crashes_and_failures | all | **PASS** | 0 | <= 0 |
| timeouts | all | **PASS** | 0 | <= 0 |
| script_errors | all | **PASS** | 0 | <= 0 |
| meaning_alterations | all | **PASS** | 0 | <= 0 |
| token_truncations | all | **PASS** | 0 | <= 0 |
| silence_coverage | all | **NOT_RUN** | 0 | >= 1 silence check, 0 hallucinations |
| cancel_probe | all | **NOT_RUN** | not_run | passed (leaked_words == 0) |
| clean_provenance | all | **INCOMPARABLE** | verified_dirty | verified_clean |
| language_coverage | es | **NOT_RUN** | 0 | >= 3 |
| language_coverage | pt | **NOT_RUN** | 0 | >= 3 |
| comparability | all | **INCOMPARABLE** | LIMITED_COMPARABILITY |  |

- **clean_provenance** details: release gate requires a clean committed working tree build

- **comparability** details: instrumentation level differs (metrics vs trace); pass --allow-limited-comparability --justification "..." to inspect deltas under WARNING

## 3. Resource, Qualification & Desktop Probe Status

- Latest physical stability run `20261214T234558Z-2cc51b3-resources-87c2` (`en`, `10` sessions): idle CPU `0.03%`, post-warmup `+0.00 MiB`, leak suspected `false`
- Desktop process tree: `measured` () | Timing events: `unavailable` (no opt-in DEDUB_BENCH_EVENTS_LOG found; launch dev build with DEDUB_BENCH_EVENTS_LOG=<path> to collect interactive desktop end-to-end timing)

## 4. Open Engineering Findings & Failures

- **[HIGH] FAIL-001** (`missing_beginning`, `routing`): Whisper Turbo auto-mode drops opening 3.5s Hinglish phrase before 16s English speech
- **[MEDIUM] FAIL-002** (`memory_growth`, `inference`): Upstream sherpa-onnx v2.0.4 Go wrapper comments out SLID result C-free call
- **[HIGH] FAIL-003** (`substitution`, `inference`): Long Hinglish controls exhibit 28.9% to 34.7% WER on 70s-90s composite recordings
- **[LOW] FAIL-004** (`insertion_failure`, `coverage_gap`): Spanish/Portuguese pack audio fixtures absent and desktop live insertion unverified interactively
- **[HIGH] FAIL-006** (`memory_growth`, `inference`): Unresolved 10-session Hinglish RSS growth (+1,450 MiB across iter 1 to iter 10)
- **[HIGH] FAIL-007** (`language_routing_failure`, `routing`): Intra-recording English-to-Hindi code-switch fixture hits 40.00% WER under Auto mode
