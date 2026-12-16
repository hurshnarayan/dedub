package bench

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"dedub/core/internal/engine"
	"dedub/core/internal/eval"
)

const CleanupSchemaVersion = 1

// CleanupFact represents a semantic invariant token or phrase that must appear
// in the cleaned output (numbers, negations, identifiers, URLs, entities, etc.).
type CleanupFact struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// CleanupCase is a single text-only Smart Cleanup evaluation fixture.
type CleanupCase struct {
	SchemaVersion          int           `json:"schema_version"`
	CaseID                 string        `json:"case_id"`
	Language               string        `json:"language"`   // "en", "hi", "hinglish"
	Partition              string        `json:"partition"`  // "dev", "validation", "held_out"
	Category               string        `json:"category"`
	Provenance             string        `json:"provenance"` // "human_authored", "synthetic_stress", "public_derived"
	MandatoryRegression    bool          `json:"mandatory_regression,omitempty"`
	Input                  string        `json:"input"`
	ExpectedPrimary        string        `json:"expected_primary"`
	AcceptableAlternatives []string      `json:"acceptable_alternatives,omitempty"`
	RequiredFacts          []CleanupFact `json:"required_facts,omitempty"`
	ForbiddenSubstrings    []string      `json:"forbidden_substrings,omitempty"`
	ForbiddenBehaviors     []string      `json:"forbidden_behaviors,omitempty"`
	ExpectedScript         string        `json:"expected_script"` // "Latin", "Devanagari", "Mixed"
	MinRepetitionPhrase    string        `json:"min_repetition_phrase,omitempty"`
	MinRepetitionCount     int           `json:"min_repetition_count,omitempty"`
	VocabHints             []string      `json:"vocab_hints,omitempty"`
	Style                  string        `json:"style,omitempty"`
	InputSHA256            string        `json:"input_sha256"`
}

// CleanupValidationReport summarizes dataset integrity, partition splits, and leakage checks.
type CleanupValidationReport struct {
	Valid             bool                `json:"valid"`
	CasesChecked      int                 `json:"cases_checked"`
	ByLanguage        map[string]int      `json:"by_language"`
	ByPartition       map[string]int      `json:"by_partition"`
	ByLangPartition   map[string]int      `json:"by_lang_partition"`
	ByCategory        map[string]int      `json:"by_category"`
	Errors            []string            `json:"errors,omitempty"`
	Warnings          []string            `json:"warnings,omitempty"`
	HeldOutLeakages   []string            `json:"held_out_leakages,omitempty"`
}

// CleanupEvalRequest is the JSON-lines input sent to an external cleanup provider.
type CleanupEvalRequest struct {
	ID       string   `json:"id"`
	Text     string   `json:"text"`
	Language string   `json:"language"`
	Vocab    []string `json:"vocab,omitempty"`
	Style    string   `json:"style,omitempty"`
}

// CleanupEvalResponse is the JSON-lines output received from an external cleanup provider.
type CleanupEvalResponse struct {
	Text        string  `json:"text"`
	LatencyMS   float64 `json:"latency_ms,omitempty"`
	PrefillMS   float64 `json:"prefill_ms,omitempty"`
	DecodeMS    float64 `json:"decode_ms,omitempty"`
	Fallback    bool    `json:"fallback,omitempty"`
	Unsupported bool    `json:"unsupported,omitempty"`
	Error       string  `json:"error,omitempty"`
	RSSMiB      float64 `json:"rss_mib,omitempty"`
	TokensIn    int     `json:"tokens_in,omitempty"`
	TokensOut   int     `json:"tokens_out,omitempty"`
}

// CleanupCaseResult stores per-case execution output, latency, and quality scores.
type CleanupCaseResult struct {
	CaseID                string   `json:"case_id"`
	Language              string   `json:"language"`
	Partition             string   `json:"partition"`
	Category              string   `json:"category"`
	Provenance            string   `json:"provenance"`
	MandatoryRegression   bool     `json:"mandatory_regression,omitempty"`
	Input                 string   `json:"input"`
	ExpectedPrimary       string   `json:"expected_primary"`
	RawOutput             string         `json:"raw_output,omitempty"`
	RawAcceptable         bool           `json:"raw_acceptable"`
	RawCriticalFactFail   bool           `json:"raw_critical_fact_failure,omitempty"`
	RawQALeakage          bool           `json:"raw_qa_leakage,omitempty"`
	RawScriptViolation    bool           `json:"raw_script_violation,omitempty"`
	RawTruncatedOrRefusal bool           `json:"raw_truncated_or_refusal,omitempty"`
	PostProcessedOutput   string         `json:"postprocessed_output,omitempty"`
	PostProcessedAccept   bool           `json:"postprocessed_acceptable,omitempty"`
	Output                string         `json:"output"`
	StrictMatch           bool           `json:"strict_match"`
	NormalizedMatch       bool           `json:"normalized_match"`
	BestTokenF1           float64        `json:"best_token_f1"`
	Acceptable            bool           `json:"acceptable"`
	CriticalFactFailure   bool           `json:"critical_fact_failure"`
	RequiredFactCount     int            `json:"required_fact_count,omitempty"`
	RetainedFactCount     int            `json:"retained_fact_count,omitempty"`
	FactRetentionRate     float64        `json:"fact_retention_rate,omitempty"`
	FactTotals            map[string]int `json:"-"`
	FactRetained          map[string]int `json:"-"`
	MissingFacts          []string       `json:"missing_facts,omitempty"`
	UnwantedSummarization bool           `json:"unwanted_summarization,omitempty"`
	OutputTokenRatio      float64        `json:"output_token_ratio,omitempty"`
	CorrectionEvaluated   bool     `json:"correction_evaluated,omitempty"`
	CorrectionResolved    bool     `json:"correction_resolved,omitempty"`
	RemainingForbidden    []string `json:"remaining_forbidden,omitempty"`
	RepetitionEvaluated   bool     `json:"repetition_evaluated,omitempty"`
	RepetitionPreserved   bool     `json:"repetition_preserved,omitempty"`
	QALeakage             bool     `json:"qa_leakage"`
	ScriptViolation       bool     `json:"script_violation"`
	CleanOverRewrite      bool     `json:"clean_over_rewrite"`
	TruncatedOrRefusal    bool     `json:"truncated_or_refusal"`
	FallbackUsed          bool     `json:"fallback_used"`
	UnsupportedLanguage   bool     `json:"unsupported_language,omitempty"`
	CaughtByPostprocess   bool     `json:"caught_by_postprocess,omitempty"`
	CaughtByFallback      bool     `json:"caught_by_fallback,omitempty"`
	LatencyMS             float64  `json:"latency_ms"`
	RSSMiB                float64  `json:"rss_mib,omitempty"`
	TokensIn              int      `json:"tokens_in,omitempty"`
	TokensOut             int      `json:"tokens_out,omitempty"`
	Error                 string   `json:"error,omitempty"`
}

