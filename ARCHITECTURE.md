# dedub — Architecture

*Design doc · December 2026 · This is the blueprint. The repo starts from this document.*

---

## 0. The one-paragraph version

dedub is a phone-first dictation app: hold a button, speak, and polished text appears in whatever app you're in. It runs the heavy lifting in a **Go core** shared by thin Swift/Kotlin shells. It transcribes in **two passes** — a tiny streaming model shows text *while you speak*, then the best model for that language commits the final version when you pause. It picks the best model per language through **language packs** (Parakeet for European languages, Whisper-small for Hindi/Hinglish), sends only genuinely hard clips to a cloud turbo model, and offers a local tiny-LLM cleanup pass as the Pro feature. Five languages ship at launch (English, Spanish, Portuguese, Hindi, Hinglish); every new language is a tested pack, never a code change.

---

## 1. What dedub is

A reverse-engineered clone of Wispr Flow aimed at a specific slice of its market:

- **Phone-first.** Wispr, Superwhisper, FreeFlow, Handy, and Hex are all desktop-or-Mac-centric (or free single-model apps). Nobody owns "the best dictation on your phone, in your language, offline."
- **Best-only quality.** Not "good enough" transcription — the router picks the strongest model per language, and a cloud turbo catches hard clips.
- **$29 one-time Pro.** Against Wispr's $15/mo subscription and Superwhisper's $849 lifetime, with near-zero marginal cost because inference runs on the user's device.

---

## 2. The flow — what happens when someone dictates

```
 ┌─────────────────────────────────────────────────────────────────┐
 │  PHONE APP (thin shell — Swift on iOS, Kotlin on Android)       │
 │  audio capture · UI · text insertion · permissions              │
 └───────────────────────────┬─────────────────────────────────────┘
                             │ gomobile FFI
 ┌───────────────────────────▼─────────────────────────────────────┐
 │  GO CORE                                                        │
 │                                                                  │
 │  ④ LanguagePack Manager ──► which language? which models?        │
 │  ② Streaming Router ──────► live partials  (fast path)           │
 │  ① Engine Manager ────────► model load/warm/evict (RAM budget)   │
 │  ③ Hard-Clip Detector ────► local vs cloud turbo?                │
 │  ⑤ Cleanup Pipeline ──────► punctuation/formatting (Pro, local)  │
 │  ⑥ Eval Harness ──────────► WER/CER gates in CI + on-device      │
 └───────────────────────────┬─────────────────────────────────────┘
                             │
 ┌───────────────────────────▼─────────────────────────────────────┐
 │  RUNTIMES                                                       │
 │  sherpa-onnx (primary: Android/iOS/Go, streaming + Parakeet +    │
 │                Whisper, embedded NPUs, Apache-2.0)               │
 │  whisper.cpp (iOS path: Core ML / Apple Neural Engine, ~3x vs    │
 │                CPU — used where Core ML wins)                    │
 │  Cloud turbo (Groq-class LPU or any OpenAI-compatible API,       │
 │                BYO key — hard clips only)                        │
 └─────────────────────────────────────────────────────────────────┘
```

Step by step:

1. **App opens → models pre-warm.** The engine manager mmaps the active language pack's models into memory in the background (1–3 s on phone flash). The user never waits for a load — this is why the first dictation feels instant.
2. **User holds the mic → audio is captured** and fed to the **streaming model** declared by the language pack. Live partial text appears on screen, updated every ~500 ms chunk. First words land in **under 500 ms**.
3. **User speaks → partials keep flowing.** The streaming model is tiny (20 M params, ~50–100 MB) so it never blocks; the big model is idle.
4. **User pauses or releases → commit pass.** The full utterance goes to the pack's **final model**: Parakeet TDT 0.6b v3 for English/Spanish/Portuguese (and 22 more European languages), Whisper-small for Hindi/Hinglish. The live partials are replaced by the committed text. Sub-second on phone.
5. **Hard-clip detector runs** on every commit: clip shorter than ~1 s, heavy background noise, low decoder confidence, or ambiguous code-switch → flagged. If the user is online and has Pro/BYO key, the clip is re-run on the **cloud turbo** model; otherwise the local result stands.
6. **Cleanup (Pro only).** A local tiny-LLM (1–2 B params, int4) adds punctuation, casing, paragraph breaks, and honors the user's custom vocabulary. Free tier gets raw committed text.
7. **Text is inserted** into the host app. Models stay warm for the next dictation; they evict after ~2–5 min idle or when the app backgrounds.

