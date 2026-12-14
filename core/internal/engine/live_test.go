package engine

import "testing"

func TestStoppingPreviewDiscardsPendingAudio(t *testing.T) {
	live := &liveSession{
		pending:    []float32{0.25},
		hasPending: true,
		notify:     make(chan struct{}, 1),
	}
	live.notify <- struct{}{}
	live.stopPending()
	live.finish()
	if !live.stopped() || live.hasPending || len(live.pending) != 0 {
		t.Fatal("obsolete preview audio was retained")
	}
	for range live.notify {
	}
}

func TestStoppedPreviewCannotAcquireDecoder(t *testing.T) {
	tr := &Transcriber{}
	live := &liveSession{notify: make(chan struct{})}
	tr.offlineMu.Lock()
	attempting := make(chan struct{})
	acquired := make(chan bool)
	go func() {
		close(attempting)
		ok := tr.lockOfflineFor(live)
		if ok {
			tr.offlineMu.Unlock()
		}
		acquired <- ok
	}()
	<-attempting
	live.stopPending()
	tr.offlineMu.Unlock()
	if <-acquired {
		t.Fatal("obsolete preview acquired the native decoder")
	}
	if !tr.lockOfflineFor(nil) {
		t.Fatal("the final decoder was cancelled along with the preview")
	}
	tr.offlineMu.Unlock()
}