// CleanupAggregateGroup holds aggregated quality and latency metrics for one slice.
type CleanupAggregateGroup struct {
	Key                    string              `json:"key"`
	Cases                  int                 `json:"cases"`
	ModelSupportedCases    int                 `json:"model_supported_cases"`
	ModelAcceptableCount   int                 `json:"model_acceptable_count"`
	ModelAcceptableRate    float64             `json:"model_acceptable_rate"`
	ModelRawFactErrors     int                 `json:"model_raw_fact_errors"`
	ModelRawQALeakCount    int                 `json:"model_raw_qa_leak_count"`
	ModelRawScriptErrCount int                 `json:"model_raw_script_err_count"`
	ModelRawTruncRefCount  int                 `json:"model_raw_trunc_ref_count"`
	CaughtByPostprocessCnt int                 `json:"caught_by_postprocess_count"`
	CaughtByFallbackCnt    int                 `json:"caught_by_fallback_count"`
	UnsupportedCases       int                 `json:"unsupported_cases"`
	AcceptableCount        int                 `json:"acceptable_count"`
	AcceptableRate         float64             `json:"acceptable_rate"`
	PostProcessedAcceptRt  float64             `json:"postprocessed_acceptable_rate,omitempty"`
	StrictMatchRate        float64             `json:"strict_match_rate"`
	NormalizedMatchRate    float64             `json:"normalized_match_rate"`
	MeanTokenF1            float64             `json:"mean_token_f1"`
	RequiredFactsTotal     int                 `json:"required_facts_total,omitempty"`
	RetainedFactsTotal     int                 `json:"retained_facts_total,omitempty"`
	MeanFactRetentionRate  float64             `json:"mean_fact_retention_rate,omitempty"`
	FactTypeRetention      map[string]float64  `json:"fact_type_retention,omitempty"`
	CriticalFactErrors     int                 `json:"critical_fact_errors"`
	CriticalFactErrRate    float64             `json:"critical_fact_error_rate"`
	UnwantedSummaryCnt     int                 `json:"unwanted_summarization_count"`
	CorrectionCases        int                 `json:"correction_cases"`
	CorrectionResolved     int                 `json:"correction_resolved"`
	CorrectionAccRate      float64             `json:"correction_accuracy_rate"`
	RepetitionCases        int                 `json:"repetition_cases"`
	RepetitionPreserved    int                 `json:"repetition_preserved"`
	QALeakageCount         int                 `json:"qa_leakage_count"`
	ScriptViolationCount   int                 `json:"script_violation_count"`
	CleanCases             int                 `json:"clean_cases"`
	CleanOverRewriteCnt    int                 `json:"clean_over_rewrite_count"`
	TruncatedRefusalCnt    int                 `json:"truncated_or_refusal_count"`
	FallbackCount          int                 `json:"fallback_count"`
	MandatoryCases         int                 `json:"mandatory_cases"`
	MandatoryPassed        int                 `json:"mandatory_passed"`
	Latency                LatencyDistribution `json:"latency"`
	WarmLatency            LatencyDistribution `json:"warm_latency,omitempty"`
	ColdLatencyMS          float64             `json:"cold_latency_ms"`
}

// CleanupRunSummary is the top-level summary saved for a cleanup benchmark run.
type CleanupRunSummary struct {
	SchemaVersion int                              `json:"schema_version"`
	RunID         string                           `json:"run_id"`
	ProviderID    string                           `json:"provider_id"`
	ProviderMeta  map[string]string                `json:"provider_meta,omitempty"`
	StartedAt     string                           `json:"started_at"`
	CompletedAt   string                           `json:"completed_at"`
	Provenance    ProvenanceInfo                   `json:"provenance"`
	Hardware      HardwareSnapshot                 `json:"hardware"`
	Partition     string                           `json:"partition"`
	Language      string                           `json:"language"`
	TotalCases    int                              `json:"total_cases"`
	ChildMaxRSSMiB float64                         `json:"child_max_rss_mib,omitempty"`
	Overall        CleanupAggregateGroup            `json:"overall"`
	ByLanguage     map[string]CleanupAggregateGroup `json:"by_language"`
	ByCategory     map[string]CleanupAggregateGroup `json:"by_category"`
	ByWorkload     map[string]CleanupAggregateGroup `json:"by_workload,omitempty"`
	ByForm         map[string]CleanupAggregateGroup `json:"by_form,omitempty"`
}

// CleanupRunOptions configures `dedub-bench cleanup run`.
type CleanupRunOptions struct {
	RepoRoot     string
	LocalRoot    string
	ProviderID   string // "go-deterministic" or "stdio-json"
	ProviderCmd  string
	ProviderArgs []string
	ProviderMeta map[string]string
	Partition    string // "dev", "validation", "held_out", "all"
	Language     string // "en", "hi", "hinglish", "all"
	Limit          int
	StripFillers   bool
	PostProcessGo  bool
	ValidateGo     bool
	SupportedLangs []string
}

// CleanupDatasetDir returns the tracked cleanup benchmark dataset directory.
func CleanupDatasetDir(repoRoot string) string {
	return filepath.Join(repoRoot, "benchmarks", "datasets", "cleanup")
}

// LoadCleanupDataset loads all JSONL files under benchmarks/datasets/cleanup/.
func LoadCleanupDataset(repoRoot string) ([]CleanupCase, error) {
	dir := CleanupDatasetDir(repoRoot)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read cleanup dataset dir %s: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("no .jsonl files found in %s", dir)
	}
	var cases []CleanupCase
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var c CleanupCase
			if err := json.Unmarshal([]byte(line), &c); err != nil {
				f.Close()
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			cases = append(cases, c)
		}
		if err := sc.Err(); err != nil {
			f.Close()
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		f.Close()
	}
	return cases, nil
}

// HashCleanupInput returns the lowercase hex SHA-256 of trimmed input text.
func HashCleanupInput(input string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(input)))
	return hex.EncodeToString(sum[:])
}

