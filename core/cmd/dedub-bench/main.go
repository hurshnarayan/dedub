// dedub-bench runs Dedub's permanent benchmark suites, validates datasets,
// resumes interrupted runs, compares baselines, imports historical artifacts,
// and regenerates derived reports from authoritative local results.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dedub/core/internal/bench"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	repoRoot := findRepoRoot()
	localRoot := resolveLocalRoot(repoRoot)

	var err error
	switch sub {
	case "run":
		err = cmdRun(repoRoot, localRoot, args)
	case "resume":
		err = cmdResume(repoRoot, localRoot, args)
	case "validate":
		err = cmdValidate(repoRoot, localRoot, args)
	case "compare":
		err = cmdCompare(repoRoot, localRoot, args)
	case "report":
		err = cmdReport(repoRoot, localRoot, args)
	case "regressions":
		os.Exit(cmdRegressions(repoRoot, localRoot, args))
	case "resources":
		err = cmdResources(repoRoot, localRoot, args)
	case "qualify":
		err = cmdQualify(repoRoot, localRoot, args)
	case "desktop-probe":
		err = cmdDesktopProbe(repoRoot, localRoot, args)
	case "query":
		err = cmdQuery(repoRoot, localRoot, args)
	case "overview":
		err = cmdOverview(repoRoot, localRoot, args)
	case "import-stabilization":
		err = cmdImportStab(repoRoot, localRoot, args)
	case "import-historical":
		err = cmdImportHistorical(repoRoot, localRoot, args)
	case "public-report":
		err = cmdPublicReport(repoRoot, localRoot, args)
	case "internal-report":
		err = cmdInternalReport(repoRoot, localRoot, args)
	case "release":
		err = cmdRelease(repoRoot, localRoot, args)
	case "publish-reports":
		err = cmdPublishReports(repoRoot, localRoot, args)
	case "register-dataset":
		err = cmdRegisterDataset(repoRoot, localRoot, args)
	case "cancel-probe":
		err = cmdCancelProbe(repoRoot, localRoot, args)
	case "cleanup":
		err = cmdCleanup(repoRoot, localRoot, args)
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "dedub-bench: unknown subcommand %q\n", sub)
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dedub-bench %s: %v\n", sub, err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Usage: dedub-bench <subcommand> [flags]

