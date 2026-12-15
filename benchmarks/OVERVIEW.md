# Dedub Engineering & Benchmark Overview (Auto-Generated)

Generated: 2026-12-15T06:36:41Z | Methodology: `methodology-v1` | Scoring: `scoring-v2.1`
Latest Baseline Run: `20261215T055620Z-bcd9bff-release-b3ff` (app `v0.10.0`, commit `bcd9bff`, provenance `verified_clean`, hardware `mac16_9-high-36gb`)

## 1. Active Production Models & Storage Footprint

- `streaming-zipformer-en-20m` (Streaming Zipformer EN 20M): 130.1 MiB disk, min RAM 0 GiB, roles: preview
- `parakeet-tdt-0.6b-v3-int8` (Parakeet TDT 0.6b v3 INT8): 641.3 MiB disk, min RAM 8 GiB, roles: primary_en, primary_european, preview
- `qwen3-asr-0.6b-int8` (Qwen3-ASR 0.6B INT8): 941.3 MiB disk, min RAM 8 GiB, roles: auto_probe, fallback_hi, preview
- `qwen3-asr-1.7b-int8` (Qwen3-ASR 1.7B INT8): 2293.0 MiB disk, min RAM 24 GiB, roles: primary_hi, fallback_hinglish
- `whisper-large-v3-turbo-int8` (Whisper Large v3 Turbo INT8): 989.4 MiB disk, min RAM 8 GiB, roles: primary_hinglish, fallback_commit
- `whisper-small` (Whisper Small): 1282.7 MiB disk, min RAM 0 GiB, roles: fallback_compact, language_identification
- `silero-vad` (Silero VAD): 0.6 MiB disk, min RAM 0 GiB, roles: vad
- Total catalog model storage: **6.13 GiB**

## 2. Latest Measured Accuracy, Latency & Resource Summary

- Cold start: `4950.0 ms` | Initial RSS: `9269.8 MiB` | Child OS Peak RSS: `13651.9 MiB`
- Core binary: `5.26 MiB` | Models on disk: `6.13 GiB`

| Config | Lang | Metric | Eval (Unique) | Norm Error | Norm CER | Stop p50 | Wall p50 | Wall RTF | Mean CPU % |
|---|---|---|---:|---:|---:|---:|---:|---:|---:|
| `cfg-auto-en_hi-auto-unpaced` | en | WER | 33 (11) | 0.90% | 0.16% | 381.4 ms | 384.7 ms | 0.099 | 594.3% |
| `cfg-auto-en_hi-auto-unpaced` | hi | WER | 21 (5) | 7.55% | 6.41% | 880.6 ms | 883.3 ms | 0.330 | 684.3% |
| `cfg-en-auto-unpaced` | en | WER | 33 (11) | 0.90% | 0.16% | 75.3 ms | 95.8 ms | 0.041 | 875.4% |
| `cfg-hi-auto-unpaced` | hi | WER | 21 (5) | 0.00% | 0.00% | 1171.8 ms | 1176.6 ms | 0.255 | 674.5% |
| `cfg-hinglish-auto-unpaced` | hinglish | WER | 9 (3) | 0.00% | 0.00% | 948.7 ms | 950.2 ms | 0.482 | 638.2% |

## 3. Repeated-Session Memory Stability

- Run `20261215T063611Z-bcd9bff-resources-25c9` (`en`, `auto` quality, `10` sessions): Warmup growth `+52.36 MiB`, Post-warmup growth `+0.00 MiB` (`0.00 KiB/session`), Idle delta `+0.00 MiB`, Leak suspected: `false`

## 4. Open Failures & Coverage Gaps

- **[HIGH] FAIL-001** (`missing_beginning`, layer `routing`): Whisper Turbo auto-mode drops opening 3.5s Hinglish phrase before 16s English speech
- **[MEDIUM] FAIL-002** (`memory_growth`, layer `inference`): Upstream sherpa-onnx v2.0.4 Go wrapper comments out SLID result C-free call
- **[HIGH] FAIL-003** (`substitution`, layer `inference`): Long Hinglish controls exhibit 28.9% to 34.7% WER on 70s-90s composite recordings
- **[LOW] FAIL-004** (`insertion_failure`, layer `coverage_gap`): Spanish/Portuguese pack audio fixtures absent and desktop live insertion unverified interactively
- **[HIGH] FAIL-006** (`memory_growth`, layer `inference`): Unresolved 10-session Hinglish RSS growth (+1,450 MiB across iter 1 to iter 10)
- **[HIGH] FAIL-007** (`language_routing_failure`, layer `routing`): Intra-recording English-to-Hindi code-switch fixture hits 40.00% WER under Auto mode
- Registered dataset coverage: en/regression=9, en/stress=2, hi/regression=5, hi/stress=2, hinglish/regression=2, hinglish/stress=1 (`es` and `pt` WAVs missing; physical 8 GB & 16 GB Macs untested)

## 5. Top Measured Bottlenecks & Investigation Candidates

From traced run `20261214T234421Z-2cc51b3-targeted-49fe`:
- [MEASURED] `chunk / qwen3-asr-1.7b`: `3` calls, `4643.5 ms` total decode (`1547.8 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `final / qwen3-asr-1.7b`: `3` calls, `4421.7 ms` total decode (`1473.9 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `chunk / qwen3-asr`: `5` calls, `2385.4 ms` total decode (`477.1 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `chunk / whisper-turbo`: `1` calls, `2009.0 ms` total decode (`2009.0 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `preview / qwen3-asr`: `3` calls, `498.4 ms` total decode (`166.1 ms` avg), `0.0 ms` lock wait, `0` truncations

## 6. Key Experiment Decisions (Do Not Repeat Rejected Paths Without New Evidence)

- `EXP-001` [**ACCEPTED**]: English primary model: Qwen3-ASR 0.6B vs Parakeet TDT 0.6b v3 (Non-generative acoustic transducer prevents semantic hallucination and cuts latency by >2x.)
- `EXP-002` [**ACCEPTED**]: Hindi primary model: Qwen3-ASR 0.6B vs Qwen3-ASR 1.7B INT8 (Materially higher Hindi accuracy with acceptable RAM cost on 24+ GiB systems.)
- `EXP-003` [**ACCEPTED**]: Hinglish primary model: Qwen3-ASR 1.7B vs Whisper Large v3 Turbo (auto) with Qwen3-1.7B fallback (Large accuracy win on everyday mixed Hinglish dictation; open regressions tracked explicitly.)
- `EXP-004` [**REJECTED**]: Global pack hotword prompt injection into Qwen3-ASR (Pulled global hotword injection in v0.9.0; post-ASR Vocabulary + SoundKey matching handles proper nouns without acoustic bias.)
- `EXP-005` [**ACCEPTED**]: Long Hindi tail handling: SplitAtQuietMidpoints re-split vs queuedTailPieces preservation (Resolved critical stabilization latency and truncation regression (FAIL-005).)
- `EXP-006` [**ACCEPTED**]: High-tier Apple Silicon inference threads: 5 vs 7 on M4 Max (10 perf cores) (Better utilizes Apple Silicon performance cores while staying below hyper/E-core thrashing.)
- `EXP-007` [**DEFERRED**]: Compact model policy footprint and latency baseline (simulated on 36 GiB M4 Max) (Preserved as promising resource-optimization evidence while explicitly keeping decision deferred until physical 8 GiB and 16 GiB Apple Silicon Macs are qualified and multilingual compact accuracy is benchmarked.)

Drill down: `just bench-query --failures` | `just bench-query --bottlenecks --run <id>` | `just bench-query --worst 10 --run <id>`
