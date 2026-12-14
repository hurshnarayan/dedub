package bench

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"dedub/core/internal/eval"
)

// AggregateRun derives a typed, explicitly allowlisted SanitizedRunSummary from
// authoritative RunRecord and ResultRecord slices without running inference.
func AggregateRun(run *RunRecord, results []ResultRecord) *SanitizedRunSummary {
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
		InstrumentationLevel: run.ExecutionPolicy.InstrumentationLevel,
		HardwareClass:        run.Hardware.HardwareID,
		HardwareKind:         run.Hardware.Kind,
		UnifiedRAMGiB:        run.Hardware.UnifiedRAMGiB,
		LogicalCPUs:          run.Hardware.LogicalCPUs,
		ColdStartMS:          round2(run.ColdStartMS),
		InitialRSSMiB:        round2(float64(run.InitialRSSKiB) / 1024.0),
		ChildMaxRSSMiB:       round2(float64(run.ChildMaxRSSBytes) / (1024.0 * 1024.0)),
		Storage:              run.Storage,
		ProcessRestartCount:  len(run.ProcessRestarts),
		Notes:                run.Notes,
	}
	for _, d := range run.Datasets {
		summary.Datasets = append(summary.Datasets, SanitizedDatasetSummary{
			DatasetID:      d.DatasetID,
			Revision:       d.Revision,
			Partition:      d.Partition,
			Visibility:     d.Visibility,
			RecordingCount: d.RecordingCount,
		})
	}
	for _, c := range run.Configurations {
		cs := SanitizedConfigSummary{
			ConfigID:         c.ConfigID,
			PackLanguage:     c.Requested.PackLanguage,
			AllowedLanguages: append([]string(nil), c.Requested.AllowedLanguages...),
			ModelQuality:     c.Requested.ModelQuality,
			Pacing:           c.Requested.Pacing,
		}
		if c.Resolved != nil {
			cs.ModelPolicy = c.Resolved.ModelPolicy
			cs.Threads = c.Resolved.Threads
			cs.LoadedModels = c.Resolved.LoadedModels
		}
		summary.Configurations = append(summary.Configurations, cs)
	}

	type groupKey struct {
		ConfigID string
		Language string
		Pacing   string
	}
	grouped := make(map[groupKey][]ResultRecord)
	uniqueAll := make(map[string]struct{})

	for _, r := range results {
		summary.TotalEvaluations++
		if r.Status == "ok" {
			summary.OKCount++
		} else {
			summary.FailedCount++
		}
		if r.AudioSHA256 != "" {
			uniqueAll[r.AudioSHA256] = struct{}{}
		}
		lang := r.ExpectedLanguage
		if lang == "" {
			lang = r.RequestedLanguage
		}
		gk := groupKey{ConfigID: r.ConfigID, Language: lang, Pacing: r.Pacing}
		grouped[gk] = append(grouped[gk], r)
	}
	if len(uniqueAll) > 0 {
		summary.UniqueAudioCount = len(uniqueAll)
	} else {
		summary.UniqueAudioCount = summary.TotalEvaluations
	}

	keys := make([]groupKey, 0, len(grouped))
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].ConfigID != keys[j].ConfigID {
			return keys[i].ConfigID < keys[j].ConfigID
		}
		if keys[i].Language != keys[j].Language {
			return keys[i].Language < keys[j].Language
		}
		return keys[i].Pacing < keys[j].Pacing
	})

	for _, k := range keys {
		summary.Groups = append(summary.Groups, aggregateGroup(k.ConfigID, k.Language, k.Pacing, grouped[k]))
	}
	return summary
}