Subcommands:
  run                   Execute a new benchmark run against dedub-core
  resume <run-id>       Recover and resume an interrupted or stale run
  validate              Validate dataset manifests, SHA-256 checksums, and duplicates
  compare <base> <cand> Compare matched recordings between two runs
  regressions <b > <c>  Evaluate regression gates (exit codes: 0 PASS, 1 FAIL, 2 WARN, 3 INSUF, 4 INCOMP, 5 NOT_RUN)
  resources             Run repeated-session memory, CPU, heap, and vmmap stability suite
  qualify               Run physical + optional simulated compact hardware qualification
  desktop-probe         Inspect running Dedub desktop tree and opt-in desktop timing log
  query                 Targeted engineering query (--worst, --failures, --bottlenecks, --experiments, --coverage)
  overview              Regenerate compact benchmarks/OVERVIEW.md
  report <run-id>       Regenerate summary.json/summary.csv (and optional release summary)
  internal-report       Generate sanitized internal release Markdown report
  public-report         Generate allowlisted public JSON/Markdown report
  release               Execute controlled release evaluation pipeline (private artifacts by default)
  publish-reports       Publish sanitized tracked reports (releases/reports/OVERVIEW) cleanly after benchmarking
  register-dataset      Register an external JSONL manifest without copying media into Git
  cancel-probe          Verify start -> audio -> cancel -> start -> silence emits zero leak
  cleanup               Validate, run, or compare Smart Cleanup text-only benchmarks
  import-historical     Import v0.9.0 / v0.9.1 aggregate summaries (labeled aggregate-only)
  import-stabilization  Import v0.10.0 stabilization artifacts into local/imported & releases`)
}

func findRepoRoot() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	for cur := wd; ; cur = filepath.Dir(cur) {
		if _, err := os.Stat(filepath.Join(cur, "justfile")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return wd
		}
	}
}

func resolveLocalRoot(repoRoot string) string {
	if env := strings.TrimSpace(os.Getenv("DEDUB_BENCH_ARTIFACTS_DIR")); env != "" {
		return env
	}
	return filepath.Join(repoRoot, "benchmarks", "local")
}

func cmdRun(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	level := fs.String("level", "quick", "benchmark level: quick, targeted, regression, full, release")
	dataset := fs.String("dataset", "", "filter dataset_id")
	partition := fs.String("partition", "", "filter partition")
	lang := fs.String("lang", "", "filter language (en, hi, hinglish, auto)")
	allowed := fs.String("allowed", "", "comma-separated allowed languages for auto mode")
	quality := fs.String("quality", "auto", "model quality mode: auto, quality, compact")
	paced := fs.Bool("paced", false, "feed audio in real-time pacing")
	reps := fs.Int("reps", 1, "repetitions per recording")
	warmup := fs.Int("warmup", 1, "warm-up clips per configuration")
	binPath := fs.String("bin", "dedub-core", "path to dedub-core executable")
	modelsDir := fs.String("models", "models", "models directory")
	packsDir := fs.String("packs", "packs", "packs directory")
	noMetrics := fs.Bool("no-metrics", false, "disable hello.metrics instrumentation (baseline overhead check)")
	trace := fs.Bool("trace", false, "enable detailed per-chunk and per-stage traces.jsonl")
	sampleMem := fs.Bool("sample-memory", false, "poll ps RSS during each recording")
	failFast := fs.Bool("fail-fast", false, "stop immediately if any recording fails")
	dryRun := fs.Bool("dry-run", false, "print execution plan without running inference")
	publish := fs.Bool("publish-summary", false, "export typed sanitized summary to benchmarks/releases/")
	notes := fs.String("notes", "", "run notes")
	datasetRoot := fs.String("dataset-root", "", "external dataset root directory (avoids copying media into repo)")
	shard := fs.String("shard", "", "run subset shard in K/N form (e.g. 1/4)")
	limit := fs.Int("limit", 0, "max number of planned tasks (0 = unlimited)")
	seed := fs.Int64("seed", 0, "deterministic shuffle seed (0 = manifest order)")
	durBucket := fs.String("duration-bucket", "", "filter duration bucket (lt_1s, 1_5s, 5_15s, 15_30s, 30_60s, 60_120s, ge_120s)")
	origin := fs.String("origin", "", "filter origin (human, synthetic)")
	cancelProbe := fs.Bool("cancel-probe", false, "also run start -> audio -> cancel -> silence protocol leak check")
	threads := fs.Int("threads", 0, "benchmark-only inference thread override (0 = auto hardware policy)")
	noStripFillers := fs.Bool("no-strip-fillers", false, "ablation: disable filler-word removal during benchmark")
	cleanupMode := fs.String("cleanup-mode", "", "optional cleanup mode override: off, deterministic, smart_local")
	_ = fs.Parse(args)

	shardIdx, shardTotal, err := parseShardFlag(*shard)
	if err != nil {
		return err
	}

	pacing := "unpaced"
	if *paced {
		pacing = "paced"
	}
	var allowedList []string
	if strings.TrimSpace(*allowed) != "" {
		for _, p := range strings.Split(*allowed, ",") {
			if s := strings.TrimSpace(p); s != "" {
				allowedList = append(allowedList, s)
			}
		}
	}

	opts := bench.RunOptions{
		RepoRoot:       repoRoot,
		LocalRoot:      localRoot,
		BinaryPath:     *binPath,
		ModelsDir:      *modelsDir,
		PacksDir:       *packsDir,
		Level:          *level,
		DatasetID:      *dataset,
		Partition:      *partition,
		LanguageFilter: *lang,
		AllowedLangs:   allowedList,
		ModelQuality:   *quality,
		Pacing:         pacing,
		ChunkMS:        50,
		Repetitions:    *reps,
		WarmupClips:    *warmup,
		MetricsEnabled: !*noMetrics || *trace,
		TraceEnabled:   *trace,
		SampleMemory:   *sampleMem,
		FailFast:       *failFast,
		DryRun:         *dryRun,
		SimulatedHW:    strings.EqualFold(*quality, "compact"),
		Notes:          *notes,
		DatasetRoot:    *datasetRoot,
		ShardIndex:     shardIdx,
		ShardTotal:     shardTotal,
		Limit:          *limit,
		Seed:           *seed,
		DurationBucket: *durBucket,
		OriginFilter:   *origin,
		CancelProbe:    *cancelProbe,
		Threads:        *threads,
		NoStripFillers: *noStripFillers,
		CleanupMode:    *cleanupMode,
	}

	if *dryRun {
		plan, _, _, err := bench.BuildPlan(opts)
		if err != nil {
			return err
		}
		b, _ := json.MarshalIndent(plan, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	run, err := bench.ExecuteRun(opts)
	if err != nil {
		return err
	}
	resPath := run.ArtifactPaths.Results
	summary, err := bench.AggregateRunFromFile(run, resPath)
	if err != nil {
		return err
	}
	printRunSummary(summary)
	if *publish && run.Status == bench.StatusCompleted {
		outDir, err := bench.ExportSanitizedSummaryFromFile(repoRoot, run, resPath)
		if err != nil {
			return err
		}
		fmt.Printf("Published sanitized summary: %s\n", outDir)
	}
	if run.Status != bench.StatusCompleted {
		return fmt.Errorf("run %s finished with status %s", run.RunID, run.Status)
	}
	return nil
}

func cmdResume(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("resume", flag.ExitOnError)
	binPath := fs.String("bin", "dedub-core", "path to dedub-core executable")
	modelsDir := fs.String("models", "models", "models directory")
	packsDir := fs.String("packs", "packs", "packs directory")
	datasetRoot := fs.String("dataset-root", "", "external dataset root override")
	publish := fs.Bool("publish-summary", false, "export typed sanitized summary on completion")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: dedub-bench resume <run-id>")
	}
	runID := fs.Arg(0)
	opts := bench.RunOptions{
		RepoRoot:    repoRoot,
		LocalRoot:   localRoot,
		BinaryPath:  *binPath,
		ModelsDir:   *modelsDir,
		PacksDir:    *packsDir,
		DatasetRoot: *datasetRoot,
	}
	run, err := bench.ResumeRun(opts, runID)
	if err != nil {
		return err
	}
	resPath := run.ArtifactPaths.Results
	summary, err := bench.AggregateRunFromFile(run, resPath)
	if err != nil {
		return err
	}
	printRunSummary(summary)
	if *publish && run.Status == bench.StatusCompleted {
		outDir, err := bench.ExportSanitizedSummaryFromFile(repoRoot, run, resPath)
		if err != nil {
			return err
		}
		fmt.Printf("Published sanitized summary: %s\n", outDir)
	}
	return nil
}

func cmdValidate(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	dataset := fs.String("dataset", "", "validate only dataset_id")
	datasetRoot := fs.String("dataset-root", "", "external dataset root directory")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	rep, err := bench.ValidateDatasetsWithRoot(repoRoot, localRoot, *datasetRoot, *dataset)
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Printf("Validation: valid=%v datasets=%d recordings=%d duplicates=%d warnings=%d errors=%d\n",
			rep.Valid, rep.DatasetsChecked, rep.RecordingsChecked, len(rep.DuplicateAudio), len(rep.Warnings), len(rep.Errors))
		for _, w := range rep.Warnings {
			fmt.Printf("  WARN: %s\n", w)
		}
		for _, d := range rep.DuplicateAudio {
			fmt.Printf("  DUP-AUDIO [%s]: %s\n", d.SHA256[:12], strings.Join(d.RecordingIDs, ", "))
		}
		for _, e := range rep.Errors {
			fmt.Printf("  ERR: %s\n", e)
		}
	}
	if !rep.Valid {
		return fmt.Errorf("dataset validation failed (%d errors)", len(rep.Errors))
	}
	return nil
}

func cmdCompare(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("compare", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	outPath := fs.String("out", "", "optional output Markdown/JSON file path")
	_ = fs.Parse(args)
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: dedub-bench compare <baseline-run-id> <candidate-run-id>")
	}
	baseRun, baseRes, err := bench.LoadRunAndResults(localRoot, fs.Arg(0))
	if err != nil {
		return err
	}
	candRun, candRes, err := bench.LoadRunAndResults(localRoot, fs.Arg(1))
	if err != nil {
		return err
	}
	rep := bench.CompareRuns(baseRun, baseRes, candRun, candRes)
	var out string
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		out = string(b) + "\n"
	} else {
		out = bench.FormatComparisonMarkdown(rep)
	}
	fmt.Print(out)
	if *outPath != "" {
		dest := *outPath
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(repoRoot, dest)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, []byte(out), 0644); err != nil {
			return err
		}
	}
	return nil
}

func cmdReport(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	publish := fs.Bool("publish", false, "export sanitized summary to benchmarks/releases/")
	asJSON := fs.Bool("json", false, "print summary JSON")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: dedub-bench report <run-id>")
	}
	run, resPath, err := bench.LoadRunRecordOnly(localRoot, fs.Arg(0))
	if err != nil {
		return err
	}
	summary, err := bench.AggregateRunFromFile(run, resPath)
	if err != nil {
		return err
	}
	runDir := filepath.Dir(run.ArtifactPaths.RunJSON)
	if runDir == "" || runDir == "." {
		runDir = filepath.Join(localRoot, "runs", run.RunID)
	}
	_ = bench.WriteJSONAtomic(filepath.Join(runDir, "summary.json"), summary)
	_ = bench.WriteSummaryCSV(filepath.Join(runDir, "summary.csv"), summary)

	if *asJSON {
		b, _ := json.MarshalIndent(summary, "", "  ")
		fmt.Println(string(b))
	} else {
		printRunSummary(summary)
	}
	if *publish {
		outDir, err := bench.ExportSanitizedSummaryFromFile(repoRoot, run, resPath)
		if err != nil {
			return err
		}
		fmt.Printf("Published sanitized summary: %s\n", outDir)
	}
	return nil
}

func parseShardFlag(s string) (int, int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, nil
	}
	parts := strings.SplitN(s, "/", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid --shard %q (expected K/N)", s)
	}
	idx, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	tot, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || tot <= 0 || idx < 1 || idx > tot {
		return 0, 0, fmt.Errorf("invalid --shard %q (expected 1 <= K <= N)", s)
	}
	return idx, tot, nil
}

func cmdRegisterDataset(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("register-dataset", flag.ExitOnError)
	id := fs.String("id", "", "dataset_id")
	rev := fs.String("revision", "v1", "dataset revision")
	part := fs.String("partition", "dev", "partition: dev, regression, val, held_out, stress")
	vis := fs.String("visibility", "private", "visibility: private or public")
	manifest := fs.String("manifest", "", "path to JSONL manifest (relative to dataset-root or absolute)")
	dsRoot := fs.String("dataset-root", "", "external dataset root directory")
	notes := fs.String("notes", "", "dataset notes")
	_ = fs.Parse(args)
	entry, err := bench.RegisterExternalDataset(bench.RegisterDatasetOptions{
		RepoRoot:     repoRoot,
		LocalRoot:    localRoot,
		DatasetRoot:  *dsRoot,
		DatasetID:    *id,
		Revision:     *rev,
		Partition:    *part,
		Visibility:   *vis,
		ManifestPath: *manifest,
		Notes:        *notes,
	})
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(entry, "", "  ")
	fmt.Println(string(b))
	return nil
}

func cmdCancelProbe(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("cancel-probe", flag.ExitOnError)
	binPath := fs.String("bin", "dedub-core", "path to dedub-core executable")
	modelsDir := fs.String("models", "models", "models directory")
	packsDir := fs.String("packs", "packs", "packs directory")
	quality := fs.String("quality", "auto", "model quality mode")
	_ = fs.Parse(args)
	res, err := bench.RunCancelProbe(bench.RunOptions{
		RepoRoot:     repoRoot,
		LocalRoot:    localRoot,
		BinaryPath:   *binPath,
		ModelsDir:    *modelsDir,
		PacksDir:     *packsDir,
		ModelQuality: *quality,
	})
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(b))
	if !res.Passed {
		return fmt.Errorf("cancel-probe failed: %s", res.Error)
	}
	return nil
}

func cmdImportStab(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("import-stabilization", flag.ExitOnError)
	stabDir := fs.String("dir", "/Users/harsh/personal/go-projects/dedub-stabilization.NEnT3Lis", "path to stabilization artifact directory")
	_ = fs.Parse(args)
	ids, err := bench.ImportStabilizationArtifacts(repoRoot, localRoot, *stabDir)
	if err != nil {
		return err
	}
	fmt.Printf("Imported %d stabilization runs:\n", len(ids))
	for _, id := range ids {
		fmt.Printf("  - %s\n", id)
	}
	return nil
}

func cmdRegressions(repoRoot, localRoot string, args []string) int {
	fs := flag.NewFlagSet("regressions", flag.ExitOnError)
	policyPath := fs.String("policy", bench.DefaultPolicyPath(repoRoot), "regression policy JSON path")
	resourcesID := fs.String("resources", "", "optional matching resource stability run_id under local/resources/")
	strictWarn := fs.Bool("strict-warnings", false, "exit 2 on WARNING")
	allowLimited := fs.Bool("allow-limited-comparability", false, "evaluate deltas under WARNING when runs have LIMITED_COMPARABILITY")
	justification := fs.String("justification", "", "written justification required with --allow-limited-comparability")
	asJSON := fs.Bool("json", false, "output JSON")
	outPath := fs.String("out", "", "optional file output")
	_ = fs.Parse(args)
	if fs.NArg() < 2 {
		fmt.Fprintln(os.Stderr, "usage: dedub-bench regressions <baseline-run-id> <candidate-run-id>")
		return 2
	}
	pol, err := bench.LoadRegressionPolicy(*policyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load policy: %v\n", err)
		return 1
	}
	baseRun, baseRes, err := bench.LoadRunAndResults(localRoot, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "load baseline: %v\n", err)
		return 1
	}
	candRun, candRes, err := bench.LoadRunAndResults(localRoot, fs.Arg(1))
	if err != nil {
		fmt.Fprintf(os.Stderr, "load candidate: %v\n", err)
		return 1
	}
	var resRep *bench.ResourceStabilityReport
	if *resourcesID != "" {
		raw, rErr := os.ReadFile(filepath.Join(localRoot, "resources", *resourcesID, "resources.json"))
		if rErr != nil {
			fmt.Fprintf(os.Stderr, "load resources %s: %v\n", *resourcesID, rErr)
			return 1
		}
		var rr bench.ResourceStabilityReport
		if jErr := json.Unmarshal(raw, &rr); jErr != nil {
			fmt.Fprintf(os.Stderr, "parse resources %s: %v\n", *resourcesID, jErr)
			return 1
		}
		resRep = &rr
	}
	rep := bench.EvaluateRegressionsWithOptions(pol, baseRun, baseRes, candRun, candRes, bench.RegressionOptions{
		StrictWarnings:            *strictWarn,
		AllowLimitedComparability: *allowLimited,
		Justification:             *justification,
		ResourceReport:            resRep,
	})
	var out string
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		out = string(b) + "\n"
	} else {
		out = bench.FormatRegressionMarkdown(rep)
	}
	fmt.Print(out)
	if *outPath != "" {
		dest := *outPath
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(repoRoot, dest)
		}
		_ = os.MkdirAll(filepath.Dir(dest), 0755)
		_ = os.WriteFile(dest, []byte(out), 0644)
	}
	return rep.ExitCode
}

func cmdResources(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("resources", flag.ExitOnError)
	sessions := fs.Int("sessions", 100, "repeated sessions count (e.g. 10, 100, 500, 1000)")
	mode := fs.String("mode", "en", "language mode (en, hi, hinglish, auto, all)")
	allowed := fs.String("allowed", "", "comma-separated allowed languages when mode=auto")
	quality := fs.String("quality", "auto", "model quality mode")
	threads := fs.Int("threads", 0, "benchmark-only thread override (0 = auto)")
	warmup := fs.Int("warmup", 3, "warmup sessions")
	idle := fs.Int("idle", 3, "idle seconds after final session")
	var audioPaths []string
	fs.Func("audio", "audio path to replay (repeat to cycle through recordings)", func(path string) error {
		if path != "" {
			audioPaths = append(audioPaths, path)
		}
		return nil
	})
	fullAudio := fs.Bool("full-audio", false, "replay complete recordings instead of their first 1.5 seconds")
	launchPack := fs.Bool("launch-pack", false, "launch in the requested pack, as the desktop does")
	allocationStacks := fs.Bool("allocation-stacks", false, "record live native allocation stacks on macOS; diagnostic only")
	vmmap := fs.Bool("vmmap", true, "capture vmmap -summary at milestones")
	binPath := fs.String("bin", "dedub-core", "path to dedub-core binary")
	modelsDir := fs.String("models", "models", "models directory")
	packsDir := fs.String("packs", "packs", "packs directory")
	notes := fs.String("notes", "", "notes")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	var allowedList []string
	if strings.TrimSpace(*allowed) != "" {
		for _, p := range strings.Split(*allowed, ",") {
			if s := strings.TrimSpace(p); s != "" {
				allowedList = append(allowedList, s)
			}
		}
	}

	reports, err := bench.RunMultiModeResourceSuite(bench.ResourceOptions{
		RepoRoot:        repoRoot,
		LocalRoot:       localRoot,
		BinaryPath:      *binPath,
		ModelsDir:       *modelsDir,
		PacksDir:        *packsDir,
		Mode:            *mode,
		AllowedLangs:    allowedList,
		QualityMode:     *quality,
		ThreadsOverride: *threads,
		Sessions:        *sessions,
		WarmupCount:     *warmup,
		IdleSeconds:     *idle,
		AudioPaths:       audioPaths,
		FullAudio:        *fullAudio,
		LaunchPack:       *launchPack,
		AllocationStacks: *allocationStacks,
		RunVMMAP:        *vmmap,
		Notes:           *notes,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		if len(reports) == 1 {
			b, _ := json.MarshalIndent(reports[0], "", "  ")
			fmt.Println(string(b))
		} else {
			b, _ := json.MarshalIndent(reports, "", "  ")
			fmt.Println(string(b))
		}
		return nil
	}
	for _, rep := range reports {
		fmt.Printf("Resource Stability Run %s [%s/%s threads=%d] sessions=%d/%d coldStart=%.1fms configure=%.1fms idleCPU=%.2f%% leakSuspected=%v\n",
			rep.RunID, rep.Mode, rep.QualityMode, rep.ThreadsOverride, rep.SessionsCompleted, rep.SessionsRequested, rep.ColdStartMS, rep.ConfigureMS, rep.IdleCPUPct, rep.LeakSuspected)
		fmt.Printf("Growth: warmup=%+.2f MiB | postWarmup=%+.2f MiB (%.2f KiB/sess) | idleDelta=%+.2f MiB\n",
			rep.WarmupGrowthMiB, rep.PostWarmupGrowthMiB, rep.PostWarmupSlopeKiBPerSess, rep.IdleRetentionDeltaMiB)
		fmt.Printf("Storage: binary=%.2f MiB | models=%.2f GiB | %s\n",
			float64(rep.Storage.BinarySizeBytes)/(1024*1024), float64(rep.Storage.ModelsTotalBytes)/(1024*1024*1024), rep.Storage.AppBundleStatus)
		for _, cp := range rep.Checkpoints {
			vmInfo := ""
			if cp.VMMAP != nil && cp.VMMAP.Status == "measured" {
				vmInfo = fmt.Sprintf(" footprint=%.1fMiB mallocCount=%d frag=%.1f%%",
					float64(cp.VMMAP.PhysicalFootprintBytes)/(1024*1024), cp.VMMAP.MallocAllocCount, cp.VMMAP.MallocFragmentationPct)
			}
			fmt.Printf("  - %-18s iter=%4d rss=%.1fMiB treeRSS=%.1fMiB heap=%.2fMB gc=%d userCPU=%.0fms sysCPU=%.0fms%s\n",
				cp.Phase, cp.Iteration, float64(cp.RSSKiB)/1024.0, float64(cp.ProcessTreeRSSKiB)/1024.0,
				float64(cp.HeapAllocBytes)/(1024*1024), cp.NumGC, cp.UserCPUMS, cp.SysCPUMS, vmInfo)
		}
	}
	return nil
}

func cmdQualify(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("qualify", flag.ExitOnError)
	simCompact := fs.Bool("include-simulated-compact", true, "also measure simulated compact policy tier (explicitly segregated from physical)")
	quickBench := fs.Bool("with-accuracy", true, "run targeted EN accuracy pass per tier")
	binPath := fs.String("bin", "dedub-core", "path to dedub-core binary")
	modelsDir := fs.String("models", "models", "models directory")
	packsDir := fs.String("packs", "packs", "packs directory")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	rep, err := bench.QualifyHardware(bench.QualifyOptions{
		RepoRoot:                repoRoot,
		LocalRoot:               localRoot,
		BinaryPath:              *binPath,
		ModelsDir:               *modelsDir,
		PacksDir:                *packsDir,
		IncludeSimulatedCompact: *simCompact,
		RunQuickBench:           *quickBench,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("Hardware Qualification %s | host=%s (%d GiB, %d CPUs, %s) | %s\n",
		rep.QualificationID, rep.PhysicalHardware.HardwareID, rep.PhysicalHardware.UnifiedRAMGiB,
		rep.PhysicalHardware.LogicalCPUs, rep.PhysicalHardware.OSVersion, rep.ArtifactPath)
	for _, t := range rep.Tiers {
		wer := "n/a"
		if t.EnNormWERPct != nil {
			wer = fmt.Sprintf("%.2f%%", *t.EnNormWERPct)
		}
		p50 := "n/a"
		if t.EnStopP50MS != nil {
			p50 = fmt.Sprintf("%.1fms", *t.EnStopP50MS)
		}
		fp := "n/a"
		if t.PhysicalFootprintMiB != nil {
			fp = fmt.Sprintf("%.1fMiB", *t.PhysicalFootprintMiB)
		}
		fmt.Printf("  - %-28s [%s / %s] cold=%.1fms loadRSS=%.1fMiB endRSS=%.1fMiB footprint=%s idleCPU=%.2f%% EN_WER=%s EN_P50=%s\n",
			t.Label, t.HardwareKind, t.QualityMode, t.ColdStartMS, t.AfterLoadRSSMiB, t.PostSessionRSSMiB, fp, t.IdleCPUPct, wer, p50)
		if t.Warning != "" {
			fmt.Printf("    WARNING: %s\n", t.Warning)
		}
	}
	fmt.Printf("Desktop process tree: %s (%s)\n", rep.DesktopTree.Status, rep.DesktopTree.Note)
	for k, v := range rep.UnavailableMetrics {
		fmt.Printf("Unavailable [%s]: %s\n", k, v)
	}
	return nil
}

func cmdDesktopProbe(_ string, localRoot string, args []string) error {
	fs := flag.NewFlagSet("desktop-probe", flag.ExitOnError)
	eventsLog := fs.String("events-log", "", "path to opt-in DEDUB_BENCH_EVENTS_LOG JSONL")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	rep := bench.InspectDesktopProbe(localRoot, *eventsLog)
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("Desktop Process Tree: status=%s desktopPID=%d corePID=%d treeRSS=%.1f MiB (%s)\n",
		rep.ProcessTree.Status, rep.ProcessTree.DesktopPID, rep.ProcessTree.CorePID, rep.ProcessTree.ProcessTreeRSSMiB, rep.ProcessTree.Note)
	fmt.Printf("Desktop Timing Events: status=%s sessions=%d confirmed=%d (%s)\n",
		rep.EventsStatus, rep.Sessions, rep.ConfirmedCount, rep.EventsNote)
	if rep.EventsStatus == "measured" {
		fmt.Printf("  StopDrain P50=%.1fms | CoreStop P50=%.1fms | StopToDispatch P50=%.1fms | Confirmed=%d/%d\n",
			rep.StopDrainLatency.MedianMS, rep.CoreStopLatency.MedianMS, rep.StopToDispatch.MedianMS, rep.ConfirmedCount, rep.Sessions)
	}
	return nil
}

func cmdQuery(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("query", flag.ExitOnError)
	runID := fs.String("run", "", "run_id for --worst or --bottlenecks")
	lang := fs.String("lang", "", "filter by language")
	worst := fs.Int("worst", 0, "show N worst recordings")
	failures := fs.Bool("failures", false, "list failure records")
	bottlenecks := fs.Bool("bottlenecks", false, "rank stage/model decode bottlenecks from traces.jsonl")
	experiments := fs.Bool("experiments", false, "list experiment history")
	coverage := fs.Bool("coverage", false, "show registered dataset coverage")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	resp := bench.QueryResponse{RunID: *runID}
	switch {
	case *failures:
		resp.Query = "failures"
		f, err := bench.LoadFailureRecords(repoRoot)
		if err != nil {
			return err
		}
		resp.Failures = f
	case *experiments:
		resp.Query = "experiments"
		e, err := bench.LoadExperimentRecords(repoRoot)
		if err != nil {
			return err
		}
		resp.Experiments = e
	case *coverage:
		resp.Query = "coverage"
		c, err := bench.QueryDatasetCoverage(repoRoot, localRoot)
		if err != nil {
			return err
		}
		resp.Coverage = c
	case *bottlenecks:
		if *runID == "" {
			return fmt.Errorf("--bottlenecks requires --run <run-id>")
		}
		resp.Query = "bottlenecks"
		b, err := bench.QueryBottlenecks(localRoot, *runID)
		if err != nil {
			return err
		}
		resp.Bottlenecks = b
	default:
		if *runID == "" {
			return fmt.Errorf("specify --failures, --experiments, --coverage, or --run <run-id> (--worst / --bottlenecks)")
		}
		resp.Query = "worst"
		lim := *worst
		if lim <= 0 {
			lim = 10
		}
		w, err := bench.QueryWorst(localRoot, *runID, *lang, lim)
		if err != nil {
			return err
		}
		resp.Worst = w
	}

	if *asJSON {
		b, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	switch resp.Query {
	case "failures":
		for _, f := range resp.Failures {
			fmt.Printf("[%s/%s] %s (%s, %s): %s\n", strings.ToUpper(f.Status), strings.ToUpper(f.Severity), f.FailureID, f.Category, f.OriginLayer, f.Title)
		}
	case "experiments":
		for _, e := range resp.Experiments {
			fmt.Printf("[%s] %s: %s -> %s\n", strings.ToUpper(e.Decision), e.ExperimentID, e.Title, e.ResultsSummary)
		}
	case "coverage":
		for k, v := range resp.Coverage {
			fmt.Printf("%s: %d\n", k, v)
		}
	case "bottlenecks":
		for _, bn := range resp.Bottlenecks {
			fmt.Printf("%s / %s: calls=%d totalDecode=%.1fms avg=%.1fms lock=%.1fms trunc=%d\n",
				bn.Stage, bn.Model, bn.Calls, bn.TotalDecodeMS, bn.AvgDecodeMS, bn.TotalLockMS, bn.Truncations)
		}
	case "worst":
		for _, w := range resp.Worst {
			wer := "n/a"
			if w.NormalizedWER != nil {
				wer = fmt.Sprintf("%.2f%%", *w.NormalizedWER*100)
			}
			fmt.Printf("%s [%s/%s]: edits=%d/%d (%s) stop=%.1fms cpu=%.1f%% tags=%v\n",
				w.RecordingID, w.ConfigID, w.Language, w.WordEdits, w.RefWords, wer, w.StopToFinalMS, w.CPUUtilPct, w.FailureTags)
		}
	}
	return nil
}

func cmdOverview(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("overview", flag.ExitOnError)
	printOut := fs.Bool("print", true, "print generated OVERVIEW.md")
	_ = fs.Parse(args)
	outPath, err := bench.GenerateOverview(repoRoot, localRoot)
	if err != nil {
		return err
	}
	fmt.Printf("Generated %s\n", outPath)
	if *printOut {
		raw, err := os.ReadFile(outPath)
		if err == nil {
			fmt.Print(string(raw))
		}
	}
	return nil
}

func cmdImportHistorical(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("import-historical", flag.ExitOnError)
	_ = fs.Parse(args)
	ids, err := bench.ImportHistoricalReleases(repoRoot, localRoot)
	if err != nil {
		return err
	}
	fmt.Printf("Imported %d aggregate historical releases:\n", len(ids))
	for _, id := range ids {
		fmt.Printf("  - %s\n", id)
	}
	return nil
}

func cmdPublicReport(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("public-report", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output paths JSON")
	_ = fs.Parse(args)
	paths, err := bench.GeneratePublicReport(repoRoot, localRoot)
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(paths, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("Generated public reports (privacy-checked):\n  - %s\n  - %s\n", paths.JSONPath, paths.MarkdownPath)
	return nil
}

func cmdInternalReport(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("internal-report", flag.ExitOnError)
	baseID := fs.String("baseline", "", "baseline run ID for comparison & gates")
	candID := fs.String("candidate", "", "candidate run ID (defaults to latest release summary)")
	_ = fs.Parse(args)
	outPath, err := bench.GenerateInternalReleaseReport(repoRoot, localRoot, *baseID, *candID)
	if err != nil {
		return err
	}
	fmt.Printf("Generated internal release report: %s\n", outPath)
	return nil
}

func cmdRelease(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("release", flag.ExitOnError)
	binPath := fs.String("bin", "dedub-core", "path to dedub-core executable")
	modelsDir := fs.String("models", "models", "models directory")
	packsDir := fs.String("packs", "packs", "packs directory")
	baseID := fs.String("baseline", "", "baseline run ID")
	level := fs.String("level", "release", "benchmark level (quick, regression, full, release)")
	reps := fs.Int("reps", 3, "repetitions per recording")
	warmup := fs.Int("warmup", 1, "warm-up clips per configuration")
	resMode := fs.String("resource-mode", "en", "mode for fresh paired resource stability run")
	resSessions := fs.Int("resource-sessions", 10, "session count for fresh paired resource stability run")
	skipRes := fs.Bool("skip-resources", false, "skip fresh paired resource stability run (release gate will report NOT_RUN)")
	trace := fs.Bool("trace", false, "capture per-chunk traces.jsonl")
	dryRun := fs.Bool("dry-run", false, "plan release workflow without running inference")
	publishSummary := fs.Bool("publish-summary", false, "export candidate summary to tracked benchmarks/releases/ after evaluation")
	publishReports := fs.Bool("publish-reports", false, "publish tracked internal/public reports & OVERVIEW.md after evaluation")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	res, err := bench.RunReleaseWorkflow(bench.ReleaseOptions{
		RepoRoot:         repoRoot,
		LocalRoot:        localRoot,
		BinaryPath:       *binPath,
		ModelsDir:        *modelsDir,
		PacksDir:         *packsDir,
		BaselineRunID:    *baseID,
		Level:            *level,
		Repetitions:      *reps,
		WarmupClips:      *warmup,
		ResourceMode:     *resMode,
		ResourceSessions: *resSessions,
		SkipResources:    *skipRes,
		TraceEnabled:     *trace,
		DryRun:           *dryRun,
		PublishSummary:   *publishSummary,
		PublishReports:   *publishReports,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("Release Workflow (dry_run=%v infra=%s): valid=%v planned=%d baseline=%s candidate=%s resources=%s (bin_match=%v)\n",
		res.DryRun, res.InfraStatus, res.ValidationValid, res.PlannedTasks, res.BaselineRunID, res.CandidateRunID, res.ResourceRunID, res.ResourceBinaryMatched)
	if res.CandidateRunID != "" {
		fmt.Printf("  Default Gate: %s (exit %d) | Production Release Gate: %s (exit %d)\n",
			res.DefaultGateStatus, res.DefaultExitCode, res.ReleaseGateStatus, res.ReleaseExitCode)
		if res.LocalReport != "" {
			fmt.Printf("  Local Report (private): %s\n", res.LocalReport)
		}
		if res.InternalReport != "" {
			fmt.Printf("  Internal Report (published): %s\n", res.InternalReport)
		}
		if res.PublicReports != nil {
			fmt.Printf("  Public Reports (published): %s, %s\n", res.PublicReports.JSONPath, res.PublicReports.MarkdownPath)
		}
	}
	return nil
}

func cmdPublishReports(repoRoot, localRoot string, args []string) error {
	fs := flag.NewFlagSet("publish-reports", flag.ExitOnError)
	baseID := fs.String("baseline", "", "baseline run ID")
	candID := fs.String("candidate", "", "candidate run ID (required)")
	resID := fs.String("resources", "", "optional paired resource stability run_id")
	publishSummary := fs.Bool("publish-summary", false, "also export sanitized candidate summary to benchmarks/releases/")
	_ = fs.Parse(args)
	if *candID == "" {
		return fmt.Errorf("--candidate <run-id> required")
	}
	candRun, _, err := bench.LoadRunAndResults(localRoot, *candID)
	if err != nil {
		return err
	}
	if *publishSummary && candRun.Status == bench.StatusCompleted {
		if _, err := bench.ExportSanitizedSummaryFromFile(repoRoot, candRun, candRun.ArtifactPaths.Results); err != nil {
			return err
		}
	}
	var regOpts bench.RegressionOptions
	if *resID != "" {
		raw, rErr := os.ReadFile(filepath.Join(localRoot, "resources", *resID, "resources.json"))
		if rErr != nil {
			return fmt.Errorf("load resources %s: %w", *resID, rErr)
		}
		var rr bench.ResourceStabilityReport
		if jErr := json.Unmarshal(raw, &rr); jErr != nil {
			return fmt.Errorf("parse resources %s: %w", *resID, jErr)
		}
		regOpts.ResourceReport = &rr
	}
	intPath, err := bench.GenerateInternalReleaseReportTo(repoRoot, localRoot, *baseID, *candID, "", regOpts)
	if err != nil {
		return err
	}
	pubPaths, err := bench.GeneratePublicReport(repoRoot, localRoot)
	if err != nil {
		return err
	}
	ovPath, err := bench.GenerateOverview(repoRoot, localRoot)
	if err != nil {
		return err
	}
	fmt.Printf("Published sanitized reports:\n  - Internal: %s\n  - Public:   %s, %s\n  - Overview: %s\n",
		intPath, pubPaths.JSONPath, pubPaths.MarkdownPath, ovPath)
	return nil
}

func cmdCleanup(repoRoot, localRoot string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: dedub-bench cleanup <validate|run|compare> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "validate":
		rep, err := bench.ValidateCleanupDataset(repoRoot)
		if err != nil {
			return err
		}
		fmt.Printf("Cleanup validation: valid=%v cases=%d errors=%d warnings=%d\n",
			rep.Valid, rep.CasesChecked, len(rep.Errors), len(rep.Warnings))
		for _, lang := range []string{"en", "hi", "hinglish"} {
			fmt.Printf("  lang=%s total=%d (dev=%d, validation=%d, held_out=%d, final_held_out=%d, independent_eval=%d, final_eval_v4=%d, final_eval_v4c=%d)\n",
				lang, rep.ByLanguage[lang],
				rep.ByLangPartition[lang+"/dev"],
				rep.ByLangPartition[lang+"/validation"],
				rep.ByLangPartition[lang+"/held_out"],
				rep.ByLangPartition[lang+"/final_held_out"],
				rep.ByLangPartition[lang+"/independent_eval"],
				rep.ByLangPartition[lang+"/final_eval_v4"],
				rep.ByLangPartition[lang+"/final_eval_v4c"])
		}
		for _, w := range rep.Warnings {
			fmt.Printf("  WARN: %s\n", w)
		}
		for _, e := range rep.Errors {
			fmt.Printf("  ERR:  %s\n", e)
		}
		if !rep.Valid {
			return fmt.Errorf("cleanup dataset validation failed")
		}
		return nil
	case "run":
		fs := flag.NewFlagSet("cleanup run", flag.ExitOnError)
		provider := fs.String("provider", "go-deterministic", "provider id (go-deterministic, stdio-json, or custom label with --provider-cmd)")
		providerCmd := fs.String("provider-cmd", "", "external stdio-json cleanup worker command")
		providerArgs := fs.String("provider-args", "", "space-separated args for --provider-cmd")
		partition := fs.String("partition", "dev", "partition filter: dev, validation, held_out, final_held_out, independent_eval, final_eval_v4, final_eval_v4c, all")
		lang := fs.String("lang", "all", "language filter: en, hi, hinglish, all")
		limit := fs.Int("limit", 0, "optional max cases")
		noFillers := fs.Bool("no-strip-fillers", false, "disable filler stripping for go-deterministic")
		postprocessGo := fs.Bool("postprocess-go", false, "apply deterministic Go ITN/tech/vocab post-processing after external provider output")
		validateGo := fs.Bool("validate-go", false, "run ValidateCleanupOutput safety fallback on invalid outputs")
		supportedLangs := fs.String("supported-langs", "all", "comma-separated languages natively supported by candidate (e.g. en or en,hi,hinglish)")
		_ = fs.Parse(rest)

		var pArgs []string
		if strings.TrimSpace(*providerArgs) != "" {
			pArgs = strings.Fields(*providerArgs)
		}
		var sLangs []string
		for _, tok := range strings.Split(*supportedLangs, ",") {
			if t := strings.TrimSpace(tok); t != "" && strings.ToLower(t) != "all" {
				sLangs = append(sLangs, t)
			}
		}
		sum, err := bench.RunCleanupBenchmark(bench.CleanupRunOptions{
			RepoRoot:       repoRoot,
			LocalRoot:      localRoot,
			ProviderID:     *provider,
			ProviderCmd:    *providerCmd,
			ProviderArgs:   pArgs,
			Partition:      *partition,
			Language:       *lang,
			Limit:          *limit,
			StripFillers:   !*noFillers,
			PostProcessGo:  *postprocessGo,
			ValidateGo:     *validateGo,
			SupportedLangs: sLangs,
		})
		if err != nil {
			return err
		}
		fmt.Printf("Cleanup Run %s | provider=%s partition=%s lang=%s cases=%d\n",
			sum.RunID, sum.ProviderID, sum.Partition, sum.Language, sum.TotalCases)
		printCleanupGroup := func(g bench.CleanupAggregateGroup) {
			p95 := g.Latency.MaxMS
			if g.Latency.P95MS != nil {
				p95 = *g.Latency.P95MS
			}
			fmt.Printf("  - %-12s n=%3d raw=%.1f%% pp=%.1f%% deliv=%.1f%% factRet=%.1f%%(%d/%d) sumErr=%d norm=%.1f%% f1=%.3f rawF/Q/S/R=%d/%d/%d/%d corr=%.1f%%(%d/%d) unsup=%d p50=%.1fms p95=%.1fms cold=%.1fms\n",
				g.Key, g.Cases, g.ModelAcceptableRate*100, g.PostProcessedAcceptRt*100, g.AcceptableRate*100,
				g.MeanFactRetentionRate*100, g.RetainedFactsTotal, g.RequiredFactsTotal, g.UnwantedSummaryCnt,
				g.NormalizedMatchRate*100, g.MeanTokenF1,
				g.ModelRawFactErrors, g.ModelRawQALeakCount, g.ModelRawScriptErrCount, g.ModelRawTruncRefCount,
				g.CorrectionAccRate*100, g.CorrectionResolved, g.CorrectionCases,
				g.UnsupportedCases, g.Latency.MedianMS, p95, g.ColdLatencyMS)
		}
		printCleanupGroup(sum.Overall)
		for _, l := range []string{"en", "hi", "hinglish"} {
			if g, ok := sum.ByLanguage[l]; ok {
				printCleanupGroup(g)
			}
		}
		for _, wb := range []string{"ordinary_natural", "correction_and_stress"} {
			if g, ok := sum.ByWorkload[wb]; ok {
				printCleanupGroup(g)
			}
		}
		if g, ok := sum.ByForm["long_form"]; ok {
			printCleanupGroup(g)
		}
		for _, cat := range []string{"asr_error_recovery", "asr_negative_control", "conversational_questions", "natural_restructuring"} {
			if g, ok := sum.ByCategory[cat]; ok {
				printCleanupGroup(g)
			}
		}
		if len(sum.Overall.FactTypeRetention) > 0 {
			fmt.Printf("  FactRetentionByType: %v\n", sum.Overall.FactTypeRetention)
		}
		return nil
	case "compare":
		if len(rest) < 2 {
			return fmt.Errorf("usage: dedub-bench cleanup compare <baseline-run-id> <candidate-run-id>")
		}
		out, err := bench.CompareCleanupRuns(localRoot, rest[0], rest[1])
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	default:
		return fmt.Errorf("unknown cleanup subcommand %q (expected validate|run|compare)", sub)
	}
}

func printRunSummary(s *bench.SanitizedRunSummary) {
	fmt.Printf("Run %s [%s] status=%s provenance=%s app=%s commit=%s (dirty=%s)\n",
		s.RunID, s.BenchmarkType, s.Status, s.ProvenanceStatus, s.AppVersion, s.GitCommit, s.GitDirty)
	fmt.Printf("Hardware: %s (%s, %d GiB RAM, %d CPUs) | Eval=%d UniqueAudio=%d OK=%d Failed=%d Restarts=%d\n",
		s.HardwareClass, s.HardwareKind, s.UnifiedRAMGiB, s.LogicalCPUs,
		s.TotalEvaluations, s.UniqueAudioCount, s.OKCount, s.FailedCount, s.ProcessRestartCount)
	if s.ColdStartMS > 0 {
		fmt.Printf("Startup: cold=%.1f ms initRSS=%.1f MiB childMaxRSS=%.1f MiB\n",
			s.ColdStartMS, s.InitialRSSMiB, s.ChildMaxRSSMiB)
	}
	for _, g := range s.Groups {
		wer := "n/a"
		if g.NormalizedWER != nil {
			wer = fmt.Sprintf("%.2f%%", *g.NormalizedWER*100)
		}
		cer := "n/a"
		if g.NormalizedCER != nil {
			cer = fmt.Sprintf("%.2f%%", *g.NormalizedCER*100)
		}
		lid := ""
		if g.LIDTested > 0 {
			lid = fmt.Sprintf(" LID=%d/%d", g.LIDCorrect, g.LIDTested)
		}
		metricLabel := g.ErrorMetricLabel
		if metricLabel == "" {
			metricLabel = "WER"
		}
		fmt.Printf("  - %s [%s/%s] n=%d (unique=%d): Norm%s=%s NormCER=%s StopP50=%.1fms WallP50=%.1fms WallRTF=%.3f%s\n",
			g.ConfigID, g.Language, g.Pacing, g.Evaluations, g.UniqueAudioCount,
			metricLabel, wer, cer, g.StopToFinalLatency.MedianMS, g.WallLatency.MedianMS, g.MeanWallRTF, lid)
	}
}
