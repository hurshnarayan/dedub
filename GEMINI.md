# dedub — development rules

These rules apply to every AI agent working on this project, across all apps,
services, and components. They are kept identical in `AGENTS.md`, `QWEN.md`,
and `GEMINI.md` (with `CLAUDE.md` pointing cleanly to `AGENTS.md`).

## 1. Tooling

- Run all project commands through **`just`** (recipes live in `justfile`).
  No `Makefile`, no `make`.
- Use **Bun** — not npm/pnpm — for any JavaScript/TypeScript packages,
  installs, and scripts.
- Use **mise** for runtime/tool versions and dependency installation
  (`mise.toml` pins them).
- No alternative tooling without explicit approval.

## 2. Progress tracking

- Maintain **`progress.md`** at the project root at all times.
- Update it after every completed step and before starting the next — never
  wait until the end of a feature or session.
- On resume (including after `/clear` or a context reset), read `AGENTS.md`,
  `QWEN.md`, `GEMINI.md`, `CLAUDE.md`, and `progress.md` first. Never rely on chat history
  alone.
- `progress.md` must always track: completed steps, the current step (status
  + implementation details), the next step, and blockers/pending decisions.

## 3. Branches

- A new major feature gets its own Git branch.
- Ask the user before creating or switching branches — never do it unprompted.
- Otherwise work on the current branch.

## 4. Commits

- Never `git commit` or `git push` without explicit user permission.
- At a meaningful milestone, remind the user it is a good point to commit
  (explicitly, but do not commit on their behalf).
- Commit message prefixes: `desktop-app:`, `android-app:`, `swift:`,
  `backend:`, `bug-fix:`, or `feat: <app/category> <description>`, always
  naming the app or category the change belongs to.
- Write commit messages in plain, short, direct English so anyone reading `git log` understands clearly: what changed, what was upgraded or removed (pulled), how it behaved before, and measured accuracy (WER/CER) and latency results when engine or audio changes were benchmarked.

## 5. Author identity

- The only commit author is the default Git config author:
  **Harsh Narayan <harsh.narayan@hotmail.com>**.
- Never add an AI author or `Co-Authored-By` trailer, and never change
  `git config user.name` / `user.email`.

## 6. Icons and prose

- In READMEs, docs, and UI copy, always use real icons from real icon
  libraries (Font Awesome 6, Material Icons, Lucide, or any better fit).
  Never use emoji.
- Reference icons as SVGs from the library's raw URLs, with explicit
  `width` and `alt` attributes. Font Awesome 6 lives at
  `https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/<name>.svg`.
- Write plain prose: no em dashes or en dashes as separators. Use commas,
  colons, and periods instead.

## 7. Versioning, changelog, and architecture docs

- Follow Semantic Versioning (`vMAJOR.MINOR.PATCH`) and Go module rules (`core/go.mod`):
  - `MAJOR`: breaking changes to the Go core API, stdio JSON-lines protocol, or pack schema. For `v2.0.0` and above, append `/vN` to the module path in `core/go.mod`.
  - `MINOR`: new user-facing features or milestones that stay backwards-compatible (including `v0.X.0` feature builds before `v1.0.0`).
  - `PATCH`: backwards-compatible bug fixes, performance or UI polish, and test or doc updates.
- Keep the single source of truth in **`VERSION`** at the project root (`just` injects it into builds via `-ldflags`).
- Always write **`CHANGELOG.md`** and **`ARCHITECTURE.md`** in clear, plain, complete English (turn off shorthand or caveman mode while writing docs and commit messages, then turn it back on for chat replies) so anybody reading them understands without confusion:
  - What changed, when, and how it works now.
  - What model, library, or path was upgraded, replaced, or pulled out.
  - Measured results right now: accuracy (WER/CER, language detection) and latency (ms), plus how it behaved before.
- Always update `VERSION`, `CHANGELOG.md`, and `RELEASE_NOTES.md` together on approved releases, and update `ARCHITECTURE.md` whenever model routing, cleanup stages, or platform architecture changes.
- All changelog maintenance, customer-facing release notes (`RELEASE_NOTES.md`), Semantic Versioning, metric integrity, release recommendation, release readiness, and explicit release authorization rules live in the single authoritative policy at [RELEASE_POLICY.md](RELEASE_POLICY.md). Every agent must follow [RELEASE_POLICY.md](RELEASE_POLICY.md) across all sessions, context resets, and compaction as part of the engineering definition of done.


