# Dedub Permanent Changelog, Release Notes, and Versioning Policy

This document is the single authoritative policy for maintaining `CHANGELOG.md`, `RELEASE_NOTES.md`, `VERSION`, and release assessments across Dedub. Every AI agent and contributor must follow this policy regardless of session resets, context compaction, or provider switches.

---

## 1. Technical changelog (`CHANGELOG.md`)

- Preserve `CHANGELOG.md` at the repository root along with its complete technical version history. Never silently edit or remove historical version entries.
- Maintain an `[Unreleased]` section at the top of `CHANGELOG.md` as the single technical source of truth for all accepted and verified changes since the last published release.
- Update `[Unreleased]` after every meaningful engineering change, including:
  - New features and capabilities.
  - Bug fixes.
  - Transcription accuracy improvements.
  - Latency improvements.
  - Memory, CPU, and storage optimizations.
  - Reliability and compatibility improvements.
  - Important behavioral or architectural changes.
- Preserve supporting benchmark run IDs, technical explanations, implementation decisions (accepted and relevant rejected experiments), and known limitations.

## 2. Customer-facing release notes (`RELEASE_NOTES.md`)

- Maintain `RELEASE_NOTES.md` at the repository root separately from `CHANGELOG.md`, benchmark reports, and `progress.md`.
- Maintain an `[Unreleased]` section for accepted customer-facing improvements and preserve previous customer-facing releases as versioned entries.
- Write for ordinary customers, not software engineers. Notes must be:
  - Short, professional, and easy to scan.
  - Written in plain English focused on tangible user benefits.
  - Supported by verified benchmark measurements.
  - Free of marketing exaggeration, filler, and unnecessary technical jargon.
- Lead with the most significant verified improvements using clear, measurable headlines where supported (for example, shorter startup time, lower startup memory, faster dictation, or longer-session memory stability).
- Never include implementation details, source file paths, internal model names, or benchmark run IDs in `RELEASE_NOTES.md`. Keep all technical evidence in `CHANGELOG.md` and `benchmarks/`.

## 3. Release recommendation policy

- Do not recommend a customer-facing release after every individual change or commit.
- Recommend a customer-facing release only when one or more of the following conditions are met:
  - A significant new feature is complete and verified.
  - A meaningful improvement in transcription accuracy has been achieved.
  - A substantial performance or resource optimization has been completed.
  - Several smaller improvements collectively provide meaningful customer value.
  - Important reliability, compatibility, or security problems have been resolved.
  - A critical bug requires a timely patch release.
- Internal refactoring, documentation updates, benchmark infrastructure, and routine maintenance should generally accumulate alongside user-facing work unless they independently justify a release.

## 4. Versioning policy (`VERSION`)

Follow Semantic Versioning (`vMAJOR.MINOR.PATCH`) aligned with `core/go.mod`:

- `MAJOR`: Breaking changes to the Go core API, stdio JSON-lines protocol, or language pack schema. For `v2.0.0` and above, append `/vN` to the module path in `core/go.mod`.
- `MINOR`: Significant backwards-compatible features, capabilities, or engine milestones (including `v0.X.0` feature releases prior to `v1.0.0`).
- `PATCH`: Backwards-compatible bug fixes, smaller performance or resource improvements, accuracy tuning, UI polish, and maintenance releases.

When recommending a release, inspect `VERSION` and all accumulated entries in `[Unreleased]`, recommend a version number, and explain the rationale. Never increment `VERSION` autonomously.

## 5. Release readiness criteria

Distinguish clearly among **commit readiness**, **merge readiness**, and **production release readiness**. Before recommending a production release, verify all of the following:

