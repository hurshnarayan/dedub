package engine

import (
	"sync"
	"testing"
)

func TestMetricsCollectorDisabledByDefaultAndRaceSafe(t *testing.T) {
	tr := &Transcriber{
		qualityMode: "auto",
		packLanguage: "en",
		autoLang:     NewAutoLanguageTracker([]string{"en", "hi"}),
	}
	if _, _, ok := tr.LastMetrics(); ok {
		t.Fatal("expected metrics disabled by default")
	}
	tr.SetMetricsEnabled(true)
	tr.SetTraceEnabled(true)
	m := tr.metrics.Load()
	if m == nil {
		t.Fatal("expected metrics collector after enabling")
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				m.recordCall(ModelCallMetric{
					Model:       "parakeet",
					Stage:       "commit",
					Samples:     16000,
					DecodeMS:    12.5,
					Provisional: id%2 == 0,
				}, &TraceEvent{
					Event:       "native_decode",
					Stage:       "commit",
					Model:       "parakeet",
					Provisional: id%2 == 0,
				})
				_, _, _ = tr.LastMetrics()
			}
		}(g)
	}
	wg.Wait()

	snap, _, ok := tr.LastMetrics()
	if !ok {
		t.Fatal("expected metrics snapshot")
	}
	if len(snap.ModelCalls) != 400 || len(snap.Traces) != 400 {
		t.Fatalf("expected 400 recorded calls and 400 traces, got calls=%d traces=%d", len(snap.ModelCalls), len(snap.Traces))
	}
	if len(snap.ModelSequence) != 200 {
		t.Fatalf("expected 200 non-provisional sequence entries, got %d", len(snap.ModelSequence))
	}

	cfg := tr.ResolvedConfig()
	if cfg.PackLanguage != "en" || cfg.MaxOfflineSeconds != maxOfflineSeconds {
		t.Fatalf("unexpected resolved config: %+v", cfg)
	}

	tr.SetMetricsEnabled(false)
	if _, _, ok := tr.LastMetrics(); ok {
		t.Fatal("expected metrics disabled after toggle off")
	}
}
