# dedub — build & run commands
# Project rule: everything runs through `just` (no make). `just --list` shows recipes.
set positional-arguments

CORE_BIN := "dedub-core"
CORE_EXP_BIN := "dedub-core-experimental"
VERSION := trim(read("VERSION"))
LDFLAGS := "-X dedub/core/internal/version.Version=" + VERSION

# Print the active semantic version
version:
	@echo "{{VERSION}}"

# Build the Go core binary at ./dedub-core with build-time provenance
core:
	#!/usr/bin/env bash
	set -euo pipefail
	GIT_COMMIT="$(git rev-parse HEAD 2>/dev/null || true)"
	GIT_BRANCH="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
	GIT_DIRTY="false"
	if [ -n "$(git status --porcelain 2>/dev/null)" ]; then GIT_DIRTY="true"; fi
	BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	FULL_LDFLAGS="-X dedub/core/internal/version.Version={{VERSION}} -X dedub/core/internal/version.GitCommit=$GIT_COMMIT -X dedub/core/internal/version.GitBranch=$GIT_BRANCH -X dedub/core/internal/version.GitDirty=$GIT_DIRTY -X dedub/core/internal/version.BuildTime=$BUILD_TIME -X dedub/core/internal/version.BuildConfig=production_default"
	cd core && go build -ldflags "$FULL_LDFLAGS" -o ../{{CORE_BIN}} ./cmd/dedub-core

# Build the experimental Go core binary with -tags experimental enabled
core-experimental:
	#!/usr/bin/env bash
	set -euo pipefail
	GIT_COMMIT="$(git rev-parse HEAD 2>/dev/null || true)"
	GIT_BRANCH="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
	GIT_DIRTY="false"
	if [ -n "$(git status --porcelain 2>/dev/null)" ]; then GIT_DIRTY="true"; fi
	BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	FULL_LDFLAGS="-X dedub/core/internal/version.Version={{VERSION}} -X dedub/core/internal/version.GitCommit=$GIT_COMMIT -X dedub/core/internal/version.GitBranch=$GIT_BRANCH -X dedub/core/internal/version.GitDirty=$GIT_DIRTY -X dedub/core/internal/version.BuildTime=$BUILD_TIME -X dedub/core/internal/version.BuildConfig=experimental"
	cd core && go build -tags experimental -ldflags "$FULL_LDFLAGS" -o ../{{CORE_EXP_BIN}} ./cmd/dedub-core

# Build the Swift macOS app (menu bar + overlay)
app:
	swift build --package-path mac

# Build the core, then launch the app with the core wired in
run: core models
	DEDUB_CORE={{justfile_directory()}}/{{CORE_BIN}} DEDUB_VERSION={{VERSION}} swift run --package-path mac

# Download the transcription models into models/ (gitignored):
# streaming zipformer EN for live partials, whisper small for commit pass,
# silero_vad.onnx for speech gating, plus whisper-turbo & parakeet-v3 on 16GB+ Macs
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
	@POLICY="$(cd core && go run ./cmd/dedub-core -model-policy "${DEDUB_MODEL_QUALITY:-auto}")"; \
	if [ "$POLICY" = "quality" ] || [ "$POLICY" = "quality-hi" ]; then \
		DEDUB_MODEL_QUALITY="${DEDUB_MODEL_QUALITY:-auto}" just models-quality; \
	fi

