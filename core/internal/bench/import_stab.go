package bench

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dedub/core/internal/eval"
)

type stabIsolationBuilds struct {
	SHA256  map[string]string `json:"sha256"`
	Machine []string          `json:"machine"`
}

type stabRow struct {
	Kind               string   `json:"kind"`
	ColdMS             float64  `json:"cold_ms"`
	RSSKiB             int64    `json:"rss_kib"`
	Version            string   `json:"version"`
	Model              string   `json:"model"`
	Mode               string   `json:"mode"`
	Allowed            []string `json:"allowed"`
	Clip               string   `json:"clip"`
	DurationS          float64  `json:"duration_s"`
	Actual             string   `json:"actual"`
	Reference          string   `json:"reference"`
	Lang               string   `json:"lang"`
	ExpectedLang       *string  `json:"expected_lang"`
	WallMS             float64  `json:"wall_ms"`
	StopMS             float64  `json:"stop_ms"`
	FirstPartialMS     *float64 `json:"first_partial_ms"`
	PeakSampledRSSKiB  *int64   `json:"peak_sampled_rss_kib"`
	Paced              *bool    `json:"paced"`
	WordEdits          int      `json:"word_edits"`
	RefWords           int      `json:"ref_words"`
	CharEdits          int      `json:"char_edits"`
	RefChars           int      `json:"ref_chars"`
	Scores             *struct {
		Strict     *stabEdit `json:"Strict"`
		Normalized *stabEdit `json:"Normalized"`
		Legacy     *stabEdit `json:"Legacy"`
	} `json:"scores"`
	Iteration int `json:"iteration"`
	Status    int `json:"status"`
}

type stabEdit struct {
	WordEdits int `json:"WordEdits"`
	RefWords  int `json:"RefWords"`
	CharEdits int `json:"CharEdits"`
	RefChars  int `json:"RefChars"`
	// Lowercase keys used by isolate.py private_metrics
	WordEditsL int `json:"word_edits"`
	RefWordsL  int `json:"ref_words"`
	CharEditsL int `json:"char_edits"`
	RefCharsL  int `json:"ref_chars"`
}

func (e *stabEdit) toEval() eval.EditCounts {
	if e == nil {
		return eval.EditCounts{}
	}
	we, rw, ce, rc := e.WordEdits, e.RefWords, e.CharEdits, e.RefChars
	if rw == 0 && e.RefWordsL > 0 {
		we, rw, ce, rc = e.WordEditsL, e.RefWordsL, e.CharEditsL, e.RefCharsL
	}
	return eval.EditCounts{WordEdits: we, RefWords: rw, CharEdits: ce, RefChars: rc}
}

type stabImportSpec struct {
	RunID         string
	File          string
	BuildLabel    string
	InstLevel     string
	BenchmarkType string
	ScoringVer    string
	Pacing        string
	Visibility    string
	Notes         string
}

