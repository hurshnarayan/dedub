# dedub — development rules

These rules apply to every AI agent working on this project, across all apps,
services, and components. They are kept identical in `Agents.md`, `Qwen.md`,
and `Gemini.md`.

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
- On resume (including after `/clear` or a context reset), read `Agents.md`,
  `Qwen.md`, `Gemini.md`, and `progress.md` first. Never rely on chat history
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
  (explicitly — but do not commit on their behalf).
- Commit message prefixes: `desktop-app:`, `android-app:`, `swift:`,
  `backend:`, `bug-fix:`, or `feat: <app/category> <description>` — always
  name the app or category the change belongs to.
- Messages must be descriptive: what changed, and what the state was before.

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

## 7. Versioning and changelog

- Follow Semantic Versioning (`vMAJOR.MINOR.PATCH`) and Go module rules (`core/go.mod`):
  - `MAJOR`: breaking changes to the Go core API, stdio JSON-lines protocol, or pack schema. For `v2.0.0` and above, append `/vN` to the module path in `core/go.mod`.
  - `MINOR`: new user-facing features or milestones that stay backwards-compatible (including `v0.X.0` feature builds before `v1.0.0`).
  - `PATCH`: backwards-compatible bug fixes, performance or UI polish, and test or doc updates.
- Keep the single source of truth in **`VERSION`** at the project root (`just` injects it into builds via `-ldflags`).
- Maintain **`CHANGELOG.md`** at the project root for every version and build, written in plain English so normal users understand what was added, what was fixed, and how it behaved before. Always update `VERSION` and `CHANGELOG.md` together.
