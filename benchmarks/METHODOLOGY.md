# Dedub Benchmarking Methodology

Version: `methodology-v1` (2026-12-15)

This document is the single authoritative specification for Dedub's benchmarking, evaluation, provenance, dataset management, and privacy rules. All benchmark runners and engineering summaries must follow these rules.

## 1. Core Principles

1. **Exercise production code:** Benchmarks must drive the real `dedub-core` executable over its stdio JSON-lines protocol unless an explicit Go in-process mode is documented and labeled separately.
2. **Never overwrite immutable history:** Completed runs are immutable. If a run had a scoring or labeling defect, preserve the original run and create a `correction` record referencing `supersedes_run_id`.
3. **Never fabricate or hide measurements:** Keep unknown metadata explicitly unknown (`""` or `null`). Retain timeouts, crashes, outliers, and warnings. Never omit slow or failed runs from aggregates.
4. **Separate execution conditions:** Never mix paced vs unpaced runs, cold vs warm runs, core Stop-to-final vs desktop end-to-end latency, or physical hardware vs simulated `ModelPolicy` runs.

## 2. Provenance Rules

- An executable's SHA-256 checksum is always recorded alongside build-time metadata (`version`, `git_commit`, `git_dirty`, `build_time`, `build_config`).
- Never attribute a binary to the current working tree's Git commit merely because it was invoked from that directory. If the binary does not carry verifiable build-time Git provenance, label it explicitly (`unverified_source` or `external_binary`).

## 3. Scoring Methodology (`scoring-v2.1`)

Canonical scoring lives in `core/internal/eval/scoring.go` and computes three independent views for every transcript pair:

1. **Strict (NFC):** Unicode NFC normalization, whitespace collapsed to single ASCII spaces; case and all punctuation preserved.
2. **Normalized (NFC):** Unicode NFC normalization, lowercased; preserves letters, digits, Unicode combining marks (`unicode.IsMark`), symbols (`unicode.IsSymbol`), `#@%`, ZWNJ (`\u200c`), ZWJ (`\u200d`), intra-word punctuation (`'`, `’`, `-`, `‐`, `‑`, `.`, `_`, `/`), and intra-number separators (`,`, `:`, `٫`, `٬`). Other punctuation maps to spaces.
3. **Legacy:** Pre-stabilization ASCII-oriented tokenization (treats combining marks as separators). Kept strictly for historical comparison against pre-v0.10.0 numbers.

### Tokenization Units & Error Metric Labels (`scoring-v2.1`)

- **`whitespace` (`WER`):** Space-delimited word tokenization. Mathematically identical to `scoring-v2` on whitespace scripts; historical `scoring-v2` baselines remain `COMPARABLE` with `scoring-v2.1` runs when all evaluated pairs use `whitespace`.
- **`character_cluster` (`CCER`):** Base-character plus combining-mark cluster segmentation (`auto_script` for non-space-delimited scripts: Han, Hiragana, Katakana, Thai, Lao, Khmer, Myanmar, or explicit `char_cluster`). Reported explicitly as **`CCER` (Character-Cluster Error Rate)** and never presented as conventional `WER`.
- **`mixed_cluster_and_word` (`MixedER`):** Recordings mixing space-delimited words and unspaced script clusters. Reported explicitly as **`MixedER`**.
- **Comparability rule:** Comparisons between `scoring-v2` and non-`whitespace` `scoring-v2.1` results, or pairs whose `tokenization_unit` differs between baseline and candidate, are flagged **`INCOMPARABLE`**.

### Rules and Conventions

- **Character counting:** CER counts Unicode code points (`[]rune`), not grapheme clusters, over the normalized/canonical string including single spaces between words.
- **S/I/D decomposition:** Word-level Levenshtein backtrace reports exact `substitutions`, `insertions`, `deletions`, and `exact_matches` where `substitutions + insertions + deletions == word_edits`.
- **Corpus aggregation:** Corpus WER and CER sum `word_edits` over summed `ref_words` (and `char_edits` over summed `ref_chars`). Never average per-recording WER percentages to compute corpus WER.
- **WER > 100%:** When insertions exceed reference length, WER exceeds 1.0 (`100%`). Never report `1.0 - WER` as universal accuracy.
- **Empty references (silence / non-speech):** When `ref_words == 0`, `wer` is `null` (not `0%` or `100%`). Silence recordings report `false_transcription` rate and hallucinated word/character counts separately.
- **Reference types:** Manifests distinguish `verbatim` (and `verbatim_uppercase`) transcripts from `formatted` transcripts.

## 4. Latency Definitions

- `cold_start_ms`: Process spawn + `hello` to `ready` receipt.
- `configure_ms`: In resource runs, the time after the initial `ready` to apply the requested language pack and settings. This includes any models warmed for that pack. Add it to `cold_start_ms` to estimate readiness for the requested pack.
- `first_partial_ms`: `start` sent to first non-empty `partial` received (null if none emitted).
- `wall_ms`: `start` sent to `final` received.
- `stop_to_final_ms`: `stop` sent to `final` received (core finalization latency over stdio; excludes Swift UI, Apple Intelligence cleanup, and OS text insertion).
- `wall_rtf`: `wall_ms / (audio_duration_s * 1000)`.
- `stop_to_final_ratio`: `stop_to_final_ms / (audio_duration_s * 1000)` (kept distinct from processing RTF because background chunks decode during `Feed` in paced mode).

## 5. Memory Measurement Definitions

- `sampled_peak_rss_kib`: Maximum RSS observed by external `ps -o rss=` polling during execution (subject to polling interval).
- `child_max_rss_bytes`: OS-reported `ru_maxrss` upon child exit (actual OS high-water mark for the `dedub-core` process lifetime).
- Resource comparisons match the launch pack, allowed languages, recording order, clip truncation, warmup, and session count. `first_stop_to_final_ms` is the first recording's Stop-to-final measurement before any earlier inference on that process. Compare retained allocation stacks only between matching diagnostic runs. Allocation stack logging changes allocator overhead and does not qualify as strict release resource evidence.

## 6. Dataset Integrity & Partitions

- Supported partitions: `dev`, `regression`, `validation`, `held_out`, `stress`.
- `held_out` datasets must remain isolated from routine tuning and hyperparameter/rule iteration.
- Duplicate audio (`audio_sha256`) and duplicate reference texts (`reference_sha256`) across fixtures or partitions are flagged by `just bench-validate`. Aggregations report `unique_audio_count` alongside `recording_evaluations` so shared fixtures (such as `tests/hi/` and `tests/auto/`) never inflate independent coverage.
- Reference transcripts are never passed into ASR inference, vocabulary boosting, or cleanup during benchmark execution.

## 7. Comparability & Privacy

- Matched comparisons require identical `recording_id`, `audio_sha256`, `reference_sha256`, `scoring_version`, `pacing`, `hardware_class`, and comparable `instrumentation_level`. Newly added recordings are reported separately from the matched subset.
- Private audio, transcripts, alignment positions, filenames, local paths, and machine identifiers stay strictly inside gitignored `benchmarks/local/` (or `.testvoices/`) and never enter tracked files or public reports. Public exports use typed allowlisted Go structures only and are verified by `VerifyReportPrivacy`.

## 8. Regression Gates, Statistical Tests & Language Extensibility (`scoring-v2.1` + `methodology-v1`)

- **Repetition deduplication:** Before paired statistical testing, repeated `(recording_id, config_id)` and duplicate `audio_sha256` evaluations collapse into single independent paired units so repetitions never inflate statistical sample size `n`.
- **Paired confidence intervals & significance tests:** When independent `n >= 20`, comparisons compute deterministic 1,000-resample paired bootstrap 95% confidence intervals on WER delta (percentage points) and Stop-to-final relative latency delta. Exact two-sided McNemar binomial tests run when discordant exact-match flips `>= 6`. Below those counts, tests are omitted cleanly and marked `insufficient_data`.
- **Strict comparability enforcement:** Un-waived `LIMITED_COMPARABILITY` runs (including `none` vs `trace` instrumentation, thread overrides, hardware changes, historical imports, or `unverified_binary` builds) return **`INCOMPARABLE` (exit code `4`)** in regression gates and cannot yield an unconditional `PASS`. Overriding requires `--allow-limited-comparability --justification "..."`, which caps the comparability gate at `WARNING`.
- **Empty-reference silence rules:** Silence and non-speech recordings do not evaluate `LIDCorrect` against non-empty language tags and never report `language_routing_failure` on empty output; any non-empty emitted word on silence always flags `hallucination` and increments `SilenceFalseTranscriptions`.
- **Script-aware WER tokenization:** In default `auto_script` mode, space-delimited scripts tokenize identically to `strings.Fields`, while unspaced scripts (`Han`, `Hiragana`, `Katakana`, `Thai`, `Lao`, `Khmer`, `Myanmar`) segment into base-plus-combining-mark clusters so mixed and non-space-delimited languages score accurately without code changes.