---

## 3. The speed weapon: two-pass transcription

Nobody combines live streaming with best-per-language commit quality:

| | What the user sees |
|---|---|
| FreeFlow | Nothing while speaking → text ~1 s after they stop (Groq cloud) |
| Handy | Nothing while speaking → batch transcript after release (local Parakeet/Whisper) |
| Hex | Live text — but only with 2 of its ~15 models (Parakeet English, Nemotron); the other 13 are post-hoc |
| Wispr Flow | Live-ish text, but cloud-bound and subscription-gated |
| Superwhisper | Live transcript, desktop-centric, no streaming-native decoder |
| **dedub** | **Live partials from a 20 M streaming model (<500 ms to first words) + best-model commit on pause — for every language** |

The trick is that the two passes use *different* models. The streaming pass optimizes for **latency** (small Zipformer-style transducer, runs continuously, cheap). The commit pass optimizes for **accuracy** (Parakeet TDT 0.6b — RTFx ≈ 3,333, i.e. ~3,333× real-time — or Whisper-small with Core ML/NNAPI). Neither pass compromises: you get instant feedback *and* best-only final quality. This is the architectural reason dedub can be both the fastest-feeling and the most accurate.

For Hindi/Hinglish there is no small streaming transducer yet, so the Hindi pack uses **chunked Whisper-small** for partials (re-runs every ~2 s over the utterance so far) until a better streaming Hindi model ships. The pack format makes this a config decision, not an engine decision.

---

## 4. The six components (Go core)

Everything below lives in Go, compiled once via `gomobile` and shared by both phone shells. Shells contain **only** audio capture, UI, and text insertion — no ML logic, no language logic.

### ① Engine Manager
Owns model lifecycle: which models are loaded, when to warm them, when to evict, and the RAM budget (section 7). Handles mmap of weights so Android's low-memory killer can page memory out without crashing the app. Enforces the rule: **at most one final-model resident at a time** (a bilingual user's second model loads lazily on language switch, with both kept warm only on ≥6 GB devices).

### ② Streaming Router
Feeds microphone audio to the streaming model in ~500 ms chunks, emits partial text, and on pause/stop triggers the commit pass with the final model. Owns the "text appears while you speak" UX.

### ③ Hard-Clip Detector
Scores every commit on duration, noise level, decoder confidence, and code-switch ambiguity. Hard clips → cloud turbo (if online + entitled). This is what keeps quality "best-only" without paying cloud cost for every sentence.

### ④ LanguagePack Manager
Languages are **data, not code**. Each pack is a declarative manifest (section 8) declaring: language → streaming model, final model, boosting dictionary, test fixtures, WER thresholds. Adding a language = adding a pack that passes eval. The 22 extra European languages Parakeet already supports are future packs that point at the same model — free progressive unlocks.

### ⑤ Cleanup Pipeline
Pro feature. Runs a local tiny-LLM (1–2 B params, int4) over committed text: punctuation, casing, formatting, custom-vocabulary honoring. Local-first so it works offline and costs nothing per word — this is the phone-sized answer to Superwhisper's S1-mini.

### ⑥ Eval Harness
Runs the language packs' test fixtures in CI (desktop runtime) and on-device nightly (real phones). A language **ships only when its pack passes** — WER/CER thresholds per language (section 9), including a dedicated Hinglish code-switch test set. This is the fool-proofing: quality is a gate, not a hope.

---

## 5. Models and runtimes

### The models

