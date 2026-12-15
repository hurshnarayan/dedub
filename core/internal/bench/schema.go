// Package bench implements Dedub's permanent benchmark runner, provenance
// tracker, dataset validator, crash-safe result persistence, aggregation,
// matched comparison, and sanitized reporting.
package bench

import (
	"dedub/core/internal/engine"
	"dedub/core/internal/eval"
	"dedub/core/internal/version"
)

const (
	SchemaVersion      = 1
	RunnerVersion      = "bench-v1.0.0"
	ScoringVersion     = "scoring-v2.1"
	MethodologyVersion = "methodology-v1"
)

type RunStatus string

const (
	StatusRunning     RunStatus = "running"
	StatusCompleted   RunStatus = "completed"
	StatusInterrupted RunStatus = "interrupted"
	StatusFailed      RunStatus = "failed"
	StatusStale       RunStatus = "stale"
)

// ProvenanceInfo records both binary build-time provenance and the runner's
// invocation working tree separately so unverified executables are never
// misattributed to HEAD.
type ProvenanceInfo struct {
	BinaryPath           string             `json:"binary_path"`
	BinarySHA256         string             `json:"binary_sha256"`
	BinaryBuildInfo      *version.BuildInfo `json:"binary_build_info,omitempty"`
	ProvenanceStatus     string             `json:"provenance_status"`
	BuildKind            string             `json:"build_kind"`
	AppVersion           string             `json:"app_version"`
	GitCommit            string             `json:"git_commit"`
	GitBranch            string             `json:"git_branch"`
	GitDirty             string             `json:"git_dirty"`
	GoVersion            string             `json:"go_version"`
	SherpaOnnxGoVersion  string             `json:"sherpa_onnx_go_version"`
	RunnerWorktreeCommit string             `json:"runner_worktree_commit,omitempty"`
	RunnerWorktreeDirty  bool               `json:"runner_worktree_dirty"`
	RunnerDirtyFiles     []string           `json:"runner_dirty_files,omitempty"`
	Notes                string             `json:"notes,omitempty"`
}

// HardwareSnapshot captures physical host hardware and environment state
// without recording serial numbers, machine UUIDs, or hostnames.
type HardwareSnapshot struct {
	HardwareID        string `json:"hardware_id"`
	Kind              string `json:"kind"` // "physical" or "simulated_policy"
	MachineModel      string `json:"machine_model"`
	Chip              string `json:"chip"`
	LogicalCPUs       int    `json:"logical_cpus"`
	PerfCPUs          int    `json:"perf_cpus"`
	EffCPUs           int    `json:"eff_cpus"`
	UnifiedRAMBytes   uint64 `json:"unified_ram_bytes"`
	UnifiedRAMGiB     int    `json:"unified_ram_gib"`
	OSVersion         string `json:"os_version"`
	PowerSource       string `json:"power_source"`
	LowPowerMode      string `json:"low_power_mode"`
	ThermalState      string `json:"thermal_state"`
	SwapUsedBytes     *int64 `json:"swap_used_bytes"`
	AvailableRAMBytes *int64 `json:"available_ram_bytes"`
}

type DatasetRef struct {
	DatasetID      string `json:"dataset_id"`
	Revision       string `json:"revision"`
	Partition      string `json:"partition"`
	Visibility     string `json:"visibility"`
	ManifestSHA256 string `json:"manifest_sha256"`
	RecordingCount int    `json:"recording_count"`
}

type RequestedConfig struct {
	PackLanguage     string   `json:"pack_language"`
	AllowedLanguages []string `json:"allowed_languages,omitempty"`
	ModelQuality     string   `json:"model_quality"`
	StripFillers     bool     `json:"strip_fillers"`
	Pacing           string   `json:"pacing"`
	AudioChunkMS     int      `json:"audio_chunk_ms"`
}

