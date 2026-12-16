# Dedub — agent rules

All canonical development, build tooling, commit, versioning, documentation, and benchmarking rules live in [AGENTS.md](AGENTS.md).

Before editing transcription, routing, audio processing, cleanup, or performance-critical paths, follow:

- [AGENTS.md](AGENTS.md) for general engineering rules, commit policy, and build-configuration isolation of experimental training and feedback features.
- [RELEASE_POLICY.md](RELEASE_POLICY.md) for the single authoritative changelog (`CHANGELOG.md`), customer release notes (`RELEASE_NOTES.md`), versioning, metric integrity, stable-release exclusion checks (`just verify-stable`), and release-readiness policy.
- [progress.md](progress.md) for current project state and phase continuity.
- [benchmarks/README.md](benchmarks/README.md) for benchmark commands, external datasets, CI gates, and report generation.
- [benchmarks/METHODOLOGY.md](benchmarks/METHODOLOGY.md) for scoring, provenance, resource measurement, comparability, and privacy rules.
