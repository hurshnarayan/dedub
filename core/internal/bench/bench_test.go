package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dedub/core/internal/engine"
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

func TestVMMAPParserAndRegressionGates(t *testing.T) {
	sample := `
Physical footprint:         8.8G
Physical footprint (peak):  8.9G
MALLOC_LARGE                       8.1G     8.0G     8.0G       0K       0K       0K       0K     1103
MALLOC_SMALL                     776.0M   737.2M   576.6M       0K       0K       0K       0K      194
MALLOC ZONE                         SIZE       SIZE       SIZE       SIZE      COUNT  ALLOCATED  FRAG SIZE  % FRAG   COUNT
DefaultMallocZone_0x104abc000       9.2G       9.1G       8.6G         0K    2614063       8.7G         0K      0%    1443
`
	vm := ParseVMMAPSummary(sample)
	if vm.Status != "measured" || vm.MallocAllocCount != 2614063 || vm.MallocAllocatedBytes == 0 || vm.PhysicalFootprintBytes == 0 {
		t.Fatalf("unexpected vmmap parse: %+v", vm)
	}

	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	pol, err := LoadRegressionPolicy(DefaultPolicyPath(repoRoot))
	if err != nil {
		t.Fatal(err)
	}

	baseRun := &RunRecord{
		SchemaVersion: 1, RunID: "base", ScoringVersion: ScoringVersion,
		Hardware: HardwareSnapshot{HardwareID: "mac16_9-high-36gb", Kind: "physical"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "metrics"},
		ChildMaxRSSBytes: 9500 * 1024 * 1024,
	}
	candRun := *baseRun
	candRun.RunID = "cand"
	candRun.ChildMaxRSSBytes = 10200 * 1024 * 1024 // +700 MiB -> triggers RSS fail

	good := eval.CompareDetailed("one two three", "one two three")
	bad := eval.CompareDetailed("do not deploy today", "deploy today") // dropped negation!
	w0, wBad := 0.0, 2.0/4.0
	makeSet := func(runID string, sc eval.DetailedScores, wer float64, raw, fin string) []ResultRecord {
		var out []ResultRecord
		for _, spec := range []struct{ id, lang string }{
			{"r1", "en"}, {"r2", "en"}, {"r3", "en"},
			{"h1", "hi"}, {"h2", "hi"}, {"h3", "hi"},
			{"g1", "hinglish"}, {"g2", "hinglish"}, {"g3", "hinglish"},
		} {
			s := sc
			w := wer
			if spec.lang != "en" {
				s = good
				w = 0
			}
			out = append(out, ResultRecord{
				SchemaVersion: 1, RunID: runID, RecordingID: spec.id, ConfigID: "cfg-" + spec.lang,
				Repetition: 1, Status: "ok", Pacing: "unpaced", ExpectedLanguage: spec.lang,
				RawASRText: raw, FinalText: fin, Scores: &s, NormalizedWER: &w,
				Latency: LatencyMetrics{StopToFinalMS: 100},
			})
		}
		return out
	}

	baseRes := makeSet("base", good, w0, "do not deploy today", "do not deploy today")
	candResPass := makeSet("cand", good, w0, "do not deploy today", "do not deploy today")
	candRunPass := *baseRun
	candRunPass.RunID = "cand-pass"
	passRep := EvaluateRegressions(pol, baseRun, baseRes, &candRunPass, candResPass, false)
	if passRep.OverallStatus != GatePass || passRep.ExitCode != 0 {
		t.Fatalf("expected PASS (exit 0), got %s (exit %d): %+v", passRep.OverallStatus, passRep.ExitCode, passRep.Gates)
	}

	// Deliberate regression: dropped negation + +50pp EN WER + +700 MiB RSS.
	candResFail := makeSet("cand", bad, wBad, "do not deploy today", "deploy today")
	failRep := EvaluateRegressions(pol, baseRun, baseRes, &candRun, candResFail, false)
	if failRep.OverallStatus != GateFail || failRep.ExitCode != 1 {
		t.Fatalf("expected FAIL (exit 1), got %s (exit %d)", failRep.OverallStatus, failRep.ExitCode)
	}
}

