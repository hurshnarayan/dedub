# dedub — build & run commands
# Project rule: everything runs through `just` (no make). `just --list` shows recipes.

CORE_BIN := "dedub-core"

# Build the Go core binary at ./dedub-core
core:
	cd core && go build -o ../{{CORE_BIN}} ./cmd/dedub-core

# Build the Swift macOS app (menu bar + overlay)
app:
	swift build --package-path mac

# Build the core, then launch the app with the core wired in
run: core
	DEDUB_CORE={{justfile()}}/{{CORE_BIN}} swift run --package-path mac

# Pipe a JSON-lines session through the core from a terminal
smoke: core
	printf '{"type":"hello"}\n{"type":"start"}\n{"type":"audio","pcm":[0.1,0.2]}\n{"type":"stop"}\n' | ./{{CORE_BIN}}

# Remove build outputs (core binary + swift .build)
clean:
	rm -f {{CORE_BIN}}
	rm -rf mac/.build