| Model | Job | Size / RAM | License |
|---|---|---|---|
| **Parakeet TDT 0.6b v3** (NVIDIA NeMo) | Final commit for EN/ES/PT + 22 European languages. FastConformer encoder + TDT decoder; streaming via NeMo chunked inference | 0.6 B params; int8 ≈ 600 MB weights, ~800–900 MB peak | CC-BY-4.0 |
| **Whisper-small** | Final commit for HI/Hinglish (code-switching) | 466 MiB on disk, ~852 MB memory (official whisper.cpp figures) | MIT |
| **Streaming Zipformer (20 M)** | Live partials for European languages | ~50–100 MB | varies per model |
| **Chunked Whisper-small** | Live partials for Hindi/Hinglish (until a streaming Hindi model ships) | same as Whisper-small | MIT |
| **Tiny-LLM, 1–2 B params, int4** | Pro cleanup pass (punctuation, casing, formatting) | ~1–1.5 GB peak | per model choice |
| **Cloud turbo** (Groq-class LPU or any OpenAI-compatible API, BYO key) | Hard clips only | n/a (cloud) | n/a |

Key insight that shapes everything: **the launch languages do not fit in one model.** Parakeet covers EN/ES/PT plus 22 European languages but has *no Hindi*. Whisper-small covers Hindi and Hinglish code-switching but is slower and heavier. So the router picks per language — and the language pack is where that decision is declared.

### The runtimes

| Runtime | Role | Why |
|---|---|---|
| **sherpa-onnx** (k2-fsa, Apache-2.0) | **Primary inference runtime** — runs Parakeet TDT (int8), Whisper, and streaming Zipformer | One C++ runtime covers every model family; official bindings for Android, iOS, **and Go**; streaming + non-streaming; runs on embedded NPUs (RK, Axera, Ascend); pre-built int8 Parakeet models exist. Single integration surface = fewer things to break. |
| **whisper.cpp** (ggml-org) | **iOS path for Whisper-small** | On Apple silicon, Core ML puts the encoder on the Neural Engine — **>3× faster than CPU** (ANEForge goes another ~2×). Used only where Core ML wins; sherpa-onnx everywhere else. |
| **Cloud turbo API** | Hard clips only | Groq-class LPU (~1 s for Whisper V3 Turbo) or any OpenAI-compatible endpoint; BYO key; never the default path. |

### Why a Go core (and not Rust + TypeScript like Hex)

Hex is a desktop app: TypeScript draws the window (webview shell), Rust runs the native heavy part. dedub is phone-first, so its shape is different — thin Swift/Kotlin shells on top of one shared engine, and that engine is Go:

- **The heavy lifting isn't in our language anyway.** Every model inference runs inside sherpa-onnx (C++). The Go core is the conductor — routing, language packs, the streaming pipeline, the eval gate. When the hot loop is C++, Rust's speed advantage sits idle; the conductor needs clarity and concurrency, not cycles.
- **One engine, two phones.** `gomobile` compiles the Go core into a static library both the iOS and Android shells call. sherpa-onnx ships *official Go bindings*, so the unified runtime plugs straight in — no hand-rolled FFI.
- **Goroutines are the two-pass design.** The streaming pass feeds live partials while the commit pass fires on pause — a producer/consumer pipeline, which is the textbook Go use case.
- **One static binary for the gates.** The eval harness and language-pack tooling ship as a single no-dependency binary — run the WER gate in CI or on a laptop.
- **When Rust would win:** if we ever hand-wrote model kernels or a custom decoder and needed every cycle. We don't today — the C++ runtime does the squeezing.

### What we ripped off from where (credits)

- **sherpa-onnx** (github.com/k2-fsa/sherpa-onnx) — the unified phone runtime; its model zoo supplies the int8 Parakeet and streaming Zipformer builds.
- **whisper.cpp** (github.com/ggml-org/whisper.cpp) — the iOS Core ML/ANE path and the quantization + memory figures.
- **Parakeet TDT 0.6b v3** (NVIDIA NeMo) — the European-language commit model.
- **Groq LPU** — the cloud-turbo speed target FreeFlow proved users expect (~1 s).
- **S1-mini** (Superwhisper) — the local-AI-cleanup concept, resized to phone scale.
- **llama.cpp-style int4 quantization** — for the tiny-LLM cleanup pass.

---

## 6. The five speed techniques