func TestStreamingScalingAndSharding(t *testing.T) {
	extRoot := t.TempDir()
	localRoot := t.TempDir()
	fakeRepo := t.TempDir()
	// Empty tracked registry so LoadRegistries succeeds cleanly.
	regDir := filepath.Join(fakeRepo, "benchmarks", "datasets")
	if err := os.MkdirAll(regDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "registry.csv"), []byte("dataset_id,revision,partition,visibility,manifest_path,manifest_sha256,recording_count,created_at,notes\n"), 0644); err != nil {
		t.Fatal(err)
	}

	audioRel := filepath.Join("audio", "sample.wav")
	audioAbs := filepath.Join(extRoot, audioRel)
	if err := os.MkdirAll(filepath.Dir(audioAbs), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audioAbs, []byte("RIFFfakewavdata"), 0644); err != nil {
		t.Fatal(err)
	}

	const total = 2500
	manifestPath := filepath.Join(extRoot, "ext2500.jsonl")
	var mf strings.Builder
	for i := 0; i < total; i++ {
		origin := "human"
		dur := 4.0
		if i%2 == 1 {
			origin = "synthetic"
			dur = 18.0
		}
		item := DatasetItem{
			SchemaVersion:          1,
			RecordingID:            fmt.Sprintf("ext-%04d", i),
			DatasetID:              "ext-scale",
			DatasetRevision:        "v1",
			Partition:              "dev",
			Visibility:             "private",
			AudioRelPath:           audioRel,
			AudioSHA256:            fmt.Sprintf("sha-%04d", i),
			DurationS:              dur,
			Language:               "en",
			ExpectedOutputLanguage: "en",
			Origin:                 origin,
			ReferenceText:          "hello world",
		}
		b, _ := json.Marshal(item)
		mf.Write(b)
		mf.WriteByte('\n')
	}
	if err := os.WriteFile(manifestPath, []byte(mf.String()), 0644); err != nil {
		t.Fatal(err)
	}

	entry, err := RegisterExternalDataset(RegisterDatasetOptions{
		RepoRoot:     fakeRepo,
		LocalRoot:    localRoot,
		DatasetRoot:  extRoot,
		DatasetID:    "ext-scale",
		Revision:     "v1",
		Partition:    "dev",
		Visibility:   "private",
		ManifestPath: "ext2500.jsonl",
	})
	if err != nil {
		t.Fatalf("RegisterExternalDataset: %v", err)
	}
	if entry.RecordingCount != total {
		t.Fatalf("expected RecordingCount=%d, got %d", total, entry.RecordingCount)
	}

	// Verify 4-way sharding covers all 2,500 items disjointly + seed determinism.
	seen := make(map[string]struct{}, total)
	for s := 1; s <= 4; s++ {
		plan, _, _, err := BuildPlan(RunOptions{
			RepoRoot:       fakeRepo,
			LocalRoot:      localRoot,
			DatasetRoot:    extRoot,
			DatasetID:      "ext-scale",
			Level:          "full",
			LanguageFilter: "en",
			ShardIndex:     s,
			ShardTotal:     4,
			Seed:           12345,
		})
		if err != nil {
			t.Fatalf("shard %d/4 BuildPlan: %v", s, err)
		}
		for _, task := range plan.Tasks {
			if _, dup := seen[task.Item.RecordingID]; dup {
				t.Fatalf("duplicate item %s across shards", task.Item.RecordingID)
			}
			seen[task.Item.RecordingID] = struct{}{}
		}
	}
	if len(seen) != total {
		t.Fatalf("4 shards covered %d/%d items", len(seen), total)
	}

	// Verify duration_bucket + origin + limit filters.
	planFiltered, _, _, err := BuildPlan(RunOptions{
		RepoRoot:       fakeRepo,
		LocalRoot:      localRoot,
		DatasetRoot:    extRoot,
		DatasetID:      "ext-scale",
		Level:          "full",
		LanguageFilter: "en",
		DurationBucket: "15_30s",
		OriginFilter:   "synthetic",
		Limit:          10,
	})
	if err != nil {
		t.Fatalf("filtered BuildPlan: %v", err)
	}
	if len(planFiltered.Tasks) != 10 {
		t.Fatalf("expected 10 limited tasks, got %d", len(planFiltered.Tasks))
	}

	// Verify streaming JSONL recovery, checkpointing, and streaming aggregation match slice aggregation.
	runDir := filepath.Join(localRoot, "runs", "scale-run")
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	resPath := filepath.Join(runDir, "results.jsonl")
	var rf strings.Builder
	var sliceRes []ResultRecord
	sc := eval.CompareDetailed("hello world", "hello world")
	for i := 0; i < total; i++ {
		dur := 4.0
		if i%2 == 1 {
			dur = 18.0
		}
		rec := ResultRecord{
			SchemaVersion:    1,
			RunID:            "scale-run",
			RecordingID:      fmt.Sprintf("ext-%04d", i),
			DatasetID:        "ext-scale",
			ConfigID:         "cfg-en-auto-unpaced",
			Repetition:       1,
			Status:           "ok",
			Pacing:           "unpaced",
			DurationS:        dur,
			RequestedLanguage: "en",
			ExpectedLanguage: "en",
			AudioSHA256:      fmt.Sprintf("sha-%04d", i),
			Scores:           &sc,
			Latency:          LatencyMetrics{StopToFinalMS: 120, WallMS: 240},
		}
		sliceRes = append(sliceRes, rec)
		b, _ := json.Marshal(rec)
		rf.Write(b)
		rf.WriteByte('\n')
	}
	// Append partial corrupt line to confirm streaming quarantine.
	rf.WriteString("{\"recording_id\":\"partial\"")
	if err := os.WriteFile(resPath, []byte(rf.String()), 0644); err != nil {
		t.Fatal(err)
	}
	completed, trunc, err := ReconcileCheckpointFromFile(runDir, "scale-run", resPath)
	if err != nil {
		t.Fatalf("ReconcileCheckpointFromFile: %v", err)
	}
	if len(completed) != total || trunc == 0 {
		t.Fatalf("expected %d completed keys and trunc>0, got %d trunc=%d", total, len(completed), trunc)
	}
	run := &RunRecord{SchemaVersion: 1, RunID: "scale-run", ScoringVersion: ScoringVersion}
	sumSlice := AggregateRun(run, sliceRes)
	sumStream, err := AggregateRunFromFile(run, resPath)
	if err != nil {
		t.Fatalf("AggregateRunFromFile: %v", err)
	}
	if sumStream.TotalEvaluations != sumSlice.TotalEvaluations || sumStream.UniqueAudioCount != total {
		t.Fatalf("streaming summary mismatch: stream=%d/%d slice=%d", sumStream.TotalEvaluations, sumStream.UniqueAudioCount, sumSlice.TotalEvaluations)
	}
	if len(sumStream.DurationBuckets) != 2 {
		t.Fatalf("expected 2 duration buckets (1_5s, 15_30s), got %d", len(sumStream.DurationBuckets))
	}
}