type ResolvedConfigRecord struct {
	ModelPolicy             string            `json:"model_policy"`
	Threads                 int               `json:"threads"`
	LoadedModels            map[string]string `json:"loaded_models"`
	SileroVADLoaded         bool              `json:"silero_vad_loaded"`
	SileroThreshold         float64           `json:"silero_threshold"`
	MaxOfflineSeconds       int               `json:"max_offline_seconds"`
	QwenMaxTotalLen         int               `json:"qwen_max_total_len"`
	QwenMaxNewTokens        int               `json:"qwen_max_new_tokens"`
	WhisperMaxContextTokens int               `json:"whisper_max_context_tokens"`
	LIDPrefixMaxSeconds     float64           `json:"lid_prefix_max_seconds"`
}

type ConfigSpec struct {
	ConfigID  string                `json:"config_id"`
	Requested RequestedConfig       `json:"requested"`
	Resolved  *ResolvedConfigRecord `json:"resolved,omitempty"`
}

type ExecutionPolicy struct {
	Repetitions          int    `json:"repetitions"`
	WarmupClips          int    `json:"warmup_clips"`
	Pacing               string `json:"pacing"`
	ChunkMS              int    `json:"chunk_ms"`
	InstrumentationLevel string `json:"instrumentation_level"` // "none", "metrics", or "trace"
	InProcess            bool   `json:"in_process"`
	SampleMemory         bool   `json:"sample_memory"`
	TimeoutFloorSec      int    `json:"timeout_floor_sec"`
	DatasetRoot          string `json:"dataset_root,omitempty"`
	ShardIndex           int    `json:"shard_index,omitempty"`
	ShardTotal           int    `json:"shard_total,omitempty"`
	Limit                int    `json:"limit,omitempty"`
	Seed                 int64  `json:"seed,omitempty"`
	DurationBucket       string `json:"duration_bucket,omitempty"`
	OriginFilter         string `json:"origin_filter,omitempty"`
	ThreadsOverride      int    `json:"threads_override,omitempty"`
	StripFillers         *bool  `json:"strip_fillers,omitempty"`
	CancelProbe          bool   `json:"cancel_probe,omitempty"`
}

type ProcessRestartEvent struct {
	Timestamp   string `json:"timestamp"`
	AfterIndex  int    `json:"after_index"`
	RecordingID string `json:"recording_id"`
	ConfigID    string `json:"config_id"`
	Reason      string `json:"reason"`
	MaxRSSBytes int64  `json:"max_rss_bytes,omitempty"`
}

