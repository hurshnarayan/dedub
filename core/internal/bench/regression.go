package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type GateStatus string

const (
	GatePass             GateStatus = "PASS"
	GateWarning          GateStatus = "WARNING"
	GateFail             GateStatus = "FAIL"
	GateInsufficientData GateStatus = "INSUFFICIENT_DATA"
	GateIncomparable     GateStatus = "INCOMPARABLE"
	GateNotRun           GateStatus = "NOT_RUN"
)

type LanguagePolicyOverride struct {
	MinSamplesAccuracy       *int     `json:"min_samples_accuracy,omitempty"`
	MinSamplesLatency        *int     `json:"min_samples_latency,omitempty"`
	WarnWERDeltaPP           *float64 `json:"warn_wer_delta_pp,omitempty"`
	FailWERDeltaPP           *float64 `json:"fail_wer_delta_pp,omitempty"`
	WarnStopMedianRelDelta   *float64 `json:"warn_stop_median_rel_delta,omitempty"`
	FailStopMedianRelDelta   *float64 `json:"fail_stop_median_rel_delta,omitempty"`
}

type RegressionPolicy struct {
	SchemaVersion              int                                `json:"schema_version"`
	PolicyID                   string                             `json:"policy_id"`
	Mode                       string                             `json:"mode"`
	Notes                      string                             `json:"notes"`
	MinSamplesForAccuracyGate  int                                `json:"min_samples_for_accuracy_gate"`
	MinSamplesForLatencyGate   int                                `json:"min_samples_for_latency_gate"`
	RequiredLanguages          []string                           `json:"required_languages"`
	RequireCleanProvenance     bool                               `json:"require_clean_provenance,omitempty"`
	RequireCancelProbe         bool                               `json:"require_cancel_probe,omitempty"`
	RequireSilenceCheck        bool                               `json:"require_silence_check,omitempty"`
	LanguageOverrides          map[string]LanguagePolicyOverride `json:"language_overrides,omitempty"`
	CriticalInvariants         struct {
		MaxCrashes            int `json:"max_crashes"`
		MaxTimeouts           int `json:"max_timeouts"`
		MaxScriptErrors       int `json:"max_script_errors"`
		MaxMeaningAlterations int `json:"max_meaning_alterations"`
		MaxTruncationWarnings int `json:"max_truncation_warnings"`
	} `json:"critical_invariants"`
	AccuracyGates struct {
		WarnWERDeltaPP float64 `json:"warn_wer_delta_pp"`
		FailWERDeltaPP float64 `json:"fail_wer_delta_pp"`
		WarnLIDDropPP  float64 `json:"warn_lid_drop_pp"`
		FailLIDDropPP  float64 `json:"fail_lid_drop_pp"`
	} `json:"accuracy_gates"`
	LatencyGates struct {
		WarnStopMedianRelDelta float64 `json:"warn_stop_median_rel_delta"`
		FailStopMedianRelDelta float64 `json:"fail_stop_median_rel_delta"`
		WarnColdStartRelDelta  float64 `json:"warn_cold_start_rel_delta"`
		FailColdStartRelDelta  float64 `json:"fail_cold_start_rel_delta"`
	} `json:"latency_gates"`
	ResourceGates struct {
		WarnChildMaxRSSDeltaMiB float64 `json:"warn_child_max_rss_delta_mib"`
		FailChildMaxRSSDeltaMiB float64 `json:"fail_child_max_rss_delta_mib"`
		WarnCPUUtilDeltaPct     float64 `json:"warn_cpu_util_delta_pct"`
		FailCPUUtilDeltaPct     float64 `json:"fail_cpu_util_delta_pct"`
	} `json:"resource_gates"`
}

type GateResult struct {
	Gate     string     `json:"gate"`
	Scope    string     `json:"scope,omitempty"`
	Status   GateStatus `json:"status"`
	Observed string     `json:"observed"`
	Limit    string     `json:"limit,omitempty"`
	Details  []string   `json:"details,omitempty"`
}

