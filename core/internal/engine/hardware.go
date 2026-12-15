package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	TierHigh    = "high"
	TierMedium  = "medium"
	TierCompact = "compact"
)

// HardwareProfile describes host memory and CPU capacity so dedub scales
// inference threads and selects heavier or lighter local models automatically.
type HardwareProfile struct {
	TotalRAMBytes uint64 `json:"totalRamBytes"`
	LogicalCPUs   int    `json:"logicalCpus"`
	PerfCPUs      int    `json:"perfCpus"`
	Tier          string `json:"tier"`
	Threads       int    `json:"threads"`
	ModelProfile  string `json:"modelProfile"`
}

// DetectHardware inspects host RAM and CPU cores (with darwin sysctl support
// for Apple Silicon performance core counts) and computes the active tier.
func DetectHardware() HardwareProfile {
	ram := detectRAMBytes()
	logical := runtime.NumCPU()
	perf := detectPerfCPUs(logical)
	return ProfileFor(ram, logical, perf)
}

// ProfileFor computes the HardwareProfile from raw RAM and CPU counts.
func ProfileFor(ramBytes uint64, logicalCPUs, perfCPUs int) HardwareProfile {
	if logicalCPUs < 1 {
		logicalCPUs = 1
	}
	if perfCPUs < 1 {
		perfCPUs = logicalCPUs
	}

	const gb = uint64(1024 * 1024 * 1024)
	tier := TierCompact
	modelProfile := "compact"
	threads := 2

	switch {
	case ramBytes >= 16*gb || (ramBytes == 0 && logicalCPUs >= 10):
		tier = TierHigh
		modelProfile = "quality"
		threads = (perfCPUs * 3) / 4
		if threads < 4 {
			threads = 4
		}
		if threads > 8 {
			threads = 8
		}
	case ramBytes >= 8*gb || (ramBytes == 0 && logicalCPUs >= 6):
		tier = TierMedium
		modelProfile = "balanced"
		threads = logicalCPUs / 2
		if threads < 2 {
			threads = 2
		}
		if threads > 4 {
			threads = 4
		}
	default:
		if logicalCPUs >= 4 {
			threads = 2
		} else {
			threads = 1
		}
	}

	return HardwareProfile{
		TotalRAMBytes: ramBytes,
		LogicalCPUs:   logicalCPUs,
		PerfCPUs:      perfCPUs,
		Tier:          tier,
		Threads:       threads,
		ModelProfile:  modelProfile,
	}
}

// NormalizeQualityMode normalizes UI model-quality modes to "auto", "quality",
// or "compact".
func NormalizeQualityMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "quality", "best", "turbo":
		return "quality"
	case "compact", "fast", "small":
		return "compact"
	default:
		return "auto"
	}
}

// ModelPolicy is the shared eligibility decision for runtime and provisioning.
// On the 8–15 GiB tier, the smaller quality models require an explicit opt-in.
// The larger Qwen model always requires at least 24 GiB of known physical RAM.
func (hw HardwareProfile) ModelPolicy(qualityMode string) string {
	const gib = uint64(1 << 30)
	mode := NormalizeQualityMode(qualityMode)
	switch {
	case mode == "compact":
		return "compact"
	case hw.TotalRAMBytes >= 24*gib:
		return "quality-hi"
	case hw.TotalRAMBytes >= 16*gib || (mode == "quality" && hw.TotalRAMBytes >= 8*gib):
		return "quality"
	default:
		return "compact"
	}
}

// IdleUnloadDelays returns the adaptive light and deep inactivity timeouts for
// releasing heavy offline recognizers (and eventually the streaming previewer)
// based on host RAM tier.
func (hw HardwareProfile) IdleUnloadDelays() (light, deep time.Duration) {
	const gib = uint64(1 << 30)
	switch {
	case hw.TotalRAMBytes >= 24*gib:
		return 120 * time.Second, 15 * time.Minute
	case hw.TotalRAMBytes >= 16*gib:
		return 90 * time.Second, 10 * time.Minute
	default:
		return 45 * time.Second, 5 * time.Minute
	}
}

