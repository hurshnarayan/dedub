package bench

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dedub/core/internal/eval"
)

type ResourceOptions struct {
	RepoRoot     string
	LocalRoot    string
	BinaryPath   string
	ModelsDir    string
	PacksDir     string
	Mode         string // "en", "hi", "hinglish", "auto"
	AllowedLangs []string
	QualityMode  string
	Sessions     int
	WarmupCount  int
	IdleSeconds  int
	AudioRelPath string
	RunVMMAP     bool
	Notes        string
}

func MeasureStorageFootprint(repoRoot, localRoot, binPath, modelsDir string) StorageFootprint {
	sf := StorageFootprint{
		ModelDirBytes:   make(map[string]int64),
		AppBundleStatus: "unavailable",
	}
	absBin := binPath
	if !filepath.IsAbs(absBin) {
		absBin = filepath.Join(repoRoot, binPath)
	}
	if st, err := os.Stat(absBin); err == nil {
		sf.BinarySizeBytes = st.Size()
	}
	appDir := filepath.Join(repoRoot, "dist", "Dedub.app")
	if _, err := os.Stat(appDir); err == nil {
		sz := dirSizeBytes(appDir)
		sf.AppBundleSizeBytes = &sz
		sf.AppBundleStatus = "measured"
	} else {
		sf.AppBundleStatus = "unavailable (dist/Dedub.app not built)"
	}

	absModels := modelsDir
	if !filepath.IsAbs(absModels) {
		absModels = filepath.Join(repoRoot, modelsDir)
	}
	if entries, err := os.ReadDir(absModels); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sz := dirSizeBytes(filepath.Join(absModels, e.Name()))
			sf.ModelDirBytes[e.Name()] = sz
			sf.ModelsTotalBytes += sz
		}
	}
	if _, err := os.Stat(localRoot); err == nil {
		sf.LocalArtifactsBytes = dirSizeBytes(localRoot)
	}
	return sf
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, iErr := d.Info(); iErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// SampleProcessTreeRSSKiB sums RSS across rootPID and all descendants via ps.
func SampleProcessTreeRSSKiB(rootPID int) int64 {
	if rootPID <= 0 {
		return 0
	}
	out, err := exec.Command("ps", "-eo", "pid=,ppid=,rss=").Output()
	if err != nil {
		return samplePIDRSSKiB(rootPID)
	}
	type proc struct {
		pid, ppid int
		rss       int64
	}
	var procs []proc
	children := make(map[int][]int)
	rssMap := make(map[int]int64)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		rss, err3 := strconv.ParseInt(fields[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		procs = append(procs, proc{pid: pid, ppid: ppid, rss: rss})
		children[ppid] = append(children[ppid], pid)
		rssMap[pid] = rss
	}
	_ = procs
	if _, ok := rssMap[rootPID]; !ok {
		return 0
	}
	var sum int64
	queue := []int{rootPID}
	seen := make(map[int]struct{})
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, ok := seen[cur]; ok {
			continue
		}
		seen[cur] = struct{}{}
		sum += rssMap[cur]
		queue = append(queue, children[cur]...)
	}
	return sum
}

func DetectMemoryPressure() string {
	if runtime.GOOS != "darwin" {
		return "unknown"
	}
	// kern.memorystatus_vm_pressure_level: 1=normal, 2=warn, 4=critical
	switch sysctlString("kern.memorystatus_vm_pressure_level") {
	case "1":
		return "normal"
	case "2":
		return "warn"
	case "4":
		return "critical"
	}
	return "unknown"
}

