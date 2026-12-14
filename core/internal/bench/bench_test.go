package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dedub/core/internal/eval"
)

func TestProvenanceDoesNotFalseAttributeExternalBinary(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "external-dedub-core")
	// Script simulating an older binary that supports -version but not -build-info.
	script := "#!/bin/sh\nif [ \"$1\" = \"-version\" ]; then echo \"dedub-core v0.9.1\"; exit 0; fi\nexit 2\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	prov, err := InspectProvenance(repoRoot, fakeBin, false)
	if err != nil {
		t.Fatal(err)
	}
	if prov.ProvenanceStatus != "unverified_binary" {
		t.Fatalf("expected unverified_binary, got %q", prov.ProvenanceStatus)
	}
	if prov.GitCommit != "" {
		t.Fatalf("must not attribute external binary to HEAD commit %q", prov.GitCommit)
	}
	if prov.AppVersion != "v0.9.1" {
		t.Fatalf("expected reported version v0.9.1, got %q", prov.AppVersion)
	}
	if prov.BinarySHA256 == "" {
		t.Fatal("expected binary SHA256")
	}
}

func TestDatasetValidationAndLeakageDetection(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	localRoot := filepath.Join(t.TempDir(), "local")
	rep, err := ValidateDatasets(repoRoot, localRoot, "pack-core")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Valid {
		t.Fatalf("expected pack-core valid, errors=%v", rep.Errors)
	}
	if rep.RecordingsChecked != 16 {
		t.Fatalf("expected 16 recordings in pack-core, got %d", rep.RecordingsChecked)
	}
	if len(rep.DuplicateAudio) != 3 {
		t.Fatalf("expected 3 duplicate audio groups between hi/hinglish and auto, got %d", len(rep.DuplicateAudio))
	}

	// Synthetic held_out leakage test.
	fakeRepo := t.TempDir()
	fakeLocal := filepath.Join(fakeRepo, "benchmarks", "local")
	_ = os.MkdirAll(filepath.Join(fakeRepo, "benchmarks", "datasets", "manifests"), 0755)
	_ = os.MkdirAll(filepath.Join(fakeRepo, "audio"), 0755)
	wavBytes := []byte("fake-audio-bytes")
	refBytes := []byte("hello world")
	_ = os.WriteFile(filepath.Join(fakeRepo, "audio", "a.wav"), wavBytes, 0644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "audio", "a.txt"), refBytes, 0644)
	aSHA := BytesSHA256(wavBytes)
	rSHA := BytesSHA256(refBytes)
	mLines := strings.Join([]string{
		`{"schema_version":1,"recording_id":"dev-1","dataset_id":"ds1","dataset_revision":"v1","partition":"dev","visibility":"public","audio_relpath":"audio/a.wav","audio_sha256":"` + aSHA + `","reference_relpath":"audio/a.txt","reference_sha256":"` + rSHA + `","language":"en"}`,
		`{"schema_version":1,"recording_id":"hold-1","dataset_id":"ds1","dataset_revision":"v1","partition":"held_out","visibility":"public","audio_relpath":"audio/a.wav","audio_sha256":"` + aSHA + `","reference_relpath":"audio/a.txt","reference_sha256":"` + rSHA + `","language":"en"}`,
	}, "\n") + "\n"
	mPath := filepath.Join(fakeRepo, "benchmarks", "datasets", "manifests", "leak.jsonl")
	_ = os.WriteFile(mPath, []byte(mLines), 0644)
	mSHA := BytesSHA256([]byte(mLines))
	regCSV := "dataset_id,revision,partition,visibility,manifest_path,manifest_sha256,recording_count,created_at,notes\n" +
		"ds1,v1,mixed,public,benchmarks/datasets/manifests/leak.jsonl," + mSHA + ",2,2026-12-15,test\n"
	_ = os.WriteFile(filepath.Join(fakeRepo, "benchmarks", "datasets", "registry.csv"), []byte(regCSV), 0644)

	leakRep, err := ValidateDatasets(fakeRepo, fakeLocal, "")
	if err != nil {
		t.Fatal(err)
	}
	if leakRep.Valid || len(leakRep.HeldOutLeakages) == 0 {
		t.Fatalf("expected held_out leakage failure, got %+v", leakRep)
	}
}