# Download high-accuracy macOS models (Whisper large-v3-turbo + Parakeet TDT 0.6b v3 + Qwen3-ASR 0.6B)
models-quality:
	#!/usr/bin/env bash
	set -euo pipefail
	mkdir -p models
	POLICY="$(cd core && go run ./cmd/dedub-core -model-policy "${DEDUB_MODEL_QUALITY:-quality}")"
	if [ "$POLICY" = "quality" ] || [ "$POLICY" = "quality-hi" ]; then
		if [ ! -d models/whisper-turbo ]; then
			echo "downloading whisper large-v3-turbo model…"
			curl -fL -o models/whisper-turbo.tar.bz2 https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-whisper-turbo.tar.bz2
			tar xf models/whisper-turbo.tar.bz2 -C models
			mv models/sherpa-onnx-whisper-turbo models/whisper-turbo
			rm models/whisper-turbo.tar.bz2
		fi
		if [ ! -d models/parakeet ]; then
			echo "downloading parakeet TDT 0.6b v3 int8 model…"
			curl -fL -o models/parakeet.tar.bz2 https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8.tar.bz2
			tar xf models/parakeet.tar.bz2 -C models
			mv models/sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8 models/parakeet
			rm models/parakeet.tar.bz2
		fi
		if [ ! -f models/qwen3-asr/decoder.int8.onnx ]; then
			echo "downloading Qwen3-ASR 0.6B int8 multilingual model…"
			mkdir -p models/qwen3-asr/tokenizer
			curl -fL --retry 3 -o models/qwen3-asr/conv_frontend.onnx https://huggingface.co/csukuangfj2/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25/resolve/main/conv_frontend.onnx
			curl -fL --retry 3 -o models/qwen3-asr/encoder.int8.onnx https://huggingface.co/csukuangfj2/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25/resolve/main/encoder.int8.onnx
			curl -fL --retry 3 -o models/qwen3-asr/decoder.int8.onnx https://huggingface.co/csukuangfj2/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25/resolve/main/decoder.int8.onnx
			curl -fL --retry 3 -o models/qwen3-asr/tokenizer/vocab.json https://huggingface.co/csukuangfj2/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25/resolve/main/tokenizer/vocab.json
			curl -fL --retry 3 -o models/qwen3-asr/tokenizer/merges.txt https://huggingface.co/csukuangfj2/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25/resolve/main/tokenizer/merges.txt
			curl -fL --retry 3 -o models/qwen3-asr/tokenizer/tokenizer_config.json https://huggingface.co/csukuangfj2/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25/resolve/main/tokenizer/tokenizer_config.json
		fi
	fi
	if [ "$POLICY" = "quality-hi" ] && [ ! -f models/qwen3-asr-1.7b/decoder.int8.onnx.data ]; then
		echo "downloading Qwen3-ASR 1.7B int8 model for 24GB+ Mac…"
		mkdir -p models/qwen3-asr-1.7b/tokenizer
		BASE="https://huggingface.co/chinayin/sherpa-onnx-qwen3-asr-1.7B-int8/resolve/main"
		for f in conv_frontend.onnx encoder.int8.onnx decoder.int8.onnx decoder.int8.onnx.data tokenizer/config.json tokenizer/generation_config.json tokenizer/merges.txt tokenizer/tokenizer_config.json tokenizer/vocab.json; do
			curl -fL --retry 3 -C - -o "models/qwen3-asr-1.7b/$f" "$BASE/$f"
		done
	fi

# Pipe a JSON-lines session (scripts/smoke.py) through the core and print
# its responses. Exercises the full protocol: hello→ready, streaming
# partials on a tone, the commit pass, the tiny-audio guard (2 samples must
# not segfault), and ping→pong.
smoke: core models
	python3 scripts/smoke.py | ./{{CORE_BIN}}

# Run Go core and Swift desktop unit tests (stable production configuration)
test:
	cd core && go test ./...
	swift test --package-path mac --enable-swift-testing -Xswiftc -F/Library/Developer/CommandLineTools/Library/Developer/Frameworks -Xlinker -F/Library/Developer/CommandLineTools/Library/Developer/Frameworks -Xlinker -rpath -Xlinker /Library/Developer/CommandLineTools/Library/Developer/Frameworks -Xlinker -rpath -Xlinker /Library/Developer/CommandLineTools/Library/Developer/usr/lib