func aggregateGroup(configID, lang, pacing string, items []ResultRecord) SanitizedGroupSummary {
	g := SanitizedGroupSummary{
		ConfigID:    configID,
		Language:    lang,
		Pacing:      pacing,
		Evaluations: len(items),
	}
	uniqueAudio := make(map[string]struct{})
	var strictEdits, normEdits, legacyEdits, rawNormEdits eval.EditCounts
	var stopMS, wallMS, wallRTFs, stopRatios, cpuPcts []float64
	var peakRSSKiB int64
	var totalUserCPU, totalSysCPU float64

	for _, r := range items {
		if r.AudioSHA256 != "" {
			uniqueAudio[r.AudioSHA256] = struct{}{}
		}
		if r.Status != "ok" {
			g.FailedCount++
			continue
		}
		g.OKCount++
		if r.LIDCorrect != nil {
			g.LIDTested++
			if *r.LIDCorrect {
				g.LIDCorrect++
			}
		}
		if r.FallbackUsed {
			g.FallbackCount++
		}
		if r.ScriptError {
			g.ScriptErrorCount++
		}
		if r.TruncationWarning {
			g.TruncationWarningCount++
		}
		if r.FalseTranscription != nil {
			g.SilenceTested++
			if *r.FalseTranscription {
				g.SilenceFalseTranscriptions++
			}
		}
		if r.Scores != nil {
			addEditCounts(&strictEdits, r.Scores.Strict.EditCounts)
			addEditCounts(&normEdits, r.Scores.Normalized.EditCounts)
			addEditCounts(&legacyEdits, r.Scores.Legacy.EditCounts)
			if r.Scores.Normalized.RefWords > 0 && r.Scores.Normalized.WordEdits == 0 {
				g.ExactMatchCount++
			}
		}
		if r.RawScores != nil {
			addEditCounts(&rawNormEdits, r.RawScores.Normalized.EditCounts)
		}
		stopMS = append(stopMS, r.Latency.StopToFinalMS)
		wallMS = append(wallMS, r.Latency.WallMS)
		wallRTFs = append(wallRTFs, r.Latency.WallRTF)
		stopRatios = append(stopRatios, r.Latency.StopToFinalRatio)
		if r.Resources.SampledPeakRSSKiB > peakRSSKiB {
			peakRSSKiB = r.Resources.SampledPeakRSSKiB
		}
		if r.Resources.CPUUtilPct > 0 {
			cpuPcts = append(cpuPcts, r.Resources.CPUUtilPct)
		}
		totalUserCPU += r.Resources.UserCPUMS
		totalSysCPU += r.Resources.SysCPUMS
	}

	if len(uniqueAudio) > 0 {
		g.UniqueAudioCount = len(uniqueAudio)
	} else {
		g.UniqueAudioCount = len(items)
	}

	g.RefWordsTotal = normEdits.RefWords
	g.RefCharsTotal = normEdits.RefChars
	if strictEdits.RefWords > 0 {
		v := strictEdits.WER()
		g.StrictWER = &v
	}
	if strictEdits.RefChars > 0 {
		v := strictEdits.CER()
		g.StrictCER = &v
	}
	if normEdits.RefWords > 0 {
		v := normEdits.WER()
		g.NormalizedWER = &v
	}
	if normEdits.RefChars > 0 {
		v := normEdits.CER()
		g.NormalizedCER = &v
	}
	if legacyEdits.RefWords > 0 {
		v := legacyEdits.WER()
		g.LegacyWER = &v
	}
	if legacyEdits.RefChars > 0 {
		v := legacyEdits.CER()
		g.LegacyCER = &v
	}
	if rawNormEdits.RefWords > 0 {
		v := rawNormEdits.WER()
		g.RawNormalizedWER = &v
	}

	g.StopToFinalLatency = computeDistribution(stopMS)
	g.WallLatency = computeDistribution(wallMS)
	g.MeanWallRTF = round4(mean(wallRTFs))
	g.MeanStopToFinalRatio = round4(mean(stopRatios))
	if peakRSSKiB > 0 {
		v := round2(float64(peakRSSKiB) / 1024.0)
		g.SampledPeakRSSMiB = &v
	}
	if len(cpuPcts) > 0 {
		v := round2(mean(cpuPcts))
		g.MeanCPUUtilPct = &v
	}
	g.TotalUserCPUMS = round2(totalUserCPU)
	g.TotalSysCPUMS = round2(totalSysCPU)
	return g
}

func addEditCounts(dst *eval.EditCounts, src eval.EditCounts) {
	dst.WordEdits += src.WordEdits
	dst.RefWords += src.RefWords
	dst.CharEdits += src.CharEdits
	dst.RefChars += src.RefChars
}

func computeDistribution(vals []float64) LatencyDistribution {
	if len(vals) == 0 {
		return LatencyDistribution{}
	}
	sorted := append([]float64(nil), vals...)
	sort.Float64s(sorted)
	d := LatencyDistribution{
		Count:    len(sorted),
		MeanMS:   round2(mean(sorted)),
		MedianMS: round2(percentile(sorted, 0.50)),
		MinMS:    round2(sorted[0]),
		MaxMS:    round2(sorted[len(sorted)-1]),
	}
	if len(sorted) >= 10 {
		v := round2(percentile(sorted, 0.90))
		d.P90MS = &v
	}
	if len(sorted) >= 20 {
		v := round2(percentile(sorted, 0.95))
		d.P95MS = &v
	}
	if len(sorted) >= 100 {
		v := round2(percentile(sorted, 0.99))
		d.P99MS = &v
	}
	if len(sorted) < 20 {
		d.PercentileNotes = fmt.Sprintf("p95/p99 omitted (n=%d < 20)", len(sorted))
	} else if len(sorted) < 100 {
		d.PercentileNotes = fmt.Sprintf("p99 omitted (n=%d < 100)", len(sorted))
	}
	return d
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := p * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func mean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func WriteSummaryCSV(path string, summary *SanitizedRunSummary) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()

	_ = w.Write([]string{
		"run_id", "version", "git_commit", "config_id", "language", "pacing",
		"evaluations", "unique_audio", "ok_count", "failed_count",
		"ref_words", "norm_wer_pct", "norm_cer_pct", "strict_wer_pct", "legacy_wer_pct",
		"lid_correct", "lid_tested", "stop_median_ms", "stop_mean_ms", "wall_median_ms",
		"mean_wall_rtf", "mean_stop_ratio", "sampled_peak_rss_mib",
	})
	fmtOptPct := func(p *float64) string {
		if p == nil {
			return ""
		}
		return fmt.Sprintf("%.2f", *p*100)
	}
	fmtOptF := func(p *float64) string {
		if p == nil {
			return ""
		}
		return fmt.Sprintf("%.2f", *p)
	}
	for _, g := range summary.Groups {
		_ = w.Write([]string{
			summary.RunID,
			summary.AppVersion,
			summary.GitCommit,
			g.ConfigID,
			g.Language,
			g.Pacing,
			strconv.Itoa(g.Evaluations),
			strconv.Itoa(g.UniqueAudioCount),
			strconv.Itoa(g.OKCount),
			strconv.Itoa(g.FailedCount),
			strconv.Itoa(g.RefWordsTotal),
			fmtOptPct(g.NormalizedWER),
			fmtOptPct(g.NormalizedCER),
			fmtOptPct(g.StrictWER),
			fmtOptPct(g.LegacyWER),
			strconv.Itoa(g.LIDCorrect),
			strconv.Itoa(g.LIDTested),
			fmt.Sprintf("%.2f", g.StopToFinalLatency.MedianMS),
			fmt.Sprintf("%.2f", g.StopToFinalLatency.MeanMS),
			fmt.Sprintf("%.2f", g.WallLatency.MedianMS),
			fmt.Sprintf("%.4f", g.MeanWallRTF),
			fmt.Sprintf("%.4f", g.MeanStopToFinalRatio),
			fmtOptF(g.SampledPeakRSSMiB),
		})
	}
	return w.Error()
}