func TestLockStaleAndPartialJSONLRecovery(t *testing.T) {
	runDir := t.TempDir()
	lock, err := AcquireRunLock(runDir)
	if err != nil {
		t.Fatal(err)
	}
	if !IsRunLocked(runDir) {
		t.Fatal("expected run locked")
	}
	if _, err := AcquireRunLock(runDir); err == nil {
		t.Fatal("expected second lock acquisition to fail")
	}
	lock.Release()
	if IsRunLocked(runDir) {
		t.Fatal("expected run unlocked after release")
	}

	// Simulate stale running run after SIGKILL.
	_ = WriteJSONAtomic(filepath.Join(runDir, "run.json"), RunRecord{
		SchemaVersion: 1,
		RunID:         "r1",
		Status:        StatusRunning,
	})
	_, stale, err := DetectStaleRun(runDir)
	if err != nil || !stale {
		t.Fatalf("expected stale=true, got stale=%v err=%v", stale, err)
	}

	// Write valid line + duplicate key + truncated partial tail (no newline).
	r1 := ResultRecord{SchemaVersion: 1, RunID: "r1", RecordingID: "clip-1", ConfigID: "cfg-en", Repetition: 1, Status: "ok"}
	b1, _ := json.Marshal(r1)
	resPath := filepath.Join(runDir, "results.jsonl")
	raw := append(append([]byte{}, b1...), '\n')
	raw = append(raw, b1...)
	raw = append(raw, '\n')
	raw = append(raw, []byte(`{"schema_version":1,"run_id":"r1","recording_id":"clip-2`)...)
	if err := os.WriteFile(resPath, raw, 0644); err != nil {
		t.Fatal(err)
	}

	recs, truncBytes, tail, err := RecoverResultsJSONL(resPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("expected 1 deduplicated valid record, got %d", len(recs))
	}
	if truncBytes == 0 || len(tail) == 0 {
		t.Fatalf("expected partial tail truncated & quarantined, got trunc=%d tail=%q", truncBytes, string(tail))
	}
	completed, err := ReconcileCheckpoint(runDir, "r1", recs)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := completed[ResultKey("clip-1", "cfg-en", 1)]; !ok {
		t.Fatal("expected clip-1 in reconciled checkpoint")
	}
}