type ArtifactPaths struct {
	RunJSON    string `json:"run_json"`
	Checkpoint string `json:"checkpoint"`
	Results    string `json:"results"`
	Traces     string `json:"traces,omitempty"`
	Resources  string `json:"resources,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// RunTraceRecord wraps engine.TraceEvent with run/recording/config identity.
type RunTraceRecord struct {
	SchemaVersion int               `json:"schema_version"`
	RunID         string            `json:"run_id"`
	RecordingID   string            `json:"recording_id"`
	ConfigID      string            `json:"config_id"`
	Repetition    int               `json:"repetition"`
	Event         engine.TraceEvent `json:"event"`
}

// StorageFootprint records measured disk usage of binaries, models, and cache.
type StorageFootprint struct {
	BinarySizeBytes       int64            `json:"binary_size_bytes"`
	AppBundleSizeBytes    *int64           `json:"app_bundle_size_bytes,omitempty"`
	ModelsTotalBytes      int64            `json:"models_total_bytes"`
	ModelDirBytes         map[string]int64 `json:"model_dir_bytes,omitempty"`
	LocalArtifactsBytes   int64            `json:"local_artifacts_bytes,omitempty"`
	AppBundleStatus       string           `json:"app_bundle_status"`
}

// VMMAPSummary records parsed macOS `vmmap -summary` allocator and footprint metrics.
type VMMAPSummary struct {
	PhysicalFootprintBytes     int64   `json:"physical_footprint_bytes,omitempty"`
	PhysicalFootprintPeakBytes int64   `json:"physical_footprint_peak_bytes,omitempty"`
	MallocAllocatedBytes       int64   `json:"malloc_allocated_bytes,omitempty"`
	MallocAllocCount           int64   `json:"malloc_alloc_count,omitempty"`
	MallocFragmentationPct     float64 `json:"malloc_fragmentation_pct,omitempty"`
	MallocLargeBytes           int64   `json:"malloc_large_bytes,omitempty"`
	MallocSmallBytes           int64   `json:"malloc_small_bytes,omitempty"`
	Status                     string  `json:"status"` // "measured" or "unavailable"
}

type ResourceCheckpoint struct {
	Phase            string        `json:"phase"` // "after_load", "after_warmup", "session", "after_idle"
	Iteration        int           `json:"iteration"`
	Timestamp        string        `json:"timestamp"`
	RSSKiB           int64         `json:"rss_kib"`
	ProcessTreeRSSKiB int64        `json:"process_tree_rss_kib"`
	HeapAllocBytes   uint64        `json:"heap_alloc_bytes"`
	HeapInuseBytes   uint64        `json:"heap_inuse_bytes"`
	NumGC            uint32        `json:"num_gc"`
	Goroutines       int           `json:"goroutines"`
	UserCPUMS        float64       `json:"user_cpu_ms"`
	SysCPUMS         float64       `json:"sys_cpu_ms"`
	SwapUsedBytes    *int64        `json:"swap_used_bytes,omitempty"`
	MemoryPressure   string        `json:"memory_pressure"`
	VMMAP            *VMMAPSummary `json:"vmmap,omitempty"`
	AllocationStacks  string        `json:"allocation_stacks,omitempty"`
}

type ResourceStabilityReport struct {
	SchemaVersion             int                  `json:"schema_version"`
	RunID                     string               `json:"run_id"`
	StartedAt                 string               `json:"started_at"`
	CompletedAt               string               `json:"completed_at"`
	AppVersion                string               `json:"app_version"`
	GitCommit                 string               `json:"git_commit"`
	ProvenanceStatus          string               `json:"provenance_status"`
	BinarySHA256              string               `json:"binary_sha256,omitempty"`
	Hardware                  HardwareSnapshot     `json:"hardware"`
	Mode                      string               `json:"mode"`
	AllowedLanguages          []string             `json:"allowed_languages,omitempty"`
	AudioPaths                []string             `json:"audio_paths,omitempty"`
	FullAudio                 bool                 `json:"full_audio,omitempty"`
	LaunchPack                bool                 `json:"launch_pack,omitempty"`
	AllocationStacks          bool                 `json:"allocation_stacks_enabled,omitempty"`
	QualityMode               string               `json:"quality_mode"`
	ThreadsOverride           int                  `json:"threads_override,omitempty"`
	SessionsRequested         int                  `json:"sessions_requested"`
	SessionsCompleted         int                  `json:"sessions_completed"`
	ColdStartMS               float64              `json:"cold_start_ms"`
	ConfigureMS               float64              `json:"configure_ms,omitempty"`
	FirstStopToFinalMS        float64              `json:"first_stop_to_final_ms,omitempty"`
	FirstModelCalls           []engine.ModelCallMetric `json:"first_model_calls,omitempty"`
	IdleCPUPct                float64              `json:"idle_cpu_pct"`
	Storage                   StorageFootprint     `json:"storage"`
	Checkpoints               []ResourceCheckpoint `json:"checkpoints"`
	WarmupGrowthMiB           float64              `json:"warmup_growth_mib"`
	PostWarmupGrowthMiB       float64              `json:"post_warmup_growth_mib"`
	PostWarmupSlopeKiBPerSess float64              `json:"post_warmup_slope_kib_per_session"`
	IdleRetentionDeltaMiB     float64              `json:"idle_retention_delta_mib"`
	LeakSuspected             bool                 `json:"leak_suspected"`
	MetricSources             map[string]string    `json:"metric_sources"`
	Notes                     string               `json:"notes,omitempty"`
}

type DesktopProcessTreeSnapshot struct {
	Status              string  `json:"status"` // "measured" or "unavailable"
	DesktopPID          int     `json:"desktop_pid,omitempty"`
	CorePID             int     `json:"core_pid,omitempty"`
	ProcessTreeRSSKiB   int64   `json:"process_tree_rss_kib,omitempty"`
	ProcessTreeRSSMiB   float64 `json:"process_tree_rss_mib,omitempty"`
	Note                string  `json:"note,omitempty"`
}

type QualificationTierResult struct {
	Label                string            `json:"label"`
	HardwareKind         string            `json:"hardware_kind"` // "physical" or "simulated_policy"
	QualityMode          string            `json:"quality_mode"`
	Warning              string            `json:"warning,omitempty"`
	RunID                string            `json:"run_id,omitempty"`
	ColdStartMS          float64           `json:"cold_start_ms"`
	AfterLoadRSSMiB      float64           `json:"after_load_rss_mib"`
	PostSessionRSSMiB    float64           `json:"post_session_rss_mib"`
	PhysicalFootprintMiB *float64          `json:"physical_footprint_mib,omitempty"`
	IdleCPUPct           float64           `json:"idle_cpu_pct"`
	EnNormWERPct         *float64          `json:"en_norm_wer_pct,omitempty"`
	EnStopP50MS          *float64          `json:"en_stop_p50_ms,omitempty"`
}

type QualificationReport struct {
	SchemaVersion      int                        `json:"schema_version"`
	QualificationID    string                     `json:"qualification_id"`
	Timestamp          string                     `json:"timestamp"`
	AppVersion         string                     `json:"app_version"`
	GitCommit          string                     `json:"git_commit"`
	ProvenanceStatus   string                     `json:"provenance_status"`
	PhysicalHardware   HardwareSnapshot           `json:"physical_hardware"`
	Storage            StorageFootprint           `json:"storage"`
	Tiers              []QualificationTierResult  `json:"tiers"`
	DesktopTree        DesktopProcessTreeSnapshot `json:"desktop_tree"`
	UnavailableMetrics map[string]string          `json:"unavailable_metrics"`
	ArtifactPath       string                     `json:"artifact_path,omitempty"`
}

type RunRecord struct {
	SchemaVersion      int                   `json:"schema_version"`
	RunID              string                `json:"run_id"`
	RecordType         string                `json:"record_type"` // "execution", "correction", "imported_historical"
	SupersedesRunID    string                `json:"supersedes_run_id,omitempty"`
	CorrectionReason   string                `json:"correction_reason,omitempty"`
	BenchmarkType      string                `json:"benchmark_type"` // "quick", "targeted", "full", "release", "historical"
	Status             RunStatus             `json:"status"`
	StartedAt          string                `json:"started_at"`
	CompletedAt        string                `json:"completed_at,omitempty"`
	RunnerVersion      string                `json:"runner_version"`
	ScoringVersion     string                `json:"scoring_version"`
	MethodologyVersion string                `json:"methodology_version"`
	Provenance         ProvenanceInfo        `json:"provenance"`
	Hardware           HardwareSnapshot      `json:"hardware"`
	Datasets           []DatasetRef          `json:"datasets"`
	Configurations     []ConfigSpec          `json:"configurations"`
	ExecutionPolicy    ExecutionPolicy       `json:"execution_policy"`
	ColdStartMS        float64               `json:"cold_start_ms,omitempty"`
	InitialRSSKiB      int64                 `json:"initial_rss_kib,omitempty"`
	Storage            *StorageFootprint     `json:"storage,omitempty"`
	ProcessRestarts    []ProcessRestartEvent `json:"process_restarts,omitempty"`
	ChildMaxRSSBytes   int64                 `json:"child_max_rss_bytes,omitempty"`
	CancelProbe        *CancelProbeResult    `json:"cancel_probe,omitempty"`
	ArtifactPaths      ArtifactPaths         `json:"artifact_paths"`
	Notes              string                `json:"notes,omitempty"`
}

// CancelProbeResult records an interruption safety test (start -> audio -> cancel -> start -> silence -> stop).
type CancelProbeResult struct {
	Passed      bool    `json:"passed"`
	DurationMS  float64 `json:"duration_ms"`
	LeakedWords int     `json:"leaked_words"`
	LeakedText  string  `json:"leaked_text,omitempty"`
	Error       string  `json:"error,omitempty"`
}

type LatencyMetrics struct {
	WallMS           float64  `json:"wall_ms"`
	StopToFinalMS    float64  `json:"stop_to_final_ms"`
	FirstPartialMS   *float64 `json:"first_partial_ms"`
	WallRTF          float64  `json:"wall_rtf"`
	StopToFinalRatio float64  `json:"stop_to_final_ratio"`
	ChunkDrainMS     float64  `json:"chunk_drain_ms,omitempty"`
	PreviewJoinMS    float64  `json:"preview_join_ms,omitempty"`
	AssembleMS       float64  `json:"assemble_ms,omitempty"`
	PostProcessMS    float64  `json:"postprocess_ms,omitempty"`
	NativeDecodeMS   float64  `json:"native_decode_ms,omitempty"`
	LockWaitMS       float64  `json:"lock_wait_ms,omitempty"`
	ChunkCount       int      `json:"chunk_count,omitempty"`
}

type ResourceMetrics struct {
	RSSKiBAfter        int64   `json:"rss_kib_after,omitempty"`
	ProcessTreeRSSKiB  int64   `json:"process_tree_rss_kib,omitempty"`
	SampledPeakRSSKiB  int64   `json:"sampled_peak_rss_kib,omitempty"`
	HeapAllocBytes     uint64  `json:"heap_alloc_bytes,omitempty"`
	HeapInuseBytes     uint64  `json:"heap_inuse_bytes,omitempty"`
	Goroutines         int     `json:"goroutines,omitempty"`
	UserCPUMS          float64 `json:"user_cpu_ms,omitempty"`
	SysCPUMS           float64 `json:"sys_cpu_ms,omitempty"`
	CPUUtilPct         float64 `json:"cpu_util_pct,omitempty"`
	PageFaultsMinor    int64   `json:"page_faults_minor,omitempty"`
	PageFaultsMajor    int64   `json:"page_faults_major,omitempty"`
	BlockIn            int64   `json:"block_in,omitempty"`
	BlockOut           int64   `json:"block_out,omitempty"`
}

type ResultRecord struct {
	SchemaVersion       int                  `json:"schema_version"`
	RunID               string               `json:"run_id"`
	RecordingID         string               `json:"recording_id"`
	DatasetID           string               `json:"dataset_id"`
	ConfigID            string               `json:"config_id"`
	Repetition          int                  `json:"repetition"`
	CompletedAt         string               `json:"completed_at"`
	Status              string               `json:"status"` // "ok", "failed", "timeout", "crashed", "skipped"
	Error               string               `json:"error,omitempty"`
	DurationS           float64              `json:"duration_s"`
	WarmState           string               `json:"warm_state"` // "warm", "cold", "post_restart_cold"
	Pacing              string               `json:"pacing"`
	ExpectedLanguage    string               `json:"expected_language"`
	DetectedLanguage    string               `json:"detected_language"`
	LIDCorrect          *bool                `json:"lid_correct"`
	RequestedLanguage   string               `json:"requested_language"`
	AllowedLanguages    []string             `json:"allowed_languages,omitempty"`
	ModelSequence       []string             `json:"model_sequence,omitempty"`
	FallbackUsed        bool                 `json:"fallback_used"`
	RawASRText          string               `json:"raw_asr_text,omitempty"`
	FinalText           string               `json:"final_text,omitempty"`
	ReferenceText       string               `json:"reference_text,omitempty"`
	AudioSHA256         string               `json:"audio_sha256"`
	ReferenceSHA256     string               `json:"reference_sha256"`
	AudioDuplicateGroup string               `json:"audio_duplicate_group,omitempty"`
	RawScores           *eval.DetailedScores `json:"raw_scores,omitempty"`
	Scores              *eval.DetailedScores `json:"scores,omitempty"`
	NormalizedWER       *float64             `json:"normalized_wer"`
	NormalizedCER       *float64             `json:"normalized_cer"`
	TokenizationUnit    string               `json:"tokenization_unit,omitempty"`
	ErrorMetricLabel    string               `json:"error_metric_label,omitempty"`
	FalseTranscription  *bool                `json:"false_transcription,omitempty"`
	HallucinatedWords   int                  `json:"hallucinated_words,omitempty"`
	HallucinatedChars   int                  `json:"hallucinated_chars,omitempty"`
	ScriptError         bool                 `json:"script_error"`
	TruncationWarning   bool                 `json:"truncation_warning,omitempty"`
	Latency             LatencyMetrics       `json:"latency_ms"`
	Resources           ResourceMetrics      `json:"resources,omitempty"`
	ExtraMetrics        map[string]float64   `json:"extra_metrics,omitempty"`
	Warnings            []string             `json:"warnings,omitempty"`
}

// SanitizedGroupSummary and SanitizedRunSummary are explicitly allowlisted
// structures for tracked releases and reports. They intentionally omit private
// text, hashes, filenames, paths, and per-recording alignments.
type LatencyDistribution struct {
	Count           int      `json:"count"`
	MeanMS          float64  `json:"mean_ms"`
	MedianMS        float64  `json:"median_ms"`
	P90MS           *float64 `json:"p90_ms,omitempty"`
	P95MS           *float64 `json:"p95_ms,omitempty"`
	P99MS           *float64 `json:"p99_ms,omitempty"`
	MinMS           float64  `json:"min_ms"`
	MaxMS           float64  `json:"max_ms"`
	PercentileNotes string   `json:"percentile_notes,omitempty"`
}

type SanitizedGroupSummary struct {
	ConfigID                   string              `json:"config_id"`
	Language                   string              `json:"language"`
	Pacing                     string              `json:"pacing"`
	Evaluations                int                 `json:"evaluations"`
	UniqueAudioCount           int                 `json:"unique_audio_count"`
	OKCount                    int                 `json:"ok_count"`
	FailedCount                int                 `json:"failed_count"`
	RefWordsTotal              int                 `json:"ref_words_total"`
	RefCharsTotal              int                 `json:"ref_chars_total"`
	StrictWER                  *float64            `json:"strict_wer"`
	StrictCER                  *float64            `json:"strict_cer"`
	NormalizedWER              *float64            `json:"normalized_wer"`
	NormalizedCER              *float64            `json:"normalized_cer"`
	TokenizationUnit           string              `json:"tokenization_unit,omitempty"`
	ErrorMetricLabel           string              `json:"error_metric_label,omitempty"`
	LegacyWER                  *float64            `json:"legacy_wer"`
	LegacyCER                  *float64            `json:"legacy_cer"`
	RawNormalizedWER           *float64            `json:"raw_normalized_wer,omitempty"`
	ExactMatchCount            int                 `json:"exact_match_count"`
	LIDTested                  int                 `json:"lid_tested"`
	LIDCorrect                 int                 `json:"lid_correct"`
	FallbackCount              int                 `json:"fallback_count"`
	ScriptErrorCount           int                 `json:"script_error_count"`
	TruncationWarningCount     int                 `json:"truncation_warning_count"`
	SilenceTested              int                 `json:"silence_tested"`
	SilenceFalseTranscriptions int                 `json:"silence_false_transcriptions"`
	StopToFinalLatency         LatencyDistribution `json:"stop_to_final_latency"`
	WallLatency                LatencyDistribution `json:"wall_latency"`
	MeanWallRTF                float64             `json:"mean_wall_rtf"`
	MeanStopToFinalRatio       float64             `json:"mean_stop_to_final_ratio"`
	SampledPeakRSSMiB          *float64            `json:"sampled_peak_rss_mib,omitempty"`
	MeanCPUUtilPct             *float64            `json:"mean_cpu_util_pct,omitempty"`
	TotalUserCPUMS             float64             `json:"total_user_cpu_ms,omitempty"`
	TotalSysCPUMS              float64             `json:"total_sys_cpu_ms,omitempty"`
}

type SanitizedDatasetSummary struct {
	DatasetID      string `json:"dataset_id"`
	Revision       string `json:"revision"`
	Partition      string `json:"partition"`
	Visibility     string `json:"visibility"`
	RecordingCount int    `json:"recording_count"`
}

type SanitizedConfigSummary struct {
	ConfigID         string            `json:"config_id"`
	PackLanguage     string            `json:"pack_language"`
	AllowedLanguages []string          `json:"allowed_languages,omitempty"`
	ModelQuality     string            `json:"model_quality"`
	Pacing           string            `json:"pacing"`
	ModelPolicy      string            `json:"model_policy,omitempty"`
	Threads          int               `json:"threads,omitempty"`
	LoadedModels     map[string]string `json:"loaded_models,omitempty"`
}

type SanitizedRunSummary struct {
	SchemaVersion        int                       `json:"schema_version"`
	RunID                string                    `json:"run_id"`
	RecordType           string                    `json:"record_type"`
	BenchmarkType        string                    `json:"benchmark_type"`
	Status               RunStatus                 `json:"status"`
	StartedAt            string                    `json:"started_at"`
	CompletedAt          string                    `json:"completed_at,omitempty"`
	RunnerVersion        string                    `json:"runner_version"`
	ScoringVersion       string                    `json:"scoring_version"`
	MethodologyVersion   string                    `json:"methodology_version"`
	AppVersion           string                    `json:"app_version"`
	GitCommit            string                    `json:"git_commit"`
	GitDirty             string                    `json:"git_dirty"`
	BuildKind            string                    `json:"build_kind"`
	ProvenanceStatus     string                    `json:"provenance_status"`
	InstrumentationLevel string                    `json:"instrumentation_level"`
	HardwareClass        string                    `json:"hardware_class"`
	HardwareKind         string                    `json:"hardware_kind"`
	UnifiedRAMGiB        int                       `json:"unified_ram_gib"`
	LogicalCPUs          int                       `json:"logical_cpus"`
	Datasets             []SanitizedDatasetSummary `json:"datasets"`
	Configurations       []SanitizedConfigSummary  `json:"configurations"`
	ColdStartMS          float64                   `json:"cold_start_ms,omitempty"`
	InitialRSSMiB        float64                   `json:"initial_rss_mib,omitempty"`
	ChildMaxRSSMiB       float64                   `json:"child_max_rss_mib,omitempty"`
	Storage              *StorageFootprint         `json:"storage,omitempty"`
	ProcessRestartCount  int                       `json:"process_restart_count"`
	TotalEvaluations     int                       `json:"total_evaluations"`
	UniqueAudioCount     int                       `json:"unique_audio_count"`
	OKCount              int                            `json:"ok_count"`
	FailedCount          int                            `json:"failed_count"`
	Groups               []SanitizedGroupSummary        `json:"groups"`
	DurationBuckets      []SanitizedDurationSummary     `json:"duration_buckets,omitempty"`
	CancelProbePassed    *bool                          `json:"cancel_probe_passed,omitempty"`
	Notes                string                         `json:"notes,omitempty"`
}

// SanitizedDurationSummary summarizes accuracy and latency grouped by audio duration bucket.
type SanitizedDurationSummary struct {
	Bucket           string   `json:"bucket"`
	Evaluations      int      `json:"evaluations"`
	UniqueAudioCount int      `json:"unique_audio_count"`
	OKCount          int      `json:"ok_count"`
	FailedCount      int      `json:"failed_count"`
	RefWordsTotal    int      `json:"ref_words_total"`
	NormalizedWER    *float64 `json:"normalized_wer"`
	NormalizedCER    *float64 `json:"normalized_cer"`
	ErrorMetricLabel string   `json:"error_metric_label,omitempty"`
	StopMedianMS     float64  `json:"stop_median_ms"`
	MeanWallRTF      float64  `json:"mean_wall_rtf"`
}
