# Dedub Release Notes

Plain-English product updates for Dedub users. All performance and memory figures are backed by verified local benchmarks.

---

## [Unreleased]

### Highlights

- **66% shorter startup time for English dictation:** Dedub now starts in 1.7 seconds instead of 5.0 seconds when set to English, loading only what your active language needs instead of loading every speech engine upfront.
- **63% less memory at startup for English dictation:** Initial English startup memory dropped from 8.7 GiB to 3.2 GiB while keeping idle CPU usage near zero (0.01% to 0.02%).
- **59% faster startup and 56% less startup memory for European Auto detection:** When Auto detection is limited to European languages (tested with English and Spanish), startup dropped from 5.6 seconds to 2.3 seconds, initial memory dropped from 8.7 GiB to 3.8 GiB, and memory held flat across 24 consecutive dictations with zero retained language-detection leaks.
- **23% faster startup and 11% faster Hindi finalization:** Hindi startup dropped from 4.5 seconds to 3.5 seconds with 17% less startup memory (8.1 GiB to 6.7 GiB), and core Hindi finalization improved by 11%.
- **Steady memory during extended dictation and language switching:** Memory no longer grows in steps across repeated Hinglish dictations (staying flat across 400 consecutive sessions at 25.6% lower physical memory than before), peak memory across mixed-language dictation dropped by 2.4 GiB (17.4%), and switching from Hindi or Auto back to English safely frees unused heavy models.
- **Unchanged transcription accuracy:** Across 117 matched English, Hindi, Hinglish, and English/Hindi Auto evaluations, Dedub produced identical transcripts, accuracy, and language detection, with zero phantom words on silence checks.

*Measured on a 36 GiB Apple M4 Max (macOS 26.5.1) driving the speech core directly; desktop UI and paste timing were not re-measured interactively in this pass. Physical 8 GiB and 16 GiB Macs and Spanish/Portuguese evaluation audio remain pending.*

---

## v0.10.0 (2026-12-15)

- **Dedicated Hinglish and Hindi dictation quality:** Hinglish now keeps English technical words, names, and numbers intact inside Hindi sentences, while Hindi adds improved Devanagari spelling and punctuation normalization and handles long multi-sentence recordings without cutting off mid-thought.
- **More reliable long dictations and live previews:** Long recordings stay bounded during background processing so stopping dictation stays responsive, and live previews no longer stall behind heavy models.
- **Honest paste delivery tracking:** Dedub rechecks window focus before pasting and confirms insertion directly when supported by macOS Accessibility.
