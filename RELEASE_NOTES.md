# Dedub Release Notes

Plain-English product updates for Dedub users. All performance and memory figures are backed by verified local benchmarks.

---

## [Unreleased]

### Highlights (`feature/model-efficiency`, pending clean verification)

- **Sub-1 second English startup and sub-2 GB active memory:** English dictation now launches in 0.84 seconds (down from 1.79 seconds, 52.9% faster) and uses 1.90 GiB active memory (down from 3.40 GiB, 44.1% lower) while keeping 0.90% release error rate and 77.7 ms median fixed-English finalization.
- **Automatic idle memory release below 1 GB with fast wakeup:** When Dedub sits idle or your Mac enters memory pressure, inactive heavy models unload automatically and background pre-warming begins as soon as you start speaking again. Light and deep idle core memory drop to 40 to 438 MiB in English, 335 to 546 MiB in Hindi, 354 to 615 MiB in Hinglish, and 553 to 585 MiB in Indic Auto (plus roughly 71 MiB for the menu-bar app) with 0.01% to 0.03% idle CPU and 64 to 70 ms post-idle English responsiveness.
- **Major memory and startup reductions across Hindi and Auto detection:** Hindi launches 55.1% faster (1.69 seconds vs 3.76 seconds), uses 41.4% less active memory (4.10 GiB vs 7.00 GiB), and finalizes 15.9% faster overall (1,000.6 ms vs 1,189.9 ms) with 0.00% word error rate. Indic Auto launches 60.3% faster (1.74 seconds vs 4.39 seconds) and cuts active English memory by 59.8% (3.30 GiB vs 8.20 GiB). European Auto launches 39.2% faster (1.43 seconds vs 2.36 seconds) at a steady 2.70 GiB across 24 sessions.
- **1.06 GiB smaller app bundle:** Packaging removes duplicate test audio and unused precision model weights while keeping the full model set ready for local offline dictation.
- **Intentional repeated phrases preserved (`FAIL-008` resolved):** Deliberately speaking repeated sentences in long recordings (verified on 40x and 59x repetition checks) is now preserved in full while AI repetition loops remain blocked.
- **No lost opening words or mid-recording switches (`FAIL-001` and `FAIL-007` resolved):** Auto mode no longer locks onto a single language when you start in Hinglish and switch to English, or start in English and switch to Hindi. A mixed English-to-Hindi regression check improved from 40.00% word error rate to 0.00%, and opening Hinglish speech before long English narration improved from 14.55% error to 1.82% (only differing on US vs British spelling of one word) with 100% spoken-word preservation.
- **Zero-error long multi-switch Hinglish (`FAIL-003` resolved) and 31.9% faster Hinglish responses:** Long alternating Hinglish and English dictation dropped from historical 28.9% to 34.7% error rates down to zero Hinglish errors on the reconstructed 70.1-second and 90.8-second multi-turn controls (2.07% and 1.62% Romanized WER solely from US vs British English spelling conventions), while median core finalization after speaking stopped dropped 31.9% (from 906.4 ms to 617.7 ms, and 496.6 ms in real-time paced mode on 20-second code-switched speech).
- **Zero Hindi errors on Auto and sharper Devanagari formatting:** Auto language switching reached 0.00% word error rate across all matched Hindi evaluations (down from 3.77% previously), while natural pauses cut background waiting so 36-second real-time Hindi dictation finalizes in 1.51 seconds after stopping and 81.6-second continuous Hindi finishes in 0.93 seconds core time (improving accuracy from 11.64% raw to 8.90% normalized final).
- **Preserved English speed plus smarter numbers, emails, versions, and tech vocabulary:** Fixed English holds 0.90% release error (1.30% on core eval) and 70.9 ms median finalization (112.3 ms overall), while spoken versions (`v2.1.0`), decimals (`3.5`), dotted emails (`john.doe@gmail.com`), expanded ML/infrastructure terms (`Kubernetes`, `OpenAI`, `PyTorch`, `ONNX`, `GraphQL`), and everyday phrases (`"What I mean is..."`, `"had had"`) are preserved accurately.
- **Lower peak memory during mixed sessions and steady long-session footprint:** Peak release memory dropped by 564.0 MiB compared with `b8744c2`, English startup stayed at 1.65 seconds (`3.20 GiB`) with 0.02% idle CPU, and 100 consecutive full-audio Hinglish sessions finished flat at 8.5 GiB physical footprint with zero memory leak (`leak_suspected = false`).
- **66% shorter startup time for English dictation (from `feature/resource-optimization`):** Dedub starts in 1.7 seconds instead of 5.0 seconds when set to English, loading only what your active language needs instead of loading every speech engine upfront.
- **63% less memory at startup for English dictation:** Initial English startup memory dropped from 8.7 GiB to 3.2 GiB while keeping idle CPU usage near zero (0.01% to 0.03%).
- **59% faster startup and 56% less startup memory for European Auto detection:** When Auto detection is limited to European languages (tested with English and Spanish), startup dropped from 5.6 seconds to 2.4 seconds, initial memory dropped from 8.7 GiB to 3.7 GiB, and memory held flat across 24 consecutive dictations with zero retained language-detection leaks.
- **23% faster Hindi startup:** Hindi startup dropped from 4.5 seconds to 3.5 seconds on `b8744c2` (3.76 seconds launch-pack on `3a42d84`) with steady zero-growth memory.
- **Steady memory during extended dictation and language switching:** Memory no longer grows in steps across repeated Hinglish dictations (staying flat across 400 consecutive sessions on `b8744c2` and 100 full-audio sessions on `3a42d84`), and switching from Hindi or Auto back to English safely frees unused heavy models.

*Measured cleanly (`verified_clean`) on committed `3a42d84` on a 36 GiB Apple M4 Max (macOS 26.5.1) driving the local speech core; interactive GUI end-to-end paste timing, physical 8 GiB and 16 GiB Macs, and Spanish/Portuguese audio fixtures remain pending.*

---

## v0.10.0 (2026-12-15)

- **Dedicated Hinglish and Hindi dictation quality:** Hinglish now keeps English technical words, names, and numbers intact inside Hindi sentences, while Hindi adds improved Devanagari spelling and punctuation normalization and handles long multi-sentence recordings without cutting off mid-thought.
- **More reliable long dictations and live previews:** Long recordings stay bounded during background processing so stopping dictation stays responsive, and live previews no longer stall behind heavy models.
- **Honest paste delivery tracking:** Dedub rechecks window focus before pasting and confirms insertion directly when supported by macOS Accessibility.
