# Dedub Benchmarking, Evaluation & Engineering Evidence Guide

Dedub's permanent benchmarking system lives in `benchmarks/` (tracked schemas, manifests, registries, policies, sanitized summaries, failures, and experiments), `core/internal/bench/`, and `core/cmd/dedub-bench/`.

Read [OVERVIEW.md](OVERVIEW.md) first for the current baseline, open failures, bottlenecks, and past experiment decisions without loading raw history into context. Read [METHODOLOGY.md](METHODOLOGY.md) for canonical scoring, latency, provenance, resource, and privacy definitions.

## 1. Quick Start & Context-Efficient Workflow

1. Read the current snapshot:
   `just bench-overview`
2. Inspect open failures, prior experiment decisions, and per-stage decode bottlenecks:
   `just bench-query --failures`
   `just bench-query --experiments`
   `just bench-query --bottlenecks --run <run-id>`
   `just bench-query --worst 10 --run <run-id>`
3. Validate datasets and run a quick or targeted baseline:
   `just bench-validate`
   `just bench-quick`
   `just bench-lang hi`
4. Compare candidate vs baseline and check regression gates:
   `just bench-compare <baseline-run-id> <candidate-run-id>`
   `just bench-regressions <baseline-run-id> <candidate-run-id>`

## 2. Complete Command Reference

### `justfile` recipes

| Command | Purpose |
|---|---|
| `just bench-quick` | Fast developer pass across tracked fixtures |
| `just bench-lang <lang>` | Targeted run for a language (`en`, `hi`, `hinglish`, `auto`, or custom registered tags) |
| `just bench-dataset <dataset>` | Run all configs matching a registered dataset ID (e.g. `robustness-core`) |
| `just bench-full [flags]` | Full evaluation across registered visible datasets |
| `just bench-validate` | Validate manifests, SHA-256 audio/reference checksums, duplicates, and held-out leakage |
| `just bench-resume <run-id>` | Recover stale/killed run, truncate corrupt trailing JSONL bytes, and resume remaining keys |
| `just bench-compare <base> <cand>` | Matched-unit comparison with independent counts, 95% bootstrap CIs, and exact McNemar p-values |
| `just bench-regressions <base> <cand>` | Evaluate regression policy (`policies/default.json` or `--policy benchmarks/policies/release.json`) |
| `just bench-resources [flags]` | Repeated-session memory, heap, `vmmap -summary`, idle CPU, and multi-mode (`--mode all`) stability |
| `just bench-qualify [flags]` | Physical hardware qualification plus optional segregated `simulated-compact-policy` tier |
| `just bench-query [flags]` | Query `--failures`, `--experiments`, `--coverage`, `--bottlenecks`, or `--worst N` |
| `just bench-overview` | Regenerate compact `benchmarks/OVERVIEW.md` from authoritative artifacts |
| `just bench-release [flags]` | Full release pipeline (validate, cancel probe, benchmark, fresh resource stability, compare, gates, private local report; tracked writes require `--publish-summary` / `--publish-reports`) |
| `just bench-publish-reports [flags]` | Publish sanitized tracked reports (`benchmarks/releases/`, `benchmarks/reports/`, `OVERVIEW.md`) cleanly after inference runs finish |
| `just bench-public-report` | Regenerate allowlisted `benchmarks/reports/public/dedub-<version>-report.{json,md}` |
| `just bench-import-stabilization` | Import v0.10.0 stabilization JSONL evidence into `benchmarks/local/imported/` |
| `just bench <subcommand> [flags]` | Direct access to all `dedub-bench` subcommands and flags |

### Additional `dedub-bench` subcommands & key flags

- `dedub-bench run`:
  - `--level quick|targeted|regression|full|release`
  - `--dataset <id>`, `--partition dev|regression|validation|held_out|stress`, `--dataset-root <dir>`
  - `--lang <tag>`, `--allowed <c1,c2>`, `--quality auto|quality|compact`, `--paced`
  - `--reps N`, `--warmup N`, `--shard K/N`, `--limit N`, `--seed N`
  - `--duration-bucket lt_1s|1_5s|5_15s|15_30s|30_60s|60_120s|ge_120s`, `--origin human|synthetic`
  - `--threads N`, `--no-strip-fillers` (benchmark-only overrides gated behind `--metrics` / `--trace`)
  - `--no-metrics` (uninstrumented overhead check), `--trace` (write `traces.jsonl`), `--sample-memory`, `--cancel-probe`, `--dry-run`, `--publish-summary`
- `dedub-bench register-dataset --id <id> --revision v1 --partition dev --visibility private --manifest <relpath> --dataset-root <dir>`
- `dedub-bench cancel-probe`: Verify `start -> audio -> cancel -> start -> silence -> stop` leaks 0 words.
- `dedub-bench desktop-probe [--events-log <path>]`: Inspect live `Dedub` + `dedub-core` RSS via `ps` and parse opt-in `DEDUB_BENCH_EVENTS_LOG` JSONL desktop timing events without replacing `/Applications/Dedub.app`.
- `dedub-bench internal-report --baseline <id> --candidate <id>`: Write sanitized internal report to `benchmarks/reports/internal/`.
- `dedub-bench import-historical`: Import aggregate-only historical summaries for `v0.9.0` and `v0.9.1`.