// ExportSanitizedSummary writes a strictly allowlisted summary directory under
// benchmarks/releases/<version>/<run_id>/ and updates benchmarks/releases/index.csv.
func ExportSanitizedSummary(repoRoot string, run *RunRecord, results []ResultRecord) (string, error) {
	summary := AggregateRun(run, results)
	ver := run.Provenance.AppVersion
	if ver == "" {
		ver = "unversioned"
	}
	outDir := filepath.Join(repoRoot, "benchmarks", "releases", ver, run.RunID)
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return "", err
	}
	if err := WriteJSONAtomic(filepath.Join(outDir, "summary.json"), summary); err != nil {
		return "", err
	}
	if err := WriteSummaryCSV(filepath.Join(outDir, "summary.csv"), summary); err != nil {
		return "", err
	}
	if err := upsertReleasesIndex(repoRoot, summary, filepath.ToSlash(filepath.Join("benchmarks", "releases", ver, run.RunID, "summary.json"))); err != nil {
		return "", err
	}
	return outDir, nil
}

func upsertReleasesIndex(repoRoot string, s *SanitizedRunSummary, summaryRel string) error {
	idxPath := filepath.Join(repoRoot, "benchmarks", "releases", "index.csv")
	var rows [][]string
	if f, err := os.Open(idxPath); err == nil {
		r := csv.NewReader(f)
		rows, _ = r.ReadAll()
		_ = f.Close()
	}
	header := []string{"run_id", "record_type", "version", "git_commit", "benchmark_type", "hardware_id", "dataset_id", "status", "provenance_status", "summary_path", "notes"}
	if len(rows) == 0 {
		rows = append(rows, header)
	}
	var dsNames []string
	for _, d := range s.Datasets {
		dsNames = append(dsNames, d.DatasetID+"@"+d.Revision)
	}
	newRow := []string{
		s.RunID, s.RecordType, s.AppVersion, s.GitCommit, s.BenchmarkType,
		s.HardwareClass, strings.Join(dsNames, ";"), string(s.Status),
		s.ProvenanceStatus, summaryRel, s.Notes,
	}
	replaced := false
	for i := 1; i < len(rows); i++ {
		if len(rows[i]) > 0 && rows[i][0] == s.RunID {
			rows[i] = newRow
			replaced = true
			break
		}
	}
	if !replaced {
		rows = append(rows, newRow)
	}
	f, err := os.Create(idxPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.WriteAll(rows); err != nil {
		return err
	}
	return w.Error()
}

// LoadRunAndResults loads a run from benchmarks/local/runs/<runID>/ (or an
// imported run under benchmarks/local/imported/<runID>/).
func LoadRunAndResults(localRoot, runID string) (*RunRecord, []ResultRecord, error) {
	candidates := []string{
		filepath.Join(localRoot, "runs", runID),
		filepath.Join(localRoot, "imported", runID),
	}
	var runDir string
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "run.json")); err == nil {
			runDir = c
			break
		}
	}
	if runDir == "" {
		return nil, nil, fmt.Errorf("run %q not found in %s", runID, localRoot)
	}
	raw, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		return nil, nil, err
	}
	var run RunRecord
	if err := json.Unmarshal(raw, &run); err != nil {
		return nil, nil, err
	}
	resPath := run.ArtifactPaths.Results
	if resPath == "" {
		resPath = filepath.Join(runDir, "results.jsonl")
	}
	records, _, _, err := RecoverResultsJSONL(resPath)
	if err != nil {
		return nil, nil, err
	}
	return &run, records, nil
}
