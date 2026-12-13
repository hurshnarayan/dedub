# dedub — progress

> Read this first when resuming work (along with `Agents.md`, `Qwen.md`, `Gemini.md`).
> Last updated: 2026-12-13.

## Completed steps

- [x] Market research & positioning — dedub as a reverse-engineered Wispr Flow clone; direct competitors: superwhisper, Freeflow, Blip; UI references: Hex (TS/Rust webview), raymarch-transcribe (Swift). Deliverables: `competitors.csv`, `PITCH.md`.
- [x] `ARCHITECTURE.md` — 12-section technical blueprint: Go core (Engine / StreamingRouter / LanguagePack / HardClipDetector), two-pass streaming (Zipformer partials <500ms + best-model commit), runtime table, RAM budget, language packs as test-first data, eval harness, open decisions, and §12 Mac shell + stdio JSON-lines protocol.
- [x] Scaffold `core/` — Go module `dedub/core`; `dedub-core` stdio JSON-lines server (hello/start/audio/stop/ping) with a stub transcriber. Builds clean; `just smoke` passes.
- [x] Scaffold `mac/` — SwiftUI menu-bar app (`DedubApp`) + floating overlay (`OverlayView`) + `CoreBridge` (@MainActor) that spawns the Go core, taps the mic via AVAudioEngine (1024-frame chunks), and speaks JSON-lines over stdio. Builds; app launches and stays alive.
- [x] Build tooling — `justfile` (core/app/run/smoke/clean) per project rules; `mise.toml` pins Go; `.gitignore` for build outputs.
- [x] Git — repo initialized on `main`; origin set to https://github.com/hurshnarayan/dedub.git. First commit awaiting user permission.

## Current step

- Nothing in flight. Scaffold complete and verified: Go build ✓, `just smoke` ✓, Swift build ✓, GUI launch ✓.

## Next step

- Replace the stub transcriber in `core/` with the real engine: wire sherpa-onnx (streaming Zipformer for live partials, best-model commit pass) and the two-pass `StreamingRouter` from ARCHITECTURE.md §2.

## Blockers / pending decisions

- First commit + push awaiting user permission (rule: never commit without explicit OK).
- Cloud turbo default provider (Groq-class?) and BYO-key UX — undecided (ARCHITECTURE.md §11).
- Phone shells (gomobile static-lib linking) come after the Mac app is polished.