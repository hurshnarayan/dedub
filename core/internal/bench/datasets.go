package bench

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// DatasetRegistryEntry describes one registered dataset version in registry.csv.
type DatasetRegistryEntry struct {
	DatasetID      string `json:"dataset_id"`
	Revision       string `json:"revision"`
	Partition      string `json:"partition"`
	Visibility     string `json:"visibility"`
	ManifestPath   string `json:"manifest_path"`
	ManifestSHA256 string `json:"manifest_sha256"`
	RecordingCount int    `json:"recording_count"`
	CreatedAt      string `json:"created_at"`
	Notes          string `json:"notes"`
}

// DatasetItem is one recording row inside a dataset manifest JSONL file.
type DatasetItem struct {
	SchemaVersion          int      `json:"schema_version"`
	RecordingID            string   `json:"recording_id"`
	DatasetID              string   `json:"dataset_id"`
	DatasetRevision        string   `json:"dataset_revision"`
	Partition              string   `json:"partition"`
	Visibility             string   `json:"visibility"`
	AudioRelPath           string   `json:"audio_relpath"`
	AudioSHA256            string   `json:"audio_sha256"`
	ReferenceRelPath       string   `json:"reference_relpath,omitempty"`
	ReferenceText          string   `json:"reference_text,omitempty"`
	ReferenceSHA256        string   `json:"reference_sha256"`
	ReferenceType          string   `json:"reference_type"`
	AcceptedAlternatives   []string `json:"accepted_alternatives,omitempty"`
	DurationS              float64  `json:"duration_s"`
	SampleRate             int      `json:"sample_rate"`
	Channels               int      `json:"channels"`
	Format                 string   `json:"format"`
	Language               string   `json:"language"`
	ExpectedOutputLanguage string   `json:"expected_output_language"`
	ExpectedOutputScript   string   `json:"expected_output_script"`
	Accent                 string   `json:"accent"`
	Dialect                string   `json:"dialect"`
	SpeakerID              string   `json:"speaker_id"`
	SpeakingStyle          string   `json:"speaking_style"`
	SpeakingRate           string   `json:"speaking_rate"`
	RecordingConditions    string   `json:"recording_conditions"`
	BackgroundNoise        string   `json:"background_noise"`
	SNRDB                  *float64 `json:"snr_db"`
	MicClass               string   `json:"mic_class"`
	SpeechCategories       []string `json:"speech_categories,omitempty"`
	Origin                 string   `json:"origin"`
	SyntheticProvider      string   `json:"synthetic_provider"`
	SyntheticModel         string   `json:"synthetic_model"`
	ConsentUsage           string   `json:"consent_usage"`
	SourceTextSHA256       string   `json:"source_text_sha256,omitempty"`
}

type DuplicateGroup struct {
	SHA256       string   `json:"sha256"`
	RecordingIDs []string `json:"recording_ids"`
	Partitions   []string `json:"partitions"`
}

type ValidationReport struct {
	Valid              bool             `json:"valid"`
	DatasetsChecked    int              `json:"datasets_checked"`
	RecordingsChecked  int              `json:"recordings_checked"`
	Errors             []string         `json:"errors,omitempty"`
	Warnings           []string         `json:"warnings,omitempty"`
	DuplicateAudio     []DuplicateGroup `json:"duplicate_audio,omitempty"`
	DuplicateTexts     []DuplicateGroup `json:"duplicate_texts,omitempty"`
	HeldOutLeakages    []string         `json:"held_out_leakages,omitempty"`
}

// LoadRegistries loads tracked benchmarks/datasets/registry.csv and, if
// present, private local registry benchmarks/local/datasets/registry.csv.
func LoadRegistries(repoRoot, localRoot string) ([]DatasetRegistryEntry, error) {
	paths := []string{
		filepath.Join(repoRoot, "benchmarks", "datasets", "registry.csv"),
	}
	localReg := filepath.Join(localRoot, "datasets", "registry.csv")
	if _, err := os.Stat(localReg); err == nil {
		paths = append(paths, localReg)
	}
	var all []DatasetRegistryEntry
	for _, p := range paths {
		entries, err := loadRegistryCSV(p)
		if err != nil {
			return nil, err
		}
		all = append(all, entries...)
	}
	return all, nil
}