1. **Two-pass streaming** (section 3). Fast model live, best model on commit. The closest competitor — Hex — streams with only 2 of its ~15 models (English-focused); dedub streams for **every** language via its language packs.
2. **int8 everywhere, int4 where allowed.** Parakeet int8 (~600 MB) via sherpa-onnx; Whisper quantized via whisper.cpp; tiny-LLM at int4. Quantization is the difference between "fits a 4 GB phone" and "doesn't."
3. **Pre-warm + mmap.** Models load on app open, not on first dictation — the 1–3 s flash read is hidden before it's ever needed. mmap lets the OS page weights out under memory pressure without a crash-reload cycle.
4. **Vocabulary boosting.** The user's personal dictionary (names, jargon, brand terms) is injected as a decoder log-probability bias. Cheap, offline, and a large accuracy win — this is how "wrong transcription" gets fixed without a bigger model.
5. **NPU offload, CPU-first design.** Android NPUs are fragmented (RK, Axera, Ascend, Hexagon...), so the design assumes CPU (NEON/Accelerate) and treats NPU as opportunistic acceleration. iOS gets Core ML/ANE for free via whisper.cpp. Nothing depends on the NPU being present.

**Evidence the numbers work:** whisper.cpp on an iPhone 13 mini encodes a 30 s window of the base model in **1,091 ms CPU-only** (~360 ms with Core ML); on M1-class silicon, small encodes in 685 ms and base in 220 ms. Parakeet TDT runs at **RTFx ≈ 3,333**. A phone dictation commit is sub-second; the streaming pass starts in <500 ms.

---

## 7. RAM budget — the computed answer

### Per-component footprint

| Component | Loaded when | Peak RAM |
|---|---|---|
| Streaming Zipformer (20 M) | While dictation is available | ~50–100 MB |
| Parakeet TDT 0.6b v3 int8 | First EN/ES/PT dictation; kept warm | ~800–900 MB |
| Whisper-small | First HI/Hinglish dictation; kept warm | ~850 MB |
| Tiny-LLM 1–2 B int4 (Pro) | First Pro dictation | ~1–1.5 GB |
| App + OS shell | Always | ~150–250 MB |

### Whole-device scenarios

| Scenario | Peak RAM | Verdict |
|---|---|---|
| Free tier, one language | ~1.0–1.2 GB | Runs on a **3 GB** phone |
| Pro (ASR + cleanup LLM) | ~2.4–2.8 GB | **4 GB** floor, comfortable on **6 GB** |
| Bilingual user, both final models warm | ~1.9 GB models | Only kept on **≥6 GB** devices; otherwise lazy swap |

**So: 3 GB works, 4 GB is the floor, 6 GB is comfortable.** The 4–6 GB figure is right as a *target* — but with three corrections:

1. **RAM is not the binding constraint; latency is.** A 600–900 MB model takes 1–3 s to read from phone flash. If it loaded on demand, the *first* dictation would feel slow — that's the real experience risk, not RAM filling up. Hence pre-warm on app open (technique 3).
2. **"Free it right after" is half right.** Evicting after every session saves RAM but pays the reload cost every single time. Better: **keep-alive** — evict after ~2–5 min idle or on backgrounding, not after each dictation. mmap makes the in-between state free (OS pages out under pressure, no crash).
3. **"RAM only used while transcribing" is almost true** — except the streaming partial model (~50–100 MB) stays warm the whole time dictation is available. That's the price of instant first words, and it's cheap.

---

## 8. Language packs — test-first, no hardcoding

A language pack is a declarative manifest. The engine code never mentions a language; it reads packs.

```yaml
# packs/hinglish.yaml
language: hinglish
display_name: "Hinglish (English + Hindi code-switch)"
streaming_model: whisper-small-chunked   # live partials, re-run every ~2 s
final_model: whisper-small               # commit pass
boosting_dict: dicts/hinglish.txt
test_fixtures:
  - tests/hinglish/code-switch-01.wav    # expect: "mujhe 3 baje call kar-na hai"
  - tests/hinglish/pure-hindi-01.wav
wer_threshold: 0.12
```

```yaml
# packs/spanish.yaml
language: es
display_name: "Español"
streaming_model: streaming-zipformer-en-20M   # (es-specific zipformer when available)
final_model: parakeet-tdt-0.6b-v3             # language-conditioned
boosting_dict: dicts/es.txt
test_fixtures:
  - tests/es/dictation-01.wav
wer_threshold: 0.08
```

