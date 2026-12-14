package bench

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type BottleneckEntry struct {
	Stage          string  `json:"stage"`
	Model          string  `json:"model"`
	Calls          int     `json:"calls"`
	TotalDecodeMS  float64 `json:"total_decode_ms"`
	TotalLockMS    float64 `json:"total_lock_ms"`
	AvgDecodeMS    float64 `json:"avg_decode_ms"`
	Truncations    int     `json:"truncations"`
}

type WorstResultEntry struct {
	RecordingID      string   `json:"recording_id"`
	ConfigID         string   `json:"config_id"`
	Language         string   `json:"language"`
	WordEdits        int      `json:"word_edits"`
	RefWords         int      `json:"ref_words"`
	NormalizedWER    *float64 `json:"normalized_wer"`
	StopToFinalMS    float64  `json:"stop_to_final_ms"`
	CPUUtilPct       float64  `json:"cpu_util_pct"`
	FailureTags      []string `json:"failure_tags,omitempty"`
}

type QueryResponse struct {
	Query       string             `json:"query"`
	RunID       string             `json:"run_id,omitempty"`
	Worst       []WorstResultEntry `json:"worst,omitempty"`
	Bottlenecks []BottleneckEntry  `json:"bottlenecks,omitempty"`
	Failures    []FailureRecord    `json:"failures,omitempty"`
	Experiments []ExperimentRecord `json:"experiments,omitempty"`
	Coverage    map[string]int     `json:"coverage,omitempty"`
}

// QueryWorst returns the N highest-edit-count or highest-latency recordings
// without printing raw private transcripts.
func QueryWorst(localRoot, runID, langFilter string, limit int) ([]WorstResultEntry, error) {
	_, results, err := LoadRunAndResults(localRoot, runID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	var entries []WorstResultEntry
	for _, r := range results {
		lang := r.ExpectedLanguage
		if lang == "" {
			lang = r.RequestedLanguage
		}
		if langFilter != "" && !strings.EqualFold(lang, langFilter) {
			continue
		}
		edits, refW := 0, 0
		if r.Scores != nil {
			edits = r.Scores.Normalized.WordEdits
			refW = r.Scores.Normalized.RefWords
		}
		var tags []string
		for _, f := range ClassifyResultFailures(&r) {
			tags = append(tags, f.Category)
		}
		entries = append(entries, WorstResultEntry{
			RecordingID:   r.RecordingID,
			ConfigID:      r.ConfigID,
			Language:      lang,
			WordEdits:     edits,
			RefWords:      refW,
			NormalizedWER: r.NormalizedWER,
			StopToFinalMS: round2(r.Latency.StopToFinalMS),
			CPUUtilPct:    round2(r.Resources.CPUUtilPct),
			FailureTags:   tags,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].WordEdits != entries[j].WordEdits {
			return entries[i].WordEdits > entries[j].WordEdits
		}
		return entries[i].StopToFinalMS > entries[j].StopToFinalMS
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

// QueryBottlenecks aggregates native_decode events from traces.jsonl ranked
// by total decode_ms + lock_wait_ms.
func QueryBottlenecks(localRoot, runID string) ([]BottleneckEntry, error) {
	tracePath := filepath.Join(localRoot, "runs", runID, "traces.jsonl")
	f, err := os.Open(tracePath)
	if err != nil {
		return nil, fmt.Errorf("open traces for %s: %w (run with --trace to generate traces.jsonl)", runID, err)
	}
	defer f.Close()

	type key struct{ Stage, Model string }
	agg := make(map[key]*BottleneckEntry)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var tr RunTraceRecord
		if json.Unmarshal(sc.Bytes(), &tr) != nil {
			continue
		}
		if tr.Event.Event != "native_decode" {
			continue
		}
		k := key{Stage: tr.Event.Stage, Model: tr.Event.Model}
		e := agg[k]
		if e == nil {
			e = &BottleneckEntry{Stage: k.Stage, Model: k.Model}
			agg[k] = e
		}
		e.Calls++
		e.TotalDecodeMS += tr.Event.DecodeMS
		e.TotalLockMS += tr.Event.LockWaitMS
		if tr.Event.TruncationWarning {
			e.Truncations++
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	var out []BottleneckEntry
	for _, e := range agg {
		e.TotalDecodeMS = round2(e.TotalDecodeMS)
		e.TotalLockMS = round2(e.TotalLockMS)
		if e.Calls > 0 {
			e.AvgDecodeMS = round2(e.TotalDecodeMS / float64(e.Calls))
		}
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		return (out[i].TotalDecodeMS + out[i].TotalLockMS) > (out[j].TotalDecodeMS + out[j].TotalLockMS)
	})
	return out, nil
}

// QueryDatasetCoverage counts tracked recordings by language and partition.
func QueryDatasetCoverage(repoRoot, localRoot string) (map[string]int, error) {
	entries, err := LoadRegistries(repoRoot, localRoot)
	if err != nil {
		return nil, err
	}
	cov := make(map[string]int)
	for _, e := range entries {
		items, err := LoadManifest(ResolveDatasetPath(repoRoot, e.ManifestPath))
		if err != nil {
			continue
		}
		for _, it := range items {
			cov[it.Language+"/"+it.Partition]++
		}
	}
	return cov, nil
}