// ImportStabilizationArtifacts imports verified JSONL outputs from
// /Users/harsh/personal/go-projects/dedub-stabilization.NEnT3Lis/ into
// benchmarks/local/imported/ and writes sanitized historical release summaries
// under benchmarks/releases/v0.10.0-stabilization/.
func ImportStabilizationArtifacts(repoRoot, localRoot, stabDir string) ([]string, error) {
	if _, err := os.Stat(stabDir); err != nil {
		return nil, fmt.Errorf("stabilization dir not accessible: %w", err)
	}
	var builds stabIsolationBuilds
	if raw, err := os.ReadFile(filepath.Join(stabDir, "isolation-builds.json")); err == nil {
		_ = json.Unmarshal(raw, &builds)
	}

	specs := []stabImportSpec{
		{
			RunID:         "hist-v0.10.0-baseline-short",
			File:          "baseline-accuracy-scored.jsonl",
			BuildLabel:    "baseline-source",
			InstLevel:     "none",
			BenchmarkType: "historical_short",
			ScoringVer:    "scoring-v1-nfc",
			Pacing:        "unpaced",
			Visibility:    "public",
			Notes:         "Pre-stabilization baseline snapshot (72e5993 + working tree before stabilization edits); imported from baseline-accuracy-scored.jsonl",
		},
		{
			RunID:         "hist-v0.10.0-queued-fix-short",
			File:          "resume-queued-short-scored.jsonl",
			BuildLabel:    "trace-queued-fix",
			InstLevel:     "trace",
			BenchmarkType: "historical_short",
			ScoringVer:    "scoring-v1-nfc",
			Pacing:        "unpaced",
			Visibility:    "public",
			Notes:         "Stabilized queued-fix traced build; imported from resume-queued-short-scored.jsonl",
		},
		{
			RunID:         "hist-v0.10.0-queued-fix-private-hi-unpaced",
			File:          "resume-queued-unpaced.jsonl",
			BuildLabel:    "trace-queued-fix",
			InstLevel:     "trace",
			BenchmarkType: "historical_private_long",
			ScoringVer:    "scoring-v1-nfc",
			Pacing:        "unpaced",
			Visibility:    "private",
			Notes:         "81.56s studio Hindi recording (unpaced) on traced queued-fix build; imported from resume-queued-unpaced.jsonl",
		},
		{
			RunID:         "hist-v0.10.0-queued-fix-private-hi-paced",
			File:          "resume-queued-paced.jsonl",
			BuildLabel:    "trace-queued-fix",
			InstLevel:     "trace",
			BenchmarkType: "historical_private_long",
			ScoringVer:    "scoring-v1-nfc",
			Pacing:        "paced",
			Visibility:    "private",
			Notes:         "81.56s studio Hindi recording (real-time paced) on traced queued-fix build; imported from resume-queued-paced.jsonl",
		},
		{
			RunID:         "hist-v0.10.0-prod-private-hi-unpaced",
			File:          "resume-prod-private-hi.jsonl",
			BuildLabel:    "uninstrumented-prod-core",
			InstLevel:     "none",
			BenchmarkType: "historical_private_long",
			ScoringVer:    "scoring-v1-nfc",
			Pacing:        "unpaced",
			Visibility:    "private",
			Notes:         "81.56s studio Hindi recording (unpaced) on uninstrumented production dedub-core; imported from resume-prod-private-hi.jsonl",
		},
		{
			RunID:         "hist-v0.10.0-queued-fix-long-controls",
			File:          "resume-queued-controls.jsonl",
			BuildLabel:    "trace-queued-fix",
			InstLevel:     "trace",
			BenchmarkType: "historical_synthetic_long",
			ScoringVer:    "legacy-isolate-py",
			Pacing:        "unpaced",
			Visibility:    "public",
			Notes:         "Synthetic long Hindi/Hinglish controls (45s/90s/60s); isolate.py scored using legacy normalization",
		},
		{
			RunID:         "hist-v0.10.0-queued-fix-long-hinglish",
			File:          "resume-queued-hinglish.jsonl",
			BuildLabel:    "trace-queued-fix",
			InstLevel:     "trace",
			BenchmarkType: "historical_synthetic_long",
			ScoringVer:    "legacy-isolate-py",
			Pacing:        "unpaced",
			Visibility:    "public",
			Notes:         "Synthetic 70s/90s Hinglish long-check controls; isolate.py scored using legacy normalization",
		},
	}

	var importedIDs []string
	for _, spec := range specs {
		srcPath := filepath.Join(stabDir, spec.File)
		if _, err := os.Stat(srcPath); err != nil {
			continue
		}
		if err := importSingleStabFile(repoRoot, localRoot, srcPath, spec, builds); err != nil {
			return nil, fmt.Errorf("import %s: %w", spec.File, err)
		}
		importedIDs = append(importedIDs, spec.RunID)
	}
	return importedIDs, nil
}

