package bench

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type DesktopEventRecord struct {
	SchemaVersion       int      `json:"schemaVersion"`
	SessionID           string   `json:"sessionID"`
	Timestamp           string   `json:"timestamp"`
	RequestedLanguage   string   `json:"requestedLanguage"`
	DetectedLanguage    string   `json:"detectedLanguage"`
	WordCount           int      `json:"wordCount"`
	StopDrainMS         float64  `json:"stopDrainMS"`
	CoreStopToFinalMS   float64  `json:"coreStopToFinalMS"`
	AppleCleanerUsed    bool     `json:"appleCleanerUsed"`
	AppleCleanupMS      float64  `json:"appleCleanupMS"`
	InsertionDispatchMS float64  `json:"insertionDispatchMS"`
	StopToDispatchMS    float64  `json:"stopToDispatchMS"`
	Delivery            string   `json:"delivery"`
	InsertionConfirmed  bool     `json:"insertionConfirmed"`
	StopToConfirmMS     *float64 `json:"stopToConfirmMS,omitempty"`
}

type DesktopProbeReport struct {
	SchemaVersion      int                        `json:"schema_version"`
	ProcessTree        DesktopProcessTreeSnapshot `json:"process_tree"`
	EventsLogPath      string                     `json:"events_log_path,omitempty"`
	EventsStatus       string                     `json:"events_status"` // "measured" or "unavailable"
	EventsNote         string                     `json:"events_note,omitempty"`
	Sessions           int                        `json:"sessions"`
	ConfirmedCount     int                        `json:"confirmed_count"`
	StopDrainLatency   LatencyDistribution        `json:"stop_drain_latency,omitempty"`
	CoreStopLatency    LatencyDistribution        `json:"core_stop_latency,omitempty"`
	StopToDispatch     LatencyDistribution        `json:"stop_to_dispatch_latency,omitempty"`
	StopToConfirm      LatencyDistribution        `json:"stop_to_confirm_latency,omitempty"`
}

// InspectDesktopProbe measures any running Dedub GUI + dedub-core process tree
// via ps and parses opt-in DEDUB_BENCH_EVENTS_LOG desktop latency events without
// modifying or replacing /Applications/Dedub.app.
func InspectDesktopProbe(localRoot, explicitLogPath string) *DesktopProbeReport {
	rep := &DesktopProbeReport{
		SchemaVersion: SchemaVersion,
		ProcessTree:   DetectDesktopProcessTree(),
		EventsStatus:  "unavailable",
	}

	logPath := strings.TrimSpace(explicitLogPath)
	if logPath == "" {
		logPath = strings.TrimSpace(os.Getenv("DEDUB_BENCH_EVENTS_LOG"))
	}
	if logPath == "" {
		candidate := filepath.Join(localRoot, "desktop_events.jsonl")
		if _, err := os.Stat(candidate); err == nil {
			logPath = candidate
		}
	}
	if logPath == "" {
		rep.EventsNote = "no opt-in DEDUB_BENCH_EVENTS_LOG found; launch dev build with DEDUB_BENCH_EVENTS_LOG=<path> to collect interactive desktop end-to-end timing"
		return rep
	}
	f, err := os.Open(logPath)
	if err != nil {
		rep.EventsLogPath = logPath
		rep.EventsNote = "open desktop events log: " + err.Error()
		return rep
	}
	defer f.Close()

	rep.EventsLogPath = logPath
	var drain, coreStop, dispatch, confirm []float64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev DesktopEventRecord
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		rep.Sessions++
		drain = append(drain, ev.StopDrainMS)
		coreStop = append(coreStop, ev.CoreStopToFinalMS)
		dispatch = append(dispatch, ev.StopToDispatchMS)
		if ev.InsertionConfirmed {
			rep.ConfirmedCount++
		}
		if ev.StopToConfirmMS != nil {
			confirm = append(confirm, *ev.StopToConfirmMS)
		}
	}
	if rep.Sessions == 0 {
		rep.EventsNote = "events log exists but contains 0 parsed session records"
		return rep
	}
	rep.EventsStatus = "measured"
	rep.StopDrainLatency = computeDistribution(drain)
	rep.CoreStopLatency = computeDistribution(coreStop)
	rep.StopToDispatch = computeDistribution(dispatch)
	if len(confirm) > 0 {
		rep.StopToConfirm = computeDistribution(confirm)
	}
	return rep
}
