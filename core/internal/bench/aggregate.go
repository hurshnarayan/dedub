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

type groupKey struct {
	ConfigID string
	Language string
	Pacing   string
}

type groupAccum struct {
	key         groupKey
	bucket      string
	evaluations int
	uniqueAudio map[string]struct{}
	okCount     int
	failedCount int
	lidTested   int
	lidCorrect  int
	fallback    int
	scriptErr   int
	truncWarn   int
	silTested   int
	silFalse    int
	exactMatch  int
	strictEdits eval.EditCounts
	normEdits   eval.EditCounts
	legacyEdits eval.EditCounts
	rawEdits    eval.EditCounts
	tokUnits    map[string]struct{}
	stopMS      []float64
	wallMS      []float64
	wallRTFs    []float64
	stopRatios  []float64
	cpuPcts     []float64
	peakRSSKiB  int64
	totalUser   float64
	totalSys    float64
}

func newGroupAccum(k groupKey, bucket string) *groupAccum {
	return &groupAccum{
		key:         k,
		bucket:      bucket,
		uniqueAudio: make(map[string]struct{}),
		tokUnits:    make(map[string]struct{}),
	}
}

func (a *groupAccum) add(r ResultRecord) {
	a.evaluations++
	if r.AudioSHA256 != "" {
		a.uniqueAudio[r.AudioSHA256] = struct{}{}
	}
	if r.Status != "ok" {
		a.failedCount++
		return
	}
	a.okCount++
	if r.LIDCorrect != nil {
		a.lidTested++
		if *r.LIDCorrect {
			a.lidCorrect++
		}
	}
	if r.FallbackUsed {
		a.fallback++
	}
	if r.ScriptError {
		a.scriptErr++
	}
	if r.TruncationWarning {
		a.truncWarn++
	}
	if r.FalseTranscription != nil {
		a.silTested++
		if *r.FalseTranscription {
			a.silFalse++
		}
	}
	if r.Scores != nil {
		addEditCounts(&a.strictEdits, r.Scores.Strict.EditCounts)
		addEditCounts(&a.normEdits, r.Scores.Normalized.EditCounts)
		addEditCounts(&a.legacyEdits, r.Scores.Legacy.EditCounts)
		if r.Scores.Normalized.RefWords > 0 {
			u := r.TokenizationUnit
			if u == "" {
				u = r.Scores.TokenizationUnit
			}
			if u == "" {
				u = "whitespace"
			}
			a.tokUnits[u] = struct{}{}
			if r.Scores.Normalized.WordEdits == 0 {
				a.exactMatch++
			}
		}
	}
	if r.RawScores != nil {
		addEditCounts(&a.rawEdits, r.RawScores.Normalized.EditCounts)
	}
	a.stopMS = append(a.stopMS, r.Latency.StopToFinalMS)
	a.wallMS = append(a.wallMS, r.Latency.WallMS)
	a.wallRTFs = append(a.wallRTFs, r.Latency.WallRTF)
	a.stopRatios = append(a.stopRatios, r.Latency.StopToFinalRatio)
	if r.Resources.SampledPeakRSSKiB > a.peakRSSKiB {
		a.peakRSSKiB = r.Resources.SampledPeakRSSKiB
	}
	if r.Resources.CPUUtilPct > 0 {
		a.cpuPcts = append(a.cpuPcts, r.Resources.CPUUtilPct)
	}
	a.totalUser += r.Resources.UserCPUMS
	a.totalSys += r.Resources.SysCPUMS
}

