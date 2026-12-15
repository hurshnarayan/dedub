# Dedub Release Notes

Plain-English product updates for Dedub users. All performance and memory figures are backed by verified local benchmarks.

---

## [Unreleased]

### Highlights

- **No lost opening words or mid-recording switches (`FAIL-001` and `FAIL-007` resolved):** Auto mode no longer locks onto a single language when you start in Hinglish and switch to English, or start in English and switch to Hindi. A mixed English-to-Hindi regression check improved from 40.00% word error rate to 0.00%, and opening Hinglish speech before long English narration improved from 14.55% error to 1.82% (only differing on US vs British spelling of one word) with 100% spoken-word preservation.
- **Zero-error long multi-switch Hinglish (`FAIL-003` resolved) and 32.6% faster Hinglish responses:** Long alternating Hinglish and English dictation dropped from historical 28.9% to 34.7% error rates down to 0.00% on a 52.7-second multi-switch control, while median core finalization after speaking stopped dropped 32.6% (from 906.4 ms to 611.1 ms, and 516.8 ms in real-time paced mode on 20-second code-switched speech).
- **Zero Hindi errors on Auto and sharper Devanagari formatting:** Auto language switching reached 0.00% word error rate across all matched Hindi evaluations (down from 3.77% previously), while natural pauses cut background waiting so 36-second real-time Hindi dictation finalizes in 1.53 seconds after stopping. Normalized Hindi adds automatic chandrabindu, oblique plural, and verb/gender agreement cleanup, lowering errors on our 81.6-second studio Hindi test from 11.64% raw to 8.90% final.
- **Preserved English speed plus smarter numbers, emails, versions, and tech vocabulary:** Fixed English holds 0.90% release error (1.30% on core eval) and ~71 ms median finalization (`-3.4%` faster overall), while spoken versions (`v2.1.0`), decimals (`3.5`), dotted emails (`john.doe@gmail.com`), expanded ML/infrastructure terms (`Kubernetes`, `OpenAI`, `PyTorch`, `ONNX`, `GraphQL`), and everyday phrases (`"What I mean is..."`, `"had had"`) are preserved accurately.
- **Lower peak memory during mixed sessions and steady long-session footprint:** Peak release memory dropped by 419.8 MiB compared with `b8744c2`, English startup stayed at 1.7 seconds (`3.2 GiB`) with 0.03% idle CPU, and 50 consecutive full-audio Hinglish sessions finished with zero memory leak (`leak_suspected = false`).
- **66% shorter startup time for English dictation (from `feature/resource-optimization`):** Dedub starts in 1.7 seconds instead of 5.0 seconds when set to English, loading only what your active language needs instead of loading every speech engine upfront.
- **63% less memory at startup for English dictation:** Initial English startup memory dropped from 8.7 GiB to 3.2 GiB while keeping idle CPU usage near zero (0.01% to 0.03%).
- **59% faster startup and 56% less startup memory for European Auto detection:** When Auto detection is limited to European languages (tested with English and Spanish), startup dropped from 5.6 seconds to 2.3 seconds, initial memory dropped from 8.7 GiB to 3.8 GiB, and memory held flat across 24 consecutive dictations with zero retained language-detection leaks.
- **23% faster Hindi startup:** Hindi startup dropped from 4.5 seconds to 3.5 seconds with 17% less startup memory (8.1 GiB to 6.7 GiB).
- **Steady memory during extended dictation and language switching:** Memory no longer grows in steps across repeated Hinglish dictations (staying flat across 400 consecutive sessions on `b8744c2` and confirmed across 50 full-audio sessions on current code), and switching from Hindi or Auto back to English safely frees unused heavy models.

*Measured on a 36 GiB Apple M4 Max (macOS 26.5.1) driving the local speech core on the uncommitted `feature/transcription-optimization` working tree (`verified_dirty` pending clean commit); interactive GUI end-to-end paste timing, physical 8 GiB and 16 GiB Macs, and Spanish/Portuguese audio fixtures remain pending.*

---

## v0.10.0 (2026-12-15)

- **Dedicated Hinglish and Hindi dictation quality:** Hinglish now keeps English technical words, names, and numbers intact inside Hindi sentences, while Hindi adds improved Devanagari spelling and punctuation normalization and handles long multi-sentence recordings without cutting off mid-thought.
- **More reliable long dictations and live previews:** Long recordings stay bounded during background processing so stopping dictation stays responsive, and live previews no longer stall behind heavy models.
- **Honest paste delivery tracking:** Dedub rechecks window focus before pasting and confirms insertion directly when supported by macOS Accessibility.