**Rule: a language ships only when its pack passes eval.** Launch packs: `en`, `es`, `pt`, `hi`, `hinglish`. Future packs (French, German, Italian, ...) point at the same Parakeet model with a different language tag, dict, and fixtures — adding one is a data change plus a test run, not an engine change.

---

## 9. Eval harness — what makes it fool-proof

- **Fixtures per pack:** recorded WAVs with expected transcripts, committed to the repo.
- **CI:** runs all fixtures against the desktop runtime on every change to engine code or a pack.
- **On-device nightly:** runs fixtures on real phones (low and high end) to catch runtime/backend regressions (Core ML vs CPU, NNAPI quirks).
- **Thresholds:** WER ≤ 8% for EN/ES/PT, ≤ 12% for HI, plus a dedicated **Hinglish code-switch test set** (mixed-language sentences — the hardest case, and the one nobody else serves).
- **Gate:** a pack whose fixtures exceed threshold blocks the release. Quality is enforced by machinery, not by opinion.

---

## 10. Head-to-head: how this structs them

| Competitor | Their strength | dedub's answer |
|---|---|---|
| **Wispr Flow** ($15/mo, 100+ languages, cloud) | Reach, polish, ecosystem | $29 one-time; offline-capable; streaming-native; best-per-language tuning instead of 100-language averaging |
| **Superwhisper** ($849 lifetime, local + S1-mini) | Local AI formatting, BYO keys | Phone-first (they have no phone story); Hindi/Hinglish (they have none); 1/29th the price; same local-cleanup concept at phone scale |
| **FreeFlow** (free OSS, Groq cloud, Mac-only) | ~1 s speed via Groq LPU | Works offline (no Groq dependency, no rug-pull risk); phones not Mac; streaming while speaking (FreeFlow is post-hoc) |
| **Handy** (free OSS, Tauri + whisper.cpp GGML / Parakeet V3, Silero VAD) | Free, cross-platform desktop, strong local models | Phone-first (Handy is desktop-only); streaming while speaking (Handy is post-release batch); language packs + cleanup pass |
| **Hex** (free OSS, Rust, MIT, ~15-model picker, 10.5k stars) | Cross-platform desktop with a huge model menu; streams with 2 models (English-focused); MCP server for power users | Phone-first (Hex has no mobile); a router that picks the best model per language instead of making the user choose; Hindi/Hinglish pack + eval gate; streaming for **all** languages, not 2 models; Pro local cleanup |

---

## 11. Open decisions

- [x] `git init` + scaffold — done Dec 2026: `core/` (Go module, `dedub-core` stdio JSON-lines server, stub transcriber) and `mac/` (SwiftUI menu-bar app + overlay, `CoreBridge` spawns the core). The real engine (sherpa-onnx wiring, streaming router, language packs) replaces the stub next. See section 12.
- [ ] Per-OEM Android NPU strategy (start CPU-first; measure NNAPI on a real device matrix before committing).
- [ ] Hinglish streaming: chunked Whisper-small until a streaming Hindi transducer exists — revisit when sherpa-onnx or NeMo ships one.
- [ ] Tiny-LLM choice for the cleanup pass (1–2 B int4 candidates) — pick on-device eval, not spec sheets.
- [ ] Cloud turbo default provider (Groq-class) and BYO-key UX.

---

## 12. The Mac shell — scaffolded Dec 2026

The Mac app is a **thin SwiftUI shell** over the same Go core the phones will use. One engine, many shells:

```
 ┌────────────────────────────────────────────┐
 │  mac/ — Dedub.app (SwiftUI, macOS 14+)     │
 │  menu-bar item · floating overlay window   │
 │  AVAudioEngine mic tap → JSON over stdio   │
 └──────────────────┬─────────────────────────┘
                    │ spawn + JSON-lines (stdin/stdout)
 ┌──────────────────▼─────────────────────────┐
 │  core/ — dedub-core (Go binary)            │
 │  stub transcriber today, sherpa-onnx next  │
 └────────────────────────────────────────────┘
```

**Protocol (JSON-lines over stdio):**

