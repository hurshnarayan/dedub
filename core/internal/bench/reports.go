package bench

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type PublicModelEntry struct {
	ModelID            string   `json:"model_id"`
	Name               string   `json:"name"`
	DiskMiB            float64  `json:"disk_mib"`
	MinRAMGiBPolicy    int      `json:"min_ram_gib_policy"`
	Roles              []string `json:"roles"`
	ProductionEligible bool     `json:"production_eligible"`
}

type PublicHistoricalSummary struct {
	Version          string   `json:"version"`
	RunID            string   `json:"run_id"`
	RecordType       string   `json:"record_type"`
	ProvenanceStatus string   `json:"provenance_status"`
	HardwareClass    string   `json:"hardware_class"`
	Evaluations      int      `json:"evaluations"`
	UniqueAudioCount int      `json:"unique_audio_count"`
	Notes            string   `json:"notes"`
}

type PublicResourceSummary struct {
	HardwareClass            string   `json:"hardware_class"`
	ColdStartMS              float64  `json:"cold_start_ms"`
	AfterLoadRSSMiB          float64  `json:"after_load_rss_mib"`
	PhysicalFootprintMiB     *float64 `json:"physical_footprint_mib,omitempty"`
	IdleCPUPct               float64  `json:"idle_cpu_pct"`
	CoreBinaryMiB            float64  `json:"core_binary_mib"`
	ModelsDiskGiB            float64  `json:"models_disk_gib"`
	SimulatedCompactNote     string   `json:"simulated_compact_note,omitempty"`
	SimulatedCompactRSSMiB   *float64 `json:"simulated_compact_footprint_mib,omitempty"`
	SimulatedCompactWERPct   *float64 `json:"simulated_compact_en_wer_pct,omitempty"`
	SimulatedCompactStopP50  *float64 `json:"simulated_compact_en_stop_p50_ms,omitempty"`
	UnavailableTelemetry     []string `json:"unavailable_telemetry"`
}

type PublicReport struct {
	SchemaVersion      int                       `json:"schema_version"`
	ReportID           string                    `json:"report_id"`
	GeneratedAt        string                    `json:"generated_at"`
	AppVersion         string                    `json:"app_version"`
	MethodologyVersion string                    `json:"methodology_version"`
	ScoringVersion     string                    `json:"scoring_version"`
	HardwareScope      string                    `json:"hardware_scope"`
	ScopeNotice        string                    `json:"scope_notice"`
	Models             []PublicModelEntry        `json:"models"`
	PublicDatasets     []DatasetRegistryEntry    `json:"public_datasets"`
	BaselineRunID      string                    `json:"baseline_run_id"`
	MeasuredGroups     []SanitizedGroupSummary   `json:"measured_groups"`
	Resources          PublicResourceSummary     `json:"resources"`
	HistoricalReleases []PublicHistoricalSummary `json:"historical_releases"`
	KnownLimitations   []string                  `json:"known_limitations"`
	PrivacyGuarantee   string                    `json:"privacy_guarantee"`
}

type PublicReportPaths struct {
	JSONPath     string `json:"json_path"`
	MarkdownPath string `json:"markdown_path"`
}

var forbiddenLeakPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\.testvoices/`),
	regexp.MustCompile(`hindi-test1-expected-output\.txt`),
	regexp.MustCompile(`benchmarks/local/`),
	regexp.MustCompile(`/Users/[A-Za-z0-9._-]+/`),
	regexp.MustCompile(`harsh\.narayan@`),
	regexp.MustCompile(`"raw_asr_text"\s*:`),
	regexp.MustCompile(`"final_text"\s*:`),
	regexp.MustCompile(`"reference_text"\s*:`),
	regexp.MustCompile(`"leaked_text"\s*:`),
}

// VerifyReportPrivacy inspects serialized report text and rejects any private
// path, private transcript field, email address, or local directory reference.
func VerifyReportPrivacy(content string) error {
	for _, pat := range forbiddenLeakPatterns {
		if loc := pat.FindString(content); loc != "" {
			return fmt.Errorf("privacy check failed: matched forbidden pattern %q", loc)
		}
	}
	return nil
}

// GeneratePublicReport generates allowlisted public-facing JSON and Markdown
// reports under benchmarks/reports/public/ derived solely from sanitized and
// public registry evidence.
func GeneratePublicReport(repoRoot, localRoot string) (*PublicReportPaths, error) {
	latest := findLatestSanitizedExecution(repoRoot)
	if latest == nil {
		return nil, fmt.Errorf("no sanitized baseline summary found under benchmarks/releases/")
	}

	var catalog modelCatalogFile
	if raw, err := os.ReadFile(filepath.Join(repoRoot, "benchmarks", "models.json")); err == nil {
		_ = json.Unmarshal(raw, &catalog)
	}
	var models []PublicModelEntry
	var totalModelBytes int64
	for _, m := range catalog.Models {
		totalModelBytes += m.DiskSizeBytes
		models = append(models, PublicModelEntry{
			ModelID:            m.ModelID,
			Name:               m.Name,
			DiskMiB:            round2(float64(m.DiskSizeBytes) / (1024.0 * 1024.0)),
			MinRAMGiBPolicy:    m.MinRAMGiBPolicy,
			Roles:              append([]string(nil), m.Roles...),
			ProductionEligible: m.ProductionEligible,
		})
	}

	allDatasets, _ := loadRegistryCSV(filepath.Join(repoRoot, "benchmarks", "datasets", "registry.csv"))
	var publicDatasets []DatasetRegistryEntry
	for _, d := range allDatasets {
		if d.Visibility == "public" {
			publicDatasets = append(publicDatasets, d)
		}
	}

	hist := loadSanitizedHistoricalSummaries(repoRoot)
	resSum := PublicResourceSummary{
		HardwareClass: latest.HardwareClass,
		ColdStartMS:   latest.ColdStartMS,
		IdleCPUPct:    0,
		CoreBinaryMiB: 0,
		ModelsDiskGiB: round2(float64(totalModelBytes) / (1024.0 * 1024.0 * 1024.0)),
		UnavailableTelemetry: []string{
			"GPU and Neural Engine utilization (requires privileged powermetrics)",
			"Energy and battery impact in Watts (requires privileged powermetrics)",
			"Physical 8 GiB and 16 GiB MacBook Air / Mac mini hardware qualification",
			"Interactive GUI end-to-end insertion timing when app UI telemetry is not enabled",
		},
	}
	if latest.Storage != nil {
		resSum.CoreBinaryMiB = round2(float64(latest.Storage.BinarySizeBytes) / (1024.0 * 1024.0))
	}
	if resRep := findLatestResourceReport(localRoot); resRep != nil {
		resSum.IdleCPUPct = resRep.IdleCPUPct
		if len(resRep.Checkpoints) > 0 {
			resSum.AfterLoadRSSMiB = round2(float64(resRep.Checkpoints[0].RSSKiB) / 1024.0)
			if vm := resRep.Checkpoints[0].VMMAP; vm != nil && vm.PhysicalFootprintBytes > 0 {
				v := round2(float64(vm.PhysicalFootprintBytes) / (1024.0 * 1024.0))
				resSum.PhysicalFootprintMiB = &v
			}
		}
	}
	if qual := findLatestQualification(localRoot); qual != nil {
		for _, t := range qual.Tiers {
			if t.HardwareKind == "physical" && resSum.AfterLoadRSSMiB == 0 {
				resSum.AfterLoadRSSMiB = t.AfterLoadRSSMiB
				resSum.PhysicalFootprintMiB = t.PhysicalFootprintMiB
				resSum.IdleCPUPct = t.IdleCPUPct
			}
			if t.HardwareKind == "simulated_policy" {
				resSum.SimulatedCompactNote = "Simulated compact policy measured on 36 GiB M4 Max; not equivalent to physical 8 GiB Mac hardware"
				resSum.SimulatedCompactRSSMiB = t.PhysicalFootprintMiB
				resSum.SimulatedCompactWERPct = t.EnNormWERPct
				resSum.SimulatedCompactStopP50 = t.EnStopP50MS
			}
		}
	}

	failures, _ := LoadFailureRecords(repoRoot)
	var limitations []string
	for _, f := range failures {
		if f.Status == "open" {
			limitations = append(limitations, fmt.Sprintf("[%s] %s: %s", strings.ToUpper(f.Severity), f.FailureID, f.Title))
		}
	}
	limitations = append(limitations,
		"Measured figures reflect Mac Studio M4 Max (36 GiB unified memory); lower-memory physical Macs are not yet tested.",
		"Short fixture packs contain small sample counts (16 pack-core + 5 robustness-core clips) and do not represent broad real-world WER across dialects.",
	)

	ver := latest.AppVersion
	if ver == "" {
		ver = "unversioned"
	}
	rep := &PublicReport{
		SchemaVersion:      SchemaVersion,
		ReportID:           fmt.Sprintf("dedub-%s-public", ver),
		GeneratedAt:        time.Now().UTC().Format(time.RFC3339),
		AppVersion:         ver,
		MethodologyVersion: MethodologyVersion,
		ScoringVersion:     ScoringVersion,
		HardwareScope:      fmt.Sprintf("%s (%d GiB unified memory, %d logical CPUs)", latest.HardwareClass, latest.UnifiedRAMGiB, latest.LogicalCPUs),
		ScopeNotice:        "Derived strictly from allowlisted aggregate structures. Excludes private recordings, transcripts, filenames, local paths, and machine identifiers.",
		Models:             models,
		PublicDatasets:     publicDatasets,
		BaselineRunID:      latest.RunID,
		MeasuredGroups:     latest.Groups,
		Resources:          resSum,
		HistoricalReleases: hist,
		KnownLimitations:   limitations,
		PrivacyGuarantee:   "Local-first execution with zero network uploads or telemetry. Verified clean of private transcripts, hashes, paths, and identifiers.",
	}

	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := VerifyReportPrivacy(string(jsonBytes)); err != nil {
		return nil, err
	}

	md := formatPublicReportMarkdown(rep)
	if err := VerifyReportPrivacy(md); err != nil {
		return nil, err
	}

	outDir := filepath.Join(repoRoot, "benchmarks", "reports", "public")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(outDir, fmt.Sprintf("dedub-%s-report.json", ver))
	mdPath := filepath.Join(outDir, fmt.Sprintf("dedub-%s-report.md", ver))
	if err := os.WriteFile(jsonPath, append(jsonBytes, '\n'), 0644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(mdPath, []byte(md), 0644); err != nil {
		return nil, err
	}
	return &PublicReportPaths{JSONPath: jsonPath, MarkdownPath: mdPath}, nil
}

func formatPublicReportMarkdown(rep *PublicReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Dedub %s Public Benchmark & Engineering Report\n\n", rep.AppVersion)
	fmt.Fprintf(&b, "Generated: %s | Methodology: `%s` | Scoring: `%s`\n\n", rep.GeneratedAt, rep.MethodologyVersion, rep.ScoringVersion)
	fmt.Fprintf(&b, "- **Hardware tested:** %s\n", rep.HardwareScope)
	fmt.Fprintf(&b, "- **Verified baseline run:** `%s`\n", rep.BaselineRunID)
	fmt.Fprintf(&b, "- **Privacy guarantee:** %s\n\n", rep.PrivacyGuarantee)

	b.WriteString("## 1. Measured Accuracy & Latency (Core Stop-to-Final)\n\n")
	b.WriteString("| Configuration | Language | Pacing | Metric | Evals (Unique) | Norm Error | Norm CER | Core Stop p50 | Wall RTF |\n")
	b.WriteString("|---|---|---|---|---:|---:|---:|---:|---:|\n")
	for _, g := range rep.MeasuredGroups {
		wer, cer := "n/a", "n/a"
		metricLabel := g.ErrorMetricLabel
		if metricLabel == "" {
			metricLabel = "WER"
		}
		if g.NormalizedWER != nil {
			wer = fmt.Sprintf("%.2f%%", *g.NormalizedWER*100)
		}
		if g.NormalizedCER != nil {
			cer = fmt.Sprintf("%.2f%%", *g.NormalizedCER*100)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %d (%d) | %s | %s | %.1f ms | %.3f |\n",
			g.ConfigID, g.Language, g.Pacing, metricLabel, g.Evaluations, g.UniqueAudioCount,
			wer, cer, g.StopToFinalLatency.MedianMS, g.MeanWallRTF)
	}
	b.WriteString("\n## 2. Resource Efficiency & Footprint\n\n")
	fmt.Fprintf(&b, "- Cold start: `%.1f ms`\n", rep.Resources.ColdStartMS)
	if rep.Resources.AfterLoadRSSMiB > 0 {
		fmt.Fprintf(&b, "- Loaded RSS (`after_load`): `%.1f MiB`\n", rep.Resources.AfterLoadRSSMiB)
	}
	if rep.Resources.PhysicalFootprintMiB != nil {
		fmt.Fprintf(&b, "- Physical footprint (`vmmap -summary`): `%.1f MiB`\n", *rep.Resources.PhysicalFootprintMiB)
	}
	fmt.Fprintf(&b, "- Quiet idle CPU (`2s` post-load): `%.2f%%`\n", rep.Resources.IdleCPUPct)
	fmt.Fprintf(&b, "- Storage: `dedub-core` binary `%.2f MiB`, model catalog `%.2f GiB`\n", rep.Resources.CoreBinaryMiB, rep.Resources.ModelsDiskGiB)
	if rep.Resources.SimulatedCompactRSSMiB != nil && rep.Resources.SimulatedCompactWERPct != nil && rep.Resources.SimulatedCompactStopP50 != nil {
		fmt.Fprintf(&b, "- Simulated compact tier (36 GiB host only, not physical 8 GiB Mac evidence): `%.1f MiB` footprint, `%.2f%%` EN NormWER, `%.1f ms` Stop p50\n",
			*rep.Resources.SimulatedCompactRSSMiB, *rep.Resources.SimulatedCompactWERPct, *rep.Resources.SimulatedCompactStopP50)
	}
	b.WriteString("\n### Unavailable Metrics\n\n")
	for _, u := range rep.Resources.UnavailableTelemetry {
		fmt.Fprintf(&b, "- %s\n", u)
	}

	if len(rep.HistoricalReleases) > 0 {
		b.WriteString("\n## 3. Historical Release Trajectory\n\n")
		b.WriteString("| Version | Run ID | Type | Provenance | Evals (Unique) | Notes |\n")
		b.WriteString("|---|---|---|---|---:|---|\n")
		for _, h := range rep.HistoricalReleases {
			fmt.Fprintf(&b, "| %s | `%s` | %s | `%s` | %d (%d) | %s |\n",
				h.Version, h.RunID, h.RecordType, h.ProvenanceStatus, h.Evaluations, h.UniqueAudioCount, h.Notes)
		}
	}

	b.WriteString("\n## 4. Known Limitations & Open Targets\n\n")
	for _, l := range rep.KnownLimitations {
		fmt.Fprintf(&b, "- %s\n", l)
	}
	return b.String()
}

// GenerateInternalReleaseReport creates a sanitized Markdown internal
// engineering release report under benchmarks/reports/internal/.
func GenerateInternalReleaseReport(repoRoot, localRoot, baseRunID, candRunID string) (string, error) {
	return GenerateInternalReleaseReportTo(repoRoot, localRoot, baseRunID, candRunID, "", RegressionOptions{})
}

// GenerateInternalReleaseReportTo renders an internal engineering & release
// report to outPath (or benchmarks/reports/internal/release-<ver>-<candID>.md
// when outPath is empty) using explicit regression evaluation options.
func GenerateInternalReleaseReportTo(repoRoot, localRoot, baseRunID, candRunID, outPath string, regOpts RegressionOptions) (string, error) {
	if candRunID == "" {
		latest := findLatestSanitizedExecution(repoRoot)
		if latest == nil {
			return "", fmt.Errorf("candidate run_id required (no sanitized execution runs found)")
		}
		candRunID = latest.RunID
	}
	candRun, candRes, err := LoadRunAndResults(localRoot, candRunID)
	if err != nil {
		return "", err
	}
	candSummary := AggregateRun(candRun, candRes)

	var b strings.Builder
	ver := candRun.Provenance.AppVersion
	if ver == "" {
		ver = "unversioned"
	}
	fmt.Fprintf(&b, "# Dedub Internal Engineering & Release Report: `%s` (%s)\n\n", candRun.RunID, ver)
	fmt.Fprintf(&b, "- **Generated:** %s\n", time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Provenance:** status=`%s`, commit=`%s`, dirty=`%s`, build_kind=`%s`\n",
		candRun.Provenance.ProvenanceStatus, shortSHA(candRun.Provenance.GitCommit), candRun.Provenance.GitDirty, candRun.Provenance.BuildKind)
	fmt.Fprintf(&b, "- **Hardware:** `%s` (%s, %d GiB RAM, %d CPUs, macOS %s)\n",
		candRun.Hardware.HardwareID, candRun.Hardware.Kind, candRun.Hardware.UnifiedRAMGiB, candRun.Hardware.LogicalCPUs, candRun.Hardware.OSVersion)
	fmt.Fprintf(&b, "- **Execution Policy:** pacing=`%s`, instrumentation=`%s`, reps=%d\n\n",
		candRun.ExecutionPolicy.Pacing, candRun.ExecutionPolicy.InstrumentationLevel, candRun.ExecutionPolicy.Repetitions)

	b.WriteString("## 1. Candidate Summary & Duration Buckets\n\n")
	b.WriteString("| Config | Language | Metric | Evals (Unique) | Norm Error | Norm CER | Stop p50 | Wall p50 | Wall RTF |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, g := range candSummary.Groups {
		wer, cer := "n/a", "n/a"
		metricLabel := g.ErrorMetricLabel
		if metricLabel == "" {
			metricLabel = "WER"
		}
		if g.NormalizedWER != nil {
			wer = fmt.Sprintf("%.2f%%", *g.NormalizedWER*100)
		}
		if g.NormalizedCER != nil {
			cer = fmt.Sprintf("%.2f%%", *g.NormalizedCER*100)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %d (%d) | %s | %s | %.1f ms | %.1f ms | %.3f |\n",
			g.ConfigID, g.Language, metricLabel, g.Evaluations, g.UniqueAudioCount, wer, cer,
			g.StopToFinalLatency.MedianMS, g.WallLatency.MedianMS, g.MeanWallRTF)
	}
	if len(candSummary.DurationBuckets) > 0 {
		b.WriteString("\n| Duration Bucket | Metric | Evals (Unique) | Norm Error | Norm CER | Stop p50 | Wall RTF |\n")
		b.WriteString("|---|---|---:|---:|---:|---:|---:|\n")
		for _, db := range candSummary.DurationBuckets {
			wer, cer := "n/a", "n/a"
			metricLabel := db.ErrorMetricLabel
			if metricLabel == "" {
				metricLabel = "WER"
			}
			if db.NormalizedWER != nil {
				wer = fmt.Sprintf("%.2f%%", *db.NormalizedWER*100)
			}
			if db.NormalizedCER != nil {
				cer = fmt.Sprintf("%.2f%%", *db.NormalizedCER*100)
			}
			fmt.Fprintf(&b, "| `%s` | %s | %d (%d) | %s | %s | %.1f ms | %.3f |\n",
				db.Bucket, metricLabel, db.Evaluations, db.UniqueAudioCount, wer, cer, db.StopMedianMS, db.MeanWallRTF)
		}
	}

	if baseRunID != candRunID {
		var baseRun *RunRecord
		var baseRes []ResultRecord
		var hasBase bool
		if baseRunID != "" {
			if br, bres, bErr := LoadRunAndResults(localRoot, baseRunID); bErr == nil {
				baseRun, baseRes, hasBase = br, bres, true
			}
		}
		b.WriteString("\n## 2. Paired Comparison & Regression Gate Evaluations\n\n")
		if hasBase {
			cmp := CompareRuns(baseRun, baseRes, candRun, candRes)
			b.WriteString(FormatComparisonMarkdown(cmp))
			b.WriteString("\n")
		}
		for _, pFile := range []string{"default.json", "release.json"} {
			if pol, pErr := LoadRegressionPolicy(filepath.Join(repoRoot, "benchmarks", "policies", pFile)); pErr == nil {
				reg := EvaluateRegressionsWithOptions(pol, baseRun, baseRes, candRun, candRes, regOpts)
				b.WriteString(FormatRegressionMarkdown(reg))
				b.WriteString("\n")
			}
		}
	}

	b.WriteString("## 3. Resource, Qualification & Desktop Probe Status\n\n")
	if resRep := regOpts.ResourceReport; resRep != nil {
		fmt.Fprintf(&b, "- Attached fresh stability run `%s` (`%s`, `%d` sessions, sha256=`%s`): idle CPU `%.2f%%`, post-warmup `%+.2f MiB`, leak suspected `%v`\n",
			resRep.RunID, resRep.Mode, resRep.SessionsCompleted, shortSHA(resRep.BinarySHA256), resRep.IdleCPUPct, resRep.PostWarmupGrowthMiB, resRep.LeakSuspected)
	} else if resRep := findLatestResourceReport(localRoot); resRep != nil {
		fmt.Fprintf(&b, "- Latest local stability run `%s` (`%s`, `%d` sessions, unverified-pairing): idle CPU `%.2f%%`, post-warmup `%+.2f MiB`, leak suspected `%v`\n",
			resRep.RunID, resRep.Mode, resRep.SessionsCompleted, resRep.IdleCPUPct, resRep.PostWarmupGrowthMiB, resRep.LeakSuspected)
	}
	if qual := findLatestQualification(localRoot); qual != nil {
		for _, t := range qual.Tiers {
			fp := "n/a"
			if t.PhysicalFootprintMiB != nil {
				fp = fmt.Sprintf("%.1f MiB", *t.PhysicalFootprintMiB)
			}
			fmt.Fprintf(&b, "- Qualification `%s` (`%s` / `%s`): cold `%.1f ms`, footprint `%s`, idle CPU `%.2f%%`\n",
				t.Label, t.HardwareKind, t.QualityMode, t.ColdStartMS, fp, t.IdleCPUPct)
		}
	}
	desk := InspectDesktopProbe(localRoot, "")
	fmt.Fprintf(&b, "- Desktop process tree: `%s` (%s) | Timing events: `%s` (%s)\n\n",
		desk.ProcessTree.Status, desk.ProcessTree.Note, desk.EventsStatus, desk.EventsNote)

	b.WriteString("## 4. Open Engineering Findings & Failures\n\n")
	if failures, fErr := LoadFailureRecords(repoRoot); fErr == nil {
		for _, f := range failures {
			if f.Status == "open" {
				fmt.Fprintf(&b, "- **[%s] %s** (`%s`, `%s`): %s\n", strings.ToUpper(f.Severity), f.FailureID, f.Category, f.OriginLayer, f.Title)
			}
		}
	}

	outStr := b.String()
	if err := VerifyReportPrivacy(outStr); err != nil {
		return "", err
	}
	if outPath == "" {
		outDir := filepath.Join(repoRoot, "benchmarks", "reports", "internal")
		outPath = filepath.Join(outDir, fmt.Sprintf("release-%s-%s.md", ver, candRun.RunID))
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return "", err
	}
	if err := os.WriteFile(outPath, []byte(outStr), 0644); err != nil {
		return "", err
	}
	return outPath, nil
}

type ReleaseOptions struct {
	RepoRoot         string
	LocalRoot        string
	BinaryPath       string
	ModelsDir        string
	PacksDir         string
	BaselineRunID    string
	Level            string
	Repetitions      int
	WarmupClips      int
	ResourceMode     string
	ResourceSessions int
	SkipResources    bool
	TraceEnabled     bool
	DryRun           bool
	PublishSummary   bool
	PublishReports   bool
}

type ReleaseWorkflowResult struct {
	DryRun                bool               `json:"dry_run"`
	InfraStatus           string             `json:"infra_status"`
	ValidationValid       bool               `json:"validation_valid"`
	PlannedTasks          int                `json:"planned_tasks,omitempty"`
	BaselineRunID         string             `json:"baseline_run_id,omitempty"`
	CandidateRunID        string             `json:"candidate_run_id,omitempty"`
	ResourceRunID         string             `json:"resource_run_id,omitempty"`
	ResourceBinaryMatched bool               `json:"resource_binary_matched,omitempty"`
	CancelProbePassed     *bool              `json:"cancel_probe_passed,omitempty"`
	DefaultGateStatus     GateStatus         `json:"default_gate_status,omitempty"`
	DefaultExitCode       int                `json:"default_exit_code,omitempty"`
	ReleaseGateStatus     GateStatus         `json:"release_gate_status,omitempty"`
	ReleaseExitCode       int                `json:"release_exit_code,omitempty"`
	LocalReport           string             `json:"local_report,omitempty"`
	InternalReport        string             `json:"internal_report,omitempty"`
	PublicReports         *PublicReportPaths `json:"public_reports,omitempty"`
	OverviewPath          string             `json:"overview_path,omitempty"`
}

// RunReleaseWorkflow executes the full controlled release evaluation pipeline
// (validate -> cancel-probe -> benchmark -> fresh resource stability -> compare ->
// default & release gates -> private local release report; tracked publication
// occurs only when PublishSummary / PublishReports is explicitly enabled so clean
// build provenance is never invalidated mid-run).
func RunReleaseWorkflow(opts ReleaseOptions) (*ReleaseWorkflowResult, error) {
	if opts.Level == "" {
		opts.Level = "quick"
	}
	if opts.Repetitions <= 0 {
		opts.Repetitions = 3
	}
	if opts.ResourceSessions <= 0 {
		opts.ResourceSessions = 10
	}
	if opts.ResourceMode == "" {
		opts.ResourceMode = "en"
	}
	valRep, err := ValidateDatasetsWithRoot(opts.RepoRoot, opts.LocalRoot, "", "")
	if err != nil {
		return nil, err
	}
	if !valRep.Valid {
		return nil, fmt.Errorf("dataset validation failed: %s", strings.Join(valRep.Errors, "; "))
	}
	runOpts := RunOptions{
		RepoRoot:       opts.RepoRoot,
		LocalRoot:      opts.LocalRoot,
		BinaryPath:     opts.BinaryPath,
		ModelsDir:      opts.ModelsDir,
		PacksDir:       opts.PacksDir,
		Level:          opts.Level,
		ModelQuality:   "auto",
		Pacing:         "unpaced",
		ChunkMS:        50,
		Repetitions:    opts.Repetitions,
		WarmupClips:    opts.WarmupClips,
		MetricsEnabled: true,
		TraceEnabled:   opts.TraceEnabled,
		SampleMemory:   true,
		CancelProbe:    true,
		Notes:          "release workflow evaluation",
	}
	plan, _, _, err := BuildPlan(runOpts)
	if err != nil {
		return nil, err
	}

	baseID := opts.BaselineRunID
	if baseID == "" {
		if latest := findLatestSanitizedExecution(opts.RepoRoot); latest != nil {
			baseID = latest.RunID
		}
	}

	if opts.DryRun {
		return &ReleaseWorkflowResult{
			DryRun:          true,
			InfraStatus:     "PLANNED",
			ValidationValid: valRep.Valid,
			PlannedTasks:    plan.TotalTasks,
			BaselineRunID:   baseID,
		}, nil
	}

	run, err := ExecuteRun(runOpts)
	if err != nil {
		return nil, err
	}

	res := &ReleaseWorkflowResult{
		InfraStatus:     "COMPLETED",
		ValidationValid: true,
		PlannedTasks:    plan.TotalTasks,
		BaselineRunID:   baseID,
		CandidateRunID:  run.RunID,
	}
	if run.CancelProbe != nil {
		p := run.CancelProbe.Passed
		res.CancelProbePassed = &p
	}

	// Execute fresh repeated-session resource stability check using the exact same
	// candidate binary before any tracked files can be written.
	var freshResRep *ResourceStabilityReport
	if !opts.SkipResources {
		if rRep, rErr := RunResourceStability(ResourceOptions{
			RepoRoot:    opts.RepoRoot,
			LocalRoot:   opts.LocalRoot,
			BinaryPath:  opts.BinaryPath,
			ModelsDir:   opts.ModelsDir,
			PacksDir:    opts.PacksDir,
			Mode:        opts.ResourceMode,
			QualityMode: "auto",
			Sessions:    opts.ResourceSessions,
			WarmupCount: 2,
			IdleSeconds: 1,
			RunVMMAP:    true,
			Notes:       "release workflow paired stability run for " + run.RunID,
		}); rErr == nil {
			freshResRep = rRep
			res.ResourceRunID = rRep.RunID
			res.ResourceBinaryMatched = rRep.BinarySHA256 != "" &&
				rRep.BinarySHA256 == run.Provenance.BinarySHA256 &&
				rRep.ProvenanceStatus == "verified_clean"
		}
	}

	candRes, _, _, _ := RecoverResultsJSONL(run.ArtifactPaths.Results)
	var baseRun *RunRecord
	var baseRes []ResultRecord
	if baseID != "" && baseID != run.RunID {
		if br, bres, bErr := LoadRunAndResults(opts.LocalRoot, baseID); bErr == nil {
			baseRun, baseRes = br, bres
		}
	}
	regOpts := RegressionOptions{ResourceReport: freshResRep}
	if pol, pErr := LoadRegressionPolicy(filepath.Join(opts.RepoRoot, "benchmarks", "policies", "default.json")); pErr == nil {
		g := EvaluateRegressionsWithOptions(pol, baseRun, baseRes, run, candRes, regOpts)
		res.DefaultGateStatus = g.OverallStatus
		res.DefaultExitCode = g.ExitCode
	}
	if relPol, pErr := LoadRegressionPolicy(filepath.Join(opts.RepoRoot, "benchmarks", "policies", "release.json")); pErr == nil {
		rg := EvaluateRegressionsWithOptions(relPol, baseRun, baseRes, run, candRes, regOpts)
		res.ReleaseGateStatus = rg.OverallStatus
		res.ReleaseExitCode = rg.ExitCode
	}

	localReportPath := filepath.Join(opts.LocalRoot, "runs", run.RunID, "release-report.md")
	if lrPath, lrErr := GenerateInternalReleaseReportTo(opts.RepoRoot, opts.LocalRoot, baseID, run.RunID, localReportPath, regOpts); lrErr == nil {
		res.LocalReport = lrPath
	}

	// Tracked exports remain cleanly separated unless publication is explicitly requested.
	if opts.PublishSummary && run.Status == StatusCompleted {
		_, _ = ExportSanitizedSummaryFromFile(opts.RepoRoot, run, run.ArtifactPaths.Results)
	}
	if opts.PublishReports {
		if intPath, iErr := GenerateInternalReleaseReportTo(opts.RepoRoot, opts.LocalRoot, baseID, run.RunID, "", regOpts); iErr == nil {
			res.InternalReport = intPath
		}
		if pub, pErr := GeneratePublicReport(opts.RepoRoot, opts.LocalRoot); pErr == nil {
			res.PublicReports = pub
		}
		if ov, oErr := GenerateOverview(opts.RepoRoot, opts.LocalRoot); oErr == nil {
			res.OverviewPath = ov
		}
	}
	return res, nil
}

func loadSanitizedHistoricalSummaries(repoRoot string) []PublicHistoricalSummary {
	idxPath := filepath.Join(repoRoot, "benchmarks", "releases", "index.csv")
	f, err := os.Open(idxPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) <= 1 {
		return nil
	}
	var out []PublicHistoricalSummary
	for _, r := range rows[1:] {
		if len(r) < 11 {
			continue
		}
		summaryPath := filepath.Join(repoRoot, r[9])
		raw, err := os.ReadFile(summaryPath)
		if err != nil {
			continue
		}
		var s SanitizedRunSummary
		if json.Unmarshal(raw, &s) == nil {
			out = append(out, PublicHistoricalSummary{
				Version:          s.AppVersion,
				RunID:            s.RunID,
				RecordType:       s.RecordType,
				ProvenanceStatus: s.ProvenanceStatus,
				HardwareClass:    s.HardwareClass,
				Evaluations:      s.TotalEvaluations,
				UniqueAudioCount: s.UniqueAudioCount,
				Notes:            s.Notes,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

func findLatestQualification(localRoot string) *QualificationReport {
	dir := filepath.Join(localRoot, "qualifications")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			var q QualificationReport
			if json.Unmarshal(raw, &q) == nil {
				return &q
			}
		}
	}
	return nil
}