func importSingleStabFile(repoRoot, localRoot, srcPath string, spec stabImportSpec, builds stabIsolationBuilds) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()

	var startup stabRow
	var rows []stabRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r stabRow
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			continue
		}
		switch r.Kind {
		case "startup":
			startup = r
		case "fixture", "long", "private_metrics":
			rows = append(rows, r)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}

	outDir := filepath.Join(localRoot, "imported", spec.RunID)
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	resPath := filepath.Join(outDir, "results.jsonl")
	resF, err := os.Create(resPath)
	if err != nil {
		return err
	}
	defer resF.Close()

	var results []ResultRecord
	cfgSeen := make(map[string]ConfigSpec)
	for i, r := range rows {
		pacing := spec.Pacing
		if r.Paced != nil && *r.Paced {
			pacing = "paced"
		}
		cfgID := "hist-" + sanitizeID(r.Mode)
		if len(r.Allowed) > 0 {
			cfgID += "-" + sanitizeID(strings.Join(r.Allowed, "_"))
		}
		cfgID += "-" + pacing
		if _, ok := cfgSeen[cfgID]; !ok {
			cfgSeen[cfgID] = ConfigSpec{
				ConfigID: cfgID,
				Requested: RequestedConfig{
					PackLanguage:     r.Mode,
					AllowedLanguages: r.Allowed,
					ModelQuality:     "auto",
					StripFillers:     true,
					Pacing:           pacing,
					AudioChunkMS:     50,
				},
			}
		}

		var det eval.DetailedScores
		if r.Scores != nil {
			det.Strict.EditCounts = r.Scores.Strict.toEval()
			det.Normalized.EditCounts = r.Scores.Normalized.toEval()
			det.Legacy.EditCounts = r.Scores.Legacy.toEval()
		} else if r.RefWords > 0 || r.WordEdits > 0 {
			det.Legacy.EditCounts = eval.EditCounts{
				WordEdits: r.WordEdits,
				RefWords:  r.RefWords,
				CharEdits: r.CharEdits,
				RefChars:  r.RefChars,
			}
			// Keep Normalized unset when only legacy counts exist in historical log.
		}

		expLang := r.Mode
		if r.ExpectedLang != nil && *r.ExpectedLang != "" {
			expLang = *r.ExpectedLang
		}
		var lidOK *bool
		if r.ExpectedLang != nil && *r.ExpectedLang != "" && r.Mode == "auto" {
			ok := strings.EqualFold(*r.ExpectedLang, r.Lang)
			lidOK = &ok
		}

		var normWER, normCER *float64
		if det.Normalized.RefWords > 0 {
			v := det.Normalized.WER()
			normWER = &v
		}
		if det.Normalized.RefChars > 0 {
			v := det.Normalized.CER()
			normCER = &v
		}

		var peakRSS int64
		if r.PeakSampledRSSKiB != nil {
			peakRSS = *r.PeakSampledRSSKiB
		}

		durMS := r.DurationS * 1000.0
		var wallRTF, stopRatio float64
		if durMS > 0 {
			wallRTF = r.WallMS / durMS
			stopRatio = r.StopMS / durMS
		}

		recID := fmt.Sprintf("hist-%02d-%s", i+1, sanitizeID(strings.TrimSuffix(r.Clip, filepath.Ext(r.Clip))))
		rec := ResultRecord{
			SchemaVersion:     SchemaVersion,
			RunID:             spec.RunID,
			RecordingID:       recID,
			DatasetID:         "stabilization-artifact",
			ConfigID:          cfgID,
			Repetition:        1,
			Status:            "ok",
			DurationS:         r.DurationS,
			WarmState:         "warm",
			Pacing:            pacing,
			ExpectedLanguage:  expLang,
			DetectedLanguage:  r.Lang,
			LIDCorrect:        lidOK,
			RequestedLanguage: r.Mode,
			AllowedLanguages:  r.Allowed,
			Scores:            &det,
			NormalizedWER:     normWER,
			NormalizedCER:     normCER,
			Latency: LatencyMetrics{
				WallMS:           r.WallMS,
				StopToFinalMS:    r.StopMS,
				FirstPartialMS:   r.FirstPartialMS,
				WallRTF:          wallRTF,
				StopToFinalRatio: stopRatio,
			},
			Resources: ResourceMetrics{SampledPeakRSSKiB: peakRSS},
		}
		if spec.Visibility == "public" {
			rec.FinalText = r.Actual
			rec.ReferenceText = r.Reference
		}
		line, _ := json.Marshal(rec)
		_, _ = resF.Write(append(line, '\n'))
		results = append(results, rec)
	}

	var configs []ConfigSpec
	for _, c := range cfgSeen {
		configs = append(configs, c)
	}

	binSHA := builds.SHA256[spec.BuildLabel]
	run := &RunRecord{
		SchemaVersion:      SchemaVersion,
		RunID:              spec.RunID,
		RecordType:         "imported_historical",
		BenchmarkType:      spec.BenchmarkType,
		Status:             StatusCompleted,
		RunnerVersion:      "stabilization-isolate-py",
		ScoringVersion:     spec.ScoringVer,
		MethodologyVersion: "pre-methodology-v1",
		Provenance: ProvenanceInfo{
			BinaryPath:       spec.BuildLabel,
			BinarySHA256:     binSHA,
			ProvenanceStatus: "imported_stabilization_artifact",
			BuildKind:        spec.BuildLabel,
			AppVersion:       "v0.10.0-stabilization",
			GitCommit:        "72e5993-to-8cb5741",
			GitDirty:         "true",
			Notes:            "Imported from stabilization artifact; not identical to clean commit 8cb5741",
		},
		Hardware: HardwareSnapshot{
			HardwareID:      "mac16_9-high-36gb",
			Kind:            "physical",
			MachineModel:    "Mac16,9",
			Chip:            "Apple M4 Max",
			LogicalCPUs:     14,
			PerfCPUs:        10,
			EffCPUs:         4,
			UnifiedRAMBytes: 38654705664,
			UnifiedRAMGiB:   36,
		},
		Datasets: []DatasetRef{
			{
				DatasetID:      "stabilization-artifact",
				Revision:       "2026-12-15",
				Partition:      "historical",
				Visibility:     spec.Visibility,
				RecordingCount: len(results),
			},
		},
		Configurations: configs,
		ExecutionPolicy: ExecutionPolicy{
			Repetitions:          1,
			Pacing:               spec.Pacing,
			ChunkMS:              50,
			InstrumentationLevel: spec.InstLevel,
		},
		ColdStartMS:   startup.ColdMS,
		InitialRSSKiB: startup.RSSKiB,
		ArtifactPaths: ArtifactPaths{
			RunJSON: filepath.Join(outDir, "run.json"),
			Results: resPath,
			Summary: filepath.Join(outDir, "summary.json"),
		},
		Notes: spec.Notes,
	}

	if err := WriteJSONAtomic(run.ArtifactPaths.RunJSON, run); err != nil {
		return err
	}
	summary := AggregateRun(run, results)
	_ = WriteJSONAtomic(run.ArtifactPaths.Summary, summary)
	_ = WriteSummaryCSV(filepath.Join(outDir, "summary.csv"), summary)
	_, err = ExportSanitizedSummary(repoRoot, run, results)
	return err
}