func RunVMMAPSummary(pid int) *VMMAPSummary {
	if runtime.GOOS != "darwin" || pid <= 0 {
		return &VMMAPSummary{Status: "unavailable (requires darwin)"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "vmmap", "-summary", strconv.Itoa(pid)).Output()
	if err != nil {
		return &VMMAPSummary{Status: "unavailable (" + err.Error() + ")"}
	}
	return ParseVMMAPSummary(string(out))
}

var (
	reFootprint     = regexp.MustCompile(`(?m)^Physical footprint:\s+([0-9.]+[KMG]?)`)
	reFootprintPeak = regexp.MustCompile(`(?m)^Physical footprint \(peak\):\s+([0-9.]+[KMG]?)`)
	reDefaultMalloc = regexp.MustCompile(`(?m)^DefaultMallocZone\S*\s+\S+\s+\S+\s+\S+\s+\S+\s+(\d+)\s+([0-9.]+[KMG]?)\s+\S+\s+([0-9.]+)%`)
	reMallocLarge   = regexp.MustCompile(`(?m)^MALLOC_LARGE\s+\S+\s+([0-9.]+[KMG]?)`)
	reMallocSmall   = regexp.MustCompile(`(?m)^MALLOC_SMALL\s+\S+\s+([0-9.]+[KMG]?)`)
)

func ParseVMMAPSummary(text string) *VMMAPSummary {
	v := &VMMAPSummary{Status: "measured"}
	if m := reFootprint.FindStringSubmatch(text); len(m) == 2 {
		v.PhysicalFootprintBytes = parseHumanSize(m[1])
	}
	if m := reFootprintPeak.FindStringSubmatch(text); len(m) == 2 {
		v.PhysicalFootprintPeakBytes = parseHumanSize(m[1])
	}
	if m := reDefaultMalloc.FindStringSubmatch(text); len(m) == 4 {
		v.MallocAllocCount, _ = strconv.ParseInt(m[1], 10, 64)
		v.MallocAllocatedBytes = parseHumanSize(m[2])
		v.MallocFragmentationPct, _ = strconv.ParseFloat(m[3], 64)
	}
	if m := reMallocLarge.FindStringSubmatch(text); len(m) == 2 {
		v.MallocLargeBytes = parseHumanSize(m[1])
	}
	if m := reMallocSmall.FindStringSubmatch(text); len(m) == 2 {
		v.MallocSmallBytes = parseHumanSize(m[1])
	}
	if v.PhysicalFootprintBytes == 0 && v.MallocAllocatedBytes == 0 {
		v.Status = "unavailable (could not parse vmmap output)"
	}
	return v
}

func parseHumanSize(tok string) int64 {
	tok = strings.TrimSpace(tok)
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
	f, err := strconv.ParseFloat(tok, 64)
	if err != nil {
		return 0
	}
	return int64(f * mult)
}

// RunResourceStability runs a controlled repeated-session stability and memory
// benchmark over dedub-core without elevated privileges.
func RunResourceStability(opts ResourceOptions) (*ResourceStabilityReport, error) {
	if opts.Sessions <= 0 {
		opts.Sessions = 100
	}
	if opts.WarmupCount <= 0 {
		opts.WarmupCount = 3
	}
	if opts.IdleSeconds <= 0 {
		opts.IdleSeconds = 3
	}
	if opts.Mode == "" {
		opts.Mode = "en"
	}
	if opts.QualityMode == "" {
		opts.QualityMode = "auto"
	}
	if opts.AudioRelPath == "" {
		switch opts.Mode {
		case "hi":
			opts.AudioRelPath = "tests/hi/dictation-01.wav"
		case "hinglish":
			opts.AudioRelPath = "tests/hinglish/code-switch-01.wav"
		default:
			opts.AudioRelPath = "tests/en/0.wav"
		}
	}

	audioAbs := ResolveDatasetPath(opts.RepoRoot, opts.AudioRelPath)
	samples, rate, err := eval.LoadWAV(audioAbs)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", opts.AudioRelPath, err)
	}
	// Keep repeated-session clip ~1.5s so 100-500 sessions run briskly while exercising full cycle.
	if len(samples) > rate*3/2 {
		samples = samples[:rate*3/2]
	}

	prov, err := InspectProvenance(opts.RepoRoot, opts.BinaryPath, false)
	if err != nil {
		return nil, err
	}
	hw := DetectHardwareSnapshot(strings.EqualFold(opts.QualityMode, "compact"))
	storage := MeasureStorageFootprint(opts.RepoRoot, opts.LocalRoot, opts.BinaryPath, opts.ModelsDir)
	runID := GenerateRunID(prov.GitCommit, "resources")
	started := time.Now().UTC().Format(time.RFC3339)

	runDir := filepath.Join(opts.LocalRoot, "runs", runID)
	if err := os.MkdirAll(runDir, 0755); err != nil {
		return nil, err
	}
	stderrF, err := os.Create(filepath.Join(runDir, "stderr.log"))
	if err != nil {
		return nil, err
	}
	defer stderrF.Close()

	runOpts := RunOptions{
		RepoRoot:   opts.RepoRoot,
		LocalRoot:  opts.LocalRoot,
		BinaryPath: opts.BinaryPath,
		ModelsDir:  opts.ModelsDir,
		PacksDir:   opts.PacksDir,
	}
	policy := ExecutionPolicy{InstrumentationLevel: "metrics", ChunkMS: 50, TimeoutFloorSec: 45}
	ctx := context.Background()
	client, coldMS, _, _, _, err := startCoreClient(ctx, runOpts, policy, opts.QualityMode, stderrF)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	reqCfg := RequestedConfig{
		PackLanguage:     opts.Mode,
		AllowedLanguages: opts.AllowedLangs,
		ModelQuality:     opts.QualityMode,
		StripFillers:     true,
		Pacing:           "unpaced",
		AudioChunkMS:     50,
	}
	if err := client.Configure(reqCfg, opts.PacksDir, opts.RepoRoot); err != nil {
		return nil, err
	}

	captureCheckpoint := func(phase string, iter int, withVMMAP bool) ResourceCheckpoint {
		pid := 0
		if client.cmd.Process != nil {
			pid = client.cmd.Process.Pid
		}
		st, _ := client.PingStats(ctx)
		cp := ResourceCheckpoint{
			Phase:             phase,
			Iteration:         iter,
			Timestamp:         time.Now().UTC().Format(time.RFC3339),
			RSSKiB:            samplePIDRSSKiB(pid),
			ProcessTreeRSSKiB: SampleProcessTreeRSSKiB(pid),
			SwapUsedBytes:     detectSwapUsedBytes(),
			MemoryPressure:    DetectMemoryPressure(),
		}
		if st != nil {
			cp.HeapAllocBytes = st.HeapAlloc
			cp.HeapInuseBytes = st.HeapInuse
			cp.NumGC = st.NumGC
			cp.Goroutines = st.Goroutines
			cp.UserCPUMS = st.UserCPUMS
			cp.SysCPUMS = st.SysCPUMS
		}
		if withVMMAP {
			cp.VMMAP = RunVMMAPSummary(pid)
		}
		return cp
	}

	var checkpoints []ResourceCheckpoint
	checkpoints = append(checkpoints, captureCheckpoint("after_load", 0, opts.RunVMMAP))

	chunkSamples := rate / 20
	for w := 0; w < opts.WarmupCount; w++ {
		if _, err := client.Transcribe(ctx, samples, rate, false, chunkSamples, 45*time.Second, false); err != nil {
			return nil, fmt.Errorf("warmup %d: %w", w, err)
		}
	}
	checkpoints = append(checkpoints, captureCheckpoint("after_warmup", 0, opts.RunVMMAP))

	milestones := map[int]bool{
		1: true, 10: true, 25: true, 50: true, 100: true,
		250: true, 500: true, 800: true, 1000: true, opts.Sessions: true,
	}
	completed := 0
	for i := 1; i <= opts.Sessions; i++ {
		if _, err := client.Transcribe(ctx, samples, rate, false, chunkSamples, 45*time.Second, false); err != nil {
			return nil, fmt.Errorf("session %d: %w", i, err)
		}
		completed = i
		if milestones[i] {
			withVMMAP := opts.RunVMMAP && (i == 10 || i == 100 || i == 500 || i == opts.Sessions)
			checkpoints = append(checkpoints, captureCheckpoint("session", i, withVMMAP))
		}
	}

	time.Sleep(time.Duration(opts.IdleSeconds) * time.Second)
	checkpoints = append(checkpoints, captureCheckpoint("after_idle", completed, opts.RunVMMAP))

	// Compute warmup vs post-warmup growth.
	afterWarmIdx := 1
	postBaseIdx := -1
	lastSessionIdx := -1
	idleIdx := len(checkpoints) - 1
	for idx, cp := range checkpoints {
		if cp.Phase == "session" {
			if postBaseIdx < 0 && (cp.Iteration >= 10 || cp.Iteration >= opts.Sessions/2) {
				postBaseIdx = idx
			}
			lastSessionIdx = idx
		}
	}
	var warmupGrowthMiB, postGrowthMiB, slopeKiB, idleDeltaMiB float64
	if postBaseIdx >= 0 && afterWarmIdx < len(checkpoints) {
		warmupGrowthMiB = round2(float64(checkpoints[postBaseIdx].RSSKiB-checkpoints[afterWarmIdx].RSSKiB) / 1024.0)
	}
	if postBaseIdx >= 0 && lastSessionIdx > postBaseIdx {
		dKiB := float64(checkpoints[lastSessionIdx].RSSKiB - checkpoints[postBaseIdx].RSSKiB)
		dSess := float64(checkpoints[lastSessionIdx].Iteration - checkpoints[postBaseIdx].Iteration)
		postGrowthMiB = round2(dKiB / 1024.0)
		if dSess > 0 {
			slopeKiB = round2(dKiB / dSess)
		}
	}
	if lastSessionIdx >= 0 && idleIdx > lastSessionIdx {
		idleDeltaMiB = round2(float64(checkpoints[idleIdx].RSSKiB-checkpoints[lastSessionIdx].RSSKiB) / 1024.0)
	}
	leakSuspected := postGrowthMiB > 32.0 && slopeKiB > 20.0

	rep := &ResourceStabilityReport{
		SchemaVersion:             SchemaVersion,
		RunID:                     runID,
		StartedAt:                 started,
		CompletedAt:               time.Now().UTC().Format(time.RFC3339),
		AppVersion:                prov.AppVersion,
		GitCommit:                 prov.GitCommit,
		ProvenanceStatus:          prov.ProvenanceStatus,
		Hardware:                  hw,
		Mode:                      opts.Mode,
		QualityMode:               opts.QualityMode,
		SessionsRequested:         opts.Sessions,
		SessionsCompleted:         completed,
		ColdStartMS:               round2(coldMS),
		Storage:                   storage,
		Checkpoints:               checkpoints,
		WarmupGrowthMiB:           warmupGrowthMiB,
		PostWarmupGrowthMiB:       postGrowthMiB,
		PostWarmupSlopeKiBPerSess: slopeKiB,
		IdleRetentionDeltaMiB:     idleDeltaMiB,
		LeakSuspected:             leakSuspected,
		MetricSources: map[string]string{
			"rss_and_process_tree":   "measured (ps -eo pid,ppid,rss)",
			"cpu_user_sys_and_faults": "measured (dedub-core syscall.Getrusage)",
			"go_heap_and_gc":         "measured (runtime.ReadMemStats)",
			"physical_footprint":     fmt.Sprintf("%s (vmmap -summary)", checkpoints[0].vmmapStatus()),
			"swap_and_pressure":      "measured (sysctl vm.swapusage & kern.memorystatus_vm_pressure_level)",
			"storage_footprint":      "measured (filesystem walk)",
			"gpu_ane_utilization":    "unavailable (requires privileged powermetrics; dedub-core uses cpu provider)",
			"energy_watts":           "unavailable (requires privileged powermetrics)",
			"desktop_app_tree":       "unavailable (standalone dedub-core benchmark without Dedub.app)",
		},
		Notes: opts.Notes,
	}

	_ = WriteJSONAtomic(filepath.Join(runDir, "resources.json"), rep)
	return rep, nil
}

func (c ResourceCheckpoint) vmmapStatus() string {
	if c.VMMAP == nil {
		return "disabled"
	}
	return c.VMMAP.Status
}