func TestPairedStatsAndStrictComparability(t *testing.T) {
	// 1. Repeated evaluations must collapse into independent units so n is not inflated.
	baseRun := &RunRecord{
		SchemaVersion: 1, RunID: "b", ScoringVersion: ScoringVersion,
		Hardware:        HardwareSnapshot{HardwareID: "mac16_9-high-36gb", Kind: "physical"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "metrics"},
	}
	candRun := *baseRun
	candRun.RunID = "c"

	var repBase, repCand []ResultRecord
	good := eval.CompareDetailed("alpha beta gamma", "alpha beta gamma")
	bad := eval.CompareDetailed("alpha beta gamma", "alpha delta gamma")
	for rep := 1; rep <= 3; rep++ {
		for i := 0; i < 8; i++ {
			id := fmt.Sprintf("u-%d", i)
			sha := fmt.Sprintf("sha-%d", i)
			repBase = append(repBase, ResultRecord{
				SchemaVersion: 1, RunID: "b", RecordingID: id, ConfigID: "cfg-en", Repetition: rep,
				Status: "ok", Pacing: "unpaced", ExpectedLanguage: "en", AudioSHA256: sha,
				Scores: &bad, Latency: LatencyMetrics{StopToFinalMS: 200},
			})
			repCand = append(repCand, ResultRecord{
				SchemaVersion: 1, RunID: "c", RecordingID: id, ConfigID: "cfg-en", Repetition: rep,
				Status: "ok", Pacing: "unpaced", ExpectedLanguage: "en", AudioSHA256: sha,
				Scores: &good, Latency: LatencyMetrics{StopToFinalMS: 100},
			})
		}
	}
	cmpRep := CompareRuns(baseRun, repBase, &candRun, repCand)
	if len(cmpRep.Languages) != 1 || cmpRep.Languages[0].MatchedRecordings != 24 || cmpRep.Languages[0].IndependentRecordings != 8 {
		t.Fatalf("expected 24 matched collapsing to 8 independent units, got %+v", cmpRep.Languages)
	}
	if cmpRep.Languages[0].Statistical == nil || cmpRep.Languages[0].Statistical.WERDeltaPP95Low != nil {
		t.Fatalf("expected bootstrap CI omitted for independent n=8 < 20, got %+v", cmpRep.Languages[0].Statistical)
	}

	// 2. >=25 independent units with 10 McNemar improvements yields significant improvement CI & p<0.05.
	var bigBase, bigCand []ResultRecord
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("ind-%02d", i)
		sha := fmt.Sprintf("ind-sha-%02d", i)
		bSc := good
		cSc := good
		if i < 10 {
			bSc = bad
		}
		bigBase = append(bigBase, ResultRecord{
			SchemaVersion: 1, RunID: "b", RecordingID: id, ConfigID: "cfg-en", Repetition: 1,
			Status: "ok", Pacing: "unpaced", ExpectedLanguage: "en", AudioSHA256: sha,
			Scores: &bSc, Latency: LatencyMetrics{StopToFinalMS: 220},
		})
		bigCand = append(bigCand, ResultRecord{
			SchemaVersion: 1, RunID: "c", RecordingID: id, ConfigID: "cfg-en", Repetition: 1,
			Status: "ok", Pacing: "unpaced", ExpectedLanguage: "en", AudioSHA256: sha,
			Scores: &cSc, Latency: LatencyMetrics{StopToFinalMS: 120},
		})
	}
	cmpBig := CompareRuns(baseRun, bigBase, &candRun, bigCand)
	sig := cmpBig.Languages[0].Statistical
	if sig == nil || sig.WERDeltaPP95Low == nil || sig.WERDeltaPP95High == nil || *sig.WERDeltaPP95High >= 0 {
		t.Fatalf("expected negative WER 95%% CI upper bound for clear improvement, got %+v", sig)
	}
	if sig.McNemarExactPValue == nil || *sig.McNemarExactPValue >= 0.01 {
		t.Fatalf("expected McNemar exact p < 0.01 for 10 vs 0 flips, got %+v", sig)
	}
	if sig.Status != "significant_improvement" {
		t.Fatalf("expected significant_improvement status, got %q", sig.Status)
	}

	// 3. Instrumentation mismatch -> LIMITED_COMPARABILITY -> regression gate blocked (INCOMPARABLE) unless waived (WARNING).
	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	pol, err := LoadRegressionPolicy(DefaultPolicyPath(repoRoot))
	if err != nil {
		t.Fatal(err)
	}
	candTrace := candRun
	candTrace.ExecutionPolicy.InstrumentationLevel = "trace"
	baseNone := *baseRun
	baseNone.ExecutionPolicy.InstrumentationLevel = "none"

	blocked := EvaluateRegressionsWithOptions(pol, &baseNone, bigBase, &candTrace, bigCand, RegressionOptions{})
	if blocked.OverallStatus != GateIncomparable || blocked.ExitCode != 4 {
		t.Fatalf("expected unwaived instrumentation mismatch to return INCOMPARABLE (exit 4), got %s (exit %d)", blocked.OverallStatus, blocked.ExitCode)
	}

	waived := EvaluateRegressionsWithOptions(pol, &baseNone, bigBase, &candTrace, bigCand, RegressionOptions{
		AllowLimitedComparability: true,
		Justification:             "checking trace vs baseline accuracy only",
	})
	if waived.OverallStatus == GatePass {
		t.Fatalf("waived LIMITED_COMPARABILITY must never yield unconditional PASS, got PASS")
	}
	if waived.OverallStatus != GateWarning && waived.OverallStatus != GateNotRun && waived.OverallStatus != GateInsufficientData {
		t.Fatalf("unexpected waived status %s", waived.OverallStatus)
	}
}

func TestDesktopProbeParsing(t *testing.T) {
	dir := t.TempDir()
	// Missing log reports unavailable honestly.
	unavail := InspectDesktopProbe(dir, "")
	if unavail.EventsStatus != "unavailable" {
		t.Fatalf("expected unavailable when no log exists, got %q", unavail.EventsStatus)
	}
	logPath := filepath.Join(dir, "desktop_events.jsonl")
	line := `{"schemaVersion":1,"sessionID":"s1","timestamp":"2026-12-15T00:00:00Z","requestedLanguage":"auto","detectedLanguage":"en","wordCount":5,"stopDrainMS":80.0,"coreStopToFinalMS":150.0,"appleCleanerUsed":false,"appleCleanupMS":0,"insertionDispatchMS":120.0,"stopToDispatchMS":350.0,"delivery":"confirmed","insertionConfirmed":true,"stopToConfirmMS":380.0}` + "\n"
	if err := os.WriteFile(logPath, []byte(line), 0644); err != nil {
		t.Fatal(err)
	}
	meas := InspectDesktopProbe(dir, logPath)
	if meas.EventsStatus != "measured" || meas.Sessions != 1 || meas.ConfirmedCount != 1 {
		t.Fatalf("unexpected desktop probe result: %+v", meas)
	}
	if meas.StopToDispatch.MedianMS != 350.0 || meas.StopToConfirm.MedianMS != 380.0 {
		t.Fatalf("unexpected desktop latencies: dispatch=%v confirm=%v", meas.StopToDispatch.MedianMS, meas.StopToConfirm.MedianMS)
	}
}

