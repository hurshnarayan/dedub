# dedub — build & run commands
# Project rule: everything runs through `just` (no make). `just --list` shows recipes.

CORE_BIN := "dedub-core"
VERSION := trim(read("VERSION"))
LDFLAGS := "-X dedub/core/internal/version.Version=" + VERSION

# Print the active semantic version
version:
	@echo "{{VERSION}}"

# Build the Go core binary at ./dedub-core
core:
	cd core && go build -ldflags "{{LDFLAGS}}" -o ../{{CORE_BIN}} ./cmd/dedub-core

# Build the Swift macOS app (menu bar + overlay)
app:
	swift build --package-path mac

# Build the core, then launch the app with the core wired in
run: core models
	DEDUB_CORE={{justfile_directory()}}/{{CORE_BIN}} DEDUB_VERSION={{VERSION}} swift run --package-path mac

# Download the transcription models into models/ (gitignored):
# streaming zipformer EN for live partials, whisper small for commit pass,
# and silero_vad.onnx for speech gating and edge trimming
models:
	mkdir -p models
	@if [ ! -d models/streaming ]; then \
		echo "downloading streaming zipformer model…"; \
		curl -fL -o models/streaming.tar.bz2 https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-streaming-zipformer-en-20M-2023-02-17.tar.bz2; \
		tar xf models/streaming.tar.bz2 -C models; \
		mv models/sherpa-onnx-streaming-zipformer-en-20M-2023-02-17 models/streaming; \
		rm models/streaming.tar.bz2; \
	fi
	@if [ ! -d models/whisper ]; then \
		echo "downloading whisper small model…"; \
		curl -fL -o models/whisper.tar.bz2 https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-whisper-small.tar.bz2; \
		tar xf models/whisper.tar.bz2 -C models; \
		mv models/sherpa-onnx-whisper-small models/whisper; \
		rm models/whisper.tar.bz2; \
	fi
	@if [ ! -f models/vad/silero_vad.onnx ]; then \
		echo "downloading silero VAD model…"; \
		mkdir -p models/vad; \
		curl -fL -o models/vad/silero_vad.onnx https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.onnx; \
	fi

# Pipe a JSON-lines session (scripts/smoke.py) through the core and print
# its responses. Exercises the full protocol: hello→ready, streaming
# partials on a tone, the commit pass, the tiny-audio guard (2 samples must
# not segfault), and ping→pong.
smoke: core models
	python3 scripts/smoke.py | ./{{CORE_BIN}}

# Run Go core unit tests
test:
	cd core && go test ./...

# Run language-pack WER/CER evaluation gates against audio fixtures
eval: models
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-eval -packs ../packs -models ../models

# Remove build outputs (core binary + swift .build)
clean:
	rm -f {{CORE_BIN}}
	rm -rf mac/.build