1. All required unit, integration, smoke, and evaluation tests pass.
2. Applicable race-detector and repeated-session stability tests pass.
3. An authoritative `verified_clean` benchmark baseline exists on the target commit.
4. No unacceptable accuracy, latency, or resource regressions exist.
5. Relevant release gates pass (never weaken release gates or hide unresolved issues).
6. Known production-blocking issues are resolved.
7. Required desktop integration and hardware compatibility checks are complete.
8. Customer-facing claims are strictly supported by benchmark evidence.
9. Outstanding limitations are documented honestly.
10. Both `CHANGELOG.md` and `RELEASE_NOTES.md` are up to date.
11. Permanent non-regression checks pass against approved comparable baselines (`benchmarks/policies/non_regression.json`, max 5% median ASR latency regression tolerance on comparable repeated runs alongside absolute latency review, zero unexplained ASR accuracy loss, zero critical semantic failures across numbers, negations, conditions, deadlines, identifiers, and QA non-answering, and separate baselines for raw ASR, standalone cleanup, integrated end-to-end latency, idle memory, active memory, and soak stability). Smart Cleanup cannot become the default until >= 95% overall cleanup acceptance and >= 98% self-correction accuracy are verified.
12. Stable build isolation verification (`just verify-stable` and `scripts/verify_stable_release.sh` against `dist/Dedub.app`) passes cleanly with zero leaked experimental training, feedback, diagnostic, retention, or export code, UI strings, or bundled helpers.

## 6. Metric integrity

- Compare cumulative gains against the last publicly released version using compatible benchmark measurements. Never sum percentages from separate experiments.
- Clearly distinguish:
  - Core transcription latency (`Stop-to-final`) from actual end-to-end desktop insertion latency.
  - Startup memory from idle memory and lifetime peak memory.
  - Language-specific improvements from overall or cross-language results.
  - Physical hardware measurements from simulated hardware policy runs.
  - Small regression suites from representative real-world evaluations.
- Never publish aspirational targets as achieved results, generalize single-language gains to all languages, or include rejected or unverified experiments in customer-facing notes.

## 7. Release candidate assessment

At the end of every meaningful engineering milestone, include a concise release candidate assessment in the final report:

- **Release recommended:** `YES` or `NO`
- **Suggested version:** (if `YES`, or current version / next candidate if `NO`)
- **Reason for recommendation**
- **Most significant customer-facing improvements**
- **Remaining release blockers**
- **Required verification before publication**

If `NO`, continue accumulating improvements under `[Unreleased]` in `CHANGELOG.md` and `RELEASE_NOTES.md`.

## 8. Explicit release authorization

Only prepare a final versioned release after explicit user approval. When authorized:

1. Verify the approved version number.
2. Finalize customer-facing notes in `RELEASE_NOTES.md`.
3. Prepare a concise in-app What's New summary.
4. Prepare GitHub Releases and website announcement content.
5. Update `VERSION` and relevant version references.
6. Move the approved `[Unreleased]` entries into the matching versioned sections of `CHANGELOG.md` and `RELEASE_NOTES.md`.
7. Perform final `verified_clean` release verification.

Never independently commit, push, tag, publish, distribute, or replace the installed application.

## 9. Experimental development feature exclusion (build-configuration gate)

- Local training diagnostics, dataset collection, local audio retention, Good and Bad feedback controls, the post-dictation quick feedback overlay, the correction editor, and the training dataset exporter are experimental development features intended exclusively for internal model improvement.
- None of these development features may ship in public stable releases unless explicitly approved by the user.
- This separation must be enforced at the build-configuration level rather than through disabled-by-default runtime preferences:
  - Stable production builds omit the `-DDEDUB_EXPERIMENTAL` Swift flag and Go `-tags experimental` (`BuildConfig=production_default`), stripping diagnostic collection, audio retention, feedback controls, correction editing, and training dataset export while reusing shared core, insertion, and UI components without maintaining separate codebases.
  - Experimental builds enable `-DDEDUB_EXPERIMENTAL` and `-tags experimental` (`BuildConfig=experimental`) under `just bundle-experimental` (`DedubExperimental.app`).
- Automated verification (`just verify-stable` and `scripts/verify_stable_release.sh`, also run automatically inside `just bundle`) is mandatory before packaging or shipping any stable release.

## 10. Permanent cross-agent enforcement

`AGENTS.md`, `QWEN.md`, `GEMINI.md`, and `CLAUDE.md` explicitly require compliance with this policy. Updating `CHANGELOG.md`, `RELEASE_NOTES.md`, and providing a release candidate assessment are permanent parts of the engineering definition of done.