// ResolveWhisperDir returns the Whisper model directory to load for modelsDir
// given qualityMode and host hardware. Prefers modelsDir/whisper-turbo when
// allowed and present on disk, falling back to modelsDir/whisper.
func ResolveWhisperDir(modelsDir, qualityMode string, hw HardwareProfile) string {
	if hw.ModelPolicy(qualityMode) != "compact" {
		turboDir := filepath.Join(modelsDir, "whisper-turbo")
		if hasWhisperModel(turboDir) {
			return turboDir
		}
	}
	return filepath.Join(modelsDir, "whisper")
}

// ResolveParakeetDir returns modelsDir/parakeet if a Parakeet TDT model is
// installed and allowed by qualityMode and host hardware.
func ResolveParakeetDir(modelsDir, qualityMode string, hw HardwareProfile) string {
	if hw.ModelPolicy(qualityMode) == "compact" {
		return ""
	}
	dir := filepath.Join(modelsDir, "parakeet")
	if hasTransducerModel(dir) {
		return dir
	}
	return ""
}

// ResolveQwen3Dir returns modelsDir/qwen3-asr if a Qwen3-ASR ONNX model is
// installed and allowed by qualityMode and host hardware.
func ResolveQwen3Dir(modelsDir, qualityMode string, hw HardwareProfile) string {
	if hw.ModelPolicy(qualityMode) == "compact" {
		return ""
	}
	dir := filepath.Join(modelsDir, "qwen3-asr")
	if hasQwen3Model(dir) {
		return dir
	}
	return ""
}

// ResolveQwen3HiDir returns modelsDir/qwen3-asr-1.7b for higher-memory hosts
// (24 GiB+ physical RAM in Auto or Best quality) when the 1.7B Qwen3-ASR
// ONNX model is installed on disk.
func ResolveQwen3HiDir(modelsDir, qualityMode string, hw HardwareProfile) string {
	if hw.ModelPolicy(qualityMode) != "quality-hi" {
		return ""
	}
	dir := filepath.Join(modelsDir, "qwen3-asr-1.7b")
	if hasQwen3Model(dir) {
		return dir
	}
	return ""
}

func hasQwen3Model(dir string) bool {
	if _, err := pickFile(dir, "conv_frontend.onnx"); err != nil {
		return false
	}
	if _, err := pickFile(dir, "encoder*.onnx"); err != nil {
		return false
	}
	dec, err := pickFile(dir, "decoder*.onnx")
	if err != nil {
		return false
	}
	// External-weight ONNX decoders (< 32 MiB wrapper) require their companion .data file.
	if info, statErr := os.Stat(dec); statErr == nil && info.Size() < 32*1024*1024 {
		if _, dataErr := os.Stat(dec + ".data"); dataErr != nil {
			return false
		}
	}
	if _, err := pickFile(filepath.Join(dir, "tokenizer"), "vocab.json"); err != nil {
		return false
	}
	return true
}

func hasWhisperModel(dir string) bool {
	if _, err := pickFile(dir, "*tokens.txt"); err != nil {
		return false
	}
	if _, err := pickFile(dir, "*encoder*.onnx"); err != nil {
		return false
	}
	if _, err := pickFile(dir, "*decoder*.onnx"); err != nil {
		return false
	}
	return true
}

func hasTransducerModel(dir string) bool {
	if _, err := pickFile(dir, "tokens.txt"); err != nil {
		return false
	}
	if _, err := pickFile(dir, "encoder*.onnx"); err != nil {
		return false
	}
	if _, err := pickFile(dir, "decoder*.onnx"); err != nil {
		return false
	}
	if _, err := pickFile(dir, "joiner*.onnx"); err != nil {
		return false
	}
	return true
}

func detectRAMBytes() uint64 {
	if runtime.GOOS != "darwin" {
		return 0
	}
	out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return 0
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func detectPerfCPUs(fallback int) int {
	if runtime.GOOS != "darwin" {
		return fallback
	}
	out, err := exec.Command("sysctl", "-n", "hw.perflevel0.physicalcpu").Output()
	if err != nil {
		return fallback
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || v < 1 {
		return fallback
	}
	return v
}
