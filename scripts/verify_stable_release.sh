#!/usr/bin/env bash
# Verifies that a stable production Dedub build excludes all experimental
# training, diagnostics, audio retention, feedback, and export features.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP_OR_BIN="${1:-}"

if [ -z "$APP_OR_BIN" ]; then
    BIN_DIR="$(swift build --package-path "$ROOT_DIR/mac" -c release --show-bin-path)"
    SWIFT_BIN="$BIN_DIR/Dedub"
    CORE_BIN="$ROOT_DIR/dedub-core"
    BUNDLE_MODE=0
elif [[ "$APP_OR_BIN" == *.app ]]; then
    BUNDLE_MODE=1
    APP_DIR="$APP_OR_BIN"
    SWIFT_BIN="$APP_DIR/Contents/MacOS/Dedub"
    CORE_BIN="$APP_DIR/Contents/MacOS/dedub-core"
else
    BUNDLE_MODE=0
    SWIFT_BIN="$APP_OR_BIN"
    CORE_BIN="$ROOT_DIR/dedub-core"
fi

if [ ! -x "$SWIFT_BIN" ]; then
    echo "FAIL: missing stable Swift binary at $SWIFT_BIN" >&2
    exit 1
fi
if [ ! -x "$CORE_BIN" ]; then
    echo "FAIL: missing stable Go core binary at $CORE_BIN" >&2
    exit 1
fi

echo "Checking Go production build configuration..."
GO_FILES="$(cd "$ROOT_DIR/core" && go list -f '{{.GoFiles}}' ./cmd/dedub-core)"
if [[ "$GO_FILES" != *"diagnostics_stable.go"* ]] || [[ "$GO_FILES" == *"diagnostics_experimental.go"* ]]; then
    echo "FAIL: production Go list unexpected: $GO_FILES" >&2
    exit 1
fi
(cd "$ROOT_DIR/core" && go test ./cmd/dedub-core >/dev/null)

BUILD_INFO="$("$CORE_BIN" -build-info)"
if [[ "$BUILD_INFO" != *'"buildConfig":"production_default"'* ]]; then
    echo "FAIL: core binary buildConfig is not production_default: $BUILD_INFO" >&2
    exit 1
fi

echo "Checking Swift binary ($SWIFT_BIN) for excluded experimental symbols and UI strings..."
FORBIDDEN_PATTERNS=(
    "CleanupDiagnosticLog"
    "TrainingFeedbackExport"
    "QuickFeedbackPrompt"
    "QuickFeedbackVisibility"
    "AudioRetentionPolicy"
    "FeedbackRating"
    "FeedbackCategory"
    "ReviewedTrainingPair"
    "dedub.cleanupDiagnostics"
    "dedub.audioRetentionPolicy"
    "dedub.quickFeedback"
    "cleanup-compare.jsonl"
    "dedub-v5-reviewed"
    "Collect local feedback diagnostics"
    "Local cleanup comparison log"
    "Optional local audio retention"
    "Post-dictation quick feedback"
    "Export Reviewed Training Pairs"
    "Export reviewed ("
    "Intended output"
    "Needs correction"
    "Save local WAV"
    "Approve audio for export"
    "Edit intended text in History"
    "Mark Good"
    "Mark Bad"
)

STRINGS_FILE="$(mktemp)"
trap 'rm -f "$STRINGS_FILE"' EXIT
strings -a "$SWIFT_BIN" > "$STRINGS_FILE"
if command -v nm >/dev/null 2>&1; then
    nm -a "$SWIFT_BIN" 2>/dev/null >> "$STRINGS_FILE" || true
fi

LEAKS=0
for pat in "${FORBIDDEN_PATTERNS[@]}"; do
    if grep -Fiq -- "$pat" "$STRINGS_FILE"; then
        echo "FAIL: forbidden experimental string/symbol found in stable binary: $pat" >&2
        LEAKS=1
    fi
done
if [ "$LEAKS" -ne 0 ]; then
    exit 1
fi

if [ "$BUNDLE_MODE" -eq 1 ]; then
    echo "Checking stable bundle layout and code signature ($APP_DIR)..."
    BUNDLE_ID="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$APP_DIR/Contents/Info.plist" 2>/dev/null || true)"
    BUNDLE_NAME="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleName' "$APP_DIR/Contents/Info.plist" 2>/dev/null || true)"
    if [ "$BUNDLE_ID" != "dev.dedub.mac" ] || [ "$BUNDLE_NAME" != "Dedub" ]; then
        echo "FAIL: unexpected bundle identity id=$BUNDLE_ID name=$BUNDLE_NAME" >&2
        exit 1
    fi
    if [ -e "$APP_DIR/Contents/Helpers/llama-server" ]; then
        echo "FAIL: stable bundle unexpectedly contains Helpers/llama-server" >&2
        exit 1
    fi
    if [ -d "$APP_DIR/Contents/Resources/models/cleanup" ] || find "$APP_DIR" -name "*.gguf" | grep -q .; then
        echo "FAIL: stable bundle unexpectedly contains experimental cleanup GGUF weights" >&2
        exit 1
    fi
    if find "$APP_DIR" \( -name "cleanup-compare*.jsonl" -o -name "diagnostics" \) | grep -q .; then
        echo "FAIL: stable bundle unexpectedly contains diagnostics artifacts" >&2
        exit 1
    fi
    codesign --verify --deep --strict "$APP_DIR"
fi

echo "PASS: stable release check verified clean ($SWIFT_BIN)"
