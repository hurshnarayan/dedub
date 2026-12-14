package bench

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"dedub/core/internal/eval"
)

type ComparabilityStatus string

const (
	Comparable          ComparabilityStatus = "COMPARABLE"
	LimitedComparability ComparabilityStatus = "LIMITED_COMPARABILITY"
	Incomparable        ComparabilityStatus = "INCOMPARABLE"
)

type LanguageComparison struct {
	Language           string   `json:"language"`
	MatchedRecordings  int      `json:"matched_recordings"`
	BaseNormWER        *float64 `json:"base_norm_wer"`
	CandNormWER        *float64 `json:"cand_norm_wer"`
	WERDeltaPP         *float64 `json:"wer_delta_pp"`
	WERRelativeDelta   *float64 `json:"wer_relative_delta"`
	BaseNormCER        *float64 `json:"base_norm_cer"`
	CandNormCER        *float64 `json:"cand_norm_cer"`
	CERDeltaPP         *float64 `json:"cer_delta_pp"`
	ImprovedCount      int      `json:"improved_count"`
	RegressedCount     int      `json:"regressed_count"`
	UnchangedCount     int      `json:"unchanged_count"`
	BaseStopMedianMS   float64  `json:"base_stop_median_ms"`
	CandStopMedianMS   float64  `json:"cand_stop_median_ms"`
	StopMedianDeltaMS  float64  `json:"stop_median_delta_ms"`
	StopMedianRelDelta *float64 `json:"stop_median_rel_delta"`
}

type RecordingDelta struct {
	RecordingID    string  `json:"recording_id"`
	ConfigID       string  `json:"config_id"`
	Language       string  `json:"language"`
	BaseWordEdits  int     `json:"base_word_edits"`
	CandWordEdits  int     `json:"cand_word_edits"`
	EditDelta      int     `json:"edit_delta"`
	BaseStopMS     float64 `json:"base_stop_ms"`
	CandStopMS     float64 `json:"cand_stop_ms"`
	LatencyDeltaMS float64 `json:"latency_delta_ms"`
}

type ComparisonReport struct {
	SchemaVersion           int                  `json:"schema_version"`
	BaselineRunID           string               `json:"baseline_run_id"`
	CandidateRunID          string               `json:"candidate_run_id"`
	Comparability           ComparabilityStatus  `json:"comparability"`
	ComparabilityReasons    []string             `json:"comparability_reasons,omitempty"`
	MatchedCount            int                  `json:"matched_count"`
	BaselineUnmatchedCount  int                  `json:"baseline_unmatched_count"`
	CandidateUnmatchedCount int                  `json:"candidate_unmatched_count"`
	FailureDelta            int                  `json:"failure_delta"`
	Languages               []LanguageComparison `json:"languages"`
	LargestImprovements     []RecordingDelta     `json:"largest_improvements,omitempty"`
	LargestRegressions      []RecordingDelta     `json:"largest_regressions,omitempty"`
}

