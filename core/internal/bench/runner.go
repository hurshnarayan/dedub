package bench

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"dedub/core/internal/engine"
	"dedub/core/internal/eval"
	"dedub/core/internal/packs"
	"dedub/core/internal/version"
)

// RunOptions configures a new or resumed benchmark execution.
type RunOptions struct {
	RepoRoot       string
	LocalRoot      string
	BinaryPath     string
	ModelsDir      string
	PacksDir       string
	Level          string // "quick", "targeted", "regression", "full", "release"
	DatasetID      string
	Partition      string
	LanguageFilter string
	AllowedLangs   []string
	ModelQuality   string
	Pacing         string // "unpaced" or "paced"
	ChunkMS        int
	Repetitions    int
	WarmupClips    int
	MetricsEnabled bool
	TraceEnabled   bool
	InProcess      bool
	SampleMemory   bool
	FailFast       bool
	DryRun         bool
	IncludeAuto    bool
	SimulatedHW    bool
	TimeoutFloorS  int
	Notes          string
	DatasetRoot    string
	ShardIndex     int
	ShardTotal     int
	Limit          int
	Seed           int64
	DurationBucket string
	OriginFilter   string
	CancelProbe    bool
	Threads        int
	NoStripFillers   bool
	CleanupMode      string
	CancelProbeAudio string
	launchPack       string
	launchAllowed    []string
	allocationStacks bool
}

type PlanItem struct {
	Item       DatasetItem
	Config     ConfigSpec
	Repetition int
}

type PlanSummary struct {
	Level       string     `json:"level"`
	RunID       string     `json:"run_id"`
	TotalTasks  int        `json:"total_tasks"`
	UniqueClips int        `json:"unique_clips"`
	Configs     []string   `json:"configs"`
	Datasets    []string   `json:"datasets"`
	Notes       string     `json:"notes,omitempty"`
	Tasks       []PlanItem `json:"-"`
}

func GenerateRunID(gitCommit, level string) string {
	shortSHA := "unknown"
	if len(gitCommit) >= 7 {
		shortSHA = gitCommit[:7]
	}
	var rnd [2]byte
	_, _ = rand.Read(rnd[:])
	return fmt.Sprintf("%s-%s-%s-%s",
		time.Now().UTC().Format("20060102T150405Z"),
		shortSHA,
		sanitizeID(level),
		hex.EncodeToString(rnd[:]),
	)
}

// BuildPlan resolves datasets, filters, and configuration specs without running
// any model inference.
func BuildPlan(opts RunOptions) (*PlanSummary, []DatasetRef, []ConfigSpec, error) {
	if opts.Level == "" {
		opts.Level = "quick"
	}
	if opts.Pacing == "" {
		opts.Pacing = "unpaced"
	}
	if opts.ChunkMS <= 0 {
		opts.ChunkMS = 50
	}
	if opts.Repetitions <= 0 {
		opts.Repetitions = 1
	}
	if opts.ModelQuality == "" {
		opts.ModelQuality = "auto"
	}

	entries, err := LoadRegistries(opts.RepoRoot, opts.LocalRoot)
	if err != nil {
		return nil, nil, nil, err
	}

	var refs []DatasetRef
	var allItems []DatasetItem
	seenDatasets := make(map[string]struct{})
	for _, e := range entries {
		if opts.DatasetID != "" && e.DatasetID != opts.DatasetID {
			continue
		}
		if opts.Partition != "" && e.Partition != opts.Partition {
			continue
		}
		if opts.DatasetID == "" && e.Visibility == "private" && opts.Level == "quick" {
			continue
		}
		absManifest := ResolveDatasetPathWithRoot(opts.RepoRoot, opts.DatasetRoot, e.ManifestPath)
		items, err := LoadManifest(absManifest)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("load %s: %w", e.ManifestPath, err)
		}
		if _, ok := seenDatasets[e.DatasetID+"@"+e.Revision]; !ok {
			seenDatasets[e.DatasetID+"@"+e.Revision] = struct{}{}
			refs = append(refs, DatasetRef{
				DatasetID:      e.DatasetID,
				Revision:       e.Revision,
				Partition:      e.Partition,
				Visibility:     e.Visibility,
				ManifestSHA256: e.ManifestSHA256,
				RecordingCount: len(items),
			})
		}
		allItems = append(allItems, items...)
	}
	if len(allItems) == 0 {
		return nil, nil, nil, fmt.Errorf("no dataset items matched filters (dataset=%q partition=%q)", opts.DatasetID, opts.Partition)
	}

	filtered, err := filterAndShardItems(allItems, opts)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(filtered) == 0 {
		return nil, nil, nil, fmt.Errorf("no dataset items remained after duration/origin/shard filters")
	}

	configs := resolveConfigSpecs(opts, filtered)
	var tasks []PlanItem
	for _, cfg := range configs {
		for rep := 1; rep <= opts.Repetitions; rep++ {
			for _, it := range filtered {
				if !itemMatchesConfig(it, cfg, opts) {
					continue
				}
				tasks = append(tasks, PlanItem{Item: it, Config: cfg, Repetition: rep})
			}
		}
	}
	if opts.Limit > 0 && len(tasks) > opts.Limit {
		tasks = tasks[:opts.Limit]
	}
	uniqueAudio := make(map[string]struct{})
	for _, t := range tasks {
		if t.Item.AudioSHA256 != "" {
			uniqueAudio[t.Item.AudioSHA256] = struct{}{}
		}
	}
	if len(tasks) == 0 {
		return nil, nil, nil, fmt.Errorf("no benchmark tasks matched language=%q level=%q", opts.LanguageFilter, opts.Level)
	}

	cfgNames := make([]string, len(configs))
	for i, c := range configs {
		cfgNames[i] = c.ConfigID
	}
	dsNames := make([]string, len(refs))
	for i, r := range refs {
		dsNames[i] = r.DatasetID + "@" + r.Revision
	}

	return &PlanSummary{
		Level:       opts.Level,
		TotalTasks:  len(tasks),
		UniqueClips: len(uniqueAudio),
		Configs:     cfgNames,
		Datasets:    dsNames,
		Tasks:       tasks,
	}, refs, configs, nil
}

func resolveConfigSpecs(opts RunOptions, items []DatasetItem) []ConfigSpec {
	var specs []ConfigSpec
	makeSpec := func(id, packLang string, allowed []string) ConfigSpec {
		if opts.Threads > 0 {
			id += fmt.Sprintf("-t%d", opts.Threads)
		}
		if opts.NoStripFillers {
			id += "-nofillers"
		}
		return ConfigSpec{
			ConfigID: id,
			Requested: RequestedConfig{
				PackLanguage:     packLang,
				AllowedLanguages: append([]string(nil), allowed...),
				ModelQuality:     opts.ModelQuality,
				StripFillers:     !opts.NoStripFillers,
				Pacing:           opts.Pacing,
				AudioChunkMS:     opts.ChunkMS,
			},
		}
	}

	discovered := discoverItemLanguages(items, opts.Level)
	autoAllowed := discoverAutoLanguages(items, opts.AllowedLangs)

	if opts.LanguageFilter != "" {
		l := strings.ToLower(strings.TrimSpace(opts.LanguageFilter))
		if l == "auto" {
			specs = append(specs, makeSpec(
				fmt.Sprintf("cfg-auto-%s-%s-%s", strings.Join(autoAllowed, "_"), opts.ModelQuality, opts.Pacing),
				"auto", autoAllowed,
			))
			return specs
		}
		specs = append(specs, makeSpec(fmt.Sprintf("cfg-%s-%s-%s", l, opts.ModelQuality, opts.Pacing), l, nil))
		return specs
	}

	for _, l := range discovered {
		specs = append(specs, makeSpec(fmt.Sprintf("cfg-%s-%s-%s", l, opts.ModelQuality, opts.Pacing), l, nil))
	}
	if opts.IncludeAuto || (len(autoAllowed) >= 2 && (opts.Level == "quick" || opts.Level == "regression" || opts.Level == "full" || opts.Level == "release")) {
		specs = append(specs, makeSpec(
			fmt.Sprintf("cfg-auto-%s-%s-%s", strings.Join(autoAllowed, "_"), opts.ModelQuality, opts.Pacing),
			"auto", autoAllowed,
		))
	}
	return specs
}