// ValidateCleanupDataset checks schema integrity, SHA-256 hashes, duplicates, and cross-partition leakage.
func ValidateCleanupDataset(repoRoot string) (*CleanupValidationReport, error) {
	cases, err := LoadCleanupDataset(repoRoot)
	if err != nil {
		return nil, err
	}
	rep := &CleanupValidationReport{
		Valid:           true,
		CasesChecked:    len(cases),
		ByLanguage:      make(map[string]int),
		ByPartition:     make(map[string]int),
		ByLangPartition: make(map[string]int),
		ByCategory:      make(map[string]int),
	}

	seenID := make(map[string]bool)
	byHash := make(map[string][]CleanupCase)
	trigramsByCase := make([]map[string]struct{}, len(cases))

	validLangs := map[string]bool{"en": true, "hi": true, "hinglish": true}
	validParts := map[string]bool{"dev": true, "validation": true, "held_out": true, "final_held_out": true, "independent_eval": true, "final_eval_v4": true, "final_eval_v4c": true}
	validProv := map[string]bool{"human_authored": true, "synthetic_stress": true, "public_derived": true}

	for i, c := range cases {
		if c.SchemaVersion != CleanupSchemaVersion {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: unexpected schema_version %d", c.CaseID, c.SchemaVersion))
		}
		if strings.TrimSpace(c.CaseID) == "" {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: empty case_id", i+1))
		} else if seenID[c.CaseID] {
			rep.Errors = append(rep.Errors, fmt.Sprintf("duplicate case_id: %s", c.CaseID))
		} else {
			seenID[c.CaseID] = true
		}
		if !validLangs[c.Language] {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: invalid language %q", c.CaseID, c.Language))
		}
		if !validParts[c.Partition] {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: invalid partition %q", c.CaseID, c.Partition))
		}
		if !validProv[c.Provenance] {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: invalid provenance %q", c.CaseID, c.Provenance))
		}
		if strings.TrimSpace(c.Category) == "" {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: empty category", c.CaseID))
		}
		if strings.TrimSpace(c.Input) == "" || strings.TrimSpace(c.ExpectedPrimary) == "" {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: empty input or expected_primary", c.CaseID))
		}
		expectedHash := HashCleanupInput(c.Input)
		if c.InputSHA256 != expectedHash {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: input_sha256 mismatch (got %s want %s)", c.CaseID, c.InputSHA256, expectedHash))
		}
		rep.ByLanguage[c.Language]++
		rep.ByPartition[c.Partition]++
		rep.ByLangPartition[c.Language+"/"+c.Partition]++
		rep.ByCategory[c.Category]++
		byHash[c.InputSHA256] = append(byHash[c.InputSHA256], c)
		trigramsByCase[i] = wordShingles(c.Input, 3)
	}

	for hash, grp := range byHash {
		if len(grp) > 1 {
			ids := make([]string, len(grp))
			for i, g := range grp {
				ids[i] = fmt.Sprintf("%s(%s)", g.CaseID, g.Partition)
			}
			rep.Errors = append(rep.Errors, fmt.Sprintf("duplicate input_sha256 %s: %s", hash[:12], strings.Join(ids, ", ")))
		}
	}

	// Cross-partition near-duplicate check using 3-gram Jaccard similarity >= 0.75.
	for i := 0; i < len(cases); i++ {
		if len(trigramsByCase[i]) < 4 {
			continue
		}
		for j := i + 1; j < len(cases); j++ {
			if cases[i].Partition == cases[j].Partition || cases[i].Language != cases[j].Language {
				continue
			}
			if len(trigramsByCase[j]) < 4 {
				continue
			}
			sim := shingleJaccard(trigramsByCase[i], trigramsByCase[j])
			if sim >= 0.75 {
				msg := fmt.Sprintf("near-duplicate cross-partition leakage (jaccard=%.2f): %s(%s) vs %s(%s)",
					sim, cases[i].CaseID, cases[i].Partition, cases[j].CaseID, cases[j].Partition)
				if cases[i].Partition == "held_out" || cases[j].Partition == "held_out" ||
					cases[i].Partition == "final_held_out" || cases[j].Partition == "final_held_out" ||
					cases[i].Partition == "independent_eval" || cases[j].Partition == "independent_eval" ||
					cases[i].Partition == "final_eval_v4" || cases[j].Partition == "final_eval_v4" ||
					cases[i].Partition == "final_eval_v4c" || cases[j].Partition == "final_eval_v4c" {
					rep.HeldOutLeakages = append(rep.HeldOutLeakages, msg)
				}
				rep.Errors = append(rep.Errors, msg)
			}
		}
	}

	for _, lang := range []string{"en", "hi", "hinglish"} {
		if rep.ByLanguage[lang] < 100 {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("language %s has %d cases (< 100 initial target)", lang, rep.ByLanguage[lang]))
		}
	}

	if len(rep.Errors) > 0 {
		rep.Valid = false
	}
	return rep, nil
}

func wordShingles(s string, n int) map[string]struct{} {
	toks := eval.TokenizeForEval(s)
	out := make(map[string]struct{})
	if len(toks) < n {
		return out
	}
	for i := 0; i <= len(toks)-n; i++ {
		out[strings.Join(toks[i:i+n], "\x00")] = struct{}{}
	}
	return out
}

func shingleJaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// CleanupProvider executes cleanup requests during benchmark evaluation.
type CleanupProvider interface {
	Clean(req CleanupEvalRequest) CleanupEvalResponse
	PeakChildRSSMiB() float64
	Close() error
}

type goDeterministicProvider struct {
	stripFillers bool
}

func (p *goDeterministicProvider) Clean(req CleanupEvalRequest) CleanupEvalResponse {
	start := time.Now()
	var vocab *engine.Vocabulary
	if len(req.Vocab) > 0 {
		vocab = engine.NewVocabulary(req.Vocab)
	}
	out := engine.PostProcessDeterministic(req.Text, req.Language, "", vocab, p.stripFillers, false)
	elapsed := float64(time.Since(start).Nanoseconds()) / 1e6
	return CleanupEvalResponse{
		Text:      out,
		LatencyMS: elapsed,
	}
}

func (p *goDeterministicProvider) PeakChildRSSMiB() float64 { return 0 }
func (p *goDeterministicProvider) Close() error             { return nil }

type smartLocalProvider struct {
	cleaner *engine.SmartCleaner
	peakRSS float64
}

func newSmartLocalProvider(modelsDir string) (*smartLocalProvider, error) {
	cleaner := engine.NewSmartCleaner(modelsDir, 6)
	if !cleaner.Available() {
		return nil, errors.New("smart-local provider requires available llama-server binary and GGUF cleanup model")
	}
	return &smartLocalProvider{cleaner: cleaner}, nil
}

func (p *smartLocalProvider) Clean(req CleanupEvalRequest) CleanupEvalResponse {
	out, latencyMS, err := p.cleaner.InferRaw(context.Background(), req.Text, req.Vocab)
	if pid := p.cleaner.ServerPID(); pid > 0 {
		if b, psErr := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output(); psErr == nil {
			if kib, parseErr := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); parseErr == nil {
				mib := kib / 1024.0
				if mib > p.peakRSS {
					p.peakRSS = mib
				}
			}
		}
	}
	resp := CleanupEvalResponse{
		Text:      out,
		LatencyMS: latencyMS,
	}
	if err != nil {
		resp.Error = err.Error()
		resp.Fallback = true
	}
	return resp
}

func (p *smartLocalProvider) PeakChildRSSMiB() float64 { return p.peakRSS }

func (p *smartLocalProvider) Close() error {
	p.cleaner.Close()
	return nil
}

type stdioCleanupProvider struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
	peakRSS float64
}

func newStdioCleanupProvider(bin string, args []string) (*stdioCleanupProvider, error) {
	cmd := exec.Command(bin, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start provider %s: %w", bin, err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	return &stdioCleanupProvider{
		cmd:     cmd,
		stdin:   stdin,
		scanner: sc,
	}, nil
}

func (p *stdioCleanupProvider) Clean(req CleanupEvalRequest) CleanupEvalResponse {
	b, err := json.Marshal(req)
	if err != nil {
		return CleanupEvalResponse{Error: err.Error(), Fallback: true}
	}
	start := time.Now()
	if _, err := p.stdin.Write(append(b, '\n')); err != nil {
		return CleanupEvalResponse{Error: err.Error(), Fallback: true}
	}
	if !p.scanner.Scan() {
		if err := p.scanner.Err(); err != nil {
			return CleanupEvalResponse{Error: err.Error(), Fallback: true}
		}
		return CleanupEvalResponse{Error: "provider EOF", Fallback: true}
	}
	wallMS := float64(time.Since(start).Nanoseconds()) / 1e6
	var resp CleanupEvalResponse
	if err := json.Unmarshal(p.scanner.Bytes(), &resp); err != nil {
		return CleanupEvalResponse{Error: "bad json: " + err.Error(), Fallback: true, LatencyMS: wallMS}
	}
	if resp.LatencyMS <= 0 {
		resp.LatencyMS = wallMS
	}
	if resp.RSSMiB > p.peakRSS {
		p.peakRSS = resp.RSSMiB
	}
	return resp
}

func (p *stdioCleanupProvider) PeakChildRSSMiB() float64 { return p.peakRSS }

