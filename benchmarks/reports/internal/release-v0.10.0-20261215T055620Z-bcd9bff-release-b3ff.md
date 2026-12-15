# Dedub Internal Engineering & Release Report: `20261215T055620Z-bcd9bff-release-b3ff` (v0.10.0)

- **Generated:** 2026-12-15T05:58:38Z
- **Provenance:** status=`verified_clean`, commit=`bcd9bff`, dirty=`false`, build_kind=`production_core`
- **Hardware:** `mac16_9-high-36gb` (physical, 36 GiB RAM, 14 CPUs, macOS 26.5.1)
- **Execution Policy:** pacing=`unpaced`, instrumentation=`metrics`, reps=3

## 1. Candidate Summary & Duration Buckets

| Config | Language | Evals (Unique) | Norm WER | Norm CER | Stop p50 | Wall p50 | Wall RTF |
|---|---|---:|---:|---:|---:|---:|---:|
| `cfg-auto-en_hi-auto-unpaced` | en | 33 (11) | 0.90% | 0.16% | 381.4 ms | 384.7 ms | 0.099 |
| `cfg-auto-en_hi-auto-unpaced` | hi | 21 (5) | 7.55% | 6.41% | 880.6 ms | 883.3 ms | 0.330 |
| `cfg-en-auto-unpaced` | en | 33 (11) | 0.90% | 0.16% | 75.3 ms | 95.8 ms | 0.041 |
| `cfg-hi-auto-unpaced` | hi | 21 (5) | 0.00% | 0.00% | 1171.8 ms | 1176.6 ms | 0.255 |
| `cfg-hinglish-auto-unpaced` | hinglish | 9 (3) | 0.00% | 0.00% | 948.7 ms | 950.2 ms | 0.482 |

| Duration Bucket | Evals (Unique) | Norm WER | Norm CER | Stop p50 | Wall RTF |
|---|---:|---:|---:|---:|---:|
| `1_5s` | 90 (13) | 0.00% | 0.00% | 370.5 ms | 0.197 |
| `5_15s` | 12 (2) | 12.50% | 8.49% | 528.1 ms | 0.103 |
| `15_30s` | 9 (2) | 1.32% | 0.26% | 1052.1 ms | 0.094 |
| `30_60s` | 6 (1) | 0.00% | 0.00% | 8716.6 ms | 0.236 |

## 2. Paired Comparison & Regression Gate Evaluations

# Benchmark Comparison: `20261215T055449Z-bcd9bff-quick-d88b` vs `20261215T055620Z-bcd9bff-release-b3ff`

- Comparability: **COMPARABLE**
- Matched evaluations: 63 (baseline unmatched: 0, candidate unmatched: 54)
- Failure count delta: +0

| Language | Matched (Indep) | Base Norm WER | Cand Norm WER | Delta (pp) | 95% CI / McNemar p | Improved / Regressed / Same | Base Stop p50 | Cand Stop p50 |
|---|---:|---:|---:|---:|---|---|---:|---:|
| en | 33 (11) | 0.90% | 0.90% | +0.00 pp | n=11 (<20) | 0 / 0 / 33 | 222.2 ms | 233.8 ms |
| hi | 21 (7) | 0.00% | 0.00% | +0.00 pp | n=7 (<20) | 0 / 0 / 21 | 1153.0 ms | 1236.5 ms |
| hinglish | 9 (3) | 0.00% | 0.00% | +0.00 pp | n=3 (<20) | 0 / 0 / 9 | 809.6 ms | 948.7 ms |

# Regression Gate Report (default-advisory-v1)

- Baseline: `20261215T055449Z-bcd9bff-quick-d88b`
- Candidate: `20261215T055620Z-bcd9bff-release-b3ff`
- Overall Status: **WARNING** (exit code `0`)

| Gate | Scope | Status | Observed | Limit |
|---|---|---|---|---|
| crashes_and_failures | all | **PASS** | 0 | <= 0 |
| timeouts | all | **PASS** | 0 | <= 0 |
| script_errors | all | **PASS** | 0 | <= 0 |
| meaning_alterations | all | **PASS** | 0 | <= 0 |
| token_truncations | all | **PASS** | 0 | <= 0 |
| wer_delta_pp | en | **PASS** | +0.00 pp | warn < +1.00 pp, fail < +2.50 pp |
| stop_median_rel_delta | en | **PASS** | +5.2% | warn < +15%, fail < +35% |
| wer_delta_pp | hi | **PASS** | +0.00 pp | warn < +1.00 pp, fail < +2.50 pp |
| stop_median_rel_delta | hi | **PASS** | +7.2% | warn < +15%, fail < +35% |
| wer_delta_pp | hinglish | **PASS** | +0.00 pp | warn < +1.00 pp, fail < +2.50 pp |
| stop_median_rel_delta | hinglish | **WARNING** | +17.2% | warn < +15%, fail < +35% |
| child_max_rss_delta_mib | all | **PASS** | -167.2 MiB | warn < +256 MiB, fail < +512 MiB |
| cpu_util_delta_pct | all | **PASS** | +6.5% | warn < +25%, fail < +50% |

# Regression Gate Report (release-gate-v1)

- Baseline: `20261215T055449Z-bcd9bff-quick-d88b`
- Candidate: `20261215T055620Z-bcd9bff-release-b3ff`
- Overall Status: **NOT_RUN** (exit code `5`)

| Gate | Scope | Status | Observed | Limit |
|---|---|---|---|---|
| crashes_and_failures | all | **PASS** | 0 | <= 0 |
| timeouts | all | **PASS** | 0 | <= 0 |
| script_errors | all | **PASS** | 0 | <= 0 |
| meaning_alterations | all | **PASS** | 0 | <= 0 |
| token_truncations | all | **PASS** | 0 | <= 0 |
| silence_coverage | all | **PASS** | tested=12 false=0 | >= 1 silence check, 0 hallucinations |
| cancel_probe | all | **PASS** | passed | passed (leaked_words == 0) |
| language_coverage | es | **NOT_RUN** | 0 | >= 3 |
| language_coverage | pt | **NOT_RUN** | 0 | >= 3 |
| wer_delta_pp | en | **PASS** | +0.00 pp | warn < +0.75 pp, fail < +2.00 pp |
| stop_median_rel_delta | en | **PASS** | +5.2% | warn < +12%, fail < +25% |
| wer_delta_pp | hi | **PASS** | +0.00 pp | warn < +0.75 pp, fail < +2.00 pp |
| stop_median_rel_delta | hi | **PASS** | +7.2% | warn < +12%, fail < +25% |
| wer_delta_pp | hinglish | **PASS** | +0.00 pp | warn < +0.75 pp, fail < +2.00 pp |
| stop_median_rel_delta | hinglish | **WARNING** | +17.2% | warn < +12%, fail < +25% |
| child_max_rss_delta_mib | all | **PASS** | -167.2 MiB | warn < +192 MiB, fail < +384 MiB |
| cpu_util_delta_pct | all | **PASS** | +6.5% | warn < +20%, fail < +40% |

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
