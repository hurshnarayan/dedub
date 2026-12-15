package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProfileForTiers(t *testing.T) {
	const gb = uint64(1024 * 1024 * 1024)

	high := ProfileFor(36*gb, 14, 10)
	if high.Tier != TierHigh || high.Threads != 7 || high.ModelProfile != "quality" {
		t.Fatalf("unexpected high profile: %+v", high)
	}

	med := ProfileFor(8*gb, 8, 4)
	if med.Tier != TierMedium || med.Threads != 4 || med.ModelProfile != "balanced" {
		t.Fatalf("unexpected medium profile: %+v", med)
	}

	low := ProfileFor(4*gb, 6, 2)
	if low.Tier != TierCompact || low.Threads != 2 || low.ModelProfile != "compact" {
		t.Fatalf("unexpected compact profile: %+v", low)
	}
}

func TestModelPolicy(t *testing.T) {
	const gib = uint64(1 << 30)
	cases := []struct {
		name     string
		ramBytes uint64
		mode     string
		want     string
	}{
		{"unknown-auto", 0, "auto", "compact"},
		{"unknown-quality", 0, "quality", "compact"},
		{"4gb-auto", 4 * gib, "auto", "compact"},
		{"4gb-quality", 4 * gib, "quality", "compact"},
		{"8gb-auto", 8 * gib, "auto", "compact"},
		{"8gb-quality", 8 * gib, "quality", "quality"},
		{"8gb-compact", 8 * gib, "compact", "compact"},
		{"16gb-auto", 16 * gib, "auto", "quality"},
		{"16gb-quality", 16 * gib, "quality", "quality"},
		{"16gb-compact", 16 * gib, "compact", "compact"},
		{"24gb-auto", 24 * gib, "auto", "quality-hi"},
		{"24gb-quality", 24 * gib, "quality", "quality-hi"},
		{"24gb-compact", 24 * gib, "compact", "compact"},
		{"36gb-auto", 36 * gib, "auto", "quality-hi"},
	}
	for _, tc := range cases {
		hw := HardwareProfile{TotalRAMBytes: tc.ramBytes}
		if got := hw.ModelPolicy(tc.mode); got != tc.want {
			t.Errorf("%s: ModelPolicy(%q) = %q, want %q", tc.name, tc.mode, got, tc.want)
		}
	}
}