func (a *groupAccum) finalizeGroup() SanitizedGroupSummary {
	g := SanitizedGroupSummary{
		ConfigID:                   a.key.ConfigID,
		Language:                   a.key.Language,
		Pacing:                     a.key.Pacing,
		Evaluations:                a.evaluations,
		OKCount:                    a.okCount,
		FailedCount:                a.failedCount,
		LIDTested:                  a.lidTested,
		LIDCorrect:                 a.lidCorrect,
		FallbackCount:              a.fallback,
		ScriptErrorCount:           a.scriptErr,
		TruncationWarningCount:     a.truncWarn,
		SilenceTested:              a.silTested,
		SilenceFalseTranscriptions: a.silFalse,
		ExactMatchCount:            a.exactMatch,
		RefWordsTotal:              a.normEdits.RefWords,
		RefCharsTotal:              a.normEdits.RefChars,
	}
	if len(a.uniqueAudio) > 0 {
		g.UniqueAudioCount = len(a.uniqueAudio)
	} else {
		g.UniqueAudioCount = a.evaluations
	}
	if a.strictEdits.RefWords > 0 {
		v := a.strictEdits.WER()
		g.StrictWER = &v
	}
	if a.strictEdits.RefChars > 0 {
		v := a.strictEdits.CER()
		g.StrictCER = &v
	}
	if a.normEdits.RefWords > 0 {
		v := a.normEdits.WER()
		g.NormalizedWER = &v
	}
	g.TokenizationUnit, g.ErrorMetricLabel = summarizeTokenizationUnits(a.tokUnits)
	if a.normEdits.RefChars > 0 {
		v := a.normEdits.CER()
		g.NormalizedCER = &v
	}
	if a.legacyEdits.RefWords > 0 {
		v := a.legacyEdits.WER()
		g.LegacyWER = &v
	}
	if a.legacyEdits.RefChars > 0 {
		v := a.legacyEdits.CER()
		g.LegacyCER = &v
	}
	if a.rawEdits.RefWords > 0 {
		v := a.rawEdits.WER()
		g.RawNormalizedWER = &v
	}
	g.StopToFinalLatency = computeDistribution(a.stopMS)
	g.WallLatency = computeDistribution(a.wallMS)
	g.MeanWallRTF = round4(mean(a.wallRTFs))
	g.MeanStopToFinalRatio = round4(mean(a.stopRatios))
	if a.peakRSSKiB > 0 {
		v := round2(float64(a.peakRSSKiB) / 1024.0)
		g.SampledPeakRSSMiB = &v
	}
	if len(a.cpuPcts) > 0 {
		v := round2(mean(a.cpuPcts))
		g.MeanCPUUtilPct = &v
	}
	g.TotalUserCPUMS = round2(a.totalUser)
	g.TotalSysCPUMS = round2(a.totalSys)
	return g
}

func (a *groupAccum) finalizeDuration() SanitizedDurationSummary {
	gs := a.finalizeGroup()
	return SanitizedDurationSummary{
		Bucket:           a.bucket,
		Evaluations:      gs.Evaluations,
		UniqueAudioCount: gs.UniqueAudioCount,
		OKCount:          gs.OKCount,
		FailedCount:      gs.FailedCount,
		RefWordsTotal:    gs.RefWordsTotal,
		NormalizedWER:    gs.NormalizedWER,
		NormalizedCER:    gs.NormalizedCER,
		ErrorMetricLabel: gs.ErrorMetricLabel,
		StopMedianMS:     gs.StopToFinalLatency.MedianMS,
		MeanWallRTF:      gs.MeanWallRTF,
	}
}

type summaryAccumulator struct {
	summary   *SanitizedRunSummary
	grouped   map[groupKey]*groupAccum
	byDur     map[string]*groupAccum
	uniqueAll map[string]struct{}
}