// CompareRuns performs a strict matched-subset comparison between two runs,
// separating matched comparisons from newly added recordings and refusing to
// hide incompatible execution conditions.
func CompareRuns(baseRun *RunRecord, baseRes []ResultRecord, candRun *RunRecord, candRes []ResultRecord) *ComparisonReport {
	rep := &ComparisonReport{
		SchemaVersion:  SchemaVersion,
		BaselineRunID:  baseRun.RunID,
		CandidateRunID: candRun.RunID,
		Comparability:  Comparable,
	}

	if baseRun.ScoringVersion != candRun.ScoringVersion {
		rep.Comparability = Incomparable
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("scoring version mismatch (%s vs %s)", baseRun.ScoringVersion, candRun.ScoringVersion))
	}
	if baseRun.ExecutionPolicy.Pacing != candRun.ExecutionPolicy.Pacing {
		rep.Comparability = Incomparable
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("pacing mismatch (%s vs %s)", baseRun.ExecutionPolicy.Pacing, candRun.ExecutionPolicy.Pacing))
	}
	if baseRun.Hardware.Kind != candRun.Hardware.Kind {
		rep.Comparability = Incomparable
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("hardware kind mismatch (%s vs %s)", baseRun.Hardware.Kind, candRun.Hardware.Kind))
	} else if baseRun.Hardware.HardwareID != candRun.Hardware.HardwareID {
		if rep.Comparability == Comparable {
			rep.Comparability = LimitedComparability
		}
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("different hardware (%s vs %s)", baseRun.Hardware.HardwareID, candRun.Hardware.HardwareID))
	}
	if baseRun.ExecutionPolicy.InstrumentationLevel != candRun.ExecutionPolicy.InstrumentationLevel {
		if rep.Comparability == Comparable {
			rep.Comparability = LimitedComparability
		}
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("instrumentation level differs (%s vs %s)", baseRun.ExecutionPolicy.InstrumentationLevel, candRun.ExecutionPolicy.InstrumentationLevel))
	}
	if baseRun.RecordType == "imported_historical" || candRun.RecordType == "imported_historical" {
		if rep.Comparability == Comparable {
			rep.Comparability = LimitedComparability
		}
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, "at least one run is an imported historical artifact rather than a native dedub-bench execution")
	}

	type matchKey struct {
		RecordingID string
		ConfigID    string
		Repetition  int
		AudioSHA    string
		RefSHA      string
	}
	makeKey := func(r ResultRecord) matchKey {
		return matchKey{
			RecordingID: r.RecordingID,
			ConfigID:    r.ConfigID,
			Repetition:  r.Repetition,
			AudioSHA:    r.AudioSHA256,
			RefSHA:      r.ReferenceSHA256,
		}
	}

	baseMap := make(map[matchKey]ResultRecord, len(baseRes))
	var baseFail, candFail int
	for _, r := range baseRes {
		if r.Status != "ok" {
			baseFail++
		}
		baseMap[makeKey(r)] = r
	}

	type pair struct {
		base ResultRecord
		cand ResultRecord
	}
	var matched []pair
	matchedBase := make(map[matchKey]struct{})
	for _, cr := range candRes {
		if cr.Status != "ok" {
			candFail++
		}
		k := makeKey(cr)
		if br, ok := baseMap[k]; ok {
			matched = append(matched, pair{base: br, cand: cr})
			matchedBase[k] = struct{}{}
		} else {
			rep.CandidateUnmatchedCount++
		}
	}
	rep.BaselineUnmatchedCount = len(baseRes) - len(matchedBase)
	rep.MatchedCount = len(matched)
	rep.FailureDelta = candFail - baseFail
	if rep.MatchedCount == 0 {
		rep.Comparability = Incomparable
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, "zero matched recordings sharing (recording_id, config_id, repetition, audio_sha256, reference_sha256)")
		return rep
	}

	byLang := make(map[string][]pair)
	var allDeltas []RecordingDelta
	for _, p := range matched {
		if p.base.Status != "ok" || p.cand.Status != "ok" || p.base.Scores == nil || p.cand.Scores == nil {
			continue
		}
		lang := p.cand.ExpectedLanguage
		if lang == "" {
			lang = p.cand.RequestedLanguage
		}
		byLang[lang] = append(byLang[lang], p)
		bEd := p.base.Scores.Normalized.WordEdits
		cEd := p.cand.Scores.Normalized.WordEdits
		allDeltas = append(allDeltas, RecordingDelta{
			RecordingID:    p.cand.RecordingID,
			ConfigID:       p.cand.ConfigID,
			Language:       lang,
			BaseWordEdits:  bEd,
			CandWordEdits:  cEd,
			EditDelta:      cEd - bEd,
			BaseStopMS:     round2(p.base.Latency.StopToFinalMS),
			CandStopMS:     round2(p.cand.Latency.StopToFinalMS),
			LatencyDeltaMS: round2(p.cand.Latency.StopToFinalMS - p.base.Latency.StopToFinalMS),
		})
	}

	langs := make([]string, 0, len(byLang))
	for l := range byLang {
		langs = append(langs, l)
	}
	sort.Strings(langs)

	for _, l := range langs {
		pairs := byLang[l]
		var bEd, cEd eval.EditCounts
		var bStops, cStops []float64
		lc := LanguageComparison{
			Language:          l,
			MatchedRecordings: len(pairs),
		}
		for _, p := range pairs {
			addEditCounts(&bEd, p.base.Scores.Normalized.EditCounts)
			addEditCounts(&cEd, p.cand.Scores.Normalized.EditCounts)
			bStops = append(bStops, p.base.Latency.StopToFinalMS)
			cStops = append(cStops, p.cand.Latency.StopToFinalMS)
			switch {
			case p.cand.Scores.Normalized.WordEdits < p.base.Scores.Normalized.WordEdits:
				lc.ImprovedCount++
			case p.cand.Scores.Normalized.WordEdits > p.base.Scores.Normalized.WordEdits:
				lc.RegressedCount++
			default:
				lc.UnchangedCount++
			}
		}
		if bEd.RefWords > 0 && cEd.RefWords > 0 {
			bw, cw := bEd.WER(), cEd.WER()
			dpp := (cw - bw) * 100
			lc.BaseNormWER = &bw
			lc.CandNormWER = &cw
			lc.WERDeltaPP = &dpp
			if bw > 0 {
				rel := (cw - bw) / bw
				lc.WERRelativeDelta = &rel
			}
		}
		if bEd.RefChars > 0 && cEd.RefChars > 0 {
			bc, cc := bEd.CER(), cEd.CER()
			dpp := (cc - bc) * 100
			lc.BaseNormCER = &bc
			lc.CandNormCER = &cc
			lc.CERDeltaPP = &dpp
		}
		sort.Float64s(bStops)
		sort.Float64s(cStops)
		lc.BaseStopMedianMS = round2(percentile(bStops, 0.50))
		lc.CandStopMedianMS = round2(percentile(cStops, 0.50))
		lc.StopMedianDeltaMS = round2(lc.CandStopMedianMS - lc.BaseStopMedianMS)
		if lc.BaseStopMedianMS > 0 {
			rel := round4((lc.CandStopMedianMS - lc.BaseStopMedianMS) / lc.BaseStopMedianMS)
			lc.StopMedianRelDelta = &rel
		}
		rep.Languages = append(rep.Languages, lc)
	}

	sort.Slice(allDeltas, func(i, j int) bool { return allDeltas[i].EditDelta < allDeltas[j].EditDelta })
	for _, d := range allDeltas {
		if d.EditDelta < 0 && len(rep.LargestImprovements) < 5 {
			rep.LargestImprovements = append(rep.LargestImprovements, d)
		}
	}
	for i := len(allDeltas) - 1; i >= 0; i-- {
		d := allDeltas[i]
		if d.EditDelta > 0 && len(rep.LargestRegressions) < 5 {
			rep.LargestRegressions = append(rep.LargestRegressions, d)
		}
	}
	return rep
}