# Run Go core and Swift desktop unit tests in experimental development configuration
test-experimental:
	cd core && go test -tags experimental ./cmd/dedub-core ./...
	swift test --package-path mac --scratch-path mac/.build-experimental --enable-swift-testing -Xswiftc -DDEDUB_EXPERIMENTAL -Xswiftc -F/Library/Developer/CommandLineTools/Library/Developer/Frameworks -Xlinker -F/Library/Developer/CommandLineTools/Library/Developer/Frameworks -Xlinker -rpath -Xlinker /Library/Developer/CommandLineTools/Library/Developer/Frameworks -Xlinker -rpath -Xlinker /Library/Developer/CommandLineTools/Library/Developer/usr/lib

# Verify stable production build excludes all experimental training/feedback features
verify-stable: core
	swift build --package-path mac -c release
	bash scripts/verify_stable_release.sh
	if [ -d dist/Dedub.app ]; then bash scripts/verify_stable_release.sh dist/Dedub.app; fi

# Run language-pack WER/CER evaluation gates against audio fixtures
eval: models
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-eval -packs ../packs -models ../models

# Run permanent benchmark suite CLI (pass subcommands/flags, e.g. just bench run --level quick)
bench *args: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench "$@"

# Fast developer benchmark across core tracked fixtures (en, hi, hinglish, auto)
bench-quick: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench run --level quick

# Full suite benchmark across all registered visible datasets
bench-full *args: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench run --level full "$@"

# Run controlled release benchmark workflow & fresh resource stability (keeps tracked docs clean unless --publish-reports is passed)
bench-release *args: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench release "$@"

# Publish tracked sanitized release/public/overview reports after clean benchmark runs finish
bench-publish-reports *args:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench publish-reports "$@"

# Generate allowlisted public-facing JSON and Markdown benchmark reports
bench-public-report:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench public-report

# Benchmark a single language mode (en, hi, hinglish, auto)
bench-lang lang: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench run --level targeted --lang {{lang}}

# Benchmark a specific registered dataset
bench-dataset dataset: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench run --level targeted --dataset {{dataset}}

# Validate dataset manifests, SHA-256 checksums, duplicates, and partition isolation
bench-validate:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench validate

# Run Smart Cleanup text-only benchmark CLI (e.g. just bench-cleanup validate | run --provider go-deterministic)
bench-cleanup *args:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench cleanup "$@"

# Resume an interrupted or stale benchmark run
bench-resume run_id: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench resume {{run_id}}

# Compare matched recordings between two benchmark runs
bench-compare base cand:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench compare {{base}} {{cand}}

# Regenerate derived summary JSON/CSV from an existing benchmark run
bench-report run_id:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench report {{run_id}}

# Import historical v0.10.0 stabilization evidence into local/imported and releases/
bench-import-stabilization:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench import-stabilization

# Evaluate configurable regression gates between baseline and candidate runs
bench-regressions base cand:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench regressions {{base}} {{cand}}

# Run repeated-session memory, CPU, heap, and vmmap stability suite
bench-resources *args: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench resources "$@"

# Run physical and simulated-policy hardware qualification check
bench-qualify *args: core
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench qualify "$@"

# Run targeted engineering queries (--failures, --experiments, --bottlenecks, --worst)
bench-query *args:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench query "$@"

# Regenerate compact coding-agent overview at benchmarks/OVERVIEW.md
bench-overview:
	cd core && go run -ldflags "{{LDFLAGS}}" ./cmd/dedub-bench overview

