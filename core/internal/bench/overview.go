package bench

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type modelCatalogFile struct {
	Models []struct {
		ModelID            string   `json:"model_id"`
		Name               string   `json:"name"`
		DiskSizeBytes      int64    `json:"disk_size_bytes"`
		Roles              []string `json:"roles"`
		ProductionEligible bool     `json:"production_eligible"`
		MinRAMGiBPolicy    int      `json:"min_ram_gib_policy"`
	} `json:"models"`
}

// GenerateOverview derives a compact (<150 lines) coding-agent overview directly
// from authoritative tracked registries, sanitized release summaries, failures,
// experiments, and optional local traced/resource runs.
func GenerateOverview(repoRoot, localRoot string) (string, error) {
	_ = RebuildFailureAndExperimentIndexes(repoRoot)

	latestRun := findLatestSanitizedExecution(repoRoot)
	latestRes := findLatestResourceReport(localRoot)
	latestTraced := findLatestTracedRun(localRoot)
	failures, _ := LoadFailureRecords(repoRoot)
	experiments, _ := LoadExperimentRecords(repoRoot)
	coverage, _ := QueryDatasetCoverage(repoRoot, localRoot)

	var models modelCatalogFile
	if raw, err := os.ReadFile(filepath.Join(repoRoot, "benchmarks", "models.json")); err == nil {
		_ = json.Unmarshal(raw, &models)
	}

	var b strings.Builder
	b.WriteString("# Dedub Engineering & Benchmark Overview (Auto-Generated)\n\n")
	fmt.Fprintf(&b, "Generated: %s | Methodology: `%s` | Scoring: `%s`\n",
		time.Now().UTC().Format(time.RFC3339), MethodologyVersion, ScoringVersion)

	if latestRun != nil {
		fmt.Fprintf(&b, "Latest Baseline Run: `%s` (app `%s`, commit `%s`, provenance `%s`, hardware `%s`)\n\n",
			latestRun.RunID, latestRun.AppVersion, shortSHA(latestRun.GitCommit), latestRun.ProvenanceStatus, latestRun.HardwareClass)
	} else {
		b.WriteString("Latest Baseline Run: `NOT_RUN` (run `just bench-quick`)\n\n")
	}

	b.WriteString("## 1. Active Production Models & Storage Footprint\n\n")
	var totalModelBytes int64
	for _, m := range models.Models {
		totalModelBytes += m.DiskSizeBytes
		fmt.Fprintf(&b, "- `%s` (%s): %.1f MiB disk, min RAM %d GiB, roles: %s\n",
			m.ModelID, m.Name, float64(m.DiskSizeBytes)/(1024*1024), m.MinRAMGiBPolicy, strings.Join(m.Roles, ", "))
	}
	fmt.Fprintf(&b, "- Total catalog model storage: **%.2f GiB**\n\n", float64(totalModelBytes)/(1024*1024*1024))

	if latestRun != nil {
		b.WriteString("## 2. Latest Measured Accuracy, Latency & Resource Summary\n\n")
		if latestRun.ColdStartMS > 0 {
			fmt.Fprintf(&b, "- Cold start: `%.1f ms` | Initial RSS: `%.1f MiB` | Child OS Peak RSS: `%.1f MiB`\n",
				latestRun.ColdStartMS, latestRun.InitialRSSMiB, latestRun.ChildMaxRSSMiB)
		}
		if latestRun.Storage != nil {
			fmt.Fprintf(&b, "- Core binary: `%.2f MiB` | Models on disk: `%.2f GiB`\n",
				float64(latestRun.Storage.BinarySizeBytes)/(1024*1024), float64(latestRun.Storage.ModelsTotalBytes)/(1024*1024*1024))
		}
		b.WriteString("\n| Config | Lang | Metric | Eval (Unique) | Norm Error | Norm CER | Stop p50 | Wall p50 | Wall RTF | Mean CPU % |\n")
		b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, g := range latestRun.Groups {
			wer, cer, cpu := "n/a", "n/a", "n/a"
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
			if g.MeanCPUUtilPct != nil {
				cpu = fmt.Sprintf("%.1f%%", *g.MeanCPUUtilPct)
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | %d (%d) | %s | %s | %.1f ms | %.1f ms | %.3f | %s |\n",
				g.ConfigID, g.Language, metricLabel, g.Evaluations, g.UniqueAudioCount, wer, cer,
				g.StopToFinalLatency.MedianMS, g.WallLatency.MedianMS, g.MeanWallRTF, cpu)
		}
		b.WriteString("\n")
	}

	if latestRes != nil {
		b.WriteString("## 3. Repeated-Session Memory Stability\n\n")
		fmt.Fprintf(&b, "- Run `%s` (`%s`, `%s` quality, `%d` sessions): Warmup growth `%+.2f MiB`, Post-warmup growth `%+.2f MiB` (`%.2f KiB/session`), Idle delta `%+.2f MiB`, Leak suspected: `%v`\n\n",
			latestRes.RunID, latestRes.Mode, latestRes.QualityMode, latestRes.SessionsCompleted,
			latestRes.WarmupGrowthMiB, latestRes.PostWarmupGrowthMiB, latestRes.PostWarmupSlopeKiBPerSess,
			latestRes.IdleRetentionDeltaMiB, latestRes.LeakSuspected)
	}

	b.WriteString("## 4. Open Failures & Coverage Gaps\n\n")
	for _, f := range failures {
		if f.Status == "resolved" {
			continue
		}
		fmt.Fprintf(&b, "- **[%s] %s** (`%s`, layer `%s`): %s\n",
			strings.ToUpper(f.Severity), f.FailureID, f.Category, f.OriginLayer, f.Title)
	}
	if len(coverage) > 0 {
		var keys []string
		for k := range coverage {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", k, coverage[k]))
		}
		fmt.Fprintf(&b, "- Registered dataset coverage: %s (`es` and `pt` WAVs missing; physical 8 GB & 16 GB Macs untested)\n\n", strings.Join(parts, ", "))
	}

	b.WriteString("## 5. Top Measured Bottlenecks & Investigation Candidates\n\n")
	if latestTraced != "" {
		if bns, err := QueryBottlenecks(localRoot, latestTraced); err == nil && len(bns) > 0 {
			fmt.Fprintf(&b, "From traced run `%s`:\n", latestTraced)
			limit := len(bns)
			if limit > 5 {
				limit = 5
			}
			for _, bn := range bns[:limit] {
				fmt.Fprintf(&b, "- [MEASURED] `%s / %s`: `%d` calls, `%.1f ms` total decode (`%.1f ms` avg), `%.1f ms` lock wait, `%d` truncations\n",
					bn.Stage, bn.Model, bn.Calls, bn.TotalDecodeMS, bn.AvgDecodeMS, bn.TotalLockMS, bn.Truncations)
			}
			b.WriteString("\n")
		}
	} else {
		b.WriteString("- No local traced run yet; execute `just bench run --level quick --trace` to populate stage bottlenecks.\n\n")
	}

	b.WriteString("## 6. Key Experiment Decisions (Do Not Repeat Rejected Paths Without New Evidence)\n\n")
	for _, e := range experiments {
		fmt.Fprintf(&b, "- `%s` [**%s**]: %s (%s)\n",
			e.ExperimentID, strings.ToUpper(e.Decision), e.Title, e.Rationale)
	}

	b.WriteString("\nDrill down: `just bench-query --failures` | `just bench-query --bottlenecks --run <id>` | `just bench-query --worst 10 --run <id>`\n")

	outPath := filepath.Join(repoRoot, "benchmarks", "OVERVIEW.md")
	if err := os.WriteFile(outPath, []byte(b.String()), 0644); err != nil {
		return "", err
	}
	return outPath, nil
}

