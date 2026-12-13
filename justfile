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
	echo "Built $APP_DIR (signed: $SIGN_ID)"

# Build dist/Dedub.app and install it into /Applications/Dedub.app
install: bundle
	rm -rf /Applications/Dedub.app
	ditto dist/Dedub.app /Applications/Dedub.app
	@echo "Installed /Applications/Dedub.app"

# Remove build outputs (core binary + swift .build + dist)
clean:
	rm -f {{CORE_BIN}}
	rm -rf mac/.build dist