func TestResolveWhisperDirRespectsModeAndTier(t *testing.T) {
	const gib = uint64(1 << 30)
	tmp := t.TempDir()
	for _, sub := range []string{"whisper", "whisper-turbo"} {
		dir := filepath.Join(tmp, sub)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"m-tokens.txt", "m-encoder.onnx", "m-decoder.onnx"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	high16 := HardwareProfile{TotalRAMBytes: 16 * gib, Tier: TierHigh, Threads: 5}
	med8 := HardwareProfile{TotalRAMBytes: 8 * gib, Tier: TierMedium, Threads: 4}
	compact4 := HardwareProfile{TotalRAMBytes: 4 * gib, Tier: TierCompact, Threads: 2}
	unknown := HardwareProfile{Tier: TierHigh, Threads: 5}

	if got := ResolveWhisperDir(tmp, "auto", high16); got != filepath.Join(tmp, "whisper-turbo") {
		t.Fatalf("16 GiB auto expected whisper-turbo, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "compact", high16); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("compact mode expected whisper, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "auto", med8); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("8 GiB auto expected whisper, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "quality", med8); got != filepath.Join(tmp, "whisper-turbo") {
		t.Fatalf("8 GiB quality expected whisper-turbo, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "auto", compact4); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("4 GiB auto expected whisper, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "quality", compact4); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("4 GiB quality expected whisper, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "quality", unknown); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("unknown RAM quality expected whisper, got %s", got)
	}
}

func TestResolveParakeetAndQwen3DirRespectPolicy(t *testing.T) {
	const gib = uint64(1 << 30)
	tmp := t.TempDir()
	pk := filepath.Join(tmp, "parakeet")
	if err := os.MkdirAll(pk, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"tokens.txt", "encoder.onnx", "decoder.onnx", "joiner.onnx"} {
		if err := os.WriteFile(filepath.Join(pk, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	q06 := filepath.Join(tmp, "qwen3-asr")
	if err := os.MkdirAll(filepath.Join(q06, "tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(q06, "conv_frontend.onnx"),
		filepath.Join(q06, "encoder.int8.onnx"),
		filepath.Join(q06, "decoder.int8.onnx"),
		filepath.Join(q06, "tokenizer", "vocab.json"),
	} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(q06, "decoder.int8.onnx.data"), []byte("w"), 0o644); err != nil {
		t.Fatal(err)
	}

	med8 := HardwareProfile{TotalRAMBytes: 8 * gib, Tier: TierMedium, Threads: 4}
	high16 := HardwareProfile{TotalRAMBytes: 16 * gib, Tier: TierHigh, Threads: 5}
	compact4 := HardwareProfile{TotalRAMBytes: 4 * gib, Tier: TierCompact, Threads: 2}

	if got := ResolveParakeetDir(tmp, "auto", med8); got != "" {
		t.Fatalf("8 GiB auto should skip parakeet, got %s", got)
	}
	if got := ResolveParakeetDir(tmp, "quality", med8); got != pk {
		t.Fatalf("8 GiB quality expected parakeet, got %s", got)
	}
	if got := ResolveParakeetDir(tmp, "auto", high16); got != pk {
		t.Fatalf("16 GiB auto expected parakeet, got %s", got)
	}
	if got := ResolveQwen3Dir(tmp, "auto", med8); got != "" {
		t.Fatalf("8 GiB auto should skip qwen3-0.6b, got %s", got)
	}
	if got := ResolveQwen3Dir(tmp, "quality", med8); got != q06 {
		t.Fatalf("8 GiB quality expected qwen3-0.6b, got %s", got)
	}
	if got := ResolveQwen3Dir(tmp, "quality", compact4); got != "" {
		t.Fatalf("4 GiB quality should skip qwen3-0.6b, got %s", got)
	}
}

func TestResolveQwen3HiDirAndExternalDataCheck(t *testing.T) {
	const gib = uint64(1 << 30)
	tmp := t.TempDir()
	q17 := filepath.Join(tmp, "qwen3-asr-1.7b")
	tok := filepath.Join(q17, "tokenizer")
	if err := os.MkdirAll(tok, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(q17, "conv_frontend.onnx"),
		filepath.Join(q17, "encoder.int8.onnx"),
		filepath.Join(q17, "decoder.int8.onnx"),
		filepath.Join(tok, "vocab.json"),
	} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	high36 := HardwareProfile{TotalRAMBytes: 36 * gib, Tier: TierHigh, Threads: 5}
	high24 := HardwareProfile{TotalRAMBytes: 24 * gib, Tier: TierHigh, Threads: 5}
	high16 := HardwareProfile{TotalRAMBytes: 16 * gib, Tier: TierHigh, Threads: 4}
	med8 := HardwareProfile{TotalRAMBytes: 8 * gib, Tier: TierMedium, Threads: 4}

	// External-weight wrapper without .data file must NOT resolve.
	if got := ResolveQwen3HiDir(tmp, "auto", high36); got != "" {
		t.Fatalf("expected missing .data to block resolve, got %s", got)
	}
	if err := os.WriteFile(filepath.Join(q17, "decoder.int8.onnx.data"), []byte("weights"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveQwen3HiDir(tmp, "auto", high36); got != q17 {
		t.Fatalf("36 GiB auto expected 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "auto", high24); got != q17 {
		t.Fatalf("24 GiB auto expected 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "compact", high36); got != "" {
		t.Fatalf("compact mode expected empty 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "auto", high16); got != "" {
		t.Fatalf("16 GiB auto expected empty 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "quality", high16); got != "" {
		t.Fatalf("16 GiB quality expected empty 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "quality", med8); got != "" {
		t.Fatalf("8 GiB quality expected empty 1.7B dir, got %s", got)
	}
	if got := stripQwenASRPrefix("language Hindi<asr_text>आज मौसम अच्छा है"); got != "आज मौसम अच्छा है" {
		t.Fatalf("stripQwenASRPrefix failed: %q", got)
	}
}

func TestIdleUnloadDelaysByRAMTier(t *testing.T) {
	const gib = uint64(1 << 30)
	l8, d8 := (HardwareProfile{TotalRAMBytes: 8 * gib}).IdleUnloadDelays()
	l16, d16 := (HardwareProfile{TotalRAMBytes: 16 * gib}).IdleUnloadDelays()
	l36, d36 := (HardwareProfile{TotalRAMBytes: 36 * gib}).IdleUnloadDelays()
	if !(l8 < l16 && l16 < l36 && d8 < d16 && d16 < d36) {
		t.Fatalf("expected shorter idle unload delays on lower-RAM Macs, got 8G=(%s,%s) 16G=(%s,%s) 36G=(%s,%s)",
			l8, d8, l16, d16, l36, d36)
	}
}