## 3. Onboarding Large External Datasets (1,000+ Clips per Language)

Keep large or private audio directories strictly outside Git. Never copy private audio or transcripts into tracked directories.

1. Place audio files, optional reference `.txt` files, and a JSONL manifest under an external directory (for example `~/DedubDatasets/hindi-v1/`).
2. Ensure every JSONL line conforms to [SCHEMA.md](SCHEMA.md) (stable `recording_id`, `dataset_id`, `dataset_revision`, `partition`, `visibility: "private"`, relative `audio_relpath`, `audio_sha256`, `reference_sha256`, `duration_s`, `language`, `expected_output_language`, `expected_output_script`, `origin`, `consent_usage`). Unknown demographic/SNR/device metadata must remain `"unknown"` or `null`.
3. Register the external dataset in private `benchmarks/local/datasets/registry.csv` (never tracked):
   `just bench register-dataset --id hi-eval-1k --revision v1 --partition val --visibility private --manifest manifest.jsonl --dataset-root ~/DedubDatasets/hindi-v1`
4. Validate checksums and partition isolation (`held_out` leakage check):
   `DEDUB_DATASET_ROOT=~/DedubDatasets/hindi-v1 just bench validate --dataset hi-eval-1k`
5. Run in bounded sharded batches or reproducible seeds without altering runner memory bounds:
   `just bench run --level full --dataset hi-eval-1k --dataset-root ~/DedubDatasets/hindi-v1 --shard 1/4 --seed 42`
   `just bench run --level full --dataset hi-eval-1k --dataset-root ~/DedubDatasets/hindi-v1 --shard 2/4 --seed 42`
   If interrupted (`SIGINT` or `SIGKILL`), recover and continue via `just bench-resume <run-id>`.

### Empirical Scalability Measurements (`TestScalabilityMemoryProfile`)

Measured on M4 Max using 10,000 synthetic manifest items and 10,000 `results.jsonl` records (`15.38 MB` on disk):
- `StreamManifest`: `+504 B` live heap delta (constant memory manifest scan via `bufio.Scanner`).
- `AggregateRunFromFile`: `+15,480 B` retained heap delta after streaming aggregation (`O(G)` edit accumulators + `O(N)` float64 latency distribution vectors; zero `ResultRecord` transcript or alignment structs retained).
- `RecoverResultsJSONL` (full in-memory slice): `+11,832,512 B` (`~11.28 MiB`, ~764x larger than streaming aggregation).

### Backing Up Local Evidence

`benchmarks/local/` (`runs/`, `imported/`, `qualifications/`, `datasets/`, and local opt-in `desktop_events.jsonl`) holds authoritative private runs and logs and is gitignored. Back up `benchmarks/local/` and `~/DedubDatasets/` via Time Machine or encrypted local disk snapshots. Do not upload private transcripts or audio externally.

## 4. Adding a New Language, Script, Model, or Policy Without Rewriting the Runner

Generic runner, aggregator, comparator, resource profiler, and report code avoids hardcoded language switches:

1. **Dataset & BCP-47 language tag:** Add manifest entries using standard tags (`ja-JP`, `ar-EG`, `fr-CA`, `es-MX`, `ta`, etc.). `BuildPlan` and `RunMultiModeResourceSuite` discover active languages from registered manifests automatically; `languageMatches` matches exact regional tags first and falls back to base primary tags (`es-MX` -> `es`) for `auto` routing probes.
2. **Script & tokenization:** Set `expected_output_script` using standard Unicode script names (`Latin`, `Devanagari`, `Arabic`, `Cyrillic`, `Han`, `Japanese`, `Korean`, `Tamil`, `Thai`, or `+`-separated sets like `Han+Hiragana+Katakana`, or `Mixed`). In `eval`, `auto_script` tokenization splits space-delimited scripts cleanly while automatically segmenting unspaced scripts (Han, Hiragana, Katakana, Thai, Lao, Khmer, Myanmar) into base+mark clusters. Override per item via `"tokenization_strategy": "whitespace" | "char_cluster" | "auto_script"`.
3. **Optional pack & custom model:** Add `packs/<lang>.yaml` and register new models in [models.json](models.json). Arbitrary model entries returned by `dedub-core` in `ResolvedConfig.Models` flow automatically into run provenance and summaries.
4. **Policy thresholds:** Add an entry under `"language_overrides"` in [policies/default.json](policies/default.json) or [policies/release.json](policies/release.json) to configure per-language minimum samples, WER delta bounds, or latency tolerances purely via JSON.

## 5. Resource, Performance & Hardware Observability Matrix

`just bench-resources` accepts repeatable `--audio` paths and cycles through them in order. Use `--full-audio` to keep the recorded duration. The default still replays at most 1.5 seconds per session. Use `--launch-pack` to measure the desktop startup path for the selected mode and Auto language list. The report records the first Stop-to-final measurement before subsequent warmup sessions.