# Build a standalone macOS app bundle at dist/Dedub.app
bundle: core models
	#!/usr/bin/env bash
	set -euo pipefail
	swift build --package-path mac -c release
	APP_DIR="dist/Dedub.app"
	CONTENTS="$APP_DIR/Contents"
	BIN_DIR="$(swift build --package-path mac -c release --show-bin-path)"
	SHERPA_MOD="$(cd core && go list -m -f '{{{{.Dir}}' github.com/k2-fsa/sherpa-onnx-go-macos/v2)"
	SHERPA_LIB="$(find "$SHERPA_MOD" -name "libsherpa-onnx-c-api.dylib" | head -n 1 | xargs dirname)"
	rm -rf "$APP_DIR"
	mkdir -p "$CONTENTS/MacOS" "$CONTENTS/Frameworks" "$CONTENTS/Resources"
	cp "$BIN_DIR/Dedub" "$CONTENTS/MacOS/Dedub"
	cp "{{CORE_BIN}}" "$CONTENTS/MacOS/{{CORE_BIN}}"
	chmod 755 "$CONTENTS/MacOS/Dedub" "$CONTENTS/MacOS/{{CORE_BIN}}"
	cp "$SHERPA_LIB/libsherpa-onnx-c-api.dylib" "$CONTENTS/Frameworks/"
	cp "$SHERPA_LIB/libonnxruntime.dylib" "$CONTENTS/Frameworks/"
	chmod 644 "$CONTENTS/Frameworks/"*.dylib
	install_name_tool -add_rpath "@executable_path/../Frameworks" "$CONTENTS/MacOS/{{CORE_BIN}}"
	cp mac/Sources/Dedub/Resources/AppIcon.icns "$CONTENTS/Resources/AppIcon.icns"
	cp mac/Sources/Dedub/Resources/menubarTemplate*.png "$CONTENTS/Resources/"
	cp -R models "$CONTENTS/Resources/models"
	rm -rf "$CONTENTS/Resources/models"/*/test_wavs
	rm -f "$CONTENTS/Resources/models/streaming/"*.int8.onnx \
	      "$CONTENTS/Resources/models/streaming/export-onnx-en-20M.sh"
	if [ -d "$CONTENTS/Resources/models/whisper-turbo" ]; then \
		rm -f "$CONTENTS/Resources/models/whisper/small-encoder.onnx" \
		      "$CONTENTS/Resources/models/whisper/small-decoder.onnx"; \
	fi
	cp -R packs "$CONTENTS/Resources/packs"
	cp -R dicts "$CONTENTS/Resources/dicts"
	cp VERSION "$CONTENTS/Resources/VERSION"
	VER="{{VERSION}}"
	SHORT_VER="${VER#v}"
	cat > "$CONTENTS/Info.plist" <<PLIST
	<?xml version="1.0" encoding="UTF-8"?>
	<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
	<plist version="1.0">
	<dict>
	  <key>CFBundleDevelopmentRegion</key><string>en</string>
	  <key>CFBundleDisplayName</key><string>Dedub</string>
	  <key>CFBundleExecutable</key><string>Dedub</string>
	  <key>CFBundleIconFile</key><string>AppIcon</string>
	  <key>CFBundleIdentifier</key><string>dev.dedub.mac</string>
	  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	  <key>CFBundleName</key><string>Dedub</string>
	  <key>CFBundlePackageType</key><string>APPL</string>
	  <key>CFBundleShortVersionString</key><string>$SHORT_VER</string>
	  <key>CFBundleVersion</key><string>$SHORT_VER</string>
	  <key>LSMinimumSystemVersion</key><string>14.0</string>
	  <key>NSMicrophoneUsageDescription</key><string>Dedub listens while you dictate and transcribes locally on your Mac.</string>
	  <key>NSPrincipalClass</key><string>NSApplication</string>
	</dict>
	</plist>
	PLIST
	SIGN_ID="${DEDUB_SIGN_IDENTITY:-}"
	if [ -z "$SIGN_ID" ]; then
		SIGN_ID="$(security find-identity -v -p codesigning 2>/dev/null | sed -n 's/.*"\(.*\)".*/\1/p' | head -n 1 || true)"
	fi
	if [ -z "$SIGN_ID" ]; then
		SIGN_ID="-"
	fi
	codesign --force --sign "$SIGN_ID" "$CONTENTS/Frameworks/libonnxruntime.dylib"
	codesign --force --sign "$SIGN_ID" "$CONTENTS/Frameworks/libsherpa-onnx-c-api.dylib"
	codesign --force --sign "$SIGN_ID" "$CONTENTS/MacOS/{{CORE_BIN}}"
	codesign --force --deep --sign "$SIGN_ID" "$APP_DIR"
	bash scripts/verify_stable_release.sh "$APP_DIR"
	echo "Built $APP_DIR (signed: $SIGN_ID)"