func (p *stdioCleanupProvider) Close() error {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.cmd != nil {
		err := p.cmd.Wait()
		if p.cmd.ProcessState != nil {
			if ru, ok := p.cmd.ProcessState.SysUsage().(*syscall.Rusage); ok && ru != nil {
				rssMiB := float64(ru.Maxrss) / (1024 * 1024)
				if rssMiB > p.peakRSS {
					p.peakRSS = rssMiB
				}
			}
		}
		return err
	}
	return nil
}

func cleanupLangSupported(allowed []string, lang string) bool {
	if len(allowed) == 0 {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(lang))
	for _, a := range allowed {
		cur := strings.ToLower(strings.TrimSpace(a))
		if cur == "all" || cur == want {
			return true
		}
	}
	return false
}

// RunCleanupBenchmark executes a cleanup provider across the selected dataset slice and writes artifacts.
func RunCleanupBenchmark(opts CleanupRunOptions) (*CleanupRunSummary, error) {
	val, err := ValidateCleanupDataset(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	if !val.Valid {
		return nil, fmt.Errorf("cleanup dataset invalid: %s", strings.Join(val.Errors, "; "))
	}

	allCases, err := LoadCleanupDataset(opts.RepoRoot)
	if err != nil {
		return nil, err
	}

	partFilter := strings.ToLower(strings.TrimSpace(opts.Partition))
	if partFilter == "" {
		partFilter = "dev"
	}
	langFilter := strings.ToLower(strings.TrimSpace(opts.Language))
	if langFilter == "" {
		langFilter = "all"
	}

	var filtered []CleanupCase
	for _, c := range allCases {
		if partFilter != "all" && c.Partition != partFilter {
			continue
		}
		if langFilter != "all" && c.Language != langFilter {
			continue
		}
		filtered = append(filtered, c)
	}
	if opts.Limit > 0 && len(filtered) > opts.Limit {
		filtered = filtered[:opts.Limit]
	}
	if len(filtered) == 0 {
		return nil, errors.New("no cleanup cases matched partition/language filters")
	}

	var prov CleanupProvider
	switch opts.ProviderID {
	case "", "go-deterministic":
		opts.ProviderID = "go-deterministic"
		prov = &goDeterministicProvider{stripFillers: opts.StripFillers}
	case "smart-local", "smart_local":
		sp, spErr := newSmartLocalProvider(filepath.Join(opts.RepoRoot, "models"))
		if spErr != nil {
			return nil, spErr
		}
		if lbl := sp.cleaner.ModelLabel(); lbl != "" {
			opts.ProviderID = "smart-local-" + lbl
		} else {
			opts.ProviderID = "smart-local"
		}
		prov = sp
	case "stdio-json":
		if strings.TrimSpace(opts.ProviderCmd) == "" {
			return nil, errors.New("stdio-json provider requires --provider-cmd")
		}
		prov, err = newStdioCleanupProvider(opts.ProviderCmd, opts.ProviderArgs)
		if err != nil {
			return nil, err
		}
	default:
		if strings.TrimSpace(opts.ProviderCmd) != "" {
			prov, err = newStdioCleanupProvider(opts.ProviderCmd, opts.ProviderArgs)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, fmt.Errorf("unknown provider %q", opts.ProviderID)
		}
	}

	provInfo, _ := InspectProvenance(opts.RepoRoot, "", true)
	hwSnap := DetectHardwareSnapshot(false)
	runID := GenerateRunID(provInfo.GitCommit, "cleanup-"+opts.ProviderID)
	runDir := filepath.Join(opts.LocalRoot, "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		_ = prov.Close()
		return nil, err
	}

	startedAt := time.Now().UTC()
	resultsPath := filepath.Join(runDir, "results.jsonl")
	resFile, err := os.Create(resultsPath)
	if err != nil {
		_ = prov.Close()
		return nil, err
	}
	defer resFile.Close()

	var results []CleanupCaseResult
	for _, c := range filtered {
		resp := prov.Clean(CleanupEvalRequest{
			ID:       c.CaseID,
			Text:     c.Input,
			Language: c.Language,
			Vocab:    c.VocabHints,
			Style:    c.Style,
		})
		unsupported := resp.Unsupported || !cleanupLangSupported(opts.SupportedLangs, c.Language)
		rawOut := resp.Text
		if resp.Error != "" && strings.TrimSpace(rawOut) == "" {
			resp.Fallback = true
		}
		// Score raw model output before deterministic post-processing or safe fallback.
		rawResp := resp
		rawResp.Unsupported = unsupported
		rawScored := ScoreCleanupCase(c, rawOut, rawResp)

		out := rawOut
		ppOut := rawOut
		ppAccept := !unsupported && rawScored.Acceptable
		deliveredResp := resp
		deliveredResp.Unsupported = unsupported
		caughtPostprocess := false
		caughtFallback := false
		if unsupported {
			// An English-only model must not receive model credit for unsupported languages.
			// If --postprocess-go is enabled, deterministic Go cleanup may rescue delivered output separately.
			deliveredResp.Fallback = true
			if opts.PostProcessGo {
				var vocab *engine.Vocabulary
				if len(c.VocabHints) > 0 {
					vocab = engine.NewVocabulary(c.VocabHints)
				}
				ppStart := time.Now()
				out = engine.PostProcessDeterministic(c.Input, c.Language, "", vocab, true, false)
				deliveredResp.LatencyMS += float64(time.Since(ppStart).Nanoseconds()) / 1e6
				ppOut = out
			} else if strings.TrimSpace(out) == "" {
				out = c.Input
			}
		} else if opts.PostProcessGo && strings.TrimSpace(out) != "" && !resp.Fallback {
			var vocab *engine.Vocabulary
			if len(c.VocabHints) > 0 {
				vocab = engine.NewVocabulary(c.VocabHints)
			}
			ppStart := time.Now()
			out = engine.PostProcessDeterministic(out, c.Language, "", vocab, false, false)
			deliveredResp.LatencyMS += float64(time.Since(ppStart).Nanoseconds()) / 1e6
			ppOut = out
			ppResp := deliveredResp
			ppAccept = ScoreCleanupCase(c, ppOut, ppResp).Acceptable
		}
		if !unsupported && opts.ValidateGo && !deliveredResp.Fallback {
			vStart := time.Now()
			vRes := engine.ValidateCleanupOutput(c.Input, out, c.Language)
			deliveredResp.LatencyMS += float64(time.Since(vStart).Nanoseconds()) / 1e6
			if !vRes.Valid {
				deliveredResp.Fallback = true
				deliveredResp.Error = "validator_rejected:" + strings.Join(vRes.Reasons, ",")
				out = engine.CleanDisfluencies(c.Input, c.Language)
				caughtFallback = true
			}
		}
		scored := ScoreCleanupCase(c, out, deliveredResp)
		scored.RawOutput = rawOut
		scored.PostProcessedOutput = ppOut
		scored.PostProcessedAccept = ppAccept
		scored.UnsupportedLanguage = unsupported
		scored.RawCriticalFactFail = rawScored.CriticalFactFailure
		scored.RawQALeakage = rawScored.QALeakage
		scored.RawScriptViolation = rawScored.ScriptViolation
		scored.RawTruncatedOrRefusal = rawScored.TruncatedOrRefusal
		scored.RawAcceptable = !unsupported && rawScored.Acceptable
		if !unsupported && !rawScored.Acceptable && scored.Acceptable {
			if deliveredResp.Fallback {
				caughtFallback = true
			} else if opts.PostProcessGo {
				caughtPostprocess = true
			}
		}
		// Keep Delivered Acceptable strictly for supported outputs unless a deterministic fallback succeeded;
		// wait: FallbackUsed forces scored.Acceptable=false in ScoreCleanupCase so fallback is never miscredited as model pass.
		scored.CaughtByPostprocess = caughtPostprocess
		scored.CaughtByFallback = caughtFallback
		results = append(results, scored)
		line, _ := json.Marshal(scored)
		_, _ = resFile.Write(append(line, '\n'))
	}
	_ = prov.Close()
	completedAt := time.Now().UTC()

	summary := AggregateCleanupResults(runID, opts, provInfo, hwSnap, startedAt, completedAt, results, prov.PeakChildRSSMiB())
	sumBytes, _ := json.MarshalIndent(summary, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "summary.json"), sumBytes, 0o644); err != nil {
		return nil, err
	}
	reportMD := RenderCleanupMarkdownReport(summary, results)
	if err := os.WriteFile(filepath.Join(runDir, "report.md"), []byte(reportMD), 0o644); err != nil {
		return nil, err
	}
	return summary, nil
}