On macOS, `--allocation-stacks` enables `MallocStackLogging=lite` for the benchmark child and saves live `malloc_history` call trees after warmup and after idle. Compare allocation counts and stacks between matching diagnostic runs. Use profiling-free resource runs for startup and memory comparisons and for the strict release gate. Allocation stacks stay in the ignored run directory.

| Metric | Mechanism | Status / Limitations |
|---|---|---|
| CPU utilization & idle CPU | `dedub-core` `ping.stats` (`syscall.Getrusage` user+sys delta + `after_load_idle_2s`) | **Measured** per recording and 2s quiet idle |
| Process RSS & tree RSS | `ps -o pid,ppid,rss` polling & `ru_maxrss` high-water mark | **Measured** (`child_max_rss_bytes` OS peak vs polled RSS) |
| Physical memory footprint & allocator | macOS `vmmap -summary` (dirty + swapped footprint, malloc zone allocs, frag %) | **Measured** in `resources` & `qualify` |
| Go heap, GC, goroutines, page faults | `runtime.ReadMemStats` & `Getrusage` (`minflt`, `majflt`, block I/O) | **Measured** via opt-in `ping.stats` |
| Storage footprint | Binary (`dedub-core`), app bundle, and per-model directory disk walk | **Measured** cleanly |
| Cold / warm startup & Stop-to-final | Monotonic clock around stdio `hello->ready` & `stop->final` | **Measured**; paced vs unpaced kept separate |
| Desktop process tree | `DetectDesktopProcessTree` via `ps` | **Measured** when `Dedub` GUI active, else `unavailable` |
| End-to-end GUI insertion timing | Opt-in `DEDUB_BENCH_EVENTS_LOG` in `DesktopBenchLog.swift` (`CoreBridge`) | **Measured** when launched interactively with env var, else `unavailable` |
| Lower-RAM Mac policies (`8 GiB` / `16 GiB`) | `just bench-qualify` (`--quality compact` flagged `simulated_policy`) | **Simulated** on 36 GiB M4 Max; physical 8/16 GiB hardware **unavailable** here |
| GPU / Neural Engine % & Watts / Battery | Privileged macOS `powermetrics` required (dedub-core uses CPU EP) | **Unavailable** (explicitly never fabricated) |
| Thermal state & swap | `sysctl` swap (`vm.swapusage`) & `NSProcessInfo.thermalState` / `vm.memorystatus` | Swap & pressure **measured**; thermal state unavailable if sensor unsupported |

## 6. Release Workflow & CI Integration

### Running a release evaluation

1. Plan without inference: `just bench-release --dry-run`
2. Execute controlled release suite on clean committed source (keeps tracked files clean so provenance stays `verified_clean`):
   `just bench-release --baseline <verified-baseline-id> --level release --reps 3`
   This validates datasets, runs `cancel-probe`, executes the benchmark suite, runs a fresh paired `RunResourceStability` check on the exact same candidate binary, evaluates `default.json` and `release.json` gates, and writes the private internal report to `benchmarks/local/runs/<cand-id>/release-report.md`.
3. Optionally publish sanitized tracked artifacts after all clean inference runs finish:
   `just bench-publish-reports --candidate <cand-id> --baseline <base-id> --resources <res-id> --publish-summary`
4. Release gates (`benchmarks/policies/release.json`) require `verified_clean` Git provenance, passing `cancel-probe`, `>=1` clean silence check (`0` hallucinations), zero critical defects (`crashes`, `timeouts`, `script_errors`, `meaning_alterations`, `token_truncations`, `missing_speech_failures`, `language_routing_failures`), `abs_group_error_ceiling <= 12.0%`, a fresh `verified_clean` matching `binary_sha256` resource stability report, matched baseline comparability, and required language coverage (`en`, `hi`, `hinglish`, `es`, `pt`). Passing an external resource run via `--resources <run-id>` enforces matching binary SHA-256 provenance (`INCOMPARABLE` otherwise). Missing coverage returns **`NOT_RUN` (exit `5`)**; incompatible baselines or resource provenance mismatches return **`INCOMPARABLE` (exit `4`)**; insufficient counts return **`INSUFFICIENT_DATA` (exit `3`)**.

### Local / CI Runner Exit Codes (`dedub-bench regressions`)

- `0`: `PASS` (or `WARNING` unless `--strict-warnings`)
- `1`: `FAIL` (threshold or critical invariant violated)
- `2`: `WARNING` (with `--strict-warnings`)
- `3`: `INSUFFICIENT_DATA`
- `4`: `INCOMPARABLE` (also triggered for `LIMITED_COMPARABILITY` unless explicitly waived with `--allow-limited-comparability --justification "..."`, which yields `WARNING`)
- `5`: `NOT_RUN`

### Example Local / Self-Hosted macOS Runner Step

```sh
GOPROXY=off just core
just bench-validate
just bench cancel-probe
just bench run --level release --cancel-probe --sample-memory
just bench-regressions --policy benchmarks/policies/release.json <baseline-id> <candidate-id>
GOPROXY=off just test && GOPROXY=off just smoke && GOPROXY=off just eval
```