func newSummaryAccumulator(run *RunRecord) *summaryAccumulator {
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
	if run.CancelProbe != nil {
		p := run.CancelProbe.Passed
		summary.CancelProbePassed = &p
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
	return &summaryAccumulator{
		summary:   summary,
		grouped:   make(map[groupKey]*groupAccum),
		byDur:     make(map[string]*groupAccum),
		uniqueAll: make(map[string]struct{}),
	}
}

func (s *summaryAccumulator) add(r ResultRecord) {
	s.summary.TotalEvaluations++
	if r.Status == "ok" {
		s.summary.OKCount++
	} else {
		s.summary.FailedCount++
	}
	if r.AudioSHA256 != "" {
		s.uniqueAll[r.AudioSHA256] = struct{}{}
	}
	lang := r.ExpectedLanguage
	if lang == "" {
		lang = r.RequestedLanguage
	}
	gk := groupKey{ConfigID: r.ConfigID, Language: lang, Pacing: r.Pacing}
	ga := s.grouped[gk]
	if ga == nil {
		ga = newGroupAccum(gk, "")
		s.grouped[gk] = ga
	}
	ga.add(r)

	bucket := DurationBucketFor(r.DurationS)
	da := s.byDur[bucket]
	if da == nil {
		da = newGroupAccum(groupKey{}, bucket)
		s.byDur[bucket] = da
	}
	da.add(r)
}

func (s *summaryAccumulator) finalize() *SanitizedRunSummary {
	if len(s.uniqueAll) > 0 {
		s.summary.UniqueAudioCount = len(s.uniqueAll)
	} else {
		s.summary.UniqueAudioCount = s.summary.TotalEvaluations
	}
	keys := make([]groupKey, 0, len(s.grouped))
	for k := range s.grouped {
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
		s.summary.Groups = append(s.summary.Groups, s.grouped[k].finalizeGroup())
	}

	bucketOrder := []string{"lt_1s", "1_5s", "5_15s", "15_30s", "30_60s", "60_120s", "ge_120s"}
	for _, b := range bucketOrder {
		if da, ok := s.byDur[b]; ok {
			s.summary.DurationBuckets = append(s.summary.DurationBuckets, da.finalizeDuration())
		}
	}
	return s.summary
}

// AggregateRun derives a typed, explicitly allowlisted SanitizedRunSummary from
// authoritative RunRecord and ResultRecord slices without running inference.
func AggregateRun(run *RunRecord, results []ResultRecord) *SanitizedRunSummary {
	acc := newSummaryAccumulator(run)
	for _, r := range results {
		acc.add(r)
	}
	return acc.finalize()
}

// AggregateRunFromFile derives a SanitizedRunSummary directly by streaming
// resultsPath in bounded memory so 10,000+ result files never bloat RAM.
func AggregateRunFromFile(run *RunRecord, resultsPath string) (*SanitizedRunSummary, error) {
	acc := newSummaryAccumulator(run)
	if _, err := StreamReadResultsJSONL(resultsPath, func(r ResultRecord) error {
		acc.add(r)
		return nil
	}); err != nil {
		return nil, err
	}
	return acc.finalize(), nil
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

func summarizeTokenizationUnits(units map[string]struct{}) (unit, label string) {
	if len(units) == 0 {
		return "whitespace", "WER"
	}
	if len(units) > 1 {
		return "mixed_cluster_and_word", "MixedER"
	}
	for u := range units {
		switch u {
		case "character_cluster":
			return "character_cluster", "CCER"
		case "mixed_cluster_and_word":
			return "mixed_cluster_and_word", "MixedER"
		default:
			return "whitespace", "WER"
		}
	}
	return "whitespace", "WER"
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
		"ref_words", "error_metric_label", "tokenization_unit", "norm_wer_pct", "norm_cer_pct", "strict_wer_pct", "legacy_wer_pct",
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
			g.ErrorMetricLabel,
			g.TokenizationUnit,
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
	return exportSanitizedSummary(repoRoot, run, AggregateRun(run, results))
}

// ExportSanitizedSummaryFromFile streams resultsPath to build and write the
// allowlisted sanitized summary without holding all ResultRecords in memory.
func ExportSanitizedSummaryFromFile(repoRoot string, run *RunRecord, resultsPath string) (string, error) {
	summary, err := AggregateRunFromFile(run, resultsPath)
	if err != nil {
		return "", err
	}
	return exportSanitizedSummary(repoRoot, run, summary)
}

func exportSanitizedSummary(repoRoot string, run *RunRecord, summary *SanitizedRunSummary) (string, error) {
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

// LoadRunRecordOnly loads only run.json (used when aggregating via streaming).
func LoadRunRecordOnly(localRoot, runID string) (*RunRecord, string, error) {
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
		return nil, "", fmt.Errorf("run %q not found in %s", runID, localRoot)
	}
	raw, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		return nil, "", err
	}
	var run RunRecord
	if err := json.Unmarshal(raw, &run); err != nil {
		return nil, "", err
	}
	resPath := run.ArtifactPaths.Results
	if resPath == "" {
		resPath = filepath.Join(runDir, "results.jsonl")
	}
	return &run, resPath, nil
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