func loadRegistryCSV(path string) ([]DatasetRegistryEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(rows) < 1 {
		return nil, fmt.Errorf("empty registry %s", path)
	}
	var out []DatasetRegistryEntry
	for idx, row := range rows[1:] {
		if len(row) < 9 {
			return nil, fmt.Errorf("%s:%d: expected 9 columns, got %d", path, idx+2, len(row))
		}
		cnt, _ := strconv.Atoi(strings.TrimSpace(row[6]))
		out = append(out, DatasetRegistryEntry{
			DatasetID:      strings.TrimSpace(row[0]),
			Revision:       strings.TrimSpace(row[1]),
			Partition:      strings.TrimSpace(row[2]),
			Visibility:     strings.TrimSpace(row[3]),
			ManifestPath:   strings.TrimSpace(row[4]),
			ManifestSHA256: strings.TrimSpace(row[5]),
			RecordingCount: cnt,
			CreatedAt:      strings.TrimSpace(row[7]),
			Notes:          strings.TrimSpace(row[8]),
		})
	}
	return out, nil
}

// LoadManifest reads a JSONL dataset manifest line-by-line (constant memory).
func LoadManifest(absPath string) ([]DatasetItem, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var items []DatasetItem
	lineNum := 0
	for sc.Scan() {
		lineNum++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item DatasetItem
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", absPath, lineNum, err)
		}
		items = append(items, item)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// ResolveDatasetPath resolves a manifest-relative path under repoRoot or
// DEDUB_DATASET_ROOT when configured.
func ResolveDatasetPath(repoRoot, relPath string) string {
	if filepath.IsAbs(relPath) {
		return relPath
	}
	candidate := filepath.Join(repoRoot, relPath)
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	if root := strings.TrimSpace(os.Getenv("DEDUB_DATASET_ROOT")); root != "" {
		alt := filepath.Join(root, relPath)
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}
	return candidate
}

// ResolveItemReference reads the authoritative reference transcript for item.
func ResolveItemReference(repoRoot string, item DatasetItem) (string, error) {
	if item.ReferenceRelPath != "" {
		p := ResolveDatasetPath(repoRoot, item.ReferenceRelPath)
		raw, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return strings.TrimSpace(item.ReferenceText), nil
}

// ValidateDatasets verifies manifest checksums, audio/reference files and
// SHA-256 hashes, duplicate recordings, and held-out partition leakage.
func ValidateDatasets(repoRoot, localRoot string, datasetFilter string) (*ValidationReport, error) {
	entries, err := LoadRegistries(repoRoot, localRoot)
	if err != nil {
		return nil, err
	}
	rep := &ValidationReport{Valid: true}

	seenRecIDs := make(map[string]string)
	byAudioSHA := make(map[string][]DatasetItem)
	byTextSHA := make(map[string][]DatasetItem)

	for _, entry := range entries {
		if datasetFilter != "" && entry.DatasetID != datasetFilter {
			continue
		}
		rep.DatasetsChecked++
		manifestAbs := ResolveDatasetPath(repoRoot, entry.ManifestPath)
		manifestSum, err := FileSHA256(manifestAbs)
		if err != nil {
			rep.Valid = false
			rep.Errors = append(rep.Errors, fmt.Sprintf("dataset %s: missing manifest %s: %v", entry.DatasetID, entry.ManifestPath, err))
			continue
		}
		if entry.ManifestSHA256 != "" && entry.ManifestSHA256 != manifestSum {
			rep.Valid = false
			rep.Errors = append(rep.Errors, fmt.Sprintf("dataset %s: manifest SHA256 mismatch (registry=%s actual=%s)", entry.DatasetID, entry.ManifestSHA256, manifestSum))
		}
		items, err := LoadManifest(manifestAbs)
		if err != nil {
			rep.Valid = false
			rep.Errors = append(rep.Errors, fmt.Sprintf("dataset %s: parse manifest: %v", entry.DatasetID, err))
			continue
		}
		if entry.RecordingCount > 0 && len(items) != entry.RecordingCount {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("dataset %s: registry recording_count=%d, manifest has %d", entry.DatasetID, entry.RecordingCount, len(items)))
		}
		for _, item := range items {
			rep.RecordingsChecked++
			if item.RecordingID == "" || item.AudioRelPath == "" || item.Language == "" {
				rep.Valid = false
				rep.Errors = append(rep.Errors, fmt.Sprintf("dataset %s: incomplete item %+v", entry.DatasetID, item.RecordingID))
				continue
			}
			key := item.DatasetID + ":" + item.RecordingID
			if prev, dup := seenRecIDs[key]; dup {
				rep.Valid = false
				rep.Errors = append(rep.Errors, fmt.Sprintf("duplicate recording_id %s across %s and %s", key, prev, entry.ManifestPath))
			}
			seenRecIDs[key] = entry.ManifestPath

			audioAbs := ResolveDatasetPath(repoRoot, item.AudioRelPath)
			aSum, err := FileSHA256(audioAbs)
			if err != nil {
				rep.Valid = false
				rep.Errors = append(rep.Errors, fmt.Sprintf("%s: audio missing (%s): %v", item.RecordingID, item.AudioRelPath, err))
			} else if item.AudioSHA256 != "" && item.AudioSHA256 != aSum {
				rep.Valid = false
				rep.Errors = append(rep.Errors, fmt.Sprintf("%s: audio SHA256 mismatch (manifest=%s actual=%s)", item.RecordingID, item.AudioSHA256, aSum))
			}

			if item.ReferenceRelPath != "" {
				refAbs := ResolveDatasetPath(repoRoot, item.ReferenceRelPath)
				rSum, err := FileSHA256(refAbs)
				if err != nil {
					rep.Valid = false
					rep.Errors = append(rep.Errors, fmt.Sprintf("%s: reference missing (%s): %v", item.RecordingID, item.ReferenceRelPath, err))
				} else if item.ReferenceSHA256 != "" && item.ReferenceSHA256 != rSum {
					rep.Valid = false
					rep.Errors = append(rep.Errors, fmt.Sprintf("%s: reference SHA256 mismatch", item.RecordingID))
				}
			}

			if item.AudioSHA256 != "" {
				byAudioSHA[item.AudioSHA256] = append(byAudioSHA[item.AudioSHA256], item)
			}
			tKey := item.SourceTextSHA256
			if tKey == "" {
				tKey = item.ReferenceSHA256
			}
			if tKey != "" {
				byTextSHA[tKey] = append(byTextSHA[tKey], item)
			}
		}
	}

	rep.DuplicateAudio, rep.HeldOutLeakages = inspectDuplicateMap(byAudioSHA, "audio", rep.HeldOutLeakages)
	var textLeakages []string
	rep.DuplicateTexts, textLeakages = inspectDuplicateMap(byTextSHA, "text", nil)
	rep.HeldOutLeakages = append(rep.HeldOutLeakages, textLeakages...)
	if len(rep.HeldOutLeakages) > 0 {
		rep.Valid = false
		rep.Errors = append(rep.Errors, rep.HeldOutLeakages...)
	}
	if len(rep.DuplicateAudio) > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("detected %d shared audio_sha256 duplicate groups across fixtures (tracked in UniqueAudioCount)", len(rep.DuplicateAudio)))
	}
	return rep, nil
}

func inspectDuplicateMap(m map[string][]DatasetItem, kind string, leakages []string) ([]DuplicateGroup, []string) {
	var groups []DuplicateGroup
	keys := make([]string, 0, len(m))
	for k := range m {
		if len(m[k]) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		items := m[k]
		ids := make([]string, 0, len(items))
		partSet := make(map[string]struct{})
		for _, it := range items {
			ids = append(ids, it.DatasetID+"/"+it.RecordingID)
			partSet[it.Partition] = struct{}{}
		}
		parts := make([]string, 0, len(partSet))
		for p := range partSet {
			parts = append(parts, p)
		}
		sort.Strings(parts)
		groups = append(groups, DuplicateGroup{
			SHA256:       k,
			RecordingIDs: ids,
			Partitions:   parts,
		})
		if _, hasHeldOut := partSet["held_out"]; hasHeldOut && len(partSet) > 1 {
			leakages = append(leakages, fmt.Sprintf("held_out %s leakage (%s): %s", kind, k[:12], strings.Join(ids, ", ")))
		}
	}
	return groups, leakages
}
