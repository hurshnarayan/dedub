# dedub

Local voice dictation for your pocket and your desk. Hold a button, talk, and polished text appears wherever your cursor is.

Phone-first, offline by default, five languages at launch, $29 once. Same architecture as [Hex](https://github.com/anomalyco/hex): one Go engine, thin shells on top.

## How it works

- hold the shortcut, speak, then let go. Text lands at the cursor.
- a tiny streaming model shows text while you talk (first words in under 500 ms), then the best model for that language commits the final version when you pause.
- everything runs on your device. After the first model download, nothing leaves your machine.
- a router picks the strongest model per language, so you never choose one from a menu.

## What it does

- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/microphone.svg" width="16" alt="microphone"> **Hold to dictate.** Polished text pastes at the cursor in whatever app is focused.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/bolt.svg" width="16" alt="bolt"> **Live text in every language.** Hex streams for 2 of its ~15 models. dedub streams for all of them.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/language.svg" width="16" alt="language"> **Best model per language.** Parakeet for EN/ES/PT, Whisper-small for Hindi and Hinglish, chosen by a router instead of a picker.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/shield-halved.svg" width="16" alt="shield"> **Private by default.** On-device inference, no cloud bill per word, no internet required.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/wand-magic-sparkles.svg" width="16" alt="wand"> **Cleanup pass (Pro).** Punctuation, formatting, and your own vocabulary through a local tiny LLM.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/mobile-screen.svg" width="16" alt="phone"> **Phone-first.** iOS and Android shells over the same Go core. A 3 GB phone runs the free tier.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/flask.svg" width="16" alt="flask"> **Quality gates.** A language ships only when its recorded fixtures pass WER thresholds in CI.
- <img src="https://raw.githubusercontent.com/FortAwesome/Font-Awesome/6.x/svgs/solid/tags.svg" width="16" alt="price tag"> **$29 once.** No subscription and no per-word cloud bill. Wispr costs $180/year; dedub costs $29 total.

## Languages

Five at launch: English, Spanish, Portuguese, Hindi, Hinglish. Each language is a declarative language pack (manifest, recorded fixtures, WER threshold), so adding one is a data change, never an engine change. The 22 additional European languages Parakeet covers are future packs that point at the same model.

## The Mac app

The repo ships a macOS menu-bar app (SwiftUI, macOS 14+) over a Go core that speaks JSON-lines over stdin/stdout (`hello` to `ready`, `start`, `audio`, `stop` to `final`, `error`).

```sh
just core    # build the Go core
just app     # build the Swift app
just run     # run the app with the core wired in
just smoke   # pipe JSON through the core from a terminal
```

The process boundary stays even when sherpa-onnx lands: it costs microseconds and buys crash isolation.

## Roadmap

- wire sherpa-onnx into the core (streaming Zipformer for live partials)
- global hotkey and text insertion into the focused app
- vocabulary boosting for names and jargon
- phone shells over gomobile

## Docs

- [PITCH.md](PITCH.md): the pitch, competitor comparison tables, and pricing math
- [ARCHITECTURE.md](ARCHITECTURE.md): the full technical blueprint
- [competitors.csv](competitors.csv): competitor deep-dive data