## 8. Benchmarking and evidence preservation

- Read [benchmarks/METHODOLOGY.md](benchmarks/METHODOLOGY.md) and [benchmarks/README.md](benchmarks/README.md) when modifying transcription, routing, audio processing, cleanup, or performance-critical paths.
- Inspect `benchmarks/OVERVIEW.md` and `just bench-query` (`--failures`, `--experiments`, `--bottlenecks`) before investigating regressions or optimization candidates.
- Back meaningful engine or pipeline changes with appropriate benchmark runs (`just bench-quick`, `just bench-lang`, `just bench-resources`, `just bench-compare`, `just bench-regressions`, or `just bench-release`), and verify dataset integrity with `just bench-validate`.
- Never overwrite historical benchmark runs, never force limited-comparability runs to pass without written justification, never alter production defaults merely to overfit known test fixtures, and never force comparisons across incompatible scoring versions, pacing modes, or hardware classes.
- Keep `.testvoices/`, `/hindi-test1-expected-output.txt`, `benchmarks/local/`, and opt-in `DEDUB_BENCH_EVENTS_LOG` files strictly private and gitignored. Tracked summaries and public reports must use typed allowlisted exports (`VerifyReportPrivacy`) with zero private transcripts, hashes, or local paths.

## 9. Permanent non-regression gates

- Compare every meaningful change to transcription, routing, cleanup, audio processing, or runtime residency against an approved, reproducible baseline using [benchmarks/policies/non_regression.json](benchmarks/policies/non_regression.json) and existing `release.json` / `default.json` policies.
- Maintain separate baselines and metrics for: raw ASR, standalone intelligent cleanup, integrated desktop end-to-end stop-to-insertion latency, idle resource consumption, active resource consumption, and long-duration soak stability.
- Require zero unexplained ASR accuracy regression, zero critical semantic regression (numerical values, negations, conditions, deadlines, identifiers, multi-question preservation, or QA non-answering), and zero unexpected memory or CPU growth.
- Apply an initial maximum 5% median ASR latency regression tolerance on comparable repeated benchmarks (`non-regression-v1`), alongside practical user-perceived responsiveness evaluation where small 20 to 50 ms deltas accompanied by measurable quality or reliability improvements are reviewed transparently rather than hidden. Treat unexplained tail-latency regressions or multi-hundred-millisecond slowdowns as blockers requiring investigation.
- Keep Smart Cleanup strictly opt-in and experimental until both >= 95% overall cleanup acceptance and >= 98% self-correction accuracy targets are verified on blind evaluations. Never weaken existing release gates, hide unresolved regressions, or replace historical baselines with worse measurements.

## 10. Experimental development feature isolation

- Local training diagnostics, dataset collection, local audio retention, Good and Bad feedback controls, the post-dictation quick feedback overlay, the correction editor, and the training dataset exporter are experimental development features intended strictly for internal model improvement.
- None of these development features may appear in public stable releases (`Dedub.app`) unless explicitly approved by the user for a specific release.
- Enforce this boundary at the build-configuration level, not merely via disabled-by-default runtime preferences:
  - Stable production builds (`just core`, `just app`, `just test`, `just bundle`, `just install`) compile without `-tags experimental` (`BuildConfig=production_default`) in Go and without `-DDEDUB_EXPERIMENTAL` in Swift, excluding UI controls, diagnostic collection, audio retention, feedback widgets, correction editing, and training dataset export while keeping shared dictation, history, cleanup, and insertion components reusable in one codebase.
  - Experimental development builds (`just core-experimental`, `just test-experimental`, `just bundle-experimental`, `just install-experimental`) compile Go with `-tags experimental` (`BuildConfig=experimental`) and Swift with `-DDEDUB_EXPERIMENTAL` using isolated build artifacts (`dedub-core-experimental` and `mac/.build-experimental/`).
- Run `just verify-stable` (and automatic `scripts/verify_stable_release.sh` checks inside `just bundle`) on every stable release candidate to confirm zero experimental symbols, UI strings, diagnostic hooks, or experimental cleanup helpers exist in `Dedub.app`.