func TestSilenceFailureClassificationAndReleaseGates(t *testing.T) {
	lidFalse := false
	ftFalse := false
	ftTrue := true
	silZero := eval.CompareDetailed("", "")
	silHall := eval.CompareDetailed("", "Thank you.")

	// Silence emitting empty string must NOT be classified as language_routing_failure.
	cleanSil := ResultRecord{
		Status:             "ok",
		ExpectedLanguage:   "en",
		DetectedLanguage:   "",
		LIDCorrect:         &lidFalse,
		FalseTranscription: &ftFalse,
		Scores:             &silZero,
	}
	if findings := ClassifyResultFailures(&cleanSil); len(findings) != 0 {
		t.Fatalf("expected 0 findings on clean empty silence, got %+v", findings)
	}

	// Silence emitting actual text must still be flagged as hallucination.
	badSil := cleanSil
	badSil.FalseTranscription = &ftTrue
	badSil.Scores = &silHall
	findings := ClassifyResultFailures(&badSil)
	if len(findings) != 1 || findings[0].Category != "hallucination" {
		t.Fatalf("expected hallucination finding on noisy silence output, got %+v", findings)
	}

	// Strict release policy must block missing es/pt coverage, missing cancel probe, and dirty provenance.
	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	relPol, err := LoadRegressionPolicy(filepath.Join(repoRoot, "benchmarks", "policies", "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	sc := eval.CompareDetailed("one two three", "one two three")
	baseRun := &RunRecord{
		SchemaVersion: 1, RunID: "rel-b", ScoringVersion: ScoringVersion,
		Provenance:      ProvenanceInfo{ProvenanceStatus: "verified_clean"},
		Hardware:        HardwareSnapshot{HardwareID: "mac16_9-high-36gb", Kind: "physical"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "metrics"},
	}
	candRun := *baseRun
	candRun.RunID = "rel-c"
	candRun.Provenance.ProvenanceStatus = "verified_dirty"
	candRun.CancelProbe = nil
	var res []ResultRecord
	for _, spec := range []struct{ id, lang string }{
		{"e1", "en"}, {"e2", "en"}, {"e3", "en"},
		{"h1", "hi"}, {"h2", "hi"}, {"h3", "hi"},
		{"g1", "hinglish"}, {"g2", "hinglish"}, {"g3", "hinglish"},
	} {
		res = append(res, ResultRecord{
			SchemaVersion: 1, RunID: "rel-b", RecordingID: spec.id, ConfigID: "cfg-" + spec.lang,
			Repetition: 1, Status: "ok", Pacing: "unpaced", ExpectedLanguage: spec.lang,
			Scores: &sc, Latency: LatencyMetrics{StopToFinalMS: 100},
		})
	}
	rep := EvaluateRegressionsWithOptions(relPol, baseRun, res, &candRun, res, RegressionOptions{})
	if rep.OverallStatus == GatePass || rep.ExitCode == 0 {
		t.Fatalf("release gate must not PASS when es/pt missing, cancel probe missing, and provenance dirty: %+v", rep)
	}
	seenGate := make(map[string]GateStatus)
	for _, g := range rep.Gates {
		seenGate[g.Gate+":"+g.Scope] = g.Status
	}
	if seenGate["clean_provenance:"] != GateIncomparable || seenGate["cancel_probe:"] != GateNotRun || seenGate["silence_coverage:"] != GateNotRun || seenGate["language_coverage:es"] != GateNotRun {
		t.Fatalf("unexpected release gate statuses: %+v", seenGate)
	}
}

func TestLanguageModelAndPolicyExtensibility(t *testing.T) {
	extRoot := t.TempDir()
	localRoot := t.TempDir()
	fakeRepo := t.TempDir()
	regDir := filepath.Join(fakeRepo, "benchmarks", "datasets")
	if err := os.MkdirAll(regDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "registry.csv"), []byte("dataset_id,revision,partition,visibility,manifest_path,manifest_sha256,recording_count,created_at,notes\n"), 0644); err != nil {
		t.Fatal(err)
	}

	audioAbs := filepath.Join(extRoot, "clip.wav")
	if err := os.WriteFile(audioAbs, []byte("RIFFfakewavdata"), 0644); err != nil {
		t.Fatal(err)
	}
	// Hypothetical multi-script future languages: ja-JP (unspaced Japanese), ar-EG (Arabic), es-MX (regional Spanish).
	items := []DatasetItem{
		{
			SchemaVersion: 1, RecordingID: "ja-1", DatasetID: "future-langs", DatasetRevision: "v1",
			Partition: "dev", Visibility: "private", AudioRelPath: "clip.wav", AudioSHA256: "sha-ja-1",
			DurationS: 3.0, Language: "ja-JP", ExpectedOutputLanguage: "ja-JP", ExpectedOutputScript: "Japanese",
			TokenizationStrategy: "auto_script", ReferenceText: "東京で話す",
		},
		{
			SchemaVersion: 1, RecordingID: "ar-1", DatasetID: "future-langs", DatasetRevision: "v1",
			Partition: "dev", Visibility: "private", AudioRelPath: "clip.wav", AudioSHA256: "sha-ar-1",
			DurationS: 4.0, Language: "ar-EG", ExpectedOutputLanguage: "ar-EG", ExpectedOutputScript: "Arabic",
			ReferenceText: "مرحبا بالعالم",
		},
		{
			SchemaVersion: 1, RecordingID: "auto-es-1", DatasetID: "future-langs", DatasetRevision: "v1",
			Partition: "dev", Visibility: "private", AudioRelPath: "clip.wav", AudioSHA256: "sha-es-1",
			DurationS: 2.5, Language: "es-MX", ExpectedOutputLanguage: "es-MX", ExpectedOutputScript: "Latin",
			ReferenceText: "hola mundo",
		},
	}
	var mf strings.Builder
	for _, it := range items {
		b, _ := json.Marshal(it)
		mf.Write(b)
		mf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(extRoot, "future.jsonl"), []byte(mf.String()), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := RegisterExternalDataset(RegisterDatasetOptions{
		RepoRoot: fakeRepo, LocalRoot: localRoot, DatasetRoot: extRoot,
		DatasetID: "future-langs", Revision: "v1", Partition: "dev", Visibility: "private", ManifestPath: "future.jsonl",
	}); err != nil {
		t.Fatal(err)
	}

	// BuildPlan discovers ja-jp, ar-eg, and es-mx without any hardcoded language list.
	plan, _, configs, err := BuildPlan(RunOptions{
		RepoRoot: fakeRepo, LocalRoot: localRoot, DatasetRoot: extRoot, DatasetID: "future-langs", Level: "full",
	})
	if err != nil {
		t.Fatalf("BuildPlan failed on future languages: %v", err)
	}
	cfgSeen := make(map[string]bool)
	for _, c := range configs {
		cfgSeen[c.Requested.PackLanguage] = true
	}
	for _, want := range []string{"ja-jp", "ar-eg", "es-mx"} {
		if !cfgSeen[want] {
			t.Fatalf("expected dynamically discovered config for %q, got %+v", want, cfgSeen)
		}
	}
	if len(plan.Tasks) < 3 {
		t.Fatalf("expected at least 3 planned tasks, got %d", len(plan.Tasks))
	}

	// Table-driven script validator checks Unicode scripts without language branches.
	if checkScriptViolation("東京で話す", "Japanese") {
		t.Fatal("valid Japanese text flagged as script violation")
	}
	if !checkScriptViolation("hello world", "Arabic") {
		t.Fatal("Latin text not flagged when Arabic script required")
	}
	if checkScriptViolation("mixed नमस्ते hello", "Mixed") {
		t.Fatal("Mixed script should allow multi-script text")
	}
	if !languageMatches("es-MX", "es") {
		t.Fatal("expected BCP-47 primary tag fallback es-MX -> es")
	}

	// Extensible model metadata flows through attachResolvedConfig without schema changes.
	dummyRun := &RunRecord{Configurations: configs}
	attachResolvedConfig(dummyRun, configs[0].ConfigID, &engine.ResolvedConfig{
		ModelPolicy: "future-tier",
		Threads:     6,
		Models:      map[string]string{"custom_asr_v3": "models/custom-ja-v3"},
	})
	if dummyRun.Configurations[0].Resolved == nil || dummyRun.Configurations[0].Resolved.LoadedModels["custom_asr_v3"] != "models/custom-ja-v3" {
		t.Fatalf("extensible LoadedModels missing custom model: %+v", dummyRun.Configurations[0].Resolved)
	}

	// Policy language_overrides customize thresholds purely via JSON configuration.
	minAcc := 1
	failPP := 10.0
	warnPP := 5.0
	pol := &RegressionPolicy{
		SchemaVersion: 1, PolicyID: "ext-test",
		MinSamplesForAccuracyGate: 3, MinSamplesForLatencyGate: 1,
		RequiredLanguages: []string{"ja-JP"},
		LanguageOverrides: map[string]LanguagePolicyOverride{
			"ja-JP": {MinSamplesAccuracy: &minAcc, WarnWERDeltaPP: &warnPP, FailWERDeltaPP: &failPP},
		},
	}
	scBase := eval.CompareDetailed("東京で話す", "東京で話す")
	scCand := eval.CompareDetailed("東京で話す", "東京へ話す") // 1/5 = 20pp delta > failPP=10pp
	baseRun := &RunRecord{
		SchemaVersion: 1, RunID: "ext-b", ScoringVersion: ScoringVersion,
		Hardware:        HardwareSnapshot{HardwareID: "future-mac-64gb", Kind: "physical"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "metrics"},
	}
	candRun := *baseRun
	candRun.RunID = "ext-c"
	rBase := []ResultRecord{{
		SchemaVersion: 1, RunID: "ext-b", RecordingID: "ja-1", ConfigID: "cfg-ja-jp",
		Repetition: 1, Status: "ok", Pacing: "unpaced", ExpectedLanguage: "ja-JP",
		AudioSHA256: "sha-ja-1", Scores: &scBase, ExtraMetrics: map[string]float64{"custom_prosody": 0.91},
		Latency: LatencyMetrics{StopToFinalMS: 90},
	}}
	rCand := []ResultRecord{{
		SchemaVersion: 1, RunID: "ext-c", RecordingID: "ja-1", ConfigID: "cfg-ja-jp",
		Repetition: 1, Status: "ok", Pacing: "unpaced", ExpectedLanguage: "ja-JP",
		AudioSHA256: "sha-ja-1", Scores: &scCand, ExtraMetrics: map[string]float64{"custom_prosody": 0.88},
		Latency: LatencyMetrics{StopToFinalMS: 95},
	}}
	sum := AggregateRun(&candRun, rCand)
	if len(sum.Groups) != 1 || sum.Groups[0].Language != "ja-JP" {
		t.Fatalf("unexpected dynamic aggregation group: %+v", sum.Groups)
	}
	gateRep := EvaluateRegressionsWithOptions(pol, baseRun, rBase, &candRun, rCand, RegressionOptions{})
	if gateRep.OverallStatus != GateFail {
		t.Fatalf("expected custom language_overrides FailWERDeltaPP=10pp to catch +20pp delta, got %s (%+v)", gateRep.OverallStatus, gateRep.Gates)
	}
}

func TestScalabilityMemoryProfile(t *testing.T) {
	dir := t.TempDir()
	const n = 10000

	mfPath := filepath.Join(dir, "manifest10k.jsonl")
	var mf strings.Builder
	for i := 0; i < n; i++ {
		item := DatasetItem{
			SchemaVersion: 1, RecordingID: fmt.Sprintf("r-%05d", i), DatasetID: "scale10k",
			DatasetRevision: "v1", Partition: "dev", Visibility: "private",
			AudioRelPath: "audio/clip.wav", AudioSHA256: fmt.Sprintf("sha-%05d", i),
			DurationS: 5.0, Language: "en", ExpectedOutputLanguage: "en",
		}
		b, _ := json.Marshal(item)
		mf.Write(b)
		mf.WriteByte('\n')
	}
	if err := os.WriteFile(mfPath, []byte(mf.String()), 0644); err != nil {
		t.Fatal(err)
	}

	resPath := filepath.Join(dir, "results10k.jsonl")
	sampleTxt := strings.Repeat("word ", 35)
	sc := eval.CompareDetailed(sampleTxt, sampleTxt)
	var rf strings.Builder
	for i := 0; i < n; i++ {
		rec := ResultRecord{
			SchemaVersion: 1, RunID: "scale10k", RecordingID: fmt.Sprintf("r-%05d", i),
			DatasetID: "scale10k", ConfigID: "cfg-en", Repetition: 1, Status: "ok", Pacing: "unpaced",
			DurationS: 5.0, RequestedLanguage: "en", ExpectedLanguage: "en",
			AudioSHA256: fmt.Sprintf("sha-%05d", i), RawASRText: sampleTxt, FinalText: sampleTxt, ReferenceText: sampleTxt,
			Scores: &sc, Latency: LatencyMetrics{StopToFinalMS: float64(100 + (i % 50)), WallMS: 200},
		}
		b, _ := json.Marshal(rec)
		rf.Write(b)
		rf.WriteByte('\n')
	}
	if err := os.WriteFile(resPath, []byte(rf.String()), 0644); err != nil {
		t.Fatal(err)
	}
	rf.Reset()
	mf.Reset()

	heapLive := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}

	baseHeap := heapLive()
	countMF := 0
	if err := StreamManifest(mfPath, func(DatasetItem) error {
		countMF++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	afterManifestHeap := heapLive()
	if countMF != n {
		t.Fatalf("expected %d manifest items streamed, got %d", n, countMF)
	}

	run := &RunRecord{SchemaVersion: 1, RunID: "scale10k", ScoringVersion: ScoringVersion}
	sum, err := AggregateRunFromFile(run, resPath)
	if err != nil {
		t.Fatal(err)
	}
	afterStreamAggHeap := heapLive()
	if sum.TotalEvaluations != n || sum.UniqueAudioCount != n {
		t.Fatalf("expected 10000 evals & unique, got %d/%d", sum.TotalEvaluations, sum.UniqueAudioCount)
	}

	// Contrast with retaining all 10,000 full ResultRecords in RAM.
	allRecs, _, _, err := RecoverResultsJSONL(resPath)
	if err != nil {
		t.Fatal(err)
	}
	afterFullSliceHeap := heapLive()
	runtime.KeepAlive(allRecs)

	manifestDelta := int64(afterManifestHeap) - int64(baseHeap)
	streamAggDelta := int64(afterStreamAggHeap) - int64(baseHeap)
	fullSliceDelta := int64(afterFullSliceHeap) - int64(baseHeap)
	t.Logf("10k empirical heap deltas: StreamManifest=%d B | StreamAggregate=%d B | FullSlice=%d B (results10k size=%d B)",
		manifestDelta, streamAggDelta, fullSliceDelta, func() int64 { st, _ := os.Stat(resPath); return st.Size() }())
}

func TestPublicAndInternalReportsAndPrivacy(t *testing.T) {
	// Verify privacy checker rejects forbidden content.
	badInputs := []string{
		"path /Users/someone/secret.wav",
		"leaked .testvoices/hindi-test1.wav",
		"see hindi-test1-expected-output.txt",
		"file under benchmarks/local/runs/x",
		`{"raw_asr_text":"secret user words"}`,
		`{"final_text":"secret user words"}`,
		"contact harsh.narayan@hotmail.com",
	}
	for _, s := range badInputs {
		if err := VerifyReportPrivacy(s); err == nil {
			t.Fatalf("expected VerifyReportPrivacy to reject %q", s)
		}
	}

	fakeRepo := t.TempDir()
	localRoot := filepath.Join(fakeRepo, "benchmarks", "local")
	_ = os.MkdirAll(filepath.Join(fakeRepo, "benchmarks", "datasets"), 0755)
	_ = os.MkdirAll(filepath.Join(fakeRepo, "benchmarks", "policies"), 0755)
	_ = os.MkdirAll(filepath.Join(fakeRepo, "benchmarks", "failures"), 0755)
	_ = os.MkdirAll(filepath.Join(fakeRepo, "benchmarks", "releases"), 0755)
	_ = os.WriteFile(filepath.Join(fakeRepo, "benchmarks", "datasets", "registry.csv"),
		[]byte("dataset_id,revision,partition,visibility,manifest_path,manifest_sha256,recording_count,created_at,notes\n"), 0644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "benchmarks", "models.json"),
		[]byte(`{"models":[{"model_id":"parakeet","name":"Parakeet","disk_size_bytes":1048576,"min_ram_gib_policy":8,"roles":["primary_en"],"production_eligible":true}]}`), 0644)

	realRepo := filepath.Clean(filepath.Join("..", "..", ".."))
	if polRaw, err := os.ReadFile(DefaultPolicyPath(realRepo)); err == nil {
		_ = os.WriteFile(filepath.Join(fakeRepo, "benchmarks", "policies", "default.json"), polRaw, 0644)
	}
	if relRaw, err := os.ReadFile(filepath.Join(realRepo, "benchmarks", "policies", "release.json")); err == nil {
		_ = os.WriteFile(filepath.Join(fakeRepo, "benchmarks", "policies", "release.json"), relRaw, 0644)
	}

	ids, err := ImportHistoricalReleases(fakeRepo, localRoot)
	if err != nil || len(ids) != 2 {
		t.Fatalf("ImportHistoricalReleases: ids=%v err=%v", ids, err)
	}

	// Create a synthetic execution run with non-historical record_type and export summary.
	runDir := filepath.Join(localRoot, "runs", "20261215T000000Z-abc1234-quick-0001")
	_ = os.MkdirAll(runDir, 0755)
	sc := eval.CompareDetailed("one two three", "one two three")
	res := []ResultRecord{{
		SchemaVersion: 1, RunID: "20261215T000000Z-abc1234-quick-0001", RecordingID: "r1",
		ConfigID: "cfg-en-auto-unpaced", Repetition: 1, Status: "ok", Pacing: "unpaced",
		DurationS: 2.0, ExpectedLanguage: "en", RawASRText: "PRIVATE_SHOULD_NEVER_APPEAR_IN_REPORTS",
		FinalText: "PRIVATE_SHOULD_NEVER_APPEAR_IN_REPORTS", ReferenceText: "PRIVATE_SHOULD_NEVER_APPEAR_IN_REPORTS",
		Scores: &sc, Latency: LatencyMetrics{StopToFinalMS: 100, WallMS: 150},
	}}
	resBytes, _ := json.Marshal(res[0])
	resFile := filepath.Join(runDir, "results.jsonl")
	_ = os.WriteFile(resFile, append(resBytes, '\n'), 0644)
	runRec := &RunRecord{
		SchemaVersion: 1, RunID: "20261215T000000Z-abc1234-quick-0001", RecordType: "execution",
		BenchmarkType: "quick", Status: StatusCompleted,
		Provenance: ProvenanceInfo{AppVersion: "v0.10.0", GitCommit: "abc1234", ProvenanceStatus: "verified_clean"},
		Hardware:   HardwareSnapshot{HardwareID: "mac16_9-high-36gb", Kind: "physical", UnifiedRAMGiB: 36, LogicalCPUs: 14},
		ArtifactPaths: ArtifactPaths{RunJSON: filepath.Join(runDir, "run.json"), Results: resFile},
	}
	_ = WriteJSONAtomic(runRec.ArtifactPaths.RunJSON, runRec)
	if _, err := ExportSanitizedSummary(fakeRepo, runRec, res); err != nil {
		t.Fatal(err)
	}

	pubPaths, err := GeneratePublicReport(fakeRepo, localRoot)
	if err != nil {
		t.Fatalf("GeneratePublicReport: %v", err)
	}
	pubRaw, _ := os.ReadFile(pubPaths.JSONPath)
	pubMD, _ := os.ReadFile(pubPaths.MarkdownPath)
	if strings.Contains(string(pubRaw), "PRIVATE_SHOULD_NEVER_APPEAR") || strings.Contains(string(pubMD), "PRIVATE_SHOULD_NEVER_APPEAR") {
		t.Fatal("public report leaked private transcript")
	}

	intPath, err := GenerateInternalReleaseReport(fakeRepo, localRoot, "", runRec.RunID)
	if err != nil {
		t.Fatalf("GenerateInternalReleaseReport: %v", err)
	}
	intRaw, _ := os.ReadFile(intPath)
	if strings.Contains(string(intRaw), "PRIVATE_SHOULD_NEVER_APPEAR") {
		t.Fatal("internal report leaked private transcript")
	}
}

func TestScoringVersionV21AndMetricLabelCompatibility(t *testing.T) {
	base := &RunRecord{
		RunID:          "base-v2",
		ScoringVersion: "scoring-v2",
		Hardware:       HardwareSnapshot{HardwareID: "mac16_9-high-36gb"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "off"},
	}
	candWhitespace := &RunRecord{
		RunID:          "cand-v21-ws",
		ScoringVersion: ScoringVersion,
		Hardware:       HardwareSnapshot{HardwareID: "mac16_9-high-36gb"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "off"},
	}
	detBase := eval.CompareDetailedWithOptions("hello world test one", "hello word test one", eval.ScoreOptions{Language: "en"})
	detCandWS := eval.CompareDetailedWithOptions("hello world test one", "hello world test one", eval.ScoreOptions{Language: "en"})
	detCandCCER := eval.CompareDetailedWithOptions("今日は天気", "今日天気", eval.ScoreOptions{Language: "ja"})

	rBase := []ResultRecord{{
		RunID: base.RunID, RecordingID: "rec-en-1", ConfigID: "en-parakeet", ExpectedLanguage: "en",
		Status: "ok", TokenizationUnit: detBase.TokenizationUnit, ErrorMetricLabel: detBase.ErrorMetricLabel,
		Scores: &detBase,
	}}
	rCandWS := []ResultRecord{{
		RunID: candWhitespace.RunID, RecordingID: "rec-en-1", ConfigID: "en-parakeet", ExpectedLanguage: "en",
		Status: "ok", TokenizationUnit: detCandWS.TokenizationUnit, ErrorMetricLabel: detCandWS.ErrorMetricLabel,
		Scores: &detCandWS,
	}}
	compOK := CompareRuns(base, rBase, candWhitespace, rCandWS)
	if compOK.Comparability != Comparable {
		t.Fatalf("expected scoring-v2 <-> scoring-v2.1 whitespace to be COMPARABLE, got %s blockers=%v", compOK.Comparability, compOK.ComparabilityReasons)
	}
	if len(compOK.Languages) != 1 || compOK.Languages[0].ErrorMetricLabel != "WER" {
		t.Fatalf("unexpected Languages: %+v", compOK.Languages)
	}

	// Non-whitespace scoring-v2.1 (e.g. character_cluster / CCER) must NOT be comparable with scoring-v2 or whitespace pairs.
	rCandCCER := []ResultRecord{{
		RunID: candWhitespace.RunID, RecordingID: "rec-en-1", ConfigID: "en-parakeet", ExpectedLanguage: "ja",
		Status: "ok", TokenizationUnit: detCandCCER.TokenizationUnit, ErrorMetricLabel: detCandCCER.ErrorMetricLabel,
		Scores: &detCandCCER,
	}}
	compIncompatible := CompareRuns(base, rBase, candWhitespace, rCandCCER)
	if compIncompatible.Comparability != Incomparable {
		t.Fatalf("expected scoring-v2 vs scoring-v2.1 character_cluster / mixed units to be INCOMPARABLE, got %s", compIncompatible.Comparability)
	}

	// Aggregation must propagate CCER and MixedER labels cleanly.
	sumCCER := AggregateRun(candWhitespace, rCandCCER)
	if len(sumCCER.Groups) != 1 || sumCCER.Groups[0].ErrorMetricLabel != "CCER" || sumCCER.Groups[0].TokenizationUnit != "character_cluster" {
		t.Fatalf("expected CCER group label, got %+v", sumCCER.Groups)
	}
}

func TestQualifyHardwarePersistence(t *testing.T) {
	localRoot := filepath.Join(t.TempDir(), "local")
	rep := &QualificationReport{
		SchemaVersion:   SchemaVersion,
		QualificationID: "20261215T000000Z-abc1234-qualify-0001",
		AppVersion:      "v0.10.0",
		ProvenanceStatus: "verified_clean",
	}
	if err := saveQualificationReport(localRoot, rep.QualificationID, rep); err != nil {
		t.Fatalf("saveQualificationReport failed on missing parent dir: %v", err)
	}
	if rep.ArtifactPath == "" {
		t.Fatal("expected ArtifactPath to be set")
	}
	raw, err := os.ReadFile(rep.ArtifactPath)
	if err != nil {
		t.Fatalf("qualification file unreadable: %v", err)
	}
	var decoded QualificationReport
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal saved qualification: %v", err)
	}
	if decoded.QualificationID != rep.QualificationID || decoded.ArtifactPath != rep.ArtifactPath {
		t.Fatalf("unexpected decoded qualification: %+v", decoded)
	}
	latest := findLatestQualification(localRoot)
	if latest == nil || latest.QualificationID != rep.QualificationID {
		t.Fatalf("findLatestQualification did not find persisted report: %+v", latest)
	}

	// Verify write/mkdir errors are propagated instead of silently ignored.
	badRoot := filepath.Join(t.TempDir(), "blocked-file")
	if err := os.WriteFile(badRoot, []byte("not-a-dir"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := saveQualificationReport(badRoot, rep.QualificationID, rep); err == nil {
		t.Fatal("expected error when localRoot is a regular file, got nil")
	}
}

func TestReleaseGateDetectsExistingDefectsAndStaleResources(t *testing.T) {
	relPol, err := LoadRegressionPolicy(filepath.Join("..", "..", "..", "benchmarks", "policies", "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	baseRun := &RunRecord{
		RunID: "base-r1", ScoringVersion: ScoringVersion,
		Provenance:      ProvenanceInfo{ProvenanceStatus: "verified_clean", BinarySHA256: "sha-clean-1"},
		Hardware:        HardwareSnapshot{HardwareID: "mac16_9-high-36gb"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "off"},
		CancelProbe:     &CancelProbeResult{Passed: true},
	}
	candRun := &RunRecord{
		RunID: "cand-r2", ScoringVersion: ScoringVersion,
		Provenance:      ProvenanceInfo{ProvenanceStatus: "verified_clean", BinarySHA256: "sha-clean-1"},
		Hardware:        HardwareSnapshot{HardwareID: "mac16_9-high-36gb"},
		ExecutionPolicy: ExecutionPolicy{Pacing: "unpaced", InstrumentationLevel: "off"},
		CancelProbe:     &CancelProbeResult{Passed: true},
	}

	// Candidate reproduces identical (baseline == candidate) missing-opening-speech and 100% WER defect.
	badScores := eval.CompareDetailedWithOptions("one two three", "", eval.ScoreOptions{Language: "hinglish"})
	lidFalse := false
	resDefective := []ResultRecord{{
		RunID: candRun.RunID, RecordingID: "rec-hinglish-fail", ConfigID: "auto-en-hi",
		ExpectedLanguage: "hinglish", DetectedLanguage: "en", LIDCorrect: &lidFalse,
		Status: "ok", TokenizationUnit: badScores.TokenizationUnit, ErrorMetricLabel: badScores.ErrorMetricLabel,
		Scores: &badScores,
	}}
	// Identical baseline -> delta is 0.00 pp, yet release gate MUST FAIL on missing speech, routing failure, and >12% WER ceiling!
	staleResRep := &ResourceStabilityReport{
		RunID: "old-res", BinarySHA256: "sha-old-other", ProvenanceStatus: "verified_clean",
	}
	repFail := EvaluateRegressionsWithOptions(relPol, baseRun, resDefective, candRun, resDefective, RegressionOptions{
		ResourceReport: staleResRep,
	})
	if repFail.OverallStatus != GateFail {
		t.Fatalf("expected FAIL when existing missing speech / routing / 100%% WER present, got %s (exit=%d)", repFail.OverallStatus, repFail.ExitCode)
	}
	sawGate := func(name string, want GateStatus) bool {
		for _, g := range repFail.Gates {
			if g.Gate == name && g.Status == want {
				return true
			}
		}
		return false
	}
	if !sawGate("missing_speech_failures", GateFail) {
		t.Fatalf("expected missing_speech_failures=FAIL, gates=%+v", repFail.Gates)
	}
	if !sawGate("language_routing_failures", GateFail) {
		t.Fatalf("expected language_routing_failures=FAIL, gates=%+v", repFail.Gates)
	}
	if !sawGate("abs_group_error_ceiling", GateFail) {
		t.Fatalf("expected abs_group_error_ceiling=FAIL, gates=%+v", repFail.Gates)
	}
	if !sawGate("fresh_resource_stability", GateIncomparable) {
		t.Fatalf("expected mismatched binary SHA-256 resource report to trigger fresh_resource_stability=INCOMPARABLE, gates=%+v", repFail.Gates)
	}

	// When ResourceReport is nil, fresh_resource_stability must return NOT_RUN (never silently pass).
	cleanScores := eval.CompareDetailedWithOptions("hello world test", "hello world test", eval.ScoreOptions{Language: "en"})
	lidTrue := true
	var cleanRes []ResultRecord
	for _, lang := range []string{"en", "hi", "hinglish", "es", "pt"} {
		for i := 0; i < 3; i++ {
			cleanRes = append(cleanRes, ResultRecord{
				RunID: candRun.RunID, RecordingID: fmt.Sprintf("rec-%s-%d", lang, i),
				ConfigID: "cfg-" + lang, ExpectedLanguage: lang, DetectedLanguage: lang, LIDCorrect: &lidTrue,
				Status: "ok", TokenizationUnit: cleanScores.TokenizationUnit, ErrorMetricLabel: cleanScores.ErrorMetricLabel,
				Scores: &cleanScores,
			})
		}
	}
	silFalse := false
	zeroSil := eval.CompareDetailedWithOptions("", "", eval.ScoreOptions{Language: "en"})
	cleanRes = append(cleanRes, ResultRecord{
		RunID: candRun.RunID, RecordingID: "rec-silence", ConfigID: "cfg-en", ExpectedLanguage: "en",
		Status: "ok", FalseTranscription: &silFalse, TokenizationUnit: zeroSil.TokenizationUnit,
		ErrorMetricLabel: zeroSil.ErrorMetricLabel, Scores: &zeroSil,
	})
	repNoRes := EvaluateRegressionsWithOptions(relPol, baseRun, cleanRes, candRun, cleanRes, RegressionOptions{})
	if repNoRes.OverallStatus != GateNotRun {
		t.Fatalf("expected NOT_RUN without fresh resources, got %s gates=%+v", repNoRes.OverallStatus, repNoRes.Gates)
	}

	// Matching verified_clean ResourceReport -> all gates PASS!
	matchingResRep := &ResourceStabilityReport{
		RunID: "res-match", BinarySHA256: "sha-clean-1", ProvenanceStatus: "verified_clean",
		Mode: "en", SessionsCompleted: 10, PostWarmupGrowthMiB: 0.5, IdleCPUPct: 0.0,
	}
	repPass := EvaluateRegressionsWithOptions(relPol, baseRun, cleanRes, candRun, cleanRes, RegressionOptions{
		ResourceReport: matchingResRep,
	})
	if repPass.OverallStatus != GatePass {
		t.Fatalf("expected PASS with clean metrics & matching resource stability, got %s gates=%+v", repPass.OverallStatus, repPass.Gates)
	}
	matchingResRep.AllocationStacks = true
	repProfiled := EvaluateRegressionsWithOptions(relPol, baseRun, cleanRes, candRun, cleanRes, RegressionOptions{
		ResourceReport: matchingResRep,
	})
	if repProfiled.OverallStatus != GateIncomparable {
		t.Fatalf("expected INCOMPARABLE with native allocation profiling, got %s", repProfiled.OverallStatus)
	}
}