func discoverItemLanguages(items []DatasetItem, level string) []string {
	set := make(map[string]struct{})
	for _, it := range items {
		if level == "quick" && strings.HasPrefix(it.RecordingID, "auto-") {
			continue
		}
		if lang := strings.ToLower(strings.TrimSpace(it.Language)); lang != "" && lang != "auto" {
			set[lang] = struct{}{}
		}
	}
	// If all items were auto-* prefixed, include their languages as fallback.
	if len(set) == 0 {
		for _, it := range items {
			if lang := strings.ToLower(strings.TrimSpace(it.Language)); lang != "" && lang != "auto" {
				set[lang] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

func discoverAutoLanguages(items []DatasetItem, explicit []string) []string {
	if len(explicit) > 0 {
		out := make([]string, 0, len(explicit))
		for _, l := range explicit {
			if s := strings.ToLower(strings.TrimSpace(l)); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	set := make(map[string]struct{})
	for _, it := range items {
		if strings.HasPrefix(it.RecordingID, "auto-") {
			if lang := strings.ToLower(strings.TrimSpace(it.Language)); lang != "" && lang != "auto" {
				set[lang] = struct{}{}
			}
		}
	}
	if len(set) == 0 {
		for _, it := range items {
			if lang := strings.ToLower(strings.TrimSpace(it.Language)); lang != "" && lang != "auto" {
				set[lang] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// languageMatches compares normalized BCP-47 language identifiers (e.g. "en-IN"
// matches exact "en-IN" or primary tag "en" when configured in allowed lists).
func languageMatches(itemLang, targetLang string) bool {
	il := strings.ToLower(strings.TrimSpace(itemLang))
	tl := strings.ToLower(strings.TrimSpace(targetLang))
	if il == "" || tl == "" {
		return false
	}
	if il == tl {
		return true
	}
	iBase, _, _ := strings.Cut(il, "-")
	return !strings.Contains(tl, "-") && iBase == tl
}

func itemMatchesConfig(item DatasetItem, cfg ConfigSpec, opts RunOptions) bool {
	if opts.LanguageFilter != "" && strings.EqualFold(opts.LanguageFilter, "auto") {
		if len(cfg.Requested.AllowedLanguages) == 0 {
			return true
		}
		for _, a := range cfg.Requested.AllowedLanguages {
			if languageMatches(item.Language, a) {
				return true
			}
		}
		return false
	}
	if cfg.Requested.PackLanguage == "auto" {
		if opts.Level == "quick" && !strings.HasPrefix(item.RecordingID, "auto-") {
			return false
		}
		for _, a := range cfg.Requested.AllowedLanguages {
			if languageMatches(item.Language, a) {
				return true
			}
		}
		return false
	}
	if opts.Level == "quick" && strings.HasPrefix(item.RecordingID, "auto-") {
		return false
	}
	return languageMatches(item.Language, cfg.Requested.PackLanguage)
}

// ExecuteRun starts a fresh benchmark run and returns the completed or
// interrupted RunRecord.
func ExecuteRun(opts RunOptions) (*RunRecord, error) {
	plan, refs, configs, err := BuildPlan(opts)
	if err != nil {
		return nil, err
	}
	prov, err := InspectProvenance(opts.RepoRoot, opts.BinaryPath, opts.InProcess)
	if err != nil {
		return nil, err
	}
	hw := DetectHardwareSnapshot(opts.SimulatedHW)
	runID := GenerateRunID(prov.GitCommit, opts.Level)
	plan.RunID = runID

	runDir := filepath.Join(opts.LocalRoot, "runs", runID)
	lock, err := AcquireRunLock(runDir)
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	if (opts.Threads > 0 || opts.NoStripFillers) && !opts.MetricsEnabled {
		opts.MetricsEnabled = true
	}
	var stripPtr *bool
	if opts.NoStripFillers {
		f := false
		stripPtr = &f
	}
	instLevel := "none"
	if opts.TraceEnabled {
		instLevel = "trace"
	} else if opts.MetricsEnabled {
		instLevel = "metrics"
	}
	timeoutFloor := opts.TimeoutFloorS
	if timeoutFloor <= 0 {
		timeoutFloor = 45
	}
	storage := MeasureStorageFootprint(opts.RepoRoot, opts.LocalRoot, opts.BinaryPath, opts.ModelsDir)
	var tracesPath string
	if opts.TraceEnabled {
		tracesPath = filepath.Join(runDir, "traces.jsonl")
	}

	run := &RunRecord{
		SchemaVersion:      SchemaVersion,
		RunID:              runID,
		RecordType:         "execution",
		BenchmarkType:      opts.Level,
		Status:             StatusRunning,
		StartedAt:          time.Now().UTC().Format(time.RFC3339),
		RunnerVersion:      RunnerVersion,
		ScoringVersion:     ScoringVersion,
		MethodologyVersion: MethodologyVersion,
		Provenance:         prov,
		Hardware:           hw,
		Datasets:           refs,
		Configurations:     configs,
		ExecutionPolicy: ExecutionPolicy{
			Repetitions:          opts.Repetitions,
			WarmupClips:          opts.WarmupClips,
			Pacing:               opts.Pacing,
			ChunkMS:              opts.ChunkMS,
			InstrumentationLevel: instLevel,
			InProcess:            opts.InProcess,
			SampleMemory:         opts.SampleMemory,
			TimeoutFloorSec:      timeoutFloor,
			DatasetRoot:          opts.DatasetRoot,
			ShardIndex:           opts.ShardIndex,
			ShardTotal:           opts.ShardTotal,
			Limit:                opts.Limit,
			Seed:                 opts.Seed,
			DurationBucket:       opts.DurationBucket,
			OriginFilter:         opts.OriginFilter,
			CancelProbe:          opts.CancelProbe,
			ThreadsOverride:      opts.Threads,
			StripFillers:         stripPtr,
		},
		Storage: &storage,
		ArtifactPaths: ArtifactPaths{
			RunJSON:    filepath.Join(runDir, "run.json"),
			Checkpoint: filepath.Join(runDir, "checkpoint.json"),
			Results:    filepath.Join(runDir, "results.jsonl"),
			Traces:     tracesPath,
			Stderr:     filepath.Join(runDir, "stderr.log"),
			Summary:    filepath.Join(runDir, "summary.json"),
		},
		Notes: opts.Notes,
	}

	if err := WriteJSONAtomic(run.ArtifactPaths.RunJSON, run); err != nil {
		return nil, err
	}
	if err := WriteCheckpointKeys(runDir, runID, nil); err != nil {
		return nil, err
	}
	return executePlanItems(runDir, run, opts, plan.Tasks, make(map[string]struct{}))
}

func filterAndShardItems(items []DatasetItem, opts RunOptions) ([]DatasetItem, error) {
	if opts.ShardTotal > 0 {
		if opts.ShardIndex < 1 || opts.ShardIndex > opts.ShardTotal {
			return nil, fmt.Errorf("invalid shard %d/%d (expected 1 <= index <= total)", opts.ShardIndex, opts.ShardTotal)
		}
	}
	filtered := make([]DatasetItem, 0, len(items))
	for _, it := range items {
		if opts.DurationBucket != "" && DurationBucketFor(it.DurationS) != opts.DurationBucket {
			continue
		}
		if opts.OriginFilter != "" && !strings.EqualFold(it.Origin, opts.OriginFilter) {
			continue
		}
		filtered = append(filtered, it)
	}
	if opts.Seed != 0 && len(filtered) > 1 {
		rng := mrand.New(mrand.NewPCG(uint64(opts.Seed), uint64(opts.Seed)^0x9e3779b97f4a7c15))
		rng.Shuffle(len(filtered), func(i, j int) {
			filtered[i], filtered[j] = filtered[j], filtered[i]
		})
	}
	if opts.ShardTotal > 0 {
		sharded := make([]DatasetItem, 0, (len(filtered)/opts.ShardTotal)+1)
		for idx, it := range filtered {
			if (idx%opts.ShardTotal)+1 == opts.ShardIndex {
				sharded = append(sharded, it)
			}
		}
		return sharded, nil
	}
	return filtered, nil
}

// ResumeRun recovers an interrupted or stale run, reconciles results.jsonl
// and checkpoint.json, verifies binary/dataset compatibility, and executes only
// remaining items.
func ResumeRun(opts RunOptions, runID string) (*RunRecord, error) {
	runDir := filepath.Join(opts.LocalRoot, "runs", runID)
	run, stale, err := DetectStaleRun(runDir)
	if err != nil {
		return nil, fmt.Errorf("load run %s: %w", runID, err)
	}
	if run.Status == StatusCompleted {
		return &run, nil
	}
	if stale {
		run.Status = StatusInterrupted
		run.Notes = strings.TrimSpace(run.Notes + " [recovered from stale lockless running state]")
	}

	lock, err := AcquireRunLock(runDir)
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	resultsPath := run.ArtifactPaths.Results
	if resultsPath == "" {
		resultsPath = filepath.Join(runDir, "results.jsonl")
	}
	completed, truncBytes, err := ReconcileCheckpointFromFile(runDir, runID, resultsPath)
	if err != nil {
		return nil, fmt.Errorf("recover results.jsonl: %w", err)
	}
	if truncBytes > 0 {
		run.Notes = strings.TrimSpace(fmt.Sprintf("%s [truncated %d partial tail bytes on resume]", run.Notes, truncBytes))
	}
	if opts.DatasetRoot == "" {
		opts.DatasetRoot = run.ExecutionPolicy.DatasetRoot
	}
	if opts.ShardTotal == 0 {
		opts.ShardTotal = run.ExecutionPolicy.ShardTotal
		opts.ShardIndex = run.ExecutionPolicy.ShardIndex
	}
	if opts.Limit == 0 {
		opts.Limit = run.ExecutionPolicy.Limit
	}
	if opts.Seed == 0 {
		opts.Seed = run.ExecutionPolicy.Seed
	}
	if opts.DurationBucket == "" {
		opts.DurationBucket = run.ExecutionPolicy.DurationBucket
	}
	if opts.OriginFilter == "" {
		opts.OriginFilter = run.ExecutionPolicy.OriginFilter
	}

	// Verify current binary provenance matches unless external/unverified.
	curProv, err := InspectProvenance(opts.RepoRoot, opts.BinaryPath, run.ExecutionPolicy.InProcess)
	if err != nil {
		return nil, err
	}
	if run.Provenance.BinarySHA256 != "" && curProv.BinarySHA256 != run.Provenance.BinarySHA256 {
		return nil, fmt.Errorf("cannot resume %s: binary SHA256 changed (%s -> %s)", runID, run.Provenance.BinarySHA256[:12], curProv.BinarySHA256[:12])
	}

	// Rebuild task list matching saved configurations & datasets.
	var allItems []DatasetItem
	entries, err := LoadRegistries(opts.RepoRoot, opts.LocalRoot)
	if err != nil {
		return nil, err
	}
	for _, dsRef := range run.Datasets {
		var manifestPath string
		for _, e := range entries {
			if e.DatasetID == dsRef.DatasetID && e.Revision == dsRef.Revision {
				manifestPath = ResolveDatasetPathWithRoot(opts.RepoRoot, opts.DatasetRoot, e.ManifestPath)
				break
			}
		}
		if manifestPath == "" {
			return nil, fmt.Errorf("dataset %s@%s missing from registry", dsRef.DatasetID, dsRef.Revision)
		}
		items, err := LoadManifest(manifestPath)
		if err != nil {
			return nil, err
		}
		allItems = append(allItems, items...)
	}
	tmpOpts := RunOptions{
		Level:          run.BenchmarkType,
		ShardIndex:     opts.ShardIndex,
		ShardTotal:     opts.ShardTotal,
		Limit:          opts.Limit,
		Seed:           opts.Seed,
		DurationBucket: opts.DurationBucket,
		OriginFilter:   opts.OriginFilter,
	}
	filtered, err := filterAndShardItems(allItems, tmpOpts)
	if err != nil {
		return nil, err
	}
	var tasks []PlanItem
	for _, cfg := range run.Configurations {
		for rep := 1; rep <= run.ExecutionPolicy.Repetitions; rep++ {
			for _, it := range filtered {
				if itemMatchesConfig(it, cfg, tmpOpts) {
					tasks = append(tasks, PlanItem{Item: it, Config: cfg, Repetition: rep})
				}
			}
		}
	}
	if tmpOpts.Limit > 0 && len(tasks) > tmpOpts.Limit {
		tasks = tasks[:tmpOpts.Limit]
	}

	run.Status = StatusRunning
	if err := WriteJSONAtomic(run.ArtifactPaths.RunJSON, &run); err != nil {
		return nil, err
	}
	return executePlanItems(runDir, &run, opts, tasks, completed)
}

func executePlanItems(runDir string, run *RunRecord, opts RunOptions, tasks []PlanItem, completed map[string]struct{}) (*RunRecord, error) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// Precompute duplicate audio groups across this run's items.
	audioCounts := make(map[string]int)
	for _, t := range tasks {
		if t.Item.AudioSHA256 != "" {
			audioCounts[t.Item.AudioSHA256]++
		}
	}

	resFile, err := os.OpenFile(run.ArtifactPaths.Results, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	defer resFile.Close()

	stderrFile, err := os.OpenFile(run.ArtifactPaths.Stderr, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	defer stderrFile.Close()

	var traceFile *os.File
	if run.ArtifactPaths.Traces != "" {
		traceFile, err = os.OpenFile(run.ArtifactPaths.Traces, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return nil, err
		}
		defer traceFile.Close()
	}

	var client *coreClient
	restartNeeded := true
	warmStateNext := "cold"
	activeConfigID := ""

	closeClient := func() {
		if client != nil {
			maxRSS := client.Close()
			if maxRSS > run.ChildMaxRSSBytes {
				run.ChildMaxRSSBytes = maxRSS
			}
			client = nil
		}
	}
	defer closeClient()

	sinceCheckpoint := 0

	for idx, task := range tasks {
		key := ResultKey(task.Item.RecordingID, task.Config.ConfigID, task.Repetition)
		if _, done := completed[key]; done {
			continue
		}
		if ctx.Err() != nil {
			run.Status = StatusInterrupted
			break
		}

		if restartNeeded || client == nil {
			if opts.CancelProbe && run.Status == StatusRunning && ctx.Err() == nil {
		if client == nil {
			var cerr error
			client, _, _, _, _, cerr = startCoreClient(ctx, opts, run.ExecutionPolicy, opts.ModelQuality, stderrFile)
			if cerr != nil {
				run.CancelProbe = &CancelProbeResult{Passed: false, Error: "startup: " + cerr.Error()}
			}
		}
		if client != nil {
			cpRes := runCancelProbeWithClient(ctx, client, opts.RepoRoot, opts.PacksDir)
			run.CancelProbe = &cpRes
			if !cpRes.Passed {
				run.Notes = strings.TrimSpace(run.Notes + " [cancel_probe FAILED: " + cpRes.Error + "]")
			}
		}
	}

	closeClient()
			c, coldMS, initRSS, readyCfg, readyBuild, err := startCoreClient(ctx, opts, run.ExecutionPolicy, task.Config.Requested.ModelQuality, stderrFile)
			if err != nil {
				run.Status = StatusFailed
				run.Notes = strings.TrimSpace(run.Notes + " [startup failed: " + err.Error() + "]")
				_ = WriteJSONAtomic(run.ArtifactPaths.RunJSON, run)
				return run, err
			}
			client = c
			if run.ColdStartMS == 0 {
				run.ColdStartMS = coldMS
				run.InitialRSSKiB = initRSS
			}
			if readyBuild != nil && run.Provenance.BinaryBuildInfo == nil {
				run.Provenance.BinaryBuildInfo = readyBuild
			}
			if readyCfg != nil {
				attachResolvedConfig(run, task.Config.ConfigID, readyCfg)
			}
			restartNeeded = false
			if len(run.ProcessRestarts) > 0 {
				warmStateNext = "post_restart_cold"
			}
			activeConfigID = ""
		}

		if activeConfigID != task.Config.ConfigID {
			if err := client.Configure(task.Config.Requested, opts.PacksDir, opts.RepoRoot); err != nil {
				// Configuration failed; record restart and fail gracefully if persistent.
				run.ProcessRestarts = append(run.ProcessRestarts, ProcessRestartEvent{
					Timestamp:   time.Now().UTC().Format(time.RFC3339),
					AfterIndex:  idx,
					RecordingID: task.Item.RecordingID,
					ConfigID:    task.Config.ConfigID,
					Reason:      "configure_error: " + err.Error(),
				})
				restartNeeded = true
				continue
			}
			if len(client.lastReadyCfg) > 0 {
				var rcfg engine.ResolvedConfig
				if json.Unmarshal(client.lastReadyCfg, &rcfg) == nil {
					attachResolvedConfig(run, task.Config.ConfigID, &rcfg)
				}
			}
			activeConfigID = task.Config.ConfigID

			// Optional warm-up clip on first task for this config.
			if opts.WarmupClips > 0 {
				for w := 0; w < opts.WarmupClips; w++ {
					_ = warmupTask(ctx, client, opts.RepoRoot, opts.DatasetRoot, task.Item)
				}
				if warmStateNext == "cold" {
					warmStateNext = "warm"
				}
			}
		}

		rec, traces := runSingleItem(ctx, client, opts, run, task, warmStateNext, audioCounts[task.Item.AudioSHA256] > 1)
		if warmStateNext != "warm" {
			warmStateNext = "warm"
		}
		if traceFile != nil && len(traces) > 0 {
			for _, ev := range traces {
				trLine, mErr := json.Marshal(RunTraceRecord{
					SchemaVersion: SchemaVersion,
					RunID:         run.RunID,
					RecordingID:   task.Item.RecordingID,
					ConfigID:      task.Config.ConfigID,
					Repetition:    task.Repetition,
					Event:         ev,
				})
				if mErr == nil {
					_, _ = traceFile.Write(append(trLine, '\n'))
				}
			}
			_ = traceFile.Sync()
		}

		if rec.Status == "timeout" || rec.Status == "crashed" {
			maxRSS := client.Close()
			if maxRSS > run.ChildMaxRSSBytes {
				run.ChildMaxRSSBytes = maxRSS
			}
			client = nil
			run.ProcessRestarts = append(run.ProcessRestarts, ProcessRestartEvent{
				Timestamp:   time.Now().UTC().Format(time.RFC3339),
				AfterIndex:  idx,
				RecordingID: task.Item.RecordingID,
				ConfigID:    task.Config.ConfigID,
				Reason:      rec.Status + ": " + rec.Error,
				MaxRSSBytes: maxRSS,
			})
			restartNeeded = true
			warmStateNext = "post_restart_cold"
		}

		line, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		if _, err := resFile.Write(append(line, '\n')); err != nil {
			return nil, err
		}
		_ = resFile.Sync()
		completed[key] = struct{}{}
		sinceCheckpoint++
		if sinceCheckpoint >= 25 {
			if err := WriteCheckpointKeys(runDir, run.RunID, completed); err != nil {
				return nil, err
			}
			sinceCheckpoint = 0
		}

		if opts.FailFast && rec.Status != "ok" {
			run.Status = StatusFailed
			break
		}
		if ctx.Err() != nil {
			run.Status = StatusInterrupted
			break
		}
	}

	if opts.CancelProbe && run.Status == StatusRunning && ctx.Err() == nil {
		if client == nil {
			var cerr error
			client, _, _, _, _, cerr = startCoreClient(ctx, opts, run.ExecutionPolicy, opts.ModelQuality, stderrFile)
			if cerr != nil {
				run.CancelProbe = &CancelProbeResult{Passed: false, Error: "startup: " + cerr.Error()}
			}
		}
		if client != nil {
			cpRes := runCancelProbeWithClient(ctx, client, opts.RepoRoot, opts.PacksDir)
			run.CancelProbe = &cpRes
			if !cpRes.Passed {
				run.Notes = strings.TrimSpace(run.Notes + " [cancel_probe FAILED: " + cpRes.Error + "]")
			}
		}
	}

	closeClient()
	if err := WriteCheckpointKeys(runDir, run.RunID, completed); err != nil {
		return nil, err
	}
	if run.Status == StatusRunning {
		if ctx.Err() != nil {
			run.Status = StatusInterrupted
		} else {
			run.Status = StatusCompleted
			run.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		}
	}
	if err := WriteJSONAtomic(run.ArtifactPaths.RunJSON, run); err != nil {
		return nil, err
	}
	// Derive summary files from authoritative records by streaming results.jsonl.
	summary, err := AggregateRunFromFile(run, run.ArtifactPaths.Results)
	if err != nil {
		return nil, err
	}
	_ = WriteJSONAtomic(run.ArtifactPaths.Summary, summary)
	_ = WriteSummaryCSV(filepath.Join(runDir, "summary.csv"), summary)
	return run, nil
}

func attachResolvedConfig(run *RunRecord, configID string, rcfg *engine.ResolvedConfig) {
	if rcfg == nil {
		return
	}
	loaded := make(map[string]string)
	if rcfg.StreamingModel != "" {
		loaded["streaming"] = rcfg.StreamingModel
	}
	if rcfg.WhisperModel != "" {
		loaded["whisper"] = rcfg.WhisperModel
	}
	if rcfg.ParakeetModel != "" {
		loaded["parakeet"] = rcfg.ParakeetModel
	}
	if rcfg.Qwen3Model != "" {
		loaded["qwen3"] = rcfg.Qwen3Model
	}
	if rcfg.Qwen3HiModel != "" {
		loaded["qwen3_hi"] = rcfg.Qwen3HiModel
	}
	for k, v := range rcfg.Models {
		if v != "" {
			loaded[k] = v
		}
	}
	resolved := &ResolvedConfigRecord{
		ModelPolicy:             rcfg.ModelPolicy,
		Threads:                 rcfg.Threads,
		LoadedModels:            loaded,
		SileroVADLoaded:         rcfg.SileroVADLoaded,
		SileroThreshold:         rcfg.SileroThreshold,
		MaxOfflineSeconds:       rcfg.MaxOfflineSeconds,
		QwenMaxTotalLen:         rcfg.QwenMaxTotalLen,
		QwenMaxNewTokens:        rcfg.QwenMaxNewTokens,
		WhisperMaxContextTokens: rcfg.WhisperMaxContextTokens,
		LIDPrefixMaxSeconds:     rcfg.LIDPrefixMaxSeconds,
	}
	for i := range run.Configurations {
		if run.Configurations[i].ConfigID == configID {
			run.Configurations[i].Resolved = resolved
		}
	}
}

func warmupTask(ctx context.Context, c *coreClient, repoRoot, datasetRoot string, item DatasetItem) error {
	audioPath := ResolveDatasetPathWithRoot(repoRoot, datasetRoot, item.AudioRelPath)
	samples, rate, err := eval.LoadWAV(audioPath)
	if err != nil {
		return err
	}
	if len(samples) > rate*2 {
		samples = samples[:rate*2]
	}
	_, err = c.Transcribe(ctx, samples, rate, false, 800, 30*time.Second, false)
	return err
}

func runSingleItem(ctx context.Context, c *coreClient, opts RunOptions, run *RunRecord, task PlanItem, warmState string, isDup bool) (ResultRecord, []engine.TraceEvent) {
	item := task.Item
	cfg := task.Config
	rec := ResultRecord{
		SchemaVersion:     SchemaVersion,
		RunID:             run.RunID,
		RecordingID:       item.RecordingID,
		DatasetID:         item.DatasetID,
		ConfigID:          cfg.ConfigID,
		Repetition:        task.Repetition,
		CompletedAt:       time.Now().UTC().Format(time.RFC3339),
		DurationS:         item.DurationS,
		WarmState:         warmState,
		Pacing:            cfg.Requested.Pacing,
		ExpectedLanguage:  item.ExpectedOutputLanguage,
		RequestedLanguage: cfg.Requested.PackLanguage,
		AllowedLanguages:  append([]string(nil), cfg.Requested.AllowedLanguages...),
		AudioSHA256:       item.AudioSHA256,
		ReferenceSHA256:   item.ReferenceSHA256,
	}
	if isDup && item.AudioSHA256 != "" {
		rec.AudioDuplicateGroup = item.AudioSHA256[:12]
	}

	audioPath := ResolveDatasetPathWithRoot(opts.RepoRoot, opts.DatasetRoot, item.AudioRelPath)
	samples, rate, err := eval.LoadWAV(audioPath)
	if err != nil {
		rec.Status = "failed"
		rec.Error = "load wav: " + err.Error()
		return rec, nil
	}
	if rate > 0 {
		rec.DurationS = float64(len(samples)) / float64(rate)
	}
	refText, err := ResolveItemReferenceWithRoot(opts.RepoRoot, opts.DatasetRoot, item)
	if err != nil {
		rec.Status = "failed"
		rec.Error = "load reference: " + err.Error()
		return rec, nil
	}
	if item.Visibility == "public" {
		rec.ReferenceText = refText
	}

	chunkSamples := (rate * cfg.Requested.AudioChunkMS) / 1000
	if chunkSamples <= 0 {
		chunkSamples = rate / 20
	}
	timeout := time.Duration(run.ExecutionPolicy.TimeoutFloorSec)*time.Second + time.Duration(rec.DurationS*4.0)*time.Second
	paced := cfg.Requested.Pacing == "paced"

	var beforeStats *coreRuntimeStats
	if run.ExecutionPolicy.InstrumentationLevel != "none" || run.ExecutionPolicy.SampleMemory {
		beforeStats, _ = c.PingStats(ctx)
	}

	out, err := c.Transcribe(ctx, samples, rate, paced, chunkSamples, timeout, run.ExecutionPolicy.SampleMemory)
	if err != nil {
		if ctx.Err() != nil {
			rec.Status = "failed"
			rec.Error = "cancelled"
		} else if strings.Contains(err.Error(), "timeout") {
			rec.Status = "timeout"
			rec.Error = err.Error()
		} else {
			rec.Status = "crashed"
			rec.Error = err.Error()
		}
		return rec, nil
	}

	var afterStats *coreRuntimeStats
	if run.ExecutionPolicy.InstrumentationLevel != "none" || run.ExecutionPolicy.SampleMemory {
		afterStats, _ = c.PingStats(ctx)
	}

	rec.Status = "ok"
	rec.DetectedLanguage = out.Lang

	if item.Visibility == "public" {
		rec.FinalText = out.FinalText
		rec.RawASRText = out.RawText
	}

	durMS := rec.DurationS * 1000.0
	var wallRTF, stopRatio float64
	if durMS > 0 {
		wallRTF = out.WallMS / durMS
		stopRatio = out.StopToFinalMS / durMS
	}
	rec.Latency = LatencyMetrics{
		WallMS:           out.WallMS,
		StopToFinalMS:    out.StopToFinalMS,
		FirstPartialMS:   out.FirstPartialMS,
		WallRTF:          wallRTF,
		StopToFinalRatio: stopRatio,
	}
	var traces []engine.TraceEvent
	if out.Metrics != nil {
		rec.ModelSequence = out.Metrics.ModelSequence
		rec.FallbackUsed = out.Metrics.FallbackUsed
		rec.TruncationWarning = out.Metrics.TruncationWarning
		rec.Latency.ChunkDrainMS = out.Metrics.ChunkDrainMS
		rec.Latency.PreviewJoinMS = out.Metrics.PreviewJoinMS
		rec.Latency.AssembleMS = out.Metrics.AssembleMS
		rec.Latency.PostProcessMS = out.Metrics.PostProcessMS
		rec.Latency.ChunkCount = out.Metrics.ChunkCount
		var natMS, lockMS float64
		for _, call := range out.Metrics.ModelCalls {
			natMS += call.DecodeMS
			lockMS += call.LockWaitMS
		}
		rec.Latency.NativeDecodeMS = natMS
		rec.Latency.LockWaitMS = lockMS
		traces = out.Metrics.Traces
	}
	rec.Resources = ResourceMetrics{
		RSSKiBAfter:       out.RSSKiBAfter,
		ProcessTreeRSSKiB: out.ProcessTreeRSSKiB,
		SampledPeakRSSKiB: out.SampledPeakRSSKiB,
	}
	if afterStats != nil {
		rec.Resources.HeapAllocBytes = afterStats.HeapAlloc
		rec.Resources.HeapInuseBytes = afterStats.HeapInuse
		rec.Resources.Goroutines = afterStats.Goroutines
		if beforeStats != nil {
			dUser := afterStats.UserCPUMS - beforeStats.UserCPUMS
			dSys := afterStats.SysCPUMS - beforeStats.SysCPUMS
			rec.Resources.UserCPUMS = round2(dUser)
			rec.Resources.SysCPUMS = round2(dSys)
			if out.WallMS > 0 {
				rec.Resources.CPUUtilPct = round2(((dUser + dSys) / out.WallMS) * 100.0)
			}
			rec.Resources.PageFaultsMinor = afterStats.MinFlt - beforeStats.MinFlt
			rec.Resources.PageFaultsMajor = afterStats.MajFlt - beforeStats.MajFlt
			rec.Resources.BlockIn = afterStats.Inblock - beforeStats.Inblock
			rec.Resources.BlockOut = afterStats.Oublock - beforeStats.Oublock
		}
	}
	if len(out.Warnings) > 0 {
		rec.Warnings = out.Warnings
	}

	scoreOpts := eval.ScoreOptions{
		Language:             item.Language,
		TokenizationStrategy: item.TokenizationStrategy,
	}
	det := eval.CompareDetailedWithOptions(refText, out.FinalText, scoreOpts)
	rec.Scores = &det
	rec.TokenizationUnit = det.TokenizationUnit
	rec.ErrorMetricLabel = det.ErrorMetricLabel
	if out.RawText != "" {
		rawDet := eval.CompareDetailedWithOptions(refText, out.RawText, scoreOpts)
		rec.RawScores = &rawDet
	}
	if det.Normalized.RefWords == 0 {
		ft := det.Normalized.WordEdits > 0 || det.Normalized.CharEdits > 0
		rec.FalseTranscription = &ft
		rec.HallucinatedWords = det.Normalized.Insertions
		rec.HallucinatedChars = det.Normalized.CharEdits
	} else {
		if item.ExpectedOutputLanguage != "" && strings.EqualFold(cfg.Requested.PackLanguage, "auto") {
			ok := languageMatches(out.Lang, item.ExpectedOutputLanguage)
			rec.LIDCorrect = &ok
		}
		wer := det.Normalized.WER()
		cer := det.Normalized.CER()
		rec.NormalizedWER = &wer
		rec.NormalizedCER = &cer
	}
	rec.ScriptError = checkScriptViolation(out.FinalText, item.ExpectedOutputScript)
	return rec, traces
}

var unicodeScriptTables = map[string]*unicode.RangeTable{
	"latin":      unicode.Latin,
	"devanagari": unicode.Devanagari,
	"arabic":     unicode.Arabic,
	"cyrillic":   unicode.Cyrillic,
	"han":        unicode.Han,
	"hiragana":   unicode.Hiragana,
	"katakana":   unicode.Katakana,
	"hangul":     unicode.Hangul,
	"tamil":      unicode.Tamil,
	"telugu":     unicode.Telugu,
	"bengali":    unicode.Bengali,
	"gujarati":   unicode.Gujarati,
	"gurmukhi":   unicode.Gurmukhi,
	"kannada":    unicode.Kannada,
	"malayalam":  unicode.Malayalam,
	"oriya":      unicode.Oriya,
	"thai":       unicode.Thai,
	"lao":        unicode.Lao,
	"khmer":      unicode.Khmer,
	"myanmar":    unicode.Myanmar,
	"greek":      unicode.Greek,
	"hebrew":     unicode.Hebrew,
}

func resolveExpectedScriptTables(expectedScript string) ([]*unicode.RangeTable, bool) {
	normSpec := strings.ToLower(strings.TrimSpace(expectedScript))
	if normSpec == "" || normSpec == "unknown" || normSpec == "mixed" {
		return nil, false
	}
	if normSpec == "japanese" {
		normSpec = "han+hiragana+katakana"
	} else if normSpec == "korean" {
		normSpec = "hangul+han"
	}
	parts := strings.FieldsFunc(normSpec, func(r rune) bool {
		return r == '+' || r == ',' || r == '/' || r == '|'
	})
	var tables []*unicode.RangeTable
	for _, p := range parts {
		if tbl, ok := unicodeScriptTables[strings.TrimSpace(p)]; ok {
			tables = append(tables, tbl)
		}
	}
	if len(tables) == 0 {
		return nil, false
	}
	return tables, true
}

func checkScriptViolation(text, expectedScript string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	allowed, enforced := resolveExpectedScriptTables(expectedScript)
	if !enforced {
		return false
	}
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		if !unicode.In(r, allowed...) {
			return true
		}
	}
	return false
}

// --- stdio core client ---

type stampedMsg struct {
	at  time.Time
	msg coreWireMsg
	eof bool
}

type coreRuntimeStats struct {
	HeapAlloc   uint64  `json:"heapAlloc"`
	HeapInuse   uint64  `json:"heapInuse"`
	HeapSys     uint64  `json:"heapSys"`
	StackInuse  uint64  `json:"stackInuse"`
	NumGC       uint32  `json:"numGC"`
	Goroutines  int     `json:"goroutines"`
	UserCPUMS   float64 `json:"userCpuMs"`
	SysCPUMS    float64 `json:"sysCpuMs"`
	MaxRSSBytes int64   `json:"maxRssBytes"`
	MinFlt      int64   `json:"minFlt"`
	MajFlt      int64   `json:"majFlt"`
	Inblock     int64   `json:"inblock"`
	Oublock     int64   `json:"oublock"`
}

type coreWireMsg struct {
	Type        string                 `json:"type"`
	PCM         []float32              `json:"pcm,omitempty"`
	Text        string                 `json:"text,omitempty"`
	RawText     string                 `json:"rawText,omitempty"`
	SampleRate  int                    `json:"sampleRate,omitempty"`
	Words       []string               `json:"words,omitempty"`
	Languages   []string               `json:"languages,omitempty"`
	Language    string                 `json:"language,omitempty"`
	Lang        string                 `json:"lang,omitempty"`
	Mode        string                 `json:"mode,omitempty"`
	CleanupMode string                 `json:"cleanupMode,omitempty"`
	Model       string                 `json:"model,omitempty"`
	Version     string                 `json:"version,omitempty"`
	Enabled     *bool                  `json:"enabled,omitempty"`
	MetricsFlag  *bool                  `json:"metrics,omitempty"`
	TraceFlag    *bool                  `json:"trace,omitempty"`
	Threads      *int                   `json:"threads,omitempty"`
	StripFillers *bool                  `json:"stripFillers,omitempty"`
	StatsFlag    bool                   `json:"stats,omitempty"`
	Build       *version.BuildInfo     `json:"build,omitempty"`
	Config      json.RawMessage        `json:"config,omitempty"`
	Metrics     *engine.SessionMetrics `json:"metricsData,omitempty"`
	Stats       *coreRuntimeStats      `json:"statsData,omitempty"`
}

type transcribeOutput struct {
	FinalText         string
	RawText           string
	Lang              string
	WallMS            float64
	StopToFinalMS     float64
	FirstPartialMS    *float64
	RSSKiBAfter       int64
	ProcessTreeRSSKiB int64
	SampledPeakRSSKiB int64
	Metrics           *engine.SessionMetrics
	Warnings          []string
}

type coreClient struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	msgCh        chan stampedMsg
	mu           sync.Mutex
	stderrWarns  []string
	lastReadyCfg json.RawMessage
	closedOnce   sync.Once
	maxRSSBytes  int64
}

func startCoreClient(ctx context.Context, opts RunOptions, policy ExecutionPolicy, qualityMode string, stderrLog io.Writer) (*coreClient, float64, int64, *engine.ResolvedConfig, *version.BuildInfo, error) {
	binAbs := opts.BinaryPath
	if !filepath.IsAbs(binAbs) {
		binAbs = filepath.Join(opts.RepoRoot, binAbs)
	}
	modelsAbs := opts.ModelsDir
	if !filepath.IsAbs(modelsAbs) {
		modelsAbs = filepath.Join(opts.RepoRoot, modelsAbs)
	}
	packsAbs := opts.PacksDir
	if !filepath.IsAbs(packsAbs) {
		packsAbs = filepath.Join(opts.RepoRoot, packsAbs)
	}

	args := []string{"-models", modelsAbs, "-packs", packsAbs}
	if opts.launchPack != "" {
		args = append(args, "-pack", opts.launchPack)
	}
	cmd := exec.Command(binAbs, args...)
	if opts.allocationStacks {
		cmd.Env = append(os.Environ(), "MallocStackLogging=lite")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, 0, nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, 0, nil, nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, 0, 0, nil, nil, err
	}

	c := &coreClient{
		cmd:   cmd,
		stdin: stdin,
		msgCh: make(chan stampedMsg, 256),
	}

	coldStart := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, 0, 0, nil, nil, err
	}

	// Drain stdout continuously so child never blocks on pipe writes.
	go func() {
		r := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, rErr := r.ReadBytes('\n')
			at := time.Now()
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var m coreWireMsg
				if json.Unmarshal([]byte(trimmed), &m) == nil {
					c.msgCh <- stampedMsg{at: at, msg: m}
				}
			}
			if rErr != nil {
				c.msgCh <- stampedMsg{at: time.Now(), eof: true}
				return
			}
		}
	}()

	// Drain stderr continuously to stderr.log and capture warnings.
	go func() {
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			_, _ = io.WriteString(stderrLog, line+"\n")
			if strings.Contains(line, "max_new_tokens") || strings.Contains(line, "too long") || strings.Contains(line, "warning") {
				c.mu.Lock()
				c.stderrWarns = append(c.stderrWarns, line)
				c.mu.Unlock()
			}
		}
	}()

	metricsFlag := policy.InstrumentationLevel == "metrics" || policy.InstrumentationLevel == "trace"
	traceFlag := policy.InstrumentationLevel == "trace"
	helloMsg := coreWireMsg{
		Type:        "hello",
		Mode:        qualityMode,
		CleanupMode: opts.CleanupMode,
		MetricsFlag: &metricsFlag,
		TraceFlag:   &traceFlag,
	}
	if metricsFlag && policy.ThreadsOverride > 0 {
		t := policy.ThreadsOverride
		helloMsg.Threads = &t
	}
	if metricsFlag && policy.StripFillers != nil {
		helloMsg.StripFillers = policy.StripFillers
	}
	if len(opts.launchAllowed) > 0 {
		if err := c.send(coreWireMsg{Type: "allowed_languages", Languages: opts.launchAllowed}); err != nil {
			_ = c.Close()
			return nil, 0, 0, nil, nil, err
		}
	}
	if err := c.send(helloMsg); err != nil {
		_ = c.Close()
		return nil, 0, 0, nil, nil, err
	}
	sm, err := c.waitFor(ctx, "ready", 60*time.Second, nil)
	if err != nil {
		_ = c.Close()
		return nil, 0, 0, nil, nil, fmt.Errorf("hello->ready: %w", err)
	}
	coldMS := float64(sm.at.Sub(coldStart)) / float64(time.Millisecond)
	initRSS := samplePIDRSSKiB(cmd.Process.Pid)

	var rcfg *engine.ResolvedConfig
	if len(sm.msg.Config) > 0 {
		var tmp engine.ResolvedConfig
		if json.Unmarshal(sm.msg.Config, &tmp) == nil {
			rcfg = &tmp
			c.lastReadyCfg = sm.msg.Config
		}
	}
	return c, coldMS, initRSS, rcfg, sm.msg.Build, nil
}

func (c *coreClient) send(m coreWireMsg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

func (c *coreClient) waitFor(ctx context.Context, wantType string, timeout time.Duration, onPartial func(stampedMsg)) (stampedMsg, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return stampedMsg{}, ctx.Err()
		case <-timer.C:
			return stampedMsg{}, fmt.Errorf("timeout waiting for %s after %s", wantType, timeout)
		case sm := <-c.msgCh:
			if sm.eof {
				return stampedMsg{}, fmt.Errorf("unexpected EOF waiting for %s", wantType)
			}
			if sm.msg.Type == "error" {
				return stampedMsg{}, fmt.Errorf("core error: %s", sm.msg.Text)
			}
			if sm.msg.Type == "partial" && onPartial != nil {
				onPartial(sm)
			}
			if sm.msg.Type == wantType {
				return sm, nil
			}
		}
	}
}

func (c *coreClient) PingStats(ctx context.Context) (*coreRuntimeStats, error) {
	if err := c.send(coreWireMsg{Type: "ping", StatsFlag: true}); err != nil {
		return nil, err
	}
	sm, err := c.waitFor(ctx, "pong", 10*time.Second, nil)
	if err != nil {
		return nil, err
	}
	return sm.msg.Stats, nil
}

func (c *coreClient) Configure(req RequestedConfig, packsDir, repoRoot string) error {
	c.mu.Lock()
	c.stderrWarns = nil
	c.mu.Unlock()

	if err := c.send(coreWireMsg{Type: "allowed_languages", Languages: req.AllowedLanguages}); err != nil {
		return err
	}
	strip := req.StripFillers
	if err := c.send(coreWireMsg{Type: "fillers", Enabled: &strip}); err != nil {
		return err
	}
	if err := c.send(coreWireMsg{Type: "pack", Language: req.PackLanguage}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sm, err := c.waitFor(ctx, "ready", 30*time.Second, nil)
	if err != nil {
		return err
	}
	if len(sm.msg.Config) > 0 {
		c.lastReadyCfg = sm.msg.Config
	}
	// Apply pack boosting dictionary explicitly just like dedub-eval if pack exists.
	if p, err := packs.FindByLanguage(filepath.Join(repoRoot, packsDir), req.PackLanguage); err == nil && p.BoostingDict != "" {
		dictPath := ResolveDatasetPath(repoRoot, p.BoostingDict)
		if words, err := packs.LoadDict(dictPath); err == nil {
			_ = c.send(coreWireMsg{Type: "vocab", Words: words})
		}
	} else {
		_ = c.send(coreWireMsg{Type: "vocab", Words: []string{}})
	}
	return nil
}

func (c *coreClient) Transcribe(ctx context.Context, samples []float32, rate int, paced bool, chunkSamples int, timeout time.Duration, sampleMem bool) (transcribeOutput, error) {
	c.mu.Lock()
	c.stderrWarns = nil
	c.mu.Unlock()

	var peakRSS int64
	stopPoll := make(chan struct{})
	var pollWG sync.WaitGroup
	if sampleMem && c.cmd.Process != nil {
		pid := c.cmd.Process.Pid
		pollWG.Add(1)
		go func() {
			defer pollWG.Done()
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				if r := samplePIDRSSKiB(pid); r > peakRSS {
					peakRSS = r
				}
				select {
				case <-stopPoll:
					return
				case <-ticker.C:
				}
			}
		}()
	}
	defer func() {
		close(stopPoll)
		pollWG.Wait()
	}()

	started := time.Now()
	if err := c.send(coreWireMsg{Type: "start", SampleRate: rate}); err != nil {
		return transcribeOutput{}, err
	}

	var firstPartial *float64
	drainNonBlocking := func() error {
		for {
			select {
			case sm := <-c.msgCh:
				if sm.eof {
					return fmt.Errorf("core exited during audio feed")
				}
				if sm.msg.Type == "error" {
					return fmt.Errorf("core error: %s", sm.msg.Text)
				}
				if sm.msg.Type == "partial" && strings.TrimSpace(sm.msg.Text) != "" && firstPartial == nil {
					v := float64(sm.at.Sub(started)) / float64(time.Millisecond)
					firstPartial = &v
				}
			default:
				return nil
			}
		}
	}

	for i := 0; i < len(samples); i += chunkSamples {
		if ctx.Err() != nil {
			return transcribeOutput{}, ctx.Err()
		}
		end := i + chunkSamples
		if end > len(samples) {
			end = len(samples)
		}
		if paced && rate > 0 {
			target := started.Add(time.Duration(float64(end) / float64(rate) * float64(time.Second)))
			if d := time.Until(target); d > 0 {
				select {
				case <-ctx.Done():
					return transcribeOutput{}, ctx.Err()
				case <-time.After(d):
				}
			}
		}
		if err := c.send(coreWireMsg{Type: "audio", PCM: samples[i:end]}); err != nil {
			return transcribeOutput{}, err
		}
		if err := drainNonBlocking(); err != nil {
			return transcribeOutput{}, err
		}
	}

	stopped := time.Now()
	if err := c.send(coreWireMsg{Type: "stop"}); err != nil {
		return transcribeOutput{}, err
	}
	finalMsg, err := c.waitFor(ctx, "final", timeout, func(sm stampedMsg) {
		if strings.TrimSpace(sm.msg.Text) != "" && firstPartial == nil {
			v := float64(sm.at.Sub(started)) / float64(time.Millisecond)
			firstPartial = &v
		}
	})
	if err != nil {
		return transcribeOutput{}, err
	}

	var afterRSS, treeRSS int64
	if c.cmd.Process != nil {
		afterRSS = samplePIDRSSKiB(c.cmd.Process.Pid)
		treeRSS = SampleProcessTreeRSSKiB(c.cmd.Process.Pid)
		if afterRSS > peakRSS {
			peakRSS = afterRSS
		}
	}
	c.mu.Lock()
	warns := append([]string(nil), c.stderrWarns...)
	c.mu.Unlock()

	return transcribeOutput{
		FinalText:         finalMsg.msg.Text,
		RawText:           finalMsg.msg.RawText,
		Lang:              finalMsg.msg.Lang,
		WallMS:            float64(finalMsg.at.Sub(started)) / float64(time.Millisecond),
		StopToFinalMS:     float64(finalMsg.at.Sub(stopped)) / float64(time.Millisecond),
		FirstPartialMS:    firstPartial,
		RSSKiBAfter:       afterRSS,
		ProcessTreeRSSKiB: treeRSS,
		SampledPeakRSSKiB: peakRSS,
		Metrics:           finalMsg.msg.Metrics,
		Warnings:          warns,
	}, nil
}

func (c *coreClient) Close() int64 {
	c.closedOnce.Do(func() {
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		done := make(chan error, 1)
		go func() {
			done <- c.cmd.Wait()
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			<-done
		}
		if c.cmd.ProcessState != nil {
			if ru, ok := c.cmd.ProcessState.SysUsage().(*syscall.Rusage); ok && ru != nil {
				if runtime.GOOS == "darwin" {
					c.maxRSSBytes = ru.Maxrss
				} else {
					c.maxRSSBytes = ru.Maxrss * 1024
				}
			}
		}
	})
	return c.maxRSSBytes
}

func samplePIDRSSKiB(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// RunCancelProbe runs a standalone protocol interruption test against dedub-core:
// start -> speech audio -> cancel -> start -> silence -> stop, verifying zero
// leaked audio or partial text appears in the second session's final output.
func RunCancelProbe(opts RunOptions) (*CancelProbeResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, _, _, _, _, err := startCoreClient(ctx, opts, ExecutionPolicy{InstrumentationLevel: "none"}, opts.ModelQuality, io.Discard)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	res := runCancelProbeWithClient(ctx, c, opts.RepoRoot, opts.PacksDir)
	return &res, nil
}

func runCancelProbeWithClient(ctx context.Context, c *coreClient, repoRoot, packsDir string) CancelProbeResult {
	startTime := time.Now()
	req := RequestedConfig{
		PackLanguage: "en",
		ModelQuality: "auto",
		StripFillers: true,
		Pacing:       "unpaced",
		AudioChunkMS: 50,
	}
	if err := c.Configure(req, packsDir, repoRoot); err != nil {
		return CancelProbeResult{Passed: false, DurationMS: round2(float64(time.Since(startTime)) / 1e6), Error: "configure: " + err.Error()}
	}
	speechPath := filepath.Join(repoRoot, "tests", "en", "0.wav")
	speech, rate, err := eval.LoadWAV(speechPath)
	if err != nil || rate <= 0 {
		return CancelProbeResult{Passed: false, Error: fmt.Sprintf("load %s: %v", speechPath, err)}
	}
	prefix := speech
	if len(prefix) > rate*2 {
		prefix = prefix[:rate*2]
	}
	if err := c.send(coreWireMsg{Type: "start", SampleRate: rate}); err != nil {
		return CancelProbeResult{Passed: false, Error: err.Error()}
	}
	chunk := rate / 20
	for i := 0; i < len(prefix); i += chunk {
		end := i + chunk
		if end > len(prefix) {
			end = len(prefix)
		}
		if err := c.send(coreWireMsg{Type: "audio", PCM: prefix[i:end]}); err != nil {
			return CancelProbeResult{Passed: false, Error: err.Error()}
		}
	}
	if err := c.send(coreWireMsg{Type: "cancel"}); err != nil {
		return CancelProbeResult{Passed: false, Error: err.Error()}
	}
	// Drain any pending partial events briefly, then send a fresh silent utterance.
	time.Sleep(50 * time.Millisecond)
drainLoop:
	for {
		select {
		case <-c.msgCh:
		default:
			break drainLoop
		}
	}
	silence := make([]float32, rate*3/2)
	out, err := c.Transcribe(ctx, silence, rate, false, chunk, 30*time.Second, false)
	durMS := round2(float64(time.Since(startTime)) / 1e6)
	if err != nil {
		return CancelProbeResult{Passed: false, DurationMS: durMS, Error: "follow-up session: " + err.Error()}
	}
	leaked := strings.TrimSpace(out.FinalText)
	if leaked != "" {
		words := len(strings.Fields(leaked))
		return CancelProbeResult{
			Passed:      false,
			DurationMS:  durMS,
			LeakedWords: words,
			LeakedText:  leaked,
			Error:       fmt.Sprintf("cancelled speech leaked %d word(s) into subsequent silence session", words),
		}
	}
	return CancelProbeResult{Passed: true, DurationMS: durMS}
}