func findLatestSanitizedExecution(repoRoot string) *SanitizedRunSummary {
	idxPath := filepath.Join(repoRoot, "benchmarks", "releases", "index.csv")
	f, err := os.Open(idxPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) < 2 {
		return nil
	}
	for i := len(rows) - 1; i >= 1; i-- {
		row := rows[i]
		if len(row) < 10 {
			continue
		}
		if row[1] != "execution" || row[7] != "completed" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(repoRoot, row[9]))
		if err != nil {
			continue
		}
		var s SanitizedRunSummary
		if json.Unmarshal(raw, &s) == nil {
			return &s
		}
	}
	return nil
}

func findLatestResourceReport(localRoot string) *ResourceStabilityReport {
	runsDir := filepath.Join(localRoot, "runs")
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	var fallback *ResourceStabilityReport
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(runsDir, e.Name(), "resources.json"))
		if err != nil {
			continue
		}
		var rep ResourceStabilityReport
		if json.Unmarshal(raw, &rep) == nil {
			if rep.Hardware.Kind != "simulated_policy" && rep.QualityMode != "compact" {
				return &rep
			}
			if fallback == nil {
				cp := rep
				fallback = &cp
			}
		}
	}
	return fallback
}

func findLatestTracedRun(localRoot string) string {
	runsDir := filepath.Join(localRoot, "runs")
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		return ""
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(runsDir, e.Name(), "traces.jsonl")); err == nil {
			return e.Name()
		}
	}
	return ""
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	if sha == "" {
		return "unknown"
	}
	return sha
}