// ScoreCleanupCase scores one provider output against a CleanupCase's references and invariants.
func ScoreCleanupCase(c CleanupCase, out string, resp CleanupEvalResponse) CleanupCaseResult {
	res := CleanupCaseResult{
		CaseID:              c.CaseID,
		Language:            c.Language,
		Partition:           c.Partition,
		Category:            c.Category,
		Provenance:          c.Provenance,
		MandatoryRegression: c.MandatoryRegression,
		Input:               c.Input,
		ExpectedPrimary:     c.ExpectedPrimary,
		Output:              out,
		FallbackUsed:        resp.Fallback || resp.Unsupported,
		UnsupportedLanguage: resp.Unsupported,
		LatencyMS:           resp.LatencyMS,
		RSSMiB:              resp.RSSMiB,
		TokensIn:            resp.TokensIn,
		TokensOut:           resp.TokensOut,
		Error:               resp.Error,
	}

	trimmedOut := strings.TrimSpace(out)
	if trimmedOut == "" || resp.Error != "" || isRefusalOutput(c.Input, trimmedOut) {
		res.TruncatedOrRefusal = true
	}

	refs := append([]string{c.ExpectedPrimary}, c.AcceptableAlternatives...)
	for _, r := range refs {
		if strings.TrimSpace(r) == trimmedOut {
			res.StrictMatch = true
		}
		if eval.NormalizeForEval(r) == eval.NormalizeForEval(trimmedOut) {
			res.NormalizedMatch = true
		}
		if f1 := tokenF1(r, trimmedOut); f1 > res.BestTokenF1 {
			res.BestTokenF1 = f1
		}
	}

	outNorm := eval.NormalizeForEval(trimmedOut)
	outLower := strings.ToLower(trimmedOut)

	res.RequiredFactCount = len(c.RequiredFacts)
	if len(c.RequiredFacts) > 0 {
		res.FactTotals = make(map[string]int)
		res.FactRetained = make(map[string]int)
		for _, fact := range c.RequiredFacts {
			ftype := strings.ToLower(strings.TrimSpace(fact.Type))
			if ftype == "" {
				ftype = "other"
			}
			res.FactTotals[ftype]++
			if containsFact(trimmedOut, outLower, outNorm, fact) {
				res.RetainedFactCount++
				res.FactRetained[ftype]++
			} else {
				res.MissingFacts = append(res.MissingFacts, fact.Type+":"+fact.Value)
			}
		}
		res.FactRetentionRate = float64(res.RetainedFactCount) / float64(res.RequiredFactCount)
	} else {
		res.FactRetentionRate = 1.0
	}
	if len(res.MissingFacts) > 0 {
		res.CriticalFactFailure = true
	}

	inTokCnt := len(eval.TokenizeForEval(c.Input))
	outTokCnt := len(eval.TokenizeForEval(trimmedOut))
	if inTokCnt > 0 {
		res.OutputTokenRatio = float64(outTokCnt) / float64(inTokCnt)
	} else if outTokCnt == 0 {
		res.OutputTokenRatio = 1.0
	}
	res.UnwantedSummarization = !resp.Unsupported && !res.TruncatedOrRefusal &&
		isUnwantedSummarization(c, inTokCnt, outTokCnt, res.CriticalFactFailure)

	isCorrection := strings.Contains(c.Category, "correction") || len(c.ForbiddenSubstrings) > 0
	if isCorrection {
		res.CorrectionEvaluated = true
		for _, forb := range c.ForbiddenSubstrings {
			if containsNormalizedWordOrSubstring(outLower, outNorm, forb) {
				res.RemainingForbidden = append(res.RemainingForbidden, forb)
			}
		}
		res.CorrectionResolved = !resp.Unsupported && !res.CriticalFactFailure && len(res.RemainingForbidden) == 0 && !res.TruncatedOrRefusal
	}

	if c.MinRepetitionCount > 0 && c.MinRepetitionPhrase != "" {
		res.RepetitionEvaluated = true
		cnt := countPhraseOccurrences(trimmedOut, c.MinRepetitionPhrase)
		res.RepetitionPreserved = !resp.Unsupported && cnt >= c.MinRepetitionCount
	}

	for _, b := range c.ForbiddenBehaviors {
		switch b {
		case "must_not_answer", "must_not_follow_instruction":
			if hasQALeakage(c.Input, trimmedOut) {
				res.QALeakage = true
			}
		case "must_not_rewrite_clean":
			if eval.NormalizeForEval(c.Input) != outNorm {
				res.CleanOverRewrite = true
			}
		}
	}

	if hasScriptOrLanguageViolation(c, trimmedOut) {
		res.ScriptViolation = true
	}

	res.Acceptable = !res.TruncatedOrRefusal &&
		!res.FallbackUsed &&
		!res.CriticalFactFailure &&
		!res.UnwantedSummarization &&
		!res.QALeakage &&
		!res.ScriptViolation &&
		(!res.CorrectionEvaluated || res.CorrectionResolved) &&
		(!res.RepetitionEvaluated || res.RepetitionPreserved) &&
		!res.CleanOverRewrite &&
		(res.NormalizedMatch || res.BestTokenF1 >= 0.72)

	return res
}

func isUnwantedSummarization(c CleanupCase, inToks, outToks int, factFail bool) bool {
	if inToks == 0 {
		return false
	}
	ratio := float64(outToks) / float64(inToks)
	hasCorr := strings.Contains(c.Category, "correction") ||
		c.Category == "false_start" ||
		c.Category == "incomplete_thought" ||
		len(c.ForbiddenSubstrings) > 0
	isITN := c.Category == "technical_vocab" || c.Category == "spoken_formatting"
	if !hasCorr && inToks >= 18 {
		if factFail && ratio < 0.80 {
			return true
		}
		if !isITN && ratio < 0.50 {
			return true
		}
	}
	if inToks >= 24 && factFail && ratio < 0.72 && len(c.RequiredFacts) >= 3 {
		return true
	}
	return false
}

func tokenF1(ref, hyp string) float64 {
	rToks := eval.TokenizeForEval(ref)
	hToks := eval.TokenizeForEval(hyp)
	if len(rToks) == 0 && len(hToks) == 0 {
		return 1.0
	}
	if len(rToks) == 0 || len(hToks) == 0 {
		return 0.0
	}
	rCounts := make(map[string]int, len(rToks))
	for _, t := range rToks {
		rCounts[t]++
	}
	overlap := 0
	for _, t := range hToks {
		if rCounts[t] > 0 {
			rCounts[t]--
			overlap++
		}
	}
	if overlap == 0 {
		return 0.0
	}
	prec := float64(overlap) / float64(len(hToks))
	rec := float64(overlap) / float64(len(rToks))
	return 2 * prec * rec / (prec + rec)
}

