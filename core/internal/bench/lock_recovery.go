package bench

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// RunLock holds an exclusive advisory flock on <runDir>/run.lock so no two
// processes can mutate or resume the same run concurrently.
type RunLock struct {
	path string
	file *os.File
}

type lockMeta struct {
	PID       int    `json:"pid"`
	StartedAt string `json:"started_at"`
}

func AcquireRunLock(runDir string) (*RunLock, error) {
	if err := os.MkdirAll(runDir, 0755); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(runDir, "run.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, fmt.Errorf("open run lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("run %s is locked by another active benchmark process: %w", filepath.Base(runDir), err)
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	meta, _ := json.Marshal(lockMeta{PID: os.Getpid(), StartedAt: time.Now().UTC().Format(time.RFC3339)})
	_, _ = f.Write(append(meta, '\n'))
	_ = f.Sync()
	return &RunLock{path: lockPath, file: f}, nil
}

func (l *RunLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	_ = os.Remove(l.path)
	l.file = nil
}

// IsRunLocked probes whether another process actively holds <runDir>/run.lock.
func IsRunLocked(runDir string) bool {
	lockPath := filepath.Join(runDir, "run.lock")
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0644)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// Checkpoint records reconciled completed keys and next index for resumption.
type Checkpoint struct {
	SchemaVersion int      `json:"schema_version"`
	RunID         string   `json:"run_id"`
	UpdatedAt     string   `json:"updated_at"`
	CompletedKeys []string `json:"completed_keys"`
	CompletedCnt  int      `json:"completed_count"`
}

func ResultKey(recordingID, configID string, repetition int) string {
	return fmt.Sprintf("%s|%s|%d", recordingID, configID, repetition)
}

// WriteJSONAtomic writes v cleanly using temp-file + fsync + rename.
func WriteJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RecoverResultsJSONL reads results.jsonl, quarantines and truncates any partial
// trailing bytes left by an ungraceful crash/SIGKILL, and deduplicates records
// by (recording_id, config_id, repetition).
func RecoverResultsJSONL(resultsPath string) (records []ResultRecord, truncatedBytes int64, corruptTail []byte, err error) {
	f, err := os.OpenFile(resultsPath, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, 0, nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, 0, nil, err
	}
	fileSize := st.Size()
	if fileSize == 0 {
		return nil, 0, nil, nil
	}

	reader := bufio.NewReader(f)
	var offset int64
	lastValidOffset := int64(0)
	seen := make(map[string]struct{})

	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		if len(lineBytes) == 0 && errors.Is(readErr, io.EOF) {
			break
		}
		hasNewline := len(lineBytes) > 0 && lineBytes[len(lineBytes)-1] == '\n'
		trimmed := bytes.TrimSpace(lineBytes)
		if !hasNewline {
			// Unterminated trailing line (e.g. SIGKILL mid-write).
			if len(trimmed) > 0 {
				var probe ResultRecord
				if uErr := json.Unmarshal(trimmed, &probe); uErr == nil && probe.RecordingID != "" {
					key := ResultKey(probe.RecordingID, probe.ConfigID, probe.Repetition)
					if _, dup := seen[key]; !dup {
						seen[key] = struct{}{}
						records = append(records, probe)
					}
					lastValidOffset = offset + int64(len(lineBytes))
					// Append missing newline so subsequent appends stay valid.
					_, _ = f.Seek(0, io.SeekEnd)
					_, _ = f.Write([]byte("\n"))
					lastValidOffset++
				} else {
					corruptTail = append([]byte(nil), lineBytes...)
				}
			}
			break
		}
		offset += int64(len(lineBytes))
		if len(trimmed) == 0 {
			lastValidOffset = offset
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}
		var rec ResultRecord
		if uErr := json.Unmarshal(trimmed, &rec); uErr != nil || rec.RecordingID == "" {
			// Corrupt line: truncate from lastValidOffset and quarantine remainder.
			if _, sErr := f.Seek(lastValidOffset, io.SeekStart); sErr == nil {
				rem, _ := io.ReadAll(f)
				corruptTail = rem
			}
			break
		}
		key := ResultKey(rec.RecordingID, rec.ConfigID, rec.Repetition)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			records = append(records, rec)
		}
		lastValidOffset = offset
		if errors.Is(readErr, io.EOF) {
			break
		}
	}

	if len(corruptTail) > 0 || lastValidOffset < fileSize {
		if lastValidOffset < fileSize {
			truncatedBytes = fileSize - lastValidOffset
			if len(corruptTail) > 0 {
				_ = os.WriteFile(resultsPath+".corrupt.tail", corruptTail, 0644)
			}
			if tErr := f.Truncate(lastValidOffset); tErr != nil {
				return nil, 0, nil, tErr
			}
			_ = f.Sync()
		}
	}
	return records, truncatedBytes, corruptTail, nil
}

// ReconcileCheckpoint rebuilds checkpoint.json from the authoritative recovered
// results.jsonl slice and returns a lookup set of completed keys.
func ReconcileCheckpoint(runDir, runID string, records []ResultRecord) (map[string]struct{}, error) {
	completed := make(map[string]struct{}, len(records))
	keys := make([]string, 0, len(records))
	for _, r := range records {
		k := ResultKey(r.RecordingID, r.ConfigID, r.Repetition)
		if _, ok := completed[k]; !ok {
			completed[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	cp := Checkpoint{
		SchemaVersion: SchemaVersion,
		RunID:         runID,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
		CompletedKeys: keys,
		CompletedCnt:  len(keys),
	}
	if err := WriteJSONAtomic(filepath.Join(runDir, "checkpoint.json"), cp); err != nil {
		return nil, err
	}
	return completed, nil
}

// DetectStaleRun inspects run.json and run.lock to detect a run left "running"
// after an ungraceful termination such as SIGKILL.
func DetectStaleRun(runDir string) (RunRecord, bool, error) {
	raw, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		return RunRecord{}, false, err
	}
	var run RunRecord
	if err := json.Unmarshal(raw, &run); err != nil {
		return RunRecord{}, false, err
	}
	if run.Status == StatusRunning && !IsRunLocked(runDir) {
		return run, true, nil
	}
	return run, false, nil
}
