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
	"sort"
	"strconv"
	"strings"
	"time"

	"dedub/core/internal/engine"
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
	Sessions        int
	WarmupCount     int
	IdleSeconds     int
	ThreadsOverride int
	AudioPaths       []string
	FullAudio        bool
	LaunchPack       bool
	AllocationStacks bool
	RunVMMAP        bool
	Notes           string
}

func captureAllocationStacks(pid int, dir, phase string) string {
	path := "allocations-" + phase + ".txt"
	f, err := os.OpenFile(filepath.Join(dir, path), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return "unavailable (" + err.Error() + ")"
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "malloc_history", strconv.Itoa(pid), "-callTree", "-noContent")
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Run(); err != nil {
		return "unavailable (" + err.Error() + "); see " + path
	}
	return path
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
		modes := discoverResourceModes(opts.RepoRoot, opts.LocalRoot)
		if len(modes) > 0 {
			opts.Mode = modes[0].mode
		}
	}
	if opts.QualityMode == "" {
		opts.QualityMode = "auto"
	}
	if opts.AllocationStacks && runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("native allocation stacks require macOS malloc_history")
	}
	if len(opts.AudioPaths) == 0 {
		resolved, rErr := resolveResourceAudio(opts.RepoRoot, opts.LocalRoot, opts.Mode)
		if rErr != nil {
			return nil, rErr
		}
		opts.AudioPaths = []string{resolved}
	}

	type resourceClip struct {
		samples []float32
		rate    int
	}
	clips := make([]resourceClip, 0, len(opts.AudioPaths))
	for _, path := range opts.AudioPaths {
		samples, rate, err := eval.LoadWAV(ResolveDatasetPath(opts.RepoRoot, path))
	if err != nil {
			return nil, fmt.Errorf("load %s: %w", path, err)
	}
		if !opts.FullAudio && len(samples) > rate*3/2 {
		samples = samples[:rate*3/2]
		}
		clips = append(clips, resourceClip{samples, rate})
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
		allocationStacks: opts.AllocationStacks,
	}
	if opts.LaunchPack {
		runOpts.launchPack = opts.Mode
		runOpts.launchAllowed = opts.AllowedLangs
	}
	policy := ExecutionPolicy{
		InstrumentationLevel: "metrics",
		ChunkMS:              50,
		TimeoutFloorSec:      45,
		ThreadsOverride:      opts.ThreadsOverride,
	}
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
	configureStart := time.Now()
	if err := client.Configure(reqCfg, opts.PacksDir, opts.RepoRoot); err != nil {
		return nil, err
	}
	configureMS := float64(time.Since(configureStart)) / float64(time.Millisecond)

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
		if opts.AllocationStacks && (phase == "after_warmup" || phase == "after_idle") {
			cp.AllocationStacks = captureAllocationStacks(pid, runDir, phase)
		}
		return cp
	}

	var checkpoints []ResourceCheckpoint
	cpLoad := captureCheckpoint("after_load", 0, opts.RunVMMAP)
	checkpoints = append(checkpoints, cpLoad)

	// Measure baseline idle CPU during a 2-second quiet period after model load.
	tIdleStart := time.Now()
	time.Sleep(2 * time.Second)
	idleElapsedMS := float64(time.Since(tIdleStart)) / float64(time.Millisecond)
	cpLoadIdle := captureCheckpoint("after_load_idle_2s", 0, false)
	checkpoints = append(checkpoints, cpLoadIdle)
	var idleCPUPct float64
	if idleElapsedMS > 0 {
		dCPU := (cpLoadIdle.UserCPUMS - cpLoad.UserCPUMS) + (cpLoadIdle.SysCPUMS - cpLoad.SysCPUMS)
		if dCPU < 0 {
			dCPU = 0
		}
		idleCPUPct = round2((dCPU / idleElapsedMS) * 100.0)
	}

	var firstStopToFinalMS float64
	var firstModelCalls []engine.ModelCallMetric
	transcribe := func(index int) error {
		clip := clips[index%len(clips)]
		out, err := client.Transcribe(ctx, clip.samples, clip.rate, false, clip.rate/20, 45*time.Second, false)
		if err == nil && index == 0 {
			firstStopToFinalMS = out.StopToFinalMS
			if out.Metrics != nil {
				firstModelCalls = out.Metrics.ModelCalls
			}
		}
		return err
	}
	for w := 0; w < opts.WarmupCount; w++ {
		if err := transcribe(w); err != nil {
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
		if err := transcribe(opts.WarmupCount + i - 1); err != nil {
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

	// Compute warmup vs post-warmup growth (locate after_warmup dynamically).
	afterWarmIdx := 1
	for idx, cp := range checkpoints {
		if cp.Phase == "after_warmup" {
			afterWarmIdx = idx
			break
		}
	}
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
		BinarySHA256:              prov.BinarySHA256,
		Hardware:                  hw,
		Mode:                      opts.Mode,
		AllowedLanguages:          opts.AllowedLangs,
		AudioPaths:                opts.AudioPaths,
		FullAudio:                 opts.FullAudio,
		LaunchPack:                opts.LaunchPack,
		AllocationStacks:          opts.AllocationStacks,
		QualityMode:               opts.QualityMode,
		ThreadsOverride:           opts.ThreadsOverride,
		SessionsRequested:         opts.Sessions,
		SessionsCompleted:         completed,
		ColdStartMS:               round2(coldMS),
		ConfigureMS:               round2(configureMS),
		FirstStopToFinalMS:        round2(firstStopToFinalMS),
		FirstModelCalls:           firstModelCalls,
		IdleCPUPct:                idleCPUPct,
		Storage:                   storage,
		Checkpoints:               checkpoints,
		WarmupGrowthMiB:           warmupGrowthMiB,
		PostWarmupGrowthMiB:       postGrowthMiB,
		PostWarmupSlopeKiBPerSess: slopeKiB,
		IdleRetentionDeltaMiB:     idleDeltaMiB,
		LeakSuspected:             leakSuspected,
		MetricSources: map[string]string{
			"rss_and_process_tree":    "measured (ps -eo pid,ppid,rss)",
			"cpu_user_sys_and_faults": "measured (dedub-core syscall.Getrusage)",
			"idle_cpu":                "measured (2s quiet wait PingStats Getrusage)",
			"go_heap_and_gc":          "measured (runtime.ReadMemStats)",
			"physical_footprint":      fmt.Sprintf("%s (vmmap -summary)", checkpoints[0].vmmapStatus()),
			"swap_and_pressure":       "measured (sysctl vm.swapusage & kern.memorystatus_vm_pressure_level)",
			"storage_footprint":       "measured (filesystem walk)",
			"gpu_ane_utilization":     "unavailable (requires privileged powermetrics; dedub-core uses cpu provider)",
			"energy_watts":            "unavailable (requires privileged powermetrics)",
			"desktop_app_tree":        desktopTreeSourceNote(),
		},
		Notes: opts.Notes,
	}

	if err := WriteJSONAtomic(filepath.Join(runDir, "resources.json"), rep); err != nil {
		return nil, fmt.Errorf("write resources.json: %w", err)
	}
	return rep, nil
}

type resourceModeSpec struct {
	mode    string
	audio   string
	allowed []string
}

func discoverResourceModes(repoRoot, localRoot string) []resourceModeSpec {
	entries, err := LoadRegistries(repoRoot, localRoot)
	if err != nil {
		return nil
	}
	byLang := make(map[string]string)
	var langs []string
	var autoAudio string
	autoSet := make(map[string]struct{})

	for _, e := range entries {
		if e.Visibility != "public" {
			continue
		}
		mf := ResolveDatasetPath(repoRoot, e.ManifestPath)
		_ = StreamManifest(mf, func(it DatasetItem) error {
			l := strings.ToLower(strings.TrimSpace(it.Language))
			if l == "" || it.AudioRelPath == "" {
				return nil
			}
			// Skip zero-word silence fixtures as stability speech probes.
			if it.ReferenceType == "empty_silence" {
				return nil
			}
			if _, ok := byLang[l]; !ok {
				byLang[l] = it.AudioRelPath
				langs = append(langs, l)
			}
			if strings.HasPrefix(it.RecordingID, "auto-") {
				if autoAudio == "" {
					autoAudio = it.AudioRelPath
				}
				autoSet[l] = struct{}{}
			}
			return nil
		})
	}
	sort.Strings(langs)
	out := make([]resourceModeSpec, 0, len(langs)+1)
	for _, l := range langs {
		out = append(out, resourceModeSpec{mode: l, audio: byLang[l]})
	}
	if autoAudio != "" {
		var allowed []string
		for l := range autoSet {
			allowed = append(allowed, l)
		}
		sort.Strings(allowed)
		out = append(out, resourceModeSpec{mode: "auto", audio: autoAudio, allowed: allowed})
	}
	return out
}

func resolveResourceAudio(repoRoot, localRoot, mode string) (string, error) {
	modes := discoverResourceModes(repoRoot, localRoot)
	for _, m := range modes {
		if languageMatches(m.mode, mode) || strings.EqualFold(m.mode, mode) {
			return m.audio, nil
		}
	}
	// Fallback: check datasets matching via any clip for non-auto language tags.
	entries, err := LoadRegistries(repoRoot, localRoot)
	if err == nil {
		for _, e := range entries {
			mf := ResolveDatasetPath(repoRoot, e.ManifestPath)
			var found string
			_ = StreamManifest(mf, func(it DatasetItem) error {
				if found == "" && languageMatches(it.Language, mode) && it.AudioRelPath != "" {
					found = it.AudioRelPath
				}
				return nil
			})
			if found != "" {
				return found, nil
			}
		}
	}
	return "", fmt.Errorf("no benchmark audio fixture registered for resource mode %q (pass --audio <path>)", mode)
}

// RunMultiModeResourceSuite runs RunResourceStability sequentially across all
// registered public language modes plus auto when Mode is "all", or single-mode.
func RunMultiModeResourceSuite(opts ResourceOptions) ([]*ResourceStabilityReport, error) {
	if !strings.EqualFold(opts.Mode, "all") {
		r, err := RunResourceStability(opts)
		if err != nil {
			return nil, err
		}
		return []*ResourceStabilityReport{r}, nil
	}
	modes := discoverResourceModes(opts.RepoRoot, opts.LocalRoot)
	if len(modes) == 0 {
		return nil, fmt.Errorf("no public dataset fixtures available for --mode all")
	}
	out := make([]*ResourceStabilityReport, 0, len(modes))
	for _, m := range modes {
		sub := opts
		sub.Mode = m.mode
		if len(sub.AllowedLangs) == 0 && len(m.allowed) > 0 {
			sub.AllowedLangs = m.allowed
		}
		if len(sub.AudioPaths) == 0 {
			sub.AudioPaths = []string{m.audio}
		}
		r, err := RunResourceStability(sub)
		if err != nil {
			return out, fmt.Errorf("mode %s: %w", m.mode, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// DetectDesktopProcessTree inspects running macOS processes via ps (without
// elevated privileges) to measure Dedub.app + dedub-core RSS if active.
func DetectDesktopProcessTree() DesktopProcessTreeSnapshot {
	out, err := exec.Command("ps", "-eo", "pid=,ppid=,rss=,comm=").Output()
	if err != nil {
		return DesktopProcessTreeSnapshot{Status: "unavailable", Note: "ps failed: " + err.Error()}
	}
	var deskPID, corePID int
	rssByPID := make(map[int]int64)
	children := make(map[int][]int)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 4 {
			continue
		}
		pid, e1 := strconv.Atoi(fields[0])
		ppid, e2 := strconv.Atoi(fields[1])
		rss, e3 := strconv.ParseInt(fields[2], 10, 64)
		comm := strings.Join(fields[3:], " ")
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		rssByPID[pid] = rss
		children[ppid] = append(children[ppid], pid)
		base := filepath.Base(comm)
		if (base == "Dedub" || base == "DedubApp") && deskPID == 0 {
			deskPID = pid
		}
		if base == "dedub-core" && ppid != 1 && corePID == 0 {
			corePID = pid
		}
	}
	if deskPID == 0 {
		return DesktopProcessTreeSnapshot{
			Status: "unavailable",
			Note:   "Dedub GUI application process not running in this session",
		}
	}
	var totalKiB int64
	seen := map[int]bool{deskPID: true}
	queue := []int{deskPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		totalKiB += rssByPID[cur]
		for _, ch := range children[cur] {
			if !seen[ch] {
				seen[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	return DesktopProcessTreeSnapshot{
		Status:            "measured",
		DesktopPID:        deskPID,
		CorePID:           corePID,
		ProcessTreeRSSKiB: totalKiB,
		ProcessTreeRSSMiB: round2(float64(totalKiB) / 1024.0),
	}
}

func desktopTreeSourceNote() string {
	snap := DetectDesktopProcessTree()
	if snap.Status == "measured" {
		return fmt.Sprintf("measured (Dedub pid=%d tree=%.1f MiB)", snap.DesktopPID, snap.ProcessTreeRSSMiB)
	}
	return "unavailable (" + snap.Note + ")"
}

type QualifyOptions struct {
	RepoRoot                string
	LocalRoot               string
	BinaryPath              string
	ModelsDir               string
	PacksDir                string
	Language                string
	IncludeSimulatedCompact bool
	RunQuickBench           bool
}

// QualifyHardware runs a hardware qualification pass on the physical host and,
// when requested, a clearly segregated simulated compact policy pass.
func QualifyHardware(opts QualifyOptions) (*QualificationReport, error) {
	prov, err := InspectProvenance(opts.RepoRoot, opts.BinaryPath, false)
	if err != nil {
		return nil, err
	}
	physHW := DetectHardwareSnapshot(false)
	storage := MeasureStorageFootprint(opts.RepoRoot, opts.LocalRoot, opts.BinaryPath, opts.ModelsDir)
	qualID := GenerateRunID(prov.GitCommit, "qualify")

	tiers := []struct {
		label, quality, warning string
		sim                     bool
	}{
		{
			label:   fmt.Sprintf("physical-%s", physHW.HardwareID),
			quality: "auto",
			sim:     false,
		},
	}
	if opts.IncludeSimulatedCompact {
		tiers = append(tiers, struct {
			label, quality, warning string
			sim                     bool
		}{
			label:   "simulated-compact-policy",
			quality: "compact",
			sim:     true,
			warning: fmt.Sprintf("SIMULATED compact model policy executed on physical %d GiB host (%s); NOT equivalent to a physical 8 GiB Mac", physHW.UnifiedRAMGiB, physHW.MachineModel),
		})
	}

	rep := &QualificationReport{
		SchemaVersion:    SchemaVersion,
		QualificationID:  qualID,
		Timestamp:        time.Now().UTC().Format(time.RFC3339),
		AppVersion:       prov.AppVersion,
		GitCommit:        prov.GitCommit,
		ProvenanceStatus: prov.ProvenanceStatus,
		PhysicalHardware: physHW,
		Storage:          storage,
		DesktopTree:      DetectDesktopProcessTree(),
		UnavailableMetrics: map[string]string{
			"gpu_ane_utilization":    "unavailable (requires privileged powermetrics; dedub-core runs cpu EP)",
			"energy_watts":           "unavailable (requires privileged powermetrics)",
			"physical_8gb_16gb_macs": "unavailable on this host (requires physical M1/M2/M3 8 GiB or 16 GiB test machines)",
		},
	}

	qLang := strings.TrimSpace(opts.Language)
	if qLang == "" {
		modes := discoverResourceModes(opts.RepoRoot, opts.LocalRoot)
		if len(modes) > 0 {
			qLang = modes[0].mode
		} else {
			qLang = "en"
		}
	}

	for _, t := range tiers {
		kind := "physical"
		if t.sim {
			kind = "simulated_policy"
		}
		resRep, err := RunResourceStability(ResourceOptions{
			RepoRoot:    opts.RepoRoot,
			LocalRoot:   opts.LocalRoot,
			BinaryPath:  opts.BinaryPath,
			ModelsDir:   opts.ModelsDir,
			PacksDir:    opts.PacksDir,
			Mode:        qLang,
			QualityMode: t.quality,
			Sessions:    10,
			WarmupCount: 2,
			IdleSeconds: 1,
			RunVMMAP:    true,
			Notes:       "hardware qualification: " + t.label,
		})
		if err != nil {
			return nil, fmt.Errorf("qualify %s: %w", t.label, err)
		}
		tr := QualificationTierResult{
			Label:        t.label,
			HardwareKind: kind,
			QualityMode:  t.quality,
			Warning:      t.warning,
			RunID:        resRep.RunID,
			ColdStartMS:  resRep.ColdStartMS,
			IdleCPUPct:   resRep.IdleCPUPct,
		}
		if len(resRep.Checkpoints) > 0 {
			cp0 := resRep.Checkpoints[0]
			tr.AfterLoadRSSMiB = round2(float64(cp0.RSSKiB) / 1024.0)
			if cp0.VMMAP != nil && cp0.VMMAP.PhysicalFootprintBytes > 0 {
				v := round2(float64(cp0.VMMAP.PhysicalFootprintBytes) / (1024.0 * 1024.0))
				tr.PhysicalFootprintMiB = &v
			}
			cpLast := resRep.Checkpoints[len(resRep.Checkpoints)-1]
			tr.PostSessionRSSMiB = round2(float64(cpLast.RSSKiB) / 1024.0)
		}
		if opts.RunQuickBench {
			bRun, err := ExecuteRun(RunOptions{
				RepoRoot:       opts.RepoRoot,
				LocalRoot:      opts.LocalRoot,
				BinaryPath:     opts.BinaryPath,
				ModelsDir:      opts.ModelsDir,
				PacksDir:       opts.PacksDir,
				Level:          "targeted",
				LanguageFilter: qLang,
				ModelQuality:   t.quality,
				Pacing:         "unpaced",
				ChunkMS:        50,
				Repetitions:    1,
				WarmupClips:    1,
				MetricsEnabled: true,
				SimulatedHW:    t.sim,
				Notes:          "qualification accuracy pass: " + t.label,
			})
			if err == nil {
				if sum, sErr := AggregateRunFromFile(bRun, bRun.ArtifactPaths.Results); sErr == nil {
					for _, g := range sum.Groups {
						if languageMatches(g.Language, qLang) {
							if g.NormalizedWER != nil {
								w := round2(*g.NormalizedWER * 100.0)
								tr.EnNormWERPct = &w
							}
							ms := round2(g.StopToFinalLatency.MedianMS)
							tr.EnStopP50MS = &ms
							break
						}
					}
				}
			}
		}
		rep.Tiers = append(rep.Tiers, tr)
	}

	if err := saveQualificationReport(opts.LocalRoot, qualID, rep); err != nil {
		return nil, err
	}
	return rep, nil
}

func saveQualificationReport(localRoot, qualID string, rep *QualificationReport) error {
	qualDir := filepath.Join(localRoot, "qualifications")
	if err := os.MkdirAll(qualDir, 0755); err != nil {
		return fmt.Errorf("create qualifications dir: %w", err)
	}
	outPath := filepath.Join(qualDir, qualID+".json")
	rep.ArtifactPath = outPath
	if err := WriteJSONAtomic(outPath, rep); err != nil {
		rep.ArtifactPath = ""
		return fmt.Errorf("write qualification report %s: %w", outPath, err)
	}
	return nil
}

func (c ResourceCheckpoint) vmmapStatus() string {
	if c.VMMAP == nil {
		return "disabled"
	}
	return c.VMMAP.Status
}