func TestAggregationComparisonAndSanitizedPrivacy(t *testing.T) {
	run := &RunRecord{
		SchemaVersion:  1,
		RunID:          "run-base",
		RecordType:     "execution",
		BenchmarkType:  "quick",
		Status:         StatusCompleted,
		ScoringVersion: ScoringVersion,
		Provenance:     ProvenanceInfo{AppVersion: "v0.10.0", GitCommit: "8cb5741", GitDirty: "false", BuildKind: "production_core", ProvenanceStatus: "verified_clean"},
		Hardware:       HardwareSnapshot{HardwareID: "mac16_9-high-36gb", Kind: "physical", UnifiedRAMGiB: 36, LogicalCPUs: 14},
		Datasets:       []DatasetRef{{DatasetID: "pack-core", Revision: "v1", Partition: "regression", Visibility: "private", RecordingCount: 2}},
		ExecutionPolicy: ExecutionPolicy{
			Pacing: "unpaced", InstrumentationLevel: "metrics",
		},
	}

	s1 := eval.CompareDetailed("one two three four", "one too three four") // 1/4 = 25%
	s2 := eval.CompareDetailed("", "um")                                   // silence false transcription
	ft := true
	w1 := 0.25
	baseRes := []ResultRecord{
		{
			SchemaVersion: 1, RunID: "run-base", RecordingID: "rec-1", ConfigID: "cfg-en", Repetition: 1,
			Status: "ok", DurationS: 2.0, Pacing: "unpaced", ExpectedLanguage: "en", RequestedLanguage: "en",
			FinalText: "SECRET_HYP_TEXT", ReferenceText: "SECRET_REF_TEXT", AudioSHA256: "deadbeef1234",
			Scores: &s1, NormalizedWER: &w1,
			Latency: LatencyMetrics{WallMS: 200, StopToFinalMS: 100, WallRTF: 0.1, StopToFinalRatio: 0.05},
		},
		{
			SchemaVersion: 1, RunID: "run-base", RecordingID: "rec-silence", ConfigID: "cfg-en", Repetition: 1,
			Status: "ok", DurationS: 1.0, Pacing: "unpaced", ExpectedLanguage: "en", RequestedLanguage: "en",
			FinalText: "um", AudioSHA256: "cafebabe5678",
			Scores: &s2, NormalizedWER: nil, FalseTranscription: &ft, HallucinatedWords: 1,
			Latency: LatencyMetrics{WallMS: 80, StopToFinalMS: 50},
		},
	}

	summary := AggregateRun(run, baseRes)
	if summary.UniqueAudioCount != 2 || summary.TotalEvaluations != 2 {
		t.Fatalf("unexpected counts: %+v", summary)
	}
	if len(summary.Groups) != 1 || summary.Groups[0].SilenceFalseTranscriptions != 1 {
		t.Fatalf("expected 1 silence false transcription, got %+v", summary.Groups)
	}
	if summary.Groups[0].StopToFinalLatency.P95MS != nil {
		t.Fatalf("expected p95 omitted for n=2, got %v", *summary.Groups[0].StopToFinalLatency.P95MS)
	}

	// Privacy verification: serialized SanitizedRunSummary must not leak text/hashes/paths.
	blob, _ := json.Marshal(summary)
	sBlob := string(blob)
	for _, forbidden := range []string{"SECRET_HYP_TEXT", "SECRET_REF_TEXT", "deadbeef1234", "/Users/"} {
		if strings.Contains(sBlob, forbidden) {
			t.Fatalf("sanitized summary leaked forbidden token %q", forbidden)
		}
	}

	// Comparison test: matched vs incompatible.
	candRun := *run
	candRun.RunID = "run-cand"
	s1Better := eval.CompareDetailed("one two three four", "one two three four")
	w0 := 0.0
	candRes := []ResultRecord{
		{
			SchemaVersion: 1, RunID: "run-cand", RecordingID: "rec-1", ConfigID: "cfg-en", Repetition: 1,
			Status: "ok", DurationS: 2.0, Pacing: "unpaced", ExpectedLanguage: "en", RequestedLanguage: "en",
			AudioSHA256: "deadbeef1234", Scores: &s1Better, NormalizedWER: &w0,
			Latency: LatencyMetrics{WallMS: 180, StopToFinalMS: 90},
		},
		{
			SchemaVersion: 1, RunID: "run-cand", RecordingID: "rec-new-extra", ConfigID: "cfg-en", Repetition: 1,
			Status: "ok", DurationS: 2.0, Pacing: "unpaced", ExpectedLanguage: "en", RequestedLanguage: "en",
			AudioSHA256: "00001111", Scores: &s1Better, NormalizedWER: &w0,
		},
	}
	cmp := CompareRuns(run, baseRes, &candRun, candRes)
	if cmp.Comparability != Comparable || cmp.MatchedCount != 1 || cmp.CandidateUnmatchedCount != 1 {
		t.Fatalf("unexpected matched comparison: %+v", cmp)
	}
	if len(cmp.Languages) != 1 || cmp.Languages[0].ImprovedCount != 1 || *cmp.Languages[0].WERDeltaPP != -25.0 {
		t.Fatalf("unexpected language delta: %+v", cmp.Languages)
	}

	// Incompatible pacing must be labeled INCOMPARABLE.
	incompRun := candRun
	incompRun.ExecutionPolicy.Pacing = "paced"
	incomp := CompareRuns(run, baseRes, &incompRun, candRes)
	if incomp.Comparability != Incomparable {
		t.Fatalf("expected INCOMPARABLE for paced vs unpaced, got %s", incomp.Comparability)
	}
}