| Message | Direction | Purpose |
|---|---|---|
| `{"type":"hello"}` → `{"type":"ready"}` | shell → core → shell | handshake; core announces itself alive |
| `{"type":"start"}` | shell → core | begin a dictation session |
| `{"type":"audio","pcm":[…]}` | shell → core | mic frames (float32, mono) while listening |
| `{"type":"stop"}` → `{"type":"final","text":…}` | shell → core → shell | end session; committed transcript |
| `{"type":"error","text":…}` | core → shell | recoverable errors shown in UI |

The same protocol works over gomobile FFI on phones (same Go code, different transport), so the shell never cares where the engine runs.

**Why stdio + spawn instead of linking now:** the core is a separate process today, so it can be restarted, debugged, and swapped (`just smoke` pipes JSON to it directly) while the engine is still stubs. When sherpa-onnx lands, the process boundary stays — it costs microseconds and buys crash isolation. (gomobile static-lib linking comes with the phone apps.)

**UI plan — the steal, and dedub's spin:**

- **raymarch-transcribe** is Swift, the same language as the shell: steal code directly (mic capture, model warm-up, and its `serve` stdin/stdout JSON-lines protocol shape — our protocol mirrors it).
- **Hex** is TypeScript in a webview: steal *design*, not code — layout, motion, spacing, translated into SwiftUI. Native SwiftUI is also the faster choice for an overlay pill: instant pop, native hotkeys, text lands in the focused app with no webview boot.
- **Wispr Flow**: the product spec — hold-to-talk overlay, live text while speaking, text typed into the focused field.

**Overlay design (synthesized Dec 2026, after the full reference study):**

The overlay is a **state-machine capsule**, not a static panel. Three steals, one spin each:

1. **Event-driven state (Hex `dictation/indicator.rs`):** the overlay renders from a state machine — `Hidden → Recording → Transcribing → Completed → Failed → Hidden` — never from booleans. Every transition is an event; the UI derives its appearance from state alone. Time is injected, never read from the clock, so the animation is replayable in tests.
2. **Publisher-owned live text (Hex `dictation/live_text.rs`):** the recording owns a publisher for its live text. When the recording ends — release, short tap, lost mic — dropping the publisher clears the text, so no ending can leave stale text on screen. Watchers are told on every change and never block.
3. **Spring motion (Hex `rune_hud.wgsl` + raymarch `CursorHalo.swift`):** the indicator is a spring-animated dot whose brightness tracks the live mic level, not a static green circle. Raymarch's three visual states map onto dedub's states: recording = calm blue pulse, committing = faster shimmer, done = brief warm confirmation flash, then auto-hide.

**Dedub's spin:**

- **One capsule, not a 520×190 rectangle.** A bottom-of-screen pill that grows with live text and shrinks back on completion.
- **Click-through while idle/listening.** The user never touches the overlay; a hotkey drives everything. It becomes interactive only on completion (copy / dismiss).
- **Auto-dismiss.** Completed holds ~700 ms, Failed ~600 ms, then returns to Hidden (Hex's timings). No "dismiss" button in the happy path.

**Engine wins from the study (to land next):**

- **Trailing-silence padding** before the commit pass (~400 ms of silence appended, Hex `pad_gguf_samples`): the last word never gets clipped by the model's window edge.
- **Filler-word removal** at commit ("um", "uh", "like"): Hex's `filler_words` module and raymarch-transcribe both strip fillers; dedub does it in the commit post-process.
- **Warm mic tap:** keep `AVAudioEngine` running between recordings (raymarch-transcribe `--warm`) so the first word doesn't wait for audio hardware startup.
- **Vocabulary boosting** via a second CTC model (raymarch-transcribe): deferred until the boosting dict ships.

**Build & run:**

```
just core    # builds core/dedub-core
just app     # swift build
just run     # launches the menu-bar app + overlay with the core wired in
just smoke   # pipes JSON through the core from a terminal
```

Next steps in order: land the overlay redesign (state-machine capsule, spring motion, publisher-owned text), engine wins (trailing-silence padding, filler removal, warm mic), global hotkey + text insertion into the focused app, vocabulary boosting, then the phone shells.
