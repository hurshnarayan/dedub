package bench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dedub/core/internal/engine"
	"dedub/core/internal/version"
)

// InspectProvenance collects verifiable build-time metadata directly from the
// target binary (never attributing an unverified binary to HEAD) alongside the
// runner's current working tree snapshot.
func InspectProvenance(repoRoot, binPath string, inProcess bool) (ProvenanceInfo, error) {
	info := ProvenanceInfo{
		BinaryPath:          binPath,
		SherpaOnnxGoVersion: parseSherpaVersion(filepath.Join(repoRoot, "core", "go.mod")),
		GoVersion:           runtime.Version(),
	}
	if wtCommit, wtDirty, dirtyFiles := inspectGitTree(repoRoot); wtCommit != "" {
		info.RunnerWorktreeCommit = wtCommit
		info.RunnerWorktreeDirty = wtDirty
		info.RunnerDirtyFiles = dirtyFiles
	}

	if inProcess {
		bi := version.Info()
		info.BinaryBuildInfo = &bi
		info.BuildKind = "in_process_go"
		info.AppVersion = bi.Version
		info.GitCommit = info.RunnerWorktreeCommit
		if info.RunnerWorktreeDirty {
			info.GitDirty = "true"
			info.ProvenanceStatus = "verified_dirty"
		} else if info.GitCommit != "" {
			info.GitDirty = "false"
			info.ProvenanceStatus = "verified_clean"
		} else {
			info.ProvenanceStatus = "unverified_source"
		}
		return info, nil
	}

	absBin := binPath
	if !filepath.IsAbs(absBin) {
		absBin = filepath.Join(repoRoot, binPath)
	}
	sum, err := FileSHA256(absBin)
	if err != nil {
		return info, fmt.Errorf("hash binary %s: %w", absBin, err)
	}
	info.BinarySHA256 = sum
	info.BuildKind = classifyBinaryKind(repoRoot, absBin)

	if bi, ok := queryBuildInfo(absBin); ok {
		info.BinaryBuildInfo = &bi
		info.AppVersion = bi.Version
		info.GoVersion = bi.GoVersion
		info.GitCommit = bi.GitCommit
		info.GitBranch = bi.GitBranch
		info.GitDirty = bi.GitDirty
		switch {
		case bi.GitCommit == "":
			info.ProvenanceStatus = "unverified_binary"
			info.Notes = "binary lacks embedded GitCommit build provenance"
		case bi.GitDirty == "true":
			info.ProvenanceStatus = "verified_dirty"
		default:
			info.ProvenanceStatus = "verified_clean"
		}
		return info, nil
	}

	// Older binaries only support -version. Never ascribe worktree HEAD to them.
	if ver, ok := queryLegacyVersion(absBin); ok {
		info.AppVersion = ver
	}
	info.ProvenanceStatus = "unverified_binary"
	info.Notes = "binary does not support -build-info; source commit cannot be verified from executable alone"
	return info, nil
}

func classifyBinaryKind(repoRoot, absBin string) string {
	cleanBin := filepath.Clean(absBin)
	if strings.Contains(cleanBin, ".app/Contents/MacOS/") {
		if strings.HasPrefix(cleanBin, "/Applications/") {
			return "installed_app_core"
		}
		return "release_bundle_core"
	}
	if cleanBin == filepath.Clean(filepath.Join(repoRoot, "dedub-core")) {
		return "production_core"
	}
	return "external_or_scratch_binary"
}

func queryBuildInfo(binPath string) (version.BuildInfo, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "-build-info").Output()
	if err != nil {
		return version.BuildInfo{}, false
	}
	var bi version.BuildInfo
	if err := json.Unmarshal(out, &bi); err != nil {
		return version.BuildInfo{}, false
	}
	return bi, true
}

func queryLegacyVersion(binPath string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "-version").Output()
	if err != nil {
		return "", false
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", false
	}
	return fields[len(fields)-1], true
}

func inspectGitTree(repoRoot string) (commit string, dirty bool, dirtyFiles []string) {
	cCmd := exec.Command("git", "-C", repoRoot, "rev-parse", "HEAD")
	if out, err := cCmd.Output(); err == nil {
		commit = strings.TrimSpace(string(out))
	}
	sCmd := exec.Command("git", "-C", repoRoot, "status", "--porcelain")
	if out, err := sCmd.Output(); err == nil {
		lines := strings.Split(strings.TrimRight(string(out), "\r\n"), "\n")
		for _, l := range lines {
			if strings.TrimSpace(l) != "" {
				dirty = true
				dirtyFiles = append(dirtyFiles, l)
			}
		}
	}
	return commit, dirty, dirtyFiles
}