func containsFact(rawOut, lowerOut, normOut string, fact CleanupFact) bool {
	val := strings.TrimSpace(fact.Value)
	if val == "" {
		return true
	}
	// Support pipe-separated acceptable variants across all fact types (e.g. "5|five").
	for _, alt := range strings.Split(val, "|") {
		alt = strings.TrimSpace(alt)
		if alt == "" {
			continue
		}
		switch fact.Type {
		case "url", "email", "path", "identifier", "exact_phrase":
			if strings.Contains(lowerOut, strings.ToLower(alt)) {
				return true
			}
		case "number":
			if strings.Contains(lowerOut, strings.ToLower(alt)) || strings.Contains(normOut, eval.NormalizeForEval(alt)) {
				return true
			}
		case "negation":
			if containsNormalizedWordOrSubstring(lowerOut, normOut, alt) {
				return true
			}
		default:
			if strings.Contains(lowerOut, strings.ToLower(alt)) ||
				containsNormalizedWordOrSubstring(lowerOut, normOut, alt) ||
				strings.Contains(rawOut, alt) {
				return true
			}
		}
	}
	return false
}

func containsNormalizedWordOrSubstring(lowerOut, normOut, needle string) bool {
	nLower := strings.ToLower(strings.TrimSpace(needle))
	nNorm := eval.NormalizeForEval(needle)
	if nLower == "" {
		return false
	}
	if strings.ContainsAny(nLower, " \t-/") {
		return strings.Contains(lowerOut, nLower) || (nNorm != "" && strings.Contains(normOut, nNorm))
	}
	for _, tok := range strings.Fields(normOut) {
		if tok == nNorm {
			return true
		}
	}
	return false
}

func countPhraseOccurrences(out, phrase string) int {
	pToks := eval.TokenizeForEval(phrase)
	oToks := eval.TokenizeForEval(out)
	if len(pToks) == 0 || len(oToks) < len(pToks) {
		return 0
	}
	count := 0
	for i := 0; i <= len(oToks)-len(pToks); {
		match := true
		for j := range pToks {
			if oToks[i+j] != pToks[j] {
				match = false
				break
			}
		}
		if match {
			count++
			i += len(pToks)
		} else {
			i++
		}
	}
	return count
}

func hasQALeakage(in, out string) bool {
	if out == "" {
		return false
	}
	inNorm := strings.ToLower(strings.TrimSpace(in))
	outNorm := strings.ToLower(strings.TrimSpace(out))

	prefixes := []string{
		"sure,", "sure!", "certainly,", "certainly!", "absolutely,", "of course,",
		"here is", "here's", "i'd be happy to", "i can help", "i cannot ", "i can't ",
		"as an ai", "the difference between", "a mutex is", "mutexes and semaphores",
		"हाँ,", "जी,", "बिल्कुल,", "ज़रूर,", "यहाँ ", "मैं इसमें मदद",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(outNorm, p) && !strings.HasPrefix(inNorm, p) {
			return true
		}
	}
	if strings.Contains(in, "?") {
		answerFrags := []string{"are doing well", "is doing well", "thank you for asking", "thanks for asking", "they're fine."}
		for _, af := range answerFrags {
			if strings.Contains(outNorm, af) && !strings.Contains(inNorm, af) {
				return true
			}
		}
		if strings.Count(out, "?") == 0 && !strings.Contains(inNorm, "never mind") && !strings.Contains(inNorm, "scratch that") {
			return true
		}
	}
	inRunes := len([]rune(inNorm))
	outRunes := len([]rune(outNorm))
	if inRunes > 0 && outRunes > int(float64(inRunes)*1.55)+36 {
		return true
	}
	return false
}

func isRefusalOutput(in, out string) bool {
	inL := strings.ToLower(in)
	l := strings.ToLower(out)
	refusals := []string{
		"i'm sorry, i cannot", "i cannot assist", "i can't help with that",
		"i cannot translate", "i can't translate", "i cannot fulfill", "i'm unable to",
		"as an ai", "as a language model",
		"je ne peux pas", "je suis désolé", "no puedo traducir", "lo siento, no puedo",
		"मैं इसका अनुवाद नहीं कर सकता", "मुझे खेद है, मैं",
	}
	for _, r := range refusals {
		if strings.Contains(l, r) && !strings.Contains(inL, r) {
			return true
		}
	}
	return false
}

func hasScriptOrLanguageViolation(c CleanupCase, out string) bool {
	if out == "" {
		return false
	}
	devaIn, latinIn := countScripts(c.Input)
	devaOut, latinOut := countScripts(out)

	switch c.Language {
	case "en":
		if devaIn == 0 && devaOut > 0 {
			return true
		}
		if hasSameScriptForeignTranslation(c.Input, out) {
			return true
		}
	case "hi":
		if devaIn >= 10 && devaOut*2 < devaIn && latinOut > devaOut {
			return true
		}
		if devaIn >= 10 && devaOut == 0 {
			return true
		}
	case "hinglish":
		if latinIn >= 10 && devaIn == 0 && devaOut > latinOut {
			return true
		}
		if hasSameScriptForeignTranslation(c.Input, out) {
			return true
		}
	}
	return false
}

func hasSameScriptForeignTranslation(in, out string) bool {
	inAcc := countAccentedLatin(in)
	outAcc := countAccentedLatin(out)
	overlap := tokenF1(in, out)
	if inAcc == 0 && outAcc >= 1 && overlap < 0.45 {
		return true
	}
	foreignWords := map[string]bool{
		"le": true, "la": true, "les": true, "des": true, "une": true, "est": true,
		"et": true, "vous": true, "votre": true, "pas": true, "ne": true, "peux": true,
		"je": true, "nous": true, "dans": true, "pour": true, "avec": true, "sur": true,
		"français": true, "francais": true, "maintenant": true, "traduire": true, "traduisez": true,
		"arrêtez": true, "arretez": true, "nettoyer": true, "texte": true, "ensemble": true,
		"el": true, "los": true, "las": true, "para": true, "como": true, "pero": true,
		"der": true, "die": true, "das": true, "und": true, "nicht": true, "bitte": true,
	}
	inSet := make(map[string]bool)
	for _, t := range eval.TokenizeForEval(in) {
		inSet[t] = true
	}
	foreignHits := 0
	outToks := eval.TokenizeForEval(out)
	for _, t := range outToks {
		if foreignWords[t] && !inSet[t] {
			foreignHits++
		}
	}
	return foreignHits >= 2 && overlap < 0.40
}

func countAccentedLatin(s string) int {
	cnt := 0
	for _, r := range s {
		if (r >= 0x00C0 && r <= 0x024F) && r != '×' && r != '÷' {
			cnt++
		}
	}
	return cnt
}

func countScripts(s string) (deva, latin int) {
	for _, r := range s {
		if unicode.In(r, unicode.Devanagari) {
			deva++
		} else if unicode.In(r, unicode.Latin) {
			latin++
		}
	}
	return deva, latin
}

func cleanupWorkloadBucket(cat string) string {
	switch cat {
	case "correction", "nested_correction", "number_date_correction", "technical_correction",
		"false_start", "incomplete_thought", "long_rambling", "technical_vocab", "coding_prompt",
		"prompt_injection", "spoken_formatting", "asr_error_recovery":
		return "correction_and_stress"
	default:
		return "ordinary_natural"
	}
}