// ImportHistoricalReleases imports aggregate-only historical benchmark summaries
// for v0.9.0 and v0.9.1 documented in CHANGELOG.md without fabricating missing
// per-recording raw artifacts.
func ImportHistoricalReleases(repoRoot, localRoot string) ([]string, error) {
	fPtr := func(v float64) *float64 { return &v }
	type histSpec struct {
		runID     string
		version   string
		commit    string
		threads   int
		started   string
		notes     string
		groups    []SanitizedGroupSummary
		evalTotal int
	}
	specs := []histSpec{
		{
			runID:     "hist-v0.9.0-aggregate-report",
			version:   "v0.9.0",
			commit:    "historical-v0.9.0",
			threads:   5,
			started:   "2026-12-14T18:00:00Z",
			evalTotal: 25,
			notes:     "Historical report imported from CHANGELOG.md v0.9.0 (aggregate only; raw per-recording JSONL artifacts unavailable). Pack eval: EN 1.30% WER (0.23% CER), HI 0.00%, Hinglish 0.00%. 25-clip e2e: Auto 100.00% at 733 ms avg; overall 92.75% match at 781 ms avg.",
			groups: []SanitizedGroupSummary{
				{
					ConfigID: "hist-v0.9.0-en-pack", Language: "en", Pacing: "unpaced",
					Evaluations: 3, UniqueAudioCount: 3, OKCount: 3,
					NormalizedWER: fPtr(0.013), NormalizedCER: fPtr(0.0023),
				},
				{
					ConfigID: "hist-v0.9.0-hi-pack", Language: "hi", Pacing: "unpaced",
					Evaluations: 2, UniqueAudioCount: 2, OKCount: 2,
					NormalizedWER: fPtr(0.0), NormalizedCER: fPtr(0.0),
				},
				{
					ConfigID: "hist-v0.9.0-hinglish-pack", Language: "hinglish", Pacing: "unpaced",
					Evaluations: 2, UniqueAudioCount: 2, OKCount: 2,
					NormalizedWER: fPtr(0.0), NormalizedCER: fPtr(0.0),
				},
				{
					ConfigID: "hist-v0.9.0-e2e-25clip", Language: "auto", Pacing: "unpaced",
					Evaluations: 25, UniqueAudioCount: 25, OKCount: 25,
					StopToFinalLatency: LatencyDistribution{Count: 25, MeanMS: 781.0, PercentileNotes: "historical report avg only (median/tail unavailable)"},
				},
			},
		},
		{
			runID:     "hist-v0.9.1-aggregate-report",
			version:   "v0.9.1",
			commit:    "72e5993",
			threads:   5,
			started:   "2026-12-14T22:00:00Z",
			evalTotal: 25,
			notes:     "Historical report imported from CHANGELOG.md v0.9.1 (aggregate only; raw per-recording JSONL artifacts unavailable). Pack eval: EN 1.30% WER (0.23% CER), HI 0.00%, Hinglish 0.00%. 25-clip e2e: Auto 9/9 LID (785 ms avg), EN 250 ms avg (93.86% match), HI 1261 ms avg (94.18% match), overall 612 ms avg (93.12% match).",
			groups: []SanitizedGroupSummary{
				{
					ConfigID: "hist-v0.9.1-en-15clip", Language: "en", Pacing: "unpaced",
					Evaluations: 15, UniqueAudioCount: 15, OKCount: 15,
					StopToFinalLatency: LatencyDistribution{Count: 15, MeanMS: 250.0, PercentileNotes: "historical report avg only (median/tail unavailable)"},
				},
				{
					ConfigID: "hist-v0.9.1-hi-7clip", Language: "hi", Pacing: "unpaced",
					Evaluations: 7, UniqueAudioCount: 7, OKCount: 7,
					StopToFinalLatency: LatencyDistribution{Count: 7, MeanMS: 1261.0, PercentileNotes: "historical report avg only (median/tail unavailable)"},
				},
				{
					ConfigID: "hist-v0.9.1-auto-9clip", Language: "auto", Pacing: "unpaced",
					Evaluations: 9, UniqueAudioCount: 9, OKCount: 9, LIDTested: 9, LIDCorrect: 9,
					StopToFinalLatency: LatencyDistribution{Count: 9, MeanMS: 785.0, PercentileNotes: "historical report avg only (median/tail unavailable)"},
				},
			},
		},
	}

	var imported []string
	for _, sp := range specs {
		impDir := filepath.Join(localRoot, "imported", sp.runID)
		if err := os.MkdirAll(impDir, 0755); err != nil {
			return imported, err
		}
		run := &RunRecord{
			SchemaVersion:      SchemaVersion,
			RunID:              sp.runID,
			RecordType:         "imported_historical",
			BenchmarkType:      "historical",
			Status:             StatusCompleted,
			StartedAt:          sp.started,
			CompletedAt:        sp.started,
			RunnerVersion:      "historical-import",
			ScoringVersion:     "legacy-v1",
			MethodologyVersion: MethodologyVersion,
			Provenance: ProvenanceInfo{
				ProvenanceStatus: "historical_report_no_raw_artifacts",
				BuildKind:        "historical_report",
				AppVersion:       sp.version,
				GitCommit:        sp.commit,
				GitDirty:         "unknown",
			},
			Hardware: HardwareSnapshot{
				HardwareID:    "mac16_9-high-36gb",
				Kind:          "physical",
				MachineModel:  "Mac16,9",
				Chip:          "Apple M4 Max",
				LogicalCPUs:   14,
				UnifiedRAMGiB: 36,
			},
			Datasets: []DatasetRef{{
				DatasetID:      "historical-aggregate",
				Revision:       sp.version,
				Partition:      "historical",
				Visibility:     "public",
				RecordingCount: sp.evalTotal,
			}},
			ExecutionPolicy: ExecutionPolicy{
				Repetitions:          1,
				Pacing:               "unpaced",
				InstrumentationLevel: "none",
				ThreadsOverride:      sp.threads,
			},
			ArtifactPaths: ArtifactPaths{
				RunJSON: filepath.Join(impDir, "run.json"),
				Summary: filepath.Join(impDir, "summary.json"),
			},
			Notes: sp.notes,
		}
		if err := WriteJSONAtomic(run.ArtifactPaths.RunJSON, run); err != nil {
			return imported, err
		}
		summary := &SanitizedRunSummary{
			SchemaVersion:        SchemaVersion,
			RunID:                run.RunID,
			RecordType:           run.RecordType,
			BenchmarkType:        run.BenchmarkType,
			Status:               run.Status,
			StartedAt:            run.StartedAt,
			CompletedAt:          run.CompletedAt,
			RunnerVersion:        run.RunnerVersion,
			ScoringVersion:       run.ScoringVersion,
			MethodologyVersion:   run.MethodologyVersion,
			AppVersion:           run.Provenance.AppVersion,
			GitCommit:            run.Provenance.GitCommit,
			GitDirty:             run.Provenance.GitDirty,
			BuildKind:            run.Provenance.BuildKind,
			ProvenanceStatus:     run.Provenance.ProvenanceStatus,
			InstrumentationLevel: "none",
			HardwareClass:        run.Hardware.HardwareID,
			HardwareKind:         run.Hardware.Kind,
			UnifiedRAMGiB:        run.Hardware.UnifiedRAMGiB,
			LogicalCPUs:          run.Hardware.LogicalCPUs,
			TotalEvaluations:     sp.evalTotal,
			UniqueAudioCount:     sp.evalTotal,
			OKCount:              sp.evalTotal,
			Groups:               sp.groups,
			Notes:                sp.notes,
		}
		_ = WriteJSONAtomic(filepath.Join(impDir, "summary.json"), summary)
		_ = WriteSummaryCSV(filepath.Join(impDir, "summary.csv"), summary)
		relOut := filepath.Join(repoRoot, "benchmarks", "releases", sp.version, sp.runID)
		if err := os.MkdirAll(relOut, 0755); err != nil {
			return imported, err
		}
		if err := WriteJSONAtomic(filepath.Join(relOut, "summary.json"), summary); err != nil {
			return imported, err
		}
		if err := WriteSummaryCSV(filepath.Join(relOut, "summary.csv"), summary); err != nil {
			return imported, err
		}
		if err := upsertReleasesIndex(repoRoot, summary, filepath.ToSlash(filepath.Join("benchmarks", "releases", sp.version, sp.runID, "summary.json"))); err != nil {
			return imported, err
		}
		imported = append(imported, sp.runID)
	}
	return imported, nil
}