# Build a standalone experimental macOS app bundle at dist/DedubExperimental.app
# containing offline Smart Cleanup (llama-server + v4b-2b-r16-c900-Q5_K_M.gguf)
# and experimental feedback/training diagnostics without touching dist/Dedub.app or /Applications/Dedub.app.
bundle-experimental: core-experimental models
	#!/usr/bin/env bash
	set -euo pipefail
	LLAMA_BIN_DIR="benchmarks/local/cleanup-models/bin/llama-b13345"
	CLEANUP_GGUF="${DEDUB_EXPERIMENTAL_CLEANUP_MODEL:-benchmarks/local/training/runs/v4b-2b-r16/eval_900/v4b-2b-r16-c900-Q5_K_M.gguf}"
	if [ ! -x "$LLAMA_BIN_DIR/llama-server" ]; then
		echo "error: missing $LLAMA_BIN_DIR/llama-server" >&2
		exit 1
	fi
	if [ ! -f "$CLEANUP_GGUF" ]; then
		echo "error: missing cleanup checkpoint $CLEANUP_GGUF" >&2
		exit 1
	fi
	swift build --package-path mac --scratch-path mac/.build-experimental -c release -Xswiftc -DDEDUB_EXPERIMENTAL
	APP_DIR="dist/DedubExperimental.app"
	CONTENTS="$APP_DIR/Contents"
	BIN_DIR="$(swift build --package-path mac --scratch-path mac/.build-experimental -c release -Xswiftc -DDEDUB_EXPERIMENTAL --show-bin-path)"
	SHERPA_MOD="$(cd core && go list -m -f '{{{{.Dir}}' github.com/k2-fsa/sherpa-onnx-go-macos/v2)"
	SHERPA_LIB="$(find "$SHERPA_MOD" -name "libsherpa-onnx-c-api.dylib" | head -n 1 | xargs dirname)"
	rm -rf "$APP_DIR"
	mkdir -p "$CONTENTS/MacOS" "$CONTENTS/Frameworks" "$CONTENTS/Helpers" "$CONTENTS/Resources"
	cp "$BIN_DIR/Dedub" "$CONTENTS/MacOS/Dedub"
	cp "{{CORE_EXP_BIN}}" "$CONTENTS/MacOS/{{CORE_BIN}}"
	chmod 755 "$CONTENTS/MacOS/Dedub" "$CONTENTS/MacOS/{{CORE_BIN}}"
	cp "$SHERPA_LIB/libsherpa-onnx-c-api.dylib" "$CONTENTS/Frameworks/"
	cp "$SHERPA_LIB/libonnxruntime.dylib" "$CONTENTS/Frameworks/"
	chmod 644 "$CONTENTS/Frameworks/"*.dylib
	install_name_tool -add_rpath "@executable_path/../Frameworks" "$CONTENTS/MacOS/{{CORE_BIN}}"
	cp "$LLAMA_BIN_DIR/llama-server" "$CONTENTS/Helpers/llama-server"
	cp -a "$LLAMA_BIN_DIR/"*.dylib "$CONTENTS/Helpers/"
	chmod 755 "$CONTENTS/Helpers/llama-server"
	chmod 644 "$CONTENTS/Helpers/"*.dylib
	cp mac/Sources/Dedub/Resources/AppIcon.icns "$CONTENTS/Resources/AppIcon.icns"
	cp mac/Sources/Dedub/Resources/menubarTemplate*.png "$CONTENTS/Resources/"
	cp -R models "$CONTENTS/Resources/models"
	rm -rf "$CONTENTS/Resources/models"/*/test_wavs
	rm -f "$CONTENTS/Resources/models/streaming/"*.int8.onnx \
	      "$CONTENTS/Resources/models/streaming/export-onnx-en-20M.sh"
	if [ -d "$CONTENTS/Resources/models/whisper-turbo" ]; then
		rm -f "$CONTENTS/Resources/models/whisper/small-encoder.onnx" \
		      "$CONTENTS/Resources/models/whisper/small-decoder.onnx"
	fi
	mkdir -p "$CONTENTS/Resources/models/cleanup"
	cp "$CLEANUP_GGUF" "$CONTENTS/Resources/models/cleanup/$(basename "$CLEANUP_GGUF")"
	cp -R packs "$CONTENTS/Resources/packs"
	cp -R dicts "$CONTENTS/Resources/dicts"
	cp VERSION "$CONTENTS/Resources/VERSION"
	VER="{{VERSION}}"
	SHORT_VER="${VER#v}"
	cat > "$CONTENTS/Info.plist" <<PLIST
	<?xml version="1.0" encoding="UTF-8"?>
	<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
	<plist version="1.0">
	<dict>
	  <key>CFBundleDevelopmentRegion</key><string>en</string>
	  <key>CFBundleDisplayName</key><string>Dedub Experimental</string>
	  <key>CFBundleExecutable</key><string>Dedub</string>
	  <key>CFBundleIconFile</key><string>AppIcon</string>
	  <key>CFBundleIdentifier</key><string>dev.dedub.mac.experimental</string>
	  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	  <key>CFBundleName</key><string>Dedub Experimental</string>
	  <key>CFBundlePackageType</key><string>APPL</string>
	  <key>CFBundleShortVersionString</key><string>$SHORT_VER</string>
	  <key>CFBundleVersion</key><string>$SHORT_VER</string>
	  <key>LSMinimumSystemVersion</key><string>14.0</string>
	  <key>NSMicrophoneUsageDescription</key><string>Dedub Experimental listens while you dictate and transcribes locally on your Mac.</string>
	  <key>NSPrincipalClass</key><string>NSApplication</string>
	</dict>
	</plist>
	PLIST
	SIGN_ID="${DEDUB_SIGN_IDENTITY:-}"
	if [ -z "$SIGN_ID" ]; then
		SIGN_ID="$(security find-identity -v -p codesigning 2>/dev/null | sed -n 's/.*"\(.*\)".*/\1/p' | head -n 1 || true)"
	fi
	if [ -z "$SIGN_ID" ]; then
		SIGN_ID="-"
	fi
	for lib in "$CONTENTS/Frameworks/"*.dylib "$CONTENTS/Helpers/"*.dylib; do
		codesign --force --sign "$SIGN_ID" "$lib"
	done
	codesign --force --sign "$SIGN_ID" "$CONTENTS/Helpers/llama-server"
	codesign --force --sign "$SIGN_ID" "$CONTENTS/MacOS/{{CORE_BIN}}"
	codesign --force --deep --sign "$SIGN_ID" "$APP_DIR"
	codesign --verify --deep --strict "$APP_DIR"
	echo "Built $APP_DIR (signed: $SIGN_ID, cleanup: $(basename "$CLEANUP_GGUF"))"

# Build dist/Dedub.app and install it into /Applications/Dedub.app
install: bundle
	rm -rf /Applications/Dedub.app
	ditto dist/Dedub.app /Applications/Dedub.app
	@echo "Installed /Applications/Dedub.app"

# Build dist/DedubExperimental.app and install it into /Applications/DedubExperimental.app
# without replacing or modifying /Applications/Dedub.app or user data.
install-experimental: bundle-experimental
	rm -rf /Applications/DedubExperimental.app
	ditto dist/DedubExperimental.app /Applications/DedubExperimental.app
	@echo "Installed /Applications/DedubExperimental.app (preserved /Applications/Dedub.app)"

# Remove build outputs (core binary + swift .build + dist)
clean:
	rm -f {{CORE_BIN}} {{CORE_EXP_BIN}}
	rm -rf mac/.build mac/.build-experimental dist