type RegressionOptions struct {
	StrictWarnings            bool
	AllowLimitedComparability bool
	Justification             string
}

type RegressionReport struct {
	SchemaVersion  int          `json:"schema_version"`
	PolicyID       string       `json:"policy_id"`
	BaselineRunID  string       `json:"baseline_run_id"`
	CandidateRunID string       `json:"candidate_run_id"`
	OverallStatus  GateStatus   `json:"overall_status"`
	ExitCode       int          `json:"exit_code"`
	Gates          []GateResult `json:"gates"`
}

func LoadRegressionPolicy(path string) (*RegressionPolicy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p RegressionPolicy
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// EvaluateRegressions checks candidate critical invariants, accuracy/latency/resource
// deltas against a matched baseline, and required language coverage.
func EvaluateRegressions(pol *RegressionPolicy, baseRun *RunRecord, baseRes []ResultRecord, candRun *RunRecord, candRes []ResultRecord, strictWarnings bool) *RegressionReport {
	return EvaluateRegressionsWithOptions(pol, baseRun, baseRes, candRun, candRes, RegressionOptions{
		StrictWarnings: strictWarnings,
	})
}

// EvaluateRegressionsWithOptions enforces strict comparability: both INCOMPARABLE
// and un-waived LIMITED_COMPARABILITY (e.g. instrumentation level mismatch or
// unverified binary) return INCOMPARABLE (exit 4) rather than unconditional PASS.
func EvaluateRegressionsWithOptions(pol *RegressionPolicy, baseRun *RunRecord, baseRes []ResultRecord, candRun *RunRecord, candRes []ResultRecord, opts RegressionOptions) *RegressionReport {
	strictWarnings := opts.StrictWarnings
	rep := &RegressionReport{
		SchemaVersion:  SchemaVersion,
		PolicyID:       pol.PolicyID,
		BaselineRunID:  baseRun.RunID,
		CandidateRunID: candRun.RunID,
		OverallStatus:  GatePass,
	}

	var crashes, timeouts, scriptErrs, meaningAlts, truncs, silTested, silFalse int
	var crashIDs, timeoutIDs, scriptIDs, meaningIDs, truncIDs, silIDs []string
	langCounts := make(map[string]int)
	var candCPU []float64
	var baseCPU []float64

	for _, r := range candRes {
		lang := r.ExpectedLanguage
		if lang == "" {
			lang = r.RequestedLanguage
		}
		if r.Status == "ok" && (r.Scores == nil || r.Scores.Normalized.RefWords > 0) {
			langCounts[lang]++
		}
		if r.FalseTranscription != nil {
			silTested++
			if *r.FalseTranscription {
				silFalse++
				silIDs = append(silIDs, r.RecordingID)
			}
		}
		if r.Resources.CPUUtilPct > 0 {
			candCPU = append(candCPU, r.Resources.CPUUtilPct)
		}
		switch r.Status {
		case "crashed", "failed":
			crashes++
			crashIDs = append(crashIDs, r.RecordingID)
		case "timeout":
			timeouts++
			timeoutIDs = append(timeoutIDs, r.RecordingID)
		}
		for _, f := range ClassifyResultFailures(&r) {
			switch f.Category {
			case "incorrect_script":
				scriptErrs++
				scriptIDs = append(scriptIDs, r.RecordingID)
			case "meaning_alteration":
				meaningAlts++
				meaningIDs = append(meaningIDs, r.RecordingID)
			case "token_truncation":
				truncs++
				truncIDs = append(truncIDs, r.RecordingID)
			}
		}
	}
	for _, r := range baseRes {
		if r.Resources.CPUUtilPct > 0 {
			baseCPU = append(baseCPU, r.Resources.CPUUtilPct)
		}
	}

	addCritical := func(name string, obs, max int, ids []string) {
		st := GatePass
		if obs > max {
			st = GateFail
		}
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     name,
			Status:   st,
			Observed: fmt.Sprintf("%d", obs),
			Limit:    fmt.Sprintf("<= %d", max),
			Details:  ids,
		})
	}
	addCritical("crashes_and_failures", crashes, pol.CriticalInvariants.MaxCrashes, crashIDs)
	addCritical("timeouts", timeouts, pol.CriticalInvariants.MaxTimeouts, timeoutIDs)
	addCritical("script_errors", scriptErrs, pol.CriticalInvariants.MaxScriptErrors, scriptIDs)
	addCritical("meaning_alterations", meaningAlts, pol.CriticalInvariants.MaxMeaningAlterations, meaningIDs)
	addCritical("token_truncations", truncs, pol.CriticalInvariants.MaxTruncationWarnings, truncIDs)

	if silFalse > 0 {
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     "silence_hallucinations",
			Status:   GateFail,
			Observed: fmt.Sprintf("%d", silFalse),
			Limit:    "== 0",
			Details:  silIDs,
		})
	} else if pol.RequireSilenceCheck {
		st := GatePass
		obs := fmt.Sprintf("tested=%d false=0", silTested)
		if silTested == 0 {
			st = GateNotRun
			obs = "0"
		}
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     "silence_coverage",
			Status:   st,
			Observed: obs,
			Limit:    ">= 1 silence check, 0 hallucinations",
		})
	}
	if pol.RequireCancelProbe {
		st := GatePass
		obs := "passed"
		var details []string
		if candRun.CancelProbe == nil {
			st = GateNotRun
			obs = "not_run"
		} else if !candRun.CancelProbe.Passed {
			st = GateFail
			obs = candRun.CancelProbe.Error
			details = []string{fmt.Sprintf("leaked_words=%d", candRun.CancelProbe.LeakedWords)}
		}
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     "cancel_probe",
			Status:   st,
			Observed: obs,
			Limit:    "passed (leaked_words == 0)",
			Details:  details,
		})
	}
	if pol.RequireCleanProvenance && candRun.Provenance.ProvenanceStatus != "verified_clean" {
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     "clean_provenance",
			Status:   GateIncomparable,
			Observed: candRun.Provenance.ProvenanceStatus,
			Limit:    "verified_clean",
			Details:  []string{"release gate requires a clean committed working tree build"},
		})
	}

	if len(candRes) == 0 {
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     "candidate_results",
			Status:   GateNotRun,
			Observed: "0",
			Limit:    ">= 1",
		})
	}

	for _, reqLang := range pol.RequiredLanguages {
		cnt := langCounts[reqLang]
		if cnt == 0 {
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "language_coverage",
				Scope:    reqLang,
				Status:   GateNotRun,
				Observed: "0",
				Limit:    fmt.Sprintf(">= %d", pol.MinSamplesForAccuracyGate),
			})
		} else if cnt < pol.MinSamplesForAccuracyGate {
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "language_coverage",
				Scope:    reqLang,
				Status:   GateInsufficientData,
				Observed: fmt.Sprintf("%d", cnt),
				Limit:    fmt.Sprintf(">= %d", pol.MinSamplesForAccuracyGate),
			})
		}
	}

	cmp := CompareRuns(baseRun, baseRes, candRun, candRes)
	runDeltaGates := false
	switch cmp.Comparability {
	case Incomparable:
		rep.Gates = append(rep.Gates, GateResult{
			Gate:     "comparability",
			Status:   GateIncomparable,
			Observed: string(cmp.Comparability),
			Details:  cmp.ComparabilityReasons,
		})
	case LimitedComparability:
		if opts.AllowLimitedComparability && strings.TrimSpace(opts.Justification) != "" {
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "comparability",
				Status:   GateWarning,
				Observed: fmt.Sprintf("%s (waived: %s)", cmp.Comparability, strings.TrimSpace(opts.Justification)),
				Details:  cmp.ComparabilityReasons,
			})
			runDeltaGates = true
		} else {
			details := append([]string(nil), cmp.ComparabilityReasons...)
			details = append(details, "pass --allow-limited-comparability --justification \"...\" to inspect deltas under WARNING")
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "comparability",
				Status:   GateIncomparable,
				Observed: string(cmp.Comparability),
				Details:  details,
			})
		}
	default:
		runDeltaGates = true
	}
	if runDeltaGates {
		if len(cmp.Languages) == 0 {
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "scored_language_comparisons",
				Status:   GateInsufficientData,
				Observed: "0",
				Limit:    ">= 1 language",
			})
		}
		for _, lc := range cmp.Languages {
			minAcc := pol.MinSamplesForAccuracyGate
			minLat := pol.MinSamplesForLatencyGate
			warnWER := pol.AccuracyGates.WarnWERDeltaPP
			failWER := pol.AccuracyGates.FailWERDeltaPP
			warnStop := pol.LatencyGates.WarnStopMedianRelDelta
			failStop := pol.LatencyGates.FailStopMedianRelDelta
			if ov, ok := pol.LanguageOverrides[lc.Language]; ok {
				if ov.MinSamplesAccuracy != nil {
					minAcc = *ov.MinSamplesAccuracy
				}
				if ov.MinSamplesLatency != nil {
					minLat = *ov.MinSamplesLatency
				}
				if ov.WarnWERDeltaPP != nil {
					warnWER = *ov.WarnWERDeltaPP
				}
				if ov.FailWERDeltaPP != nil {
					failWER = *ov.FailWERDeltaPP
				}
				if ov.WarnStopMedianRelDelta != nil {
					warnStop = *ov.WarnStopMedianRelDelta
				}
				if ov.FailStopMedianRelDelta != nil {
					failStop = *ov.FailStopMedianRelDelta
				}
			}
			if lc.MatchedRecordings < minAcc {
				rep.Gates = append(rep.Gates, GateResult{
					Gate:     "wer_delta_pp",
					Scope:    lc.Language,
					Status:   GateInsufficientData,
					Observed: fmt.Sprintf("matched=%d", lc.MatchedRecordings),
					Limit:    fmt.Sprintf("min=%d", minAcc),
				})
				continue
			}
			if lc.WERDeltaPP != nil {
				st := GatePass
				dpp := *lc.WERDeltaPP
				if dpp >= failWER {
					st = GateFail
				} else if dpp >= warnWER {
					st = GateWarning
				}
				rep.Gates = append(rep.Gates, GateResult{
					Gate:     "wer_delta_pp",
					Scope:    lc.Language,
					Status:   st,
					Observed: fmt.Sprintf("%+.2f pp", dpp),
					Limit:    fmt.Sprintf("warn < +%.2f pp, fail < +%.2f pp", warnWER, failWER),
				})
			}
			if lc.MatchedRecordings < minLat {
				rep.Gates = append(rep.Gates, GateResult{
					Gate:     "stop_median_rel_delta",
					Scope:    lc.Language,
					Status:   GateInsufficientData,
					Observed: fmt.Sprintf("matched=%d", lc.MatchedRecordings),
					Limit:    fmt.Sprintf("min=%d", minLat),
				})
			} else if lc.StopMedianRelDelta != nil {
				st := GatePass
				rel := *lc.StopMedianRelDelta
				if rel >= failStop {
					st = GateFail
				} else if rel >= warnStop {
					st = GateWarning
				}
				rep.Gates = append(rep.Gates, GateResult{
					Gate:     "stop_median_rel_delta",
					Scope:    lc.Language,
					Status:   st,
					Observed: fmt.Sprintf("%+.1f%%", rel*100),
					Limit:    fmt.Sprintf("warn < +%.0f%%, fail < +%.0f%%", warnStop*100, failStop*100),
				})
			}
		}

		// Resource gates: ChildMaxRSS and CPU utilization.
		if baseRun.ChildMaxRSSBytes > 0 && candRun.ChildMaxRSSBytes > 0 {
			dMiB := float64(candRun.ChildMaxRSSBytes-baseRun.ChildMaxRSSBytes) / (1024.0 * 1024.0)
			st := GatePass
			if dMiB >= pol.ResourceGates.FailChildMaxRSSDeltaMiB {
				st = GateFail
			} else if dMiB >= pol.ResourceGates.WarnChildMaxRSSDeltaMiB {
				st = GateWarning
			}
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "child_max_rss_delta_mib",
				Status:   st,
				Observed: fmt.Sprintf("%+.1f MiB", dMiB),
				Limit:    fmt.Sprintf("warn < +%.0f MiB, fail < +%.0f MiB", pol.ResourceGates.WarnChildMaxRSSDeltaMiB, pol.ResourceGates.FailChildMaxRSSDeltaMiB),
			})
		}
		if len(baseCPU) > 0 && len(candCPU) > 0 {
			dCPU := mean(candCPU) - mean(baseCPU)
			st := GatePass
			if dCPU >= pol.ResourceGates.FailCPUUtilDeltaPct {
				st = GateFail
			} else if dCPU >= pol.ResourceGates.WarnCPUUtilDeltaPct {
				st = GateWarning
			}
			rep.Gates = append(rep.Gates, GateResult{
				Gate:     "cpu_util_delta_pct",
				Status:   st,
				Observed: fmt.Sprintf("%+.1f%%", dCPU),
				Limit:    fmt.Sprintf("warn < +%.0f%%, fail < +%.0f%%", pol.ResourceGates.WarnCPUUtilDeltaPct, pol.ResourceGates.FailCPUUtilDeltaPct),
			})
		}
	}

	// Compute overall status & deterministic machine-readable exit code.
	priority := map[GateStatus]int{
		GatePass:             0,
		GateWarning:          1,
		GateInsufficientData: 2,
		GateNotRun:           3,
		GateIncomparable:     4,
		GateFail:             5,
	}
	worst := GatePass
	for _, g := range rep.Gates {
		if priority[g.Status] > priority[worst] {
			worst = g.Status
		}
	}
	rep.OverallStatus = worst
	switch worst {
	case GatePass:
		rep.ExitCode = 0
	case GateWarning:
		if strictWarnings {
			rep.ExitCode = 2
		} else {
			rep.ExitCode = 0
		}
	case GateFail:
		rep.ExitCode = 1
	case GateInsufficientData:
		rep.ExitCode = 3
	case GateIncomparable:
		rep.ExitCode = 4
	case GateNotRun:
		rep.ExitCode = 5
	}
	return rep
}

func FormatRegressionMarkdown(rep *RegressionReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Regression Gate Report (%s)\n\n", rep.PolicyID)
	fmt.Fprintf(&b, "- Baseline: `%s`\n- Candidate: `%s`\n- Overall Status: **%s** (exit code `%d`)\n\n",
		rep.BaselineRunID, rep.CandidateRunID, rep.OverallStatus, rep.ExitCode)
	b.WriteString("| Gate | Scope | Status | Observed | Limit |\n|---|---|---|---|---|\n")
	for _, g := range rep.Gates {
		scope := g.Scope
		if scope == "" {
			scope = "all"
		}
		fmt.Fprintf(&b, "| %s | %s | **%s** | %s | %s |\n", g.Gate, scope, g.Status, g.Observed, g.Limit)
	}
	for _, g := range rep.Gates {
		if len(g.Details) > 0 && g.Status != GatePass {
			fmt.Fprintf(&b, "\n- **%s** details: %s\n", g.Gate, strings.Join(g.Details, "; "))
		}
	}
	return b.String()
}

func DefaultPolicyPath(repoRoot string) string {
	return filepath.Join(repoRoot, "benchmarks", "policies", "default.json")
}
