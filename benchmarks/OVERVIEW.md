# Dedub Engineering & Benchmark Overview (Auto-Generated)

Generated: 2026-12-14T23:27:23Z | Methodology: `methodology-v1` | Scoring: `scoring-v2`
Latest Baseline Run: `20261214T232526Z-ef4b5da-quick-3145` (app `v0.10.0`, commit `ef4b5da`, provenance `verified_dirty`, hardware `mac16_9-high-36gb`)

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

- Cold start: `5002.2 ms` | Initial RSS: `9257.7 MiB` | Child OS Peak RSS: `11515.8 MiB`
- Core binary: `5.25 MiB` | Models on disk: `6.13 GiB`

| Config | Lang | Eval (Unique) | Norm WER | Norm CER | Stop p50 | Wall p50 | Wall RTF | Mean CPU % |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| `cfg-auto-en_hi-auto-unpaced` | en | 18 (6) | 0.00% | 0.00% | 234.0 ms | 236.2 ms | 0.131 | 709.5% |
| `cfg-auto-en_hi-auto-unpaced` | hi | 9 (3) | 0.00% | 0.00% | 808.2 ms | 810.5 ms | 0.387 | 684.8% |
| `cfg-en-auto-unpaced` | en | 9 (3) | 1.30% | 0.23% | 153.5 ms | 259.4 ms | 0.044 | 909.4% |
| `cfg-hi-auto-unpaced` | hi | 6 (2) | 0.00% | 0.00% | 829.3 ms | 833.2 ms | 0.252 | 686.3% |
| `cfg-hinglish-auto-unpaced` | hinglish | 6 (2) | 0.00% | 0.00% | 831.1 ms | 832.5 ms | 0.588 | 655.7% |

## 3. Repeated-Session Memory Stability

- Run `20261214T232609Z-ef4b5da-resources-9891` (`en`, `auto` quality, `50` sessions): Warmup growth `+64.92 MiB`, Post-warmup growth `+24.77 MiB` (`634.00 KiB/session`), Idle delta `+0.00 MiB`, Leak suspected: `false`

## 4. Open Failures & Coverage Gaps

- **[HIGH] FAIL-001** (`missing_beginning`, layer `routing`): Whisper Turbo auto-mode drops opening 3.5s Hinglish phrase before 16s English speech
- **[MEDIUM] FAIL-002** (`memory_growth`, layer `inference`): Upstream sherpa-onnx v2.0.4 Go wrapper comments out SLID result C-free call
- **[HIGH] FAIL-003** (`substitution`, layer `inference`): Long Hinglish controls exhibit 28.9% to 34.7% WER on 70s-90s composite recordings
- **[LOW] FAIL-004** (`insertion_failure`, layer `coverage_gap`): Spanish/Portuguese pack audio fixtures absent and desktop live insertion unverified interactively
- Registered dataset coverage: en/regression=9, hi/regression=5, hinglish/regression=2 (`es` and `pt` WAVs missing; physical 8 GB & 16 GB Macs untested)

## 5. Top Measured Bottlenecks & Investigation Candidates

From traced run `20261214T232526Z-ef4b5da-quick-3145`:
- [MEASURED] `final / qwen3-asr-1.7b`: `18` calls, `10637.6 ms` total decode (`591.0 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `final / qwen3-asr`: `27` calls, `6103.6 ms` total decode (`226.1 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `final / whisper-turbo`: `6` calls, `3961.1 ms` total decode (`660.2 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `preview / qwen3-asr`: `14` calls, `2032.0 ms` total decode (`145.1 ms` avg), `0.0 ms` lock wait, `0` truncations
- [MEASURED] `preview / parakeet`: `25` calls, `1393.7 ms` total decode (`55.8 ms` avg), `0.0 ms` lock wait, `0` truncations

## 6. Key Experiment Decisions (Do Not Repeat Rejected Paths Without New Evidence)

- `EXP-001` [**ACCEPTED**]: English primary model: Qwen3-ASR 0.6B vs Parakeet TDT 0.6b v3 (Non-generative acoustic transducer prevents semantic hallucination and cuts latency by >2x.)
- `EXP-002` [**ACCEPTED**]: Hindi primary model: Qwen3-ASR 0.6B vs Qwen3-ASR 1.7B INT8 (Materially higher Hindi accuracy with acceptable RAM cost on 24+ GiB systems.)
- `EXP-003` [**ACCEPTED**]: Hinglish primary model: Qwen3-ASR 1.7B vs Whisper Large v3 Turbo (auto) with Qwen3-1.7B fallback (Large accuracy win on everyday mixed Hinglish dictation; open regressions tracked explicitly.)
- `EXP-004` [**REJECTED**]: Global pack hotword prompt injection into Qwen3-ASR (Pulled global hotword injection in v0.9.0; post-ASR Vocabulary + SoundKey matching handles proper nouns without acoustic bias.)
- `EXP-005` [**ACCEPTED**]: Long Hindi tail handling: SplitAtQuietMidpoints re-split vs queuedTailPieces preservation (Resolved critical stabilization latency and truncation regression (FAIL-005).)
- `EXP-006` [**ACCEPTED**]: High-tier Apple Silicon inference threads: 5 vs 7 on M4 Max (10 perf cores) (Better utilizes Apple Silicon performance cores while staying below hyper/E-core thrashing.)

Drill down: `just bench-query --failures` | `just bench-query --bottlenecks --run <id>` | `just bench-query --worst 10 --run <id>`
