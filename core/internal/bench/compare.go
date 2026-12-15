package bench

import (
	"fmt"
	"math"
	mrand "math/rand/v2"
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

type PairedSignificance struct {
	IndependentUnits         int      `json:"independent_units"`
	WERDeltaPP95Low          *float64 `json:"wer_delta_pp_ci95_low,omitempty"`
	WERDeltaPP95High         *float64 `json:"wer_delta_pp_ci95_high,omitempty"`
	LatencyRel95Low          *float64 `json:"latency_rel_ci95_low,omitempty"`
	LatencyRel95High         *float64 `json:"latency_rel_ci95_high,omitempty"`
	McNemarDiscordant        int      `json:"mcnemar_discordant"`
	McNemarImprovedExact     int      `json:"mcnemar_improved_exact"`
	McNemarRegressedExact    int      `json:"mcnemar_regressed_exact"`
	McNemarExactPValue       *float64 `json:"mcnemar_exact_p_value,omitempty"`
	Status                   string   `json:"status"`
	Note                     string   `json:"note,omitempty"`
}

type LanguageComparison struct {
	Language              string              `json:"language"`
	ErrorMetricLabel      string              `json:"error_metric_label,omitempty"`
	MatchedRecordings     int                 `json:"matched_recordings"`
	IndependentRecordings int                 `json:"independent_recordings"`
	BaseNormWER           *float64            `json:"base_norm_wer"`
	CandNormWER           *float64            `json:"cand_norm_wer"`
	WERDeltaPP            *float64            `json:"wer_delta_pp"`
	WERRelativeDelta      *float64            `json:"wer_relative_delta"`
	BaseNormCER           *float64            `json:"base_norm_cer"`
	CandNormCER           *float64            `json:"cand_norm_cer"`
	CERDeltaPP            *float64            `json:"cer_delta_pp"`
	ImprovedCount         int                 `json:"improved_count"`
	RegressedCount        int                 `json:"regressed_count"`
	UnchangedCount        int                 `json:"unchanged_count"`
	BaseStopMedianMS      float64             `json:"base_stop_median_ms"`
	CandStopMedianMS      float64             `json:"cand_stop_median_ms"`
	StopMedianDeltaMS     float64             `json:"stop_median_delta_ms"`
	StopMedianRelDelta    *float64            `json:"stop_median_rel_delta"`
	Statistical           *PairedSignificance `json:"statistical_significance,omitempty"`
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

	if ok, reason := scoringVersionsCompatible(baseRun.ScoringVersion, candRun.ScoringVersion, baseRes, candRes); !ok {
		rep.Comparability = Incomparable
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, reason)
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
	if baseRun.Provenance.ProvenanceStatus == "unverified_binary" || candRun.Provenance.ProvenanceStatus == "unverified_binary" {
		if rep.Comparability == Comparable {
			rep.Comparability = LimitedComparability
		}
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, "at least one build has unverified_binary provenance")
	}
	if baseRun.ExecutionPolicy.ThreadsOverride != candRun.ExecutionPolicy.ThreadsOverride {
		if rep.Comparability == Comparable {
			rep.Comparability = LimitedComparability
		}
		rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("inference threads override differs (%d vs %d)", baseRun.ExecutionPolicy.ThreadsOverride, candRun.ExecutionPolicy.ThreadsOverride))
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

	var matched []resultPair
	matchedBase := make(map[matchKey]struct{})
	for _, cr := range candRes {
		if cr.Status != "ok" {
			candFail++
		}
		k := makeKey(cr)
		if br, ok := baseMap[k]; ok {
			matched = append(matched, resultPair{base: br, cand: cr})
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

	byLang := make(map[string][]resultPair)
	var allDeltas []RecordingDelta
	for _, p := range matched {
		if p.base.Status != "ok" || p.cand.Status != "ok" || p.base.Scores == nil || p.cand.Scores == nil {
			continue
		}
		lang := p.cand.ExpectedLanguage
		if lang == "" {
			lang = p.cand.RequestedLanguage
		}
		bu := effectiveTokenUnit(p.base)
		cu := effectiveTokenUnit(p.cand)
		if bu != cu {
			rep.Comparability = Incomparable
			rep.ComparabilityReasons = append(rep.ComparabilityReasons, fmt.Sprintf("tokenization unit mismatch on %s (%s vs %s)", p.cand.RecordingID, bu, cu))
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
		tokUnits := make(map[string]struct{})
		lc := LanguageComparison{
			Language:          l,
			MatchedRecordings: len(pairs),
		}
		for _, p := range pairs {
			tokUnits[effectiveTokenUnit(p.cand)] = struct{}{}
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
		_, lc.ErrorMetricLabel = summarizeTokenizationUnits(tokUnits)
		unitPairs := collapseRepeatedPairs(pairs)
		lc.IndependentRecordings = len(unitPairs)
		lc.Statistical = computePairedSignificance(unitPairs)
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

	b.WriteString("| Language | Metric | Matched (Indep) | Base Norm | Cand Norm | Delta (pp) | 95% CI / McNemar p | Improved / Regressed / Same | Base Stop p50 | Cand Stop p50 |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---|---|---:|---:|\n")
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
	for _, l := range rep.Languages {
		metric := l.ErrorMetricLabel
		if metric == "" {
			metric = "WER"
		}
		statStr := fmt.Sprintf("n=%d (<20)", l.IndependentRecordings)
		if l.Statistical != nil {
			if l.Statistical.WERDeltaPP95Low != nil && l.Statistical.WERDeltaPP95High != nil {
				statStr = fmt.Sprintf("[%+.2f, %+.2f] pp", *l.Statistical.WERDeltaPP95Low, *l.Statistical.WERDeltaPP95High)
			}
			if l.Statistical.McNemarExactPValue != nil {
				statStr += fmt.Sprintf(" (p=%.4f)", *l.Statistical.McNemarExactPValue)
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %d (%d) | %s | %s | %s | %s | %d / %d / %d | %.1f ms | %.1f ms |\n",
			l.Language, metric, l.MatchedRecordings, l.IndependentRecordings,
			fmtPct(l.BaseNormWER), fmtPct(l.CandNormWER),
			fmtSignedPP(l.WERDeltaPP), statStr,
			l.ImprovedCount, l.RegressedCount, l.UnchangedCount,
			l.BaseStopMedianMS, l.CandStopMedianMS,
		)
	}
	return b.String()
}

func effectiveTokenUnit(r ResultRecord) string {
	if r.TokenizationUnit != "" {
		return r.TokenizationUnit
	}
	if r.Scores != nil && r.Scores.TokenizationUnit != "" {
		return r.Scores.TokenizationUnit
	}
	return "whitespace"
}

func allWhitespaceResults(res []ResultRecord) bool {
	for _, r := range res {
		if r.Status == "ok" && effectiveTokenUnit(r) != "whitespace" {
			return false
		}
	}
	return true
}

func scoringVersionsCompatible(baseVer, candVer string, baseRes, candRes []ResultRecord) (bool, string) {
	if baseVer == candVer {
		return true, ""
	}
	// scoring-v2 and scoring-v2.1 produce mathematically identical edit counts on
	// whitespace-tokenized languages; non-whitespace cluster scoring cannot mix.
	if (baseVer == "scoring-v2" && candVer == "scoring-v2.1") || (baseVer == "scoring-v2.1" && candVer == "scoring-v2") {
		if allWhitespaceResults(baseRes) && allWhitespaceResults(candRes) {
			return true, ""
		}
		return false, fmt.Sprintf("scoring version mismatch (%s vs %s) across non-whitespace tokenization", baseVer, candVer)
	}
	return false, fmt.Sprintf("scoring version mismatch (%s vs %s)", baseVer, candVer)
}

type collapsedUnit struct {
	unitKey        string
	baseWordEdits  float64
	candWordEdits  float64
	refWords       float64
	baseStopMS     float64
	candStopMS     float64
	baseExactShare float64
	candExactShare float64
}

type resultPair struct {
	base ResultRecord
	cand ResultRecord
}

// collapseRepeatedPairs collapses repeated evaluations and duplicate audio
// hashes sharing (audio_sha256, config_id) -- falling back to (recording_id,
// config_id) -- into independent paired units so repetitions do not inflate n.
func collapseRepeatedPairs(pairs []resultPair) []collapsedUnit {
	type bucket struct {
		bEd, cEd, rw, bStop, cStop, bExact, cExact float64
		n                                          int
	}
	m := make(map[string]*bucket)
	keys := make([]string, 0)
	for _, p := range pairs {
		u := p.cand.AudioSHA256
		if u == "" {
			u = p.cand.RecordingID
		}
		uk := p.cand.ConfigID + "|" + u
		bk := m[uk]
		if bk == nil {
			bk = &bucket{}
			m[uk] = bk
			keys = append(keys, uk)
		}
		bk.bEd += float64(p.base.Scores.Normalized.WordEdits)
		bk.cEd += float64(p.cand.Scores.Normalized.WordEdits)
		bk.rw += float64(p.cand.Scores.Normalized.RefWords)
		bk.bStop += p.base.Latency.StopToFinalMS
		bk.cStop += p.cand.Latency.StopToFinalMS
		if p.base.Scores.Normalized.RefWords > 0 && p.base.Scores.Normalized.WordEdits == 0 {
			bk.bExact += 1.0
		}
		if p.cand.Scores.Normalized.RefWords > 0 && p.cand.Scores.Normalized.WordEdits == 0 {
			bk.cExact += 1.0
		}
		bk.n++
	}
	sort.Strings(keys)
	out := make([]collapsedUnit, 0, len(keys))
	for _, k := range keys {
		bk := m[k]
		fn := float64(bk.n)
		out = append(out, collapsedUnit{
			unitKey:        k,
			baseWordEdits:  bk.bEd / fn,
			candWordEdits:  bk.cEd / fn,
			refWords:       bk.rw / fn,
			baseStopMS:     bk.bStop / fn,
			candStopMS:     bk.cStop / fn,
			baseExactShare: bk.bExact / fn,
			candExactShare: bk.cExact / fn,
		})
	}
	return out
}

func computePairedSignificance(units []collapsedUnit) *PairedSignificance {
	sig := &PairedSignificance{
		IndependentUnits: len(units),
		Status:           "insufficient_data",
	}
	for _, u := range units {
		bExact := u.baseExactShare >= 0.5
		cExact := u.candExactShare >= 0.5
		if !bExact && cExact {
			sig.McNemarImprovedExact++
		} else if bExact && !cExact {
			sig.McNemarRegressedExact++
		}
	}
	disc := sig.McNemarImprovedExact + sig.McNemarRegressedExact
	sig.McNemarDiscordant = disc
	if disc >= 6 {
		p := round4(exactBinomialTwoSided(minInt(sig.McNemarImprovedExact, sig.McNemarRegressedExact), disc))
		sig.McNemarExactPValue = &p
	}

	var werUnits []collapsedUnit
	for _, u := range units {
		if u.refWords > 0 {
			werUnits = append(werUnits, u)
		}
	}
	var notes []string
	if len(werUnits) >= 20 {
		const resamples = 1000
		rng := mrand.New(mrand.NewPCG(42, 20261215))
		deltas := make([]float64, 0, resamples)
		n := len(werUnits)
		for b := 0; b < resamples; b++ {
			var bEd, cEd, rw float64
			for i := 0; i < n; i++ {
				u := werUnits[rng.IntN(n)]
				bEd += u.baseWordEdits
				cEd += u.candWordEdits
				rw += u.refWords
			}
			if rw > 0 {
				deltas = append(deltas, ((cEd-bEd)/rw)*100.0)
			}
		}
		if len(deltas) == resamples {
			sort.Float64s(deltas)
			lo := round2(percentile(deltas, 0.025))
			hi := round2(percentile(deltas, 0.975))
			sig.WERDeltaPP95Low = &lo
			sig.WERDeltaPP95High = &hi
			switch {
			case hi < 0:
				sig.Status = "significant_improvement"
			case lo > 0:
				sig.Status = "significant_regression"
			default:
				sig.Status = "no_significant_difference"
			}
		}
	} else {
		notes = append(notes, fmt.Sprintf("paired bootstrap WER CI omitted (independent n=%d < 20)", len(werUnits)))
	}
	if len(units) >= 20 {
		const resamples = 1000
		rng := mrand.New(mrand.NewPCG(43, 20261215))
		rels := make([]float64, 0, resamples)
		n := len(units)
		bBuf := make([]float64, n)
		cBuf := make([]float64, n)
		for b := 0; b < resamples; b++ {
			for i := 0; i < n; i++ {
				u := units[rng.IntN(n)]
				bBuf[i] = u.baseStopMS
				cBuf[i] = u.candStopMS
			}
			sort.Float64s(bBuf)
			sort.Float64s(cBuf)
			bm := percentile(bBuf, 0.50)
			cm := percentile(cBuf, 0.50)
			if bm > 0 {
				rels = append(rels, (cm-bm)/bm)
			}
		}
		if len(rels) == resamples {
			sort.Float64s(rels)
			lo := round4(percentile(rels, 0.025))
			hi := round4(percentile(rels, 0.975))
			sig.LatencyRel95Low = &lo
			sig.LatencyRel95High = &hi
		}
	} else {
		notes = append(notes, fmt.Sprintf("paired bootstrap latency CI omitted (independent n=%d < 20)", len(units)))
	}
	if disc < 6 {
		notes = append(notes, fmt.Sprintf("McNemar exact test omitted (discordant=%d < 6)", disc))
	}
	sig.Note = strings.Join(notes, "; ")
	return sig
}

func exactBinomialTwoSided(k, n int) float64 {
	if n <= 0 || k < 0 {
		return 1.0
	}
	var sum float64
	for i := 0; i <= k; i++ {
		logProb := lgamma(float64(n+1)) - lgamma(float64(i+1)) - lgamma(float64(n-i+1)) + float64(n)*math.Log(0.5)
		sum += math.Exp(logProb)
	}
	p := 2.0 * sum
	if p > 1.0 {
		p = 1.0
	}
	return p
}

func lgamma(x float64) float64 {
	v, _ := math.Lgamma(x)
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