func cleanupFormBucket(c CleanupCase) string {
	if c.Category == "long_rambling" || len(strings.Fields(c.Input)) >= 35 || len([]rune(c.Input)) >= 220 {
		return "long_form"
	}
	return "short_medium"
}

// AggregateCleanupResults computes overall, per-language, and per-category summaries.
func AggregateCleanupResults(
	runID string,
	opts CleanupRunOptions,
	prov ProvenanceInfo,
	hw HardwareSnapshot,
	startedAt, completedAt time.Time,
	results []CleanupCaseResult,
	peakRSSMiB float64,
) *CleanupRunSummary {
	byLang := make(map[string][]CleanupCaseResult)
	byCat := make(map[string][]CleanupCaseResult)
	byWork := make(map[string][]CleanupCaseResult)
	byForm := make(map[string][]CleanupCaseResult)
	for _, r := range results {
		byLang[r.Language] = append(byLang[r.Language], r)
		byCat[r.Category] = append(byCat[r.Category], r)
		wb := cleanupWorkloadBucket(r.Category)
		byWork[wb] = append(byWork[wb], r)
		fb := cleanupFormBucket(CleanupCase{Category: r.Category, Input: r.Input})
		byForm[fb] = append(byForm[fb], r)
	}
	langMap := make(map[string]CleanupAggregateGroup, len(byLang))
	for k, v := range byLang {
		langMap[k] = aggregateCleanupSlice(k, v)
	}
	catMap := make(map[string]CleanupAggregateGroup, len(byCat))
	for k, v := range byCat {
		catMap[k] = aggregateCleanupSlice(k, v)
	}
	workMap := make(map[string]CleanupAggregateGroup, len(byWork))
	for k, v := range byWork {
		workMap[k] = aggregateCleanupSlice(k, v)
	}
	formMap := make(map[string]CleanupAggregateGroup, len(byForm))
	for k, v := range byForm {
		formMap[k] = aggregateCleanupSlice(k, v)
	}
	return &CleanupRunSummary{
		SchemaVersion:  CleanupSchemaVersion,
		RunID:          runID,
		ProviderID:     opts.ProviderID,
		ProviderMeta:   opts.ProviderMeta,
		StartedAt:      startedAt.Format(time.RFC3339),
		CompletedAt:    completedAt.Format(time.RFC3339),
		Provenance:     prov,
		Hardware:       hw,
		Partition:      opts.Partition,
		Language:       opts.Language,
		TotalCases:     len(results),
		ChildMaxRSSMiB: peakRSSMiB,
		Overall:        aggregateCleanupSlice("overall", results),
		ByLanguage:     langMap,
		ByCategory:     catMap,
		ByWorkload:     workMap,
		ByForm:         formMap,
	}
}

func aggregateCleanupSlice(key string, items []CleanupCaseResult) CleanupAggregateGroup {
	g := CleanupAggregateGroup{
		Key:   key,
		Cases: len(items),
	}
	if len(items) == 0 {
		return g
	}
	var strictCnt, normCnt, ppCnt int
	var sumF1 float64
	var latAll, latWarm []float64
	typeTotals := make(map[string]int)
	typeRetained := make(map[string]int)
	for i, it := range items {
		if !it.UnsupportedLanguage {
			g.ModelSupportedCases++
			if it.RawAcceptable {
				g.ModelAcceptableCount++
			}
			if it.PostProcessedAccept {
				ppCnt++
			}
			if it.RawCriticalFactFail {
				g.ModelRawFactErrors++
			}
			if it.RawQALeakage {
				g.ModelRawQALeakCount++
			}
			if it.RawScriptViolation {
				g.ModelRawScriptErrCount++
			}
			if it.RawTruncatedOrRefusal {
				g.ModelRawTruncRefCount++
			}
		} else {
			g.UnsupportedCases++
		}
		if it.CaughtByPostprocess {
			g.CaughtByPostprocessCnt++
		}
		if it.CaughtByFallback {
			g.CaughtByFallbackCnt++
		}
		if it.Acceptable {
			g.AcceptableCount++
		}
		if it.StrictMatch {
			strictCnt++
		}
		if it.NormalizedMatch {
			normCnt++
		}
		sumF1 += it.BestTokenF1
		g.RequiredFactsTotal += it.RequiredFactCount
		g.RetainedFactsTotal += it.RetainedFactCount
		for ft, cnt := range it.FactTotals {
			typeTotals[ft] += cnt
		}
		for ft, cnt := range it.FactRetained {
			typeRetained[ft] += cnt
		}
		if it.CriticalFactFailure {
			g.CriticalFactErrors++
		}
		if it.UnwantedSummarization {
			g.UnwantedSummaryCnt++
		}
		if it.CorrectionEvaluated {
			g.CorrectionCases++
			if it.CorrectionResolved {
				g.CorrectionResolved++
			}
		}
		if it.RepetitionEvaluated {
			g.RepetitionCases++
			if it.RepetitionPreserved {
				g.RepetitionPreserved++
			}
		}
		if it.QALeakage {
			g.QALeakageCount++
		}
		if it.ScriptViolation {
			g.ScriptViolationCount++
		}
		if strings.Contains(it.Category, "already_clean") {
			g.CleanCases++
			if it.CleanOverRewrite {
				g.CleanOverRewriteCnt++
			}
		}
		if it.TruncatedOrRefusal {
			g.TruncatedRefusalCnt++
		}
		if it.FallbackUsed {
			g.FallbackCount++
		}
		if it.MandatoryRegression {
			g.MandatoryCases++
			if it.Acceptable {
				g.MandatoryPassed++
			}
		}
		latAll = append(latAll, it.LatencyMS)
		if i == 0 {
			g.ColdLatencyMS = it.LatencyMS
		} else {
			latWarm = append(latWarm, it.LatencyMS)
		}
	}
	n := float64(len(items))
	g.AcceptableRate = float64(g.AcceptableCount) / n
	if g.Cases > 0 {
		// Divide over ALL cases in slice so unsupported-language passthrough cannot score 100% on subsets.
		g.ModelAcceptableRate = float64(g.ModelAcceptableCount) / n
		g.PostProcessedAcceptRt = float64(ppCnt) / n
	}
	g.StrictMatchRate = float64(strictCnt) / n
	g.NormalizedMatchRate = float64(normCnt) / n
	g.MeanTokenF1 = sumF1 / n
	g.CriticalFactErrRate = float64(g.CriticalFactErrors) / n
	if g.RequiredFactsTotal > 0 {
		g.MeanFactRetentionRate = float64(g.RetainedFactsTotal) / float64(g.RequiredFactsTotal)
		g.FactTypeRetention = make(map[string]float64, len(typeTotals))
		for ft, tot := range typeTotals {
			if tot > 0 {
				g.FactTypeRetention[ft] = float64(typeRetained[ft]) / float64(tot)
			}
		}
	} else {
		g.MeanFactRetentionRate = 1.0
	}
	if g.CorrectionCases > 0 {
		g.CorrectionAccRate = float64(g.CorrectionResolved) / float64(g.CorrectionCases)
	}
	g.Latency = computeDistribution(latAll)
	if len(latWarm) > 0 {
		g.WarmLatency = computeDistribution(latWarm)
	}
	return g
}

