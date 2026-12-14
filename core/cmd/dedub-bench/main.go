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
	case "query":
		err = cmdQuery(repoRoot, localRoot, args)
	case "overview":
		err = cmdOverview(repoRoot, localRoot, args)
	case "import-stabilization":
		err = cmdImportStab(repoRoot, localRoot, args)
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
  query                 Targeted engineering query (--worst, --failures, --bottlenecks, --experiments, --coverage)
  overview              Regenerate compact benchmarks/OVERVIEW.md
  report <run-id>       Regenerate summary.json/summary.csv (and optional release summary)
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
	_ = fs.Parse(args)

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
	_, results, err := bench.LoadRunAndResults(localRoot, run.RunID)
	if err != nil {
		return err
	}
	summary := bench.AggregateRun(run, results)
	printRunSummary(summary)
	if *publish && run.Status == bench.StatusCompleted {
		outDir, err := bench.ExportSanitizedSummary(repoRoot, run, results)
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
	publish := fs.Bool("publish-summary", false, "export typed sanitized summary on completion")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: dedub-bench resume <run-id>")
	}
	runID := fs.Arg(0)
	opts := bench.RunOptions{
		RepoRoot:   repoRoot,
		LocalRoot:  localRoot,
		BinaryPath: *binPath,
		ModelsDir:  *modelsDir,
		PacksDir:   *packsDir,
	}
	run, err := bench.ResumeRun(opts, runID)
	if err != nil {
		return err
	}
	_, results, err := bench.LoadRunAndResults(localRoot, run.RunID)
	if err != nil {
		return err
	}
	summary := bench.AggregateRun(run, results)
	printRunSummary(summary)
	if *publish && run.Status == bench.StatusCompleted {
		outDir, err := bench.ExportSanitizedSummary(repoRoot, run, results)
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
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	rep, err := bench.ValidateDatasets(repoRoot, localRoot, *dataset)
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
	run, results, err := bench.LoadRunAndResults(localRoot, fs.Arg(0))
	if err != nil {
		return err
	}
	summary := bench.AggregateRun(run, results)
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
		outDir, err := bench.ExportSanitizedSummary(repoRoot, run, results)
		if err != nil {
			return err
		}
		fmt.Printf("Published sanitized summary: %s\n", outDir)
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
	strictWarn := fs.Bool("strict-warnings", false, "exit 2 on WARNING")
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
	rep := bench.EvaluateRegressions(pol, baseRun, baseRes, candRun, candRes, *strictWarn)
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
	mode := fs.String("mode", "en", "language mode (en, hi, hinglish, auto)")
	allowed := fs.String("allowed", "", "comma-separated allowed languages when mode=auto")
	quality := fs.String("quality", "auto", "model quality mode")
	warmup := fs.Int("warmup", 3, "warmup sessions")
	idle := fs.Int("idle", 3, "idle seconds after final session")
	audio := fs.String("audio", "", "optional audio relpath")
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

	rep, err := bench.RunResourceStability(bench.ResourceOptions{
		RepoRoot:     repoRoot,
		LocalRoot:    localRoot,
		BinaryPath:   *binPath,
		ModelsDir:    *modelsDir,
		PacksDir:     *packsDir,
		Mode:         *mode,
		AllowedLangs: allowedList,
		QualityMode:  *quality,
		Sessions:     *sessions,
		WarmupCount:  *warmup,
		IdleSeconds:  *idle,
		AudioRelPath: *audio,
		RunVMMAP:     *vmmap,
		Notes:        *notes,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("Resource Stability Run %s [%s/%s] sessions=%d/%d coldStart=%.1fms leakSuspected=%v\n",
		rep.RunID, rep.Mode, rep.QualityMode, rep.SessionsCompleted, rep.SessionsRequested, rep.ColdStartMS, rep.LeakSuspected)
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
		fmt.Printf("  - %-12s iter=%4d rss=%.1fMiB treeRSS=%.1fMiB heap=%.2fMB gc=%d userCPU=%.0fms sysCPU=%.0fms%s\n",
			cp.Phase, cp.Iteration, float64(cp.RSSKiB)/1024.0, float64(cp.ProcessTreeRSSKiB)/1024.0,
			float64(cp.HeapAllocBytes)/(1024*1024), cp.NumGC, cp.UserCPUMS, cp.SysCPUMS, vmInfo)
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
		fmt.Printf("  - %s [%s/%s] n=%d (unique=%d): NormWER=%s NormCER=%s StopP50=%.1fms WallP50=%.1fms WallRTF=%.3f%s\n",
			g.ConfigID, g.Language, g.Pacing, g.Evaluations, g.UniqueAudioCount,
			wer, cer, g.StopToFinalLatency.MedianMS, g.WallLatency.MedianMS, g.MeanWallRTF, lid)
	}
}
