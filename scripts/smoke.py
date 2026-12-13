#!/usr/bin/env python3
"""Emit a JSON-lines smoke-test session for dedub-core on stdout.

Exercises the full protocol:
  hello                     -> ready (loads both engines)
  start + audio + stop      -> live partials from the streaming Zipformer,
                               then the Whisper commit pass on stop
  start + 2 samples + stop  -> tiny-audio guard: must not segfault Whisper
  ping                      -> pong

Runs via `just smoke`, which pipes this into ./dedub-core and prints the
core's responses. Kept as a file (not a justfile heredoc) because just
executes each recipe line in its own sh -c shell.
"""

import json
import math

RATE = 16000


def tone(freq: float, seconds: float) -> list[float]:
    n = int(RATE * seconds)
    return [round(0.2 * math.sin(2 * math.pi * freq * i / RATE), 4) for i in range(n)]


def main() -> None:
    pcm = tone(440, 0.25)  # 0.25s of an A4 tone, split into two chunks
    session = [
        {"type": "hello"},
        {"type": "start"},
        {"type": "audio", "pcm": pcm[:1600]},
        {"type": "audio", "pcm": pcm[1600:]},
        {"type": "stop"},
        # tiny-audio guard: 2 samples must never reach the Whisper encoder
        {"type": "start"},
        {"type": "audio", "pcm": [0.1, 0.2]},
        {"type": "stop"},
        {"type": "ping"},
    ]
    print("\n".join(json.dumps(m) for m in session))


if __name__ == "__main__":
    main()