func parseSherpaVersion(goModPath string) string {
	raw, err := os.ReadFile(goModPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "github.com/k2-fsa/sherpa-onnx-go/v2") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return fields[1]
			}
		}
	}
	return ""
}

// DetectHardwareSnapshot inspects host hardware and OS state without collecting
// serial numbers or persistent device identifiers.
func DetectHardwareSnapshot(simulatedPolicy bool) HardwareSnapshot {
	hw := engine.DetectHardware()
	ramGiB := int(hw.TotalRAMBytes / (1 << 30))
	model := sysctlString("hw.model")
	chip := sysctlString("machdep.cpu.brand_string")
	if chip == "" && runtime.GOOS == "darwin" {
		chip = "Apple Silicon"
	}
	eff := sysctlInt("hw.perflevel1.physicalcpu")
	osVer := detectMacOSVersion()
	kind := "physical"
	hwID := sanitizeID(fmt.Sprintf("%s-%s-%dgb", model, hw.Tier, ramGiB))
	if simulatedPolicy {
		kind = "simulated_policy"
		hwID = "sim-" + hwID
	}

	powerSrc, lowPower := detectPowerState()
	thermal := detectThermalState()
	swap := detectSwapUsedBytes()

	return HardwareSnapshot{
		HardwareID:      hwID,
		Kind:            kind,
		MachineModel:    model,
		Chip:            chip,
		LogicalCPUs:     hw.LogicalCPUs,
		PerfCPUs:        hw.PerfCPUs,
		EffCPUs:         eff,
		UnifiedRAMBytes: hw.TotalRAMBytes,
		UnifiedRAMGiB:   ramGiB,
		OSVersion:       osVer,
		PowerSource:     powerSrc,
		LowPowerMode:    lowPower,
		ThermalState:    thermal,
		SwapUsedBytes:   swap,
	}
}

func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func BytesSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sysctlString(key string) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	out, err := exec.Command("sysctl", "-n", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func sysctlInt(key string) int {
	s := sysctlString(key)
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return v
}

func detectMacOSVersion() string {
	if runtime.GOOS != "darwin" {
		return runtime.GOOS
	}
	out, err := exec.Command("sw_vers", "-productVersion").Output()
	if err != nil {
		return "darwin"
	}
	return strings.TrimSpace(string(out))
}

func detectPowerState() (source, lowPower string) {
	source, lowPower = "unknown", "unknown"
	if runtime.GOOS != "darwin" {
		return
	}
	if out, err := exec.Command("pmset", "-g", "ps").Output(); err == nil {
		s := string(out)
		switch {
		case strings.Contains(s, "'AC Power'"):
			source = "ac"
		case strings.Contains(s, "'Battery Power'"):
			source = "battery"
		}
	}
	if out, err := exec.Command("pmset", "-g").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "lowpowermode" {
				lowPower = fields[1]
				break
			}
		}
	}
	return
}

func detectThermalState() string {
	if runtime.GOOS != "darwin" {
		return "unknown"
	}
	out, err := exec.Command("pmset", "-g", "therm").Output()
	if err != nil {
		return "unknown"
	}
	s := string(out)
	if strings.Contains(s, "CPU_Speed_Limit") {
		for _, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "CPU_Speed_Limit") {
				return strings.TrimSpace(line)
			}
		}
	}
	return "normal_or_unthrottled"
}

func detectSwapUsedBytes() *int64 {
	if runtime.GOOS != "darwin" {
		return nil
	}
	s := sysctlString("vm.swapusage")
	// Format: "total = 0.00M  used = 0.00M  free = 0.00M ..."
	idx := strings.Index(s, "used = ")
	if idx < 0 {
		return nil
	}
	rest := strings.TrimSpace(s[idx+len("used = "):])
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return nil
	}
	tok := fields[0]
	mult := float64(1)
	switch {
	case strings.HasSuffix(tok, "G"):
		mult = 1024 * 1024 * 1024
		tok = strings.TrimSuffix(tok, "G")
	case strings.HasSuffix(tok, "M"):
		mult = 1024 * 1024
		tok = strings.TrimSuffix(tok, "M")
	case strings.HasSuffix(tok, "K"):
		mult = 1024
		tok = strings.TrimSuffix(tok, "K")
	}
	val, err := strconv.ParseFloat(tok, 64)
	if err != nil {
		return nil
	}
	bytes := int64(val * mult)
	return &bytes
}

func sanitizeID(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ',' || r == ' ':
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_-")
}