func FormatComparisonMarkdown(rep *ComparisonReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Benchmark Comparison: `%s` vs `%s`\n\n", rep.BaselineRunID, rep.CandidateRunID)
	fmt.Fprintf(&b, "- Comparability: **%s**\n", rep.Comparability)
	if len(rep.ComparabilityReasons) > 0 {
		fmt.Fprintf(&b, "- Comparability notes: %s\n", strings.Join(rep.ComparabilityReasons, "; "))
	}
	fmt.Fprintf(&b, "- Matched evaluations: %d (baseline unmatched: %d, candidate unmatched: %d)\n",
		rep.MatchedCount, rep.BaselineUnmatchedCount, rep.CandidateUnmatchedCount)
	fmt.Fprintf(&b, "- Failure count delta: %+d\n\n", rep.FailureDelta)

	b.WriteString("| Language | Matched | Base Norm WER | Cand Norm WER | Delta (pp) | Relative | Improved / Regressed / Same | Base Stop p50 | Cand Stop p50 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---|---:|---:|\n")
	fmtPct := func(p *float64) string {
		if p == nil {
			return "n/a"
		}
		return fmt.Sprintf("%.2f%%", *p*100)
	}
	fmtSignedPP := func(p *float64) string {
		if p == nil {
			return "n/a"
		}
		return fmt.Sprintf("%+.2f pp", *p)
	}
	fmtSignedRel := func(p *float64) string {
		if p == nil || math.IsNaN(*p) {
			return "n/a"
		}
		return fmt.Sprintf("%+.1f%%", *p*100)
	}
	for _, l := range rep.Languages {
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %s | %d / %d / %d | %.1f ms | %.1f ms |\n",
			l.Language, l.MatchedRecordings,
			fmtPct(l.BaseNormWER), fmtPct(l.CandNormWER),
			fmtSignedPP(l.WERDeltaPP), fmtSignedRel(l.WERRelativeDelta),
			l.ImprovedCount, l.RegressedCount, l.UnchangedCount,
			l.BaseStopMedianMS, l.CandStopMedianMS,
		)
	}
	return b.String()
}