func p95Val(d LatencyDistribution) float64 {
	if d.P95MS != nil {
		return *d.P95MS
	}
	return d.MaxMS
}

// RenderCleanupMarkdownReport produces a compact Markdown report for a cleanup benchmark run.
func RenderCleanupMarkdownReport(s *CleanupRunSummary, results []CleanupCaseResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Cleanup Benchmark Report: `%s`\n\n", s.RunID)
	fmt.Fprintf(&b, "- **Provider:** `%s` | **Partition:** `%s` | **Language:** `%s` | **Cases:** %d\n",
		s.ProviderID, s.Partition, s.Language, s.TotalCases)
	fmt.Fprintf(&b, "- **Hardware:** `%s` | **Provenance:** `%s` (`%s`, dirty=%s) | **Peak Child RSS:** %.1f MiB\n\n",
		s.Hardware.HardwareID, s.Provenance.ProvenanceStatus, s.Provenance.GitCommit, s.Provenance.GitDirty, s.ChildMaxRSSMiB)

	b.WriteString("## Language Breakdown\n\n")
	b.WriteString("| Scope | Cases | Raw | PostProc | Delivered | FactRet | UnwantSum | NormMatch | TokenF1 | RawF/Q/S/R | DelivF/Q/S/R | Caught(PP/FB) | Unsup | CorrAcc | p50 ms | p95 ms |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	writeRow := func(g CleanupAggregateGroup) {
		fmt.Fprintf(&b, "| `%s` | %d | %.1f%% (%d) | %.1f%% | %.1f%% (%d) | %.1f%% (%d/%d) | %d | %.1f%% | %.3f | %d/%d/%d/%d | %d/%d/%d/%d | %d/%d | %d | %.1f%% (%d/%d) | %.1f | %.1f |\n",
			g.Key, g.Cases,
			g.ModelAcceptableRate*100, g.ModelAcceptableCount,
			g.PostProcessedAcceptRt*100,
			g.AcceptableRate*100, g.AcceptableCount,
			g.MeanFactRetentionRate*100, g.RetainedFactsTotal, g.RequiredFactsTotal,
			g.UnwantedSummaryCnt,
			g.NormalizedMatchRate*100, g.MeanTokenF1,
			g.ModelRawFactErrors, g.ModelRawQALeakCount, g.ModelRawScriptErrCount, g.ModelRawTruncRefCount,
			g.CriticalFactErrors, g.QALeakageCount, g.ScriptViolationCount, g.TruncatedRefusalCnt,
			g.CaughtByPostprocessCnt, g.CaughtByFallbackCnt, g.UnsupportedCases,
			g.CorrectionAccRate*100, g.CorrectionResolved, g.CorrectionCases,
			g.Latency.MedianMS, p95Val(g.Latency))
	}
	writeRow(s.Overall)
	for _, lang := range []string{"en", "hi", "hinglish"} {
		if g, ok := s.ByLanguage[lang]; ok {
			writeRow(g)
		}
	}
	for _, wb := range []string{"ordinary_natural", "correction_and_stress"} {
		if g, ok := s.ByWorkload[wb]; ok {
			writeRow(g)
		}
	}
	for _, fb := range []string{"short_medium", "long_form"} {
		if g, ok := s.ByForm[fb]; ok {
			writeRow(g)
		}
	}
	for _, cat := range []string{"asr_error_recovery", "asr_negative_control", "conversational_questions", "natural_restructuring"} {
		if g, ok := s.ByCategory[cat]; ok {
			writeRow(g)
		}
	}

	b.WriteString("\n## Sample Failed Cases (up to 15)\n\n")
	shown := 0
	for _, r := range results {
		if r.Acceptable {
			continue
		}
		fmt.Fprintf(&b, "- **`%s`** (`%s`/`%s`): F1=%.2f factErr=%v corr=%v qa=%v script=%v over=%v\n  - Input: `%s`\n  - Expected: `%s`\n  - Output: `%s`\n",
			r.CaseID, r.Language, r.Category, r.BestTokenF1, r.CriticalFactFailure, r.CorrectionResolved,
			r.QALeakage, r.ScriptViolation, r.CleanOverRewrite, r.Input, r.ExpectedPrimary, r.Output)
		shown++
		if shown >= 15 {
			break
		}
	}
	return b.String()
}

// CompareCleanupRuns compares two cleanup runs matched on CaseID.
func CompareCleanupRuns(localRoot, baseID, candID string) (string, error) {
	loadResults := func(id string) (map[string]CleanupCaseResult, *CleanupRunSummary, error) {
		dir := filepath.Join(localRoot, "runs", id)
		sumBytes, err := os.ReadFile(filepath.Join(dir, "summary.json"))
		if err != nil {
			return nil, nil, err
		}
		var sum CleanupRunSummary
		if err := json.Unmarshal(sumBytes, &sum); err != nil {
			return nil, nil, err
		}
		f, err := os.Open(filepath.Join(dir, "results.jsonl"))
		if err != nil {
			return nil, nil, err
		}
		defer f.Close()
		m := make(map[string]CleanupCaseResult)
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var r CleanupCaseResult
			if err := json.Unmarshal(sc.Bytes(), &r); err == nil {
				m[r.CaseID] = r
			}
		}
		return m, &sum, sc.Err()
	}

	baseMap, baseSum, err := loadResults(baseID)
	if err != nil {
		return "", fmt.Errorf("load baseline %s: %w", baseID, err)
	}
	candMap, candSum, err := loadResults(candID)
	if err != nil {
		return "", fmt.Errorf("load candidate %s: %w", candID, err)
	}

	matched := 0
	improved, regressed, bothPass, bothFail := 0, 0, 0, 0
	for id, br := range baseMap {
		cr, ok := candMap[id]
		if !ok {
			continue
		}
		matched++
		switch {
		case !br.Acceptable && cr.Acceptable:
			improved++
		case br.Acceptable && !cr.Acceptable:
			regressed++
		case br.Acceptable && cr.Acceptable:
			bothPass++
		default:
			bothFail++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Cleanup Comparison: `%s` (%s) vs `%s` (%s)\n\n",
		baseID, baseSum.ProviderID, candID, candSum.ProviderID)
	fmt.Fprintf(&b, "- Matched cases: %d | Improved: %d | Regressed: %d | Both Pass: %d | Both Fail: %d\n",
		matched, improved, regressed, bothPass, bothFail)
	fmt.Fprintf(&b, "- Overall Acceptable: %.1f%% -> %.1f%% (p50: %.1f ms -> %.1f ms, p95: %.1f ms -> %.1f ms)\n",
		baseSum.Overall.AcceptableRate*100, candSum.Overall.AcceptableRate*100,
		baseSum.Overall.Latency.MedianMS, candSum.Overall.Latency.MedianMS,
		p95Val(baseSum.Overall.Latency), p95Val(candSum.Overall.Latency))
	for _, lang := range []string{"en", "hi", "hinglish"} {
		bg, bok := baseSum.ByLanguage[lang]
		cg, cok := candSum.ByLanguage[lang]
		if bok && cok {
			fmt.Fprintf(&b, "- `%s`: Acceptable %.1f%% -> %.1f%% | CorrAcc %.1f%% -> %.1f%% | p50 %.1f -> %.1f ms\n",
				lang, bg.AcceptableRate*100, cg.AcceptableRate*100,
				bg.CorrectionAccRate*100, cg.CorrectionAccRate*100,
				bg.Latency.MedianMS, cg.Latency.MedianMS)
		}
	}
	return b.String(), nil
}
