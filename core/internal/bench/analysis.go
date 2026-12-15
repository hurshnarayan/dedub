package bench

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dedub/core/internal/engine"
)

type FailureRecord struct {
	SchemaVersion        int      `json:"schema_version"`
	FailureID            string   `json:"failure_id"`
	Title                string   `json:"title"`
	Status               string   `json:"status"` // "open", "investigating", "resolved", "wontfix"
	Severity             string   `json:"severity"` // "critical", "high", "medium", "low"
	Category             string   `json:"category"`
	OriginLayer          string   `json:"origin_layer"`
	FirstAffectedVersion string   `json:"first_affected_version"`
	FixedVersion         string   `json:"fixed_version,omitempty"`
	RunID                string   `json:"run_id,omitempty"`
	RecordingID          string   `json:"recording_id,omitempty"`
	ConfigID             string   `json:"config_id,omitempty"`
	ObservedBehavior     string   `json:"observed_behavior"`
	ExpectedBehavior     string   `json:"expected_behavior"`
	SupportingEvidence   []string `json:"supporting_evidence,omitempty"`
	SuspectedCause       string   `json:"suspected_cause,omitempty"`
	ConfirmedCause       string   `json:"confirmed_cause,omitempty"`
	AssociatedExperiment string   `json:"associated_experiment,omitempty"`
	RegressionFixture    string   `json:"regression_fixture,omitempty"`
}

type ExperimentRecord struct {
	SchemaVersion    int      `json:"schema_version"`
	ExperimentID     string   `json:"experiment_id"`
	Title            string   `json:"title"`
	Status           string   `json:"status"`
	Decision         string   `json:"decision"` // "accepted", "rejected", "deferred", "inconclusive", "superseded"
	Problem          string   `json:"problem"`
	Hypothesis       string   `json:"hypothesis"`
	BaselineRef      string   `json:"baseline_ref"`
	CandidateRef     string   `json:"candidate_ref"`
	ChangedVariables []string `json:"changed_variables"`
	DatasetAndHW     string   `json:"dataset_and_hardware"`
	RunIDs           []string `json:"run_ids,omitempty"`
	ResultsSummary   string   `json:"results_summary"`
	Regressions      []string `json:"regressions,omitempty"`
	ResourceTradeoff string   `json:"resource_tradeoff,omitempty"`
	Rationale        string   `json:"rationale"`
	FollowUp         string   `json:"follow_up,omitempty"`
	Limitations      string   `json:"limitations,omitempty"`
}

type FailureFinding struct {
	Category    string `json:"category"`
	OriginLayer string `json:"origin_layer"`
	Detail      string `json:"detail"`
	Critical    bool   `json:"critical,omitempty"`
}

// ClassifyResultFailures runs deterministic failure and meaning-preservation
// analysis over a single ResultRecord without relying on external LLMs.
func ClassifyResultFailures(r *ResultRecord) []FailureFinding {
	var findings []FailureFinding
	switch r.Status {
	case "crashed":
		findings = append(findings, FailureFinding{Category: "crash", OriginLayer: "inference", Detail: r.Error, Critical: true})
		return findings
	case "timeout":
		findings = append(findings, FailureFinding{Category: "timeout", OriginLayer: "inference", Detail: r.Error, Critical: true})
		return findings
	case "failed":
		findings = append(findings, FailureFinding{Category: "crash", OriginLayer: "runner_or_io", Detail: r.Error, Critical: true})
		return findings
	}

	if r.TruncationWarning {
		findings = append(findings, FailureFinding{
			Category:    "token_truncation",
			OriginLayer: "chunking",
			Detail:      "decoder reached token generation limit (qwenMaxNewTokens)",
			Critical:    true,
		})
	}
	if r.ScriptError {
		findings = append(findings, FailureFinding{
			Category:    "incorrect_script",
			OriginLayer: "routing_or_inference",
			Detail:      "output script violated expected_output_script",
			Critical:    true,
		})
	}
	isEmptySilence := (r.Scores != nil && r.Scores.Normalized.RefWords == 0) || r.FalseTranscription != nil
	if r.LIDCorrect != nil && !*r.LIDCorrect && !isEmptySilence {
		findings = append(findings, FailureFinding{
			Category:    "language_routing_failure",
			OriginLayer: "routing",
			Detail:      "expected " + r.ExpectedLanguage + ", detected " + r.DetectedLanguage,
		})
	}
	if r.FalseTranscription != nil && *r.FalseTranscription {
		findings = append(findings, FailureFinding{
			Category:    "hallucination",
			OriginLayer: "vad_or_inference",
			Detail:      "non-empty output emitted for empty-reference silence fixture",
		})
	}
	if r.RawASRText != "" && r.FinalText != "" {
		if err := engine.ValidateCleanupEdit(r.RawASRText, r.FinalText, nil); err != nil {
			findings = append(findings, FailureFinding{
				Category:    "meaning_alteration",
				OriginLayer: "cleanup",
				Detail:      err.Error(),
				Critical:    true,
			})
		}
	}
	if r.Scores != nil && r.Scores.Normalized.RefWords > 0 {
		n := r.Scores.Normalized
		if n.Deletions > 0 && len(r.Scores.Coverage.DeletionSpans) > 0 {
			firstSpan := r.Scores.Coverage.DeletionSpans[0]
			if firstSpan[0] == 0 {
				findings = append(findings, FailureFinding{
					Category:    "missing_beginning",
					OriginLayer: "vad_or_inference",
					Detail:      "leading reference words deleted",
				})
			} else if r.Scores.Coverage.DeletionSpans[len(r.Scores.Coverage.DeletionSpans)-1][1] == n.RefWords {
				findings = append(findings, FailureFinding{
					Category:    "missing_ending",
					OriginLayer: "vad_or_inference",
					Detail:      "trailing reference words deleted",
				})
			}
		}
		if n.Substitutions > 0 {
			findings = append(findings, FailureFinding{Category: "substitution", OriginLayer: "inference", Detail: "word substitution edits"})
		}
		if n.Insertions > 0 {
			findings = append(findings, FailureFinding{Category: "insertion", OriginLayer: "inference", Detail: "word insertion edits"})
		}
		if n.Deletions > 0 {
			findings = append(findings, FailureFinding{Category: "deletion", OriginLayer: "inference", Detail: "word deletion edits"})
		}
	}
	if r.DurationS > 0 && r.Latency.StopToFinalMS > 15000 && r.Latency.StopToFinalRatio > 0.5 {
		findings = append(findings, FailureFinding{
			Category:    "excessive_latency",
			OriginLayer: "chunking_or_inference",
			Detail:      "stop_to_final_ms exceeded 15s and 0.5x duration",
		})
	}
	return findings
}

func LoadFailureRecords(repoRoot string) ([]FailureRecord, error) {
	dir := filepath.Join(repoRoot, "benchmarks", "failures")
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	var out []FailureRecord
	for _, m := range matches {
		raw, err := os.ReadFile(m)
		if err != nil {
			return nil, err
		}
		var rec FailureRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

func LoadExperimentRecords(repoRoot string) ([]ExperimentRecord, error) {
	dir := filepath.Join(repoRoot, "benchmarks", "experiments")
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	var out []ExperimentRecord
	for _, m := range matches {
		raw, err := os.ReadFile(m)
		if err != nil {
			return nil, err
		}
		var rec ExperimentRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

func RebuildFailureAndExperimentIndexes(repoRoot string) error {
	failures, err := LoadFailureRecords(repoRoot)
	if err == nil && len(failures) > 0 {
		fPath := filepath.Join(repoRoot, "benchmarks", "failures", "index.csv")
		f, cErr := os.Create(fPath)
		if cErr == nil {
			w := csv.NewWriter(f)
			_ = w.Write([]string{"failure_id", "status", "severity", "category", "origin_layer", "first_affected_version", "fixed_version", "title"})
			for _, x := range failures {
				_ = w.Write([]string{x.FailureID, x.Status, x.Severity, x.Category, x.OriginLayer, x.FirstAffectedVersion, x.FixedVersion, x.Title})
			}
			w.Flush()
			_ = f.Close()
		}
	}
	exps, err := LoadExperimentRecords(repoRoot)
	if err == nil && len(exps) > 0 {
		ePath := filepath.Join(repoRoot, "benchmarks", "experiments", "index.csv")
		f, cErr := os.Create(ePath)
		if cErr == nil {
			w := csv.NewWriter(f)
			_ = w.Write([]string{"experiment_id", "decision", "status", "baseline_ref", "candidate_ref", "title"})
			for _, x := range exps {
				_ = w.Write([]string{x.ExperimentID, x.Decision, x.Status, x.BaselineRef, x.CandidateRef, x.Title})
			}
			w.Flush()
			_ = f.Close()
		}
	}
	return nil
}

// EvaluateMeaningInvariants checks raw vs final text using production safety rules.
func EvaluateMeaningInvariants(rawText, finalText string) string {
	if strings.TrimSpace(rawText) == "" {
		return ""
	}
	if err := engine.ValidateCleanupEdit(rawText, finalText, nil); err != nil {
		return err.Error()
	}
	return ""
}
