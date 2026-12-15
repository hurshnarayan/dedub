package engine

import "testing"

func TestPauseSegmenterSplitsLongUtteranceAtPause(t *testing.T) {
	seg := NewDictationSegmenter()
	speech := synthTone(SampleRate*6, 0.25) // 6s > 5s minimum chunk
	silence := make([]float32, SampleRate*800/1000)

	// Start with 100ms room tone so adaptive floor calibrates low.
	var stream []float32
	stream = append(stream, make([]float32, SampleRate/10)...)
	stream = append(stream, speech...)
	stream = append(stream, silence...)
	stream = append(stream, synthTone(SampleRate*2, 0.25)...)

	cuts := seg.Push(stream)
	if len(cuts) != 1 {
		t.Fatalf("expected 1 pause cut, got %d (%v)", len(cuts), cuts)
	}
	if cuts[0] <= SampleRate*5 || cuts[0] >= len(stream) {
		t.Fatalf("cut offset %d out of expected range", cuts[0])
	}
}

func TestPauseSegmenterSkipsShortUtterance(t *testing.T) {
	seg := NewDictationSegmenter()
	var stream []float32
	stream = append(stream, make([]float32, SampleRate/10)...)
	stream = append(stream, synthTone(SampleRate*2, 0.25)...)
	stream = append(stream, make([]float32, SampleRate)...)

	if cuts := seg.Push(stream); len(cuts) != 0 {
		t.Fatalf("expected zero cuts under 5s minimum, got %v", cuts)
	}
}

func TestPauseSegmenterBoundsContinuousSpeech(t *testing.T) {
	seg := NewDictationSegmenter()
	frame := synthTone(FrameSamples, 0.2)
	last := 0
	for offset := 0; offset < 90*SampleRate; offset += FrameSamples {
		// Keep the room floor stable so every frame is classified as speech.
		seg.speech = SpeechFrames{hasFloor: true, floorDB: -85}
		for _, cut := range seg.Push(frame) {
			if cut <= last || cut-last > 20*SampleRate {
				t.Fatalf("invalid cut [%d:%d]", last, cut)
			}
			last = cut
		}
	}
	if 90*SampleRate-last > 20*SampleRate {
		t.Fatalf("unsealed continuous audio exceeds 20 seconds, last cut at %d", last)
	}
}

func TestSeamRepairKeepsPiecesWhenCombinedInputIsTooLong(t *testing.T) {
	tr := &Transcriber{packLanguage: "en"}
	buf := synthTone(22*SampleRate, 0.2)
	chunks := []chunkResult{
		{start: 0, end: 11 * SampleRate, text: "Are we ready?"},
		{start: 11 * SampleRate, end: len(buf), text: "Continue."},
	}
	got, ok := tr.assembleChunked(buf, len(buf), chunks, nil, "en")
	if !ok || got != "Are we ready? Continue." {
		t.Fatalf("oversized seam should keep the decoded pieces, got %q (ok=%t)", got, ok)
	}
}

func TestOfflineSplittingPreservesAllAudio(t *testing.T) {
	for _, seconds := range []int{19, 20, 21, 30, 60, 90, 240} {
		wave := synthTone(seconds*SampleRate, 0.25)
		offset := 0
		for _, chunk := range SplitAtQuietMidpoints(wave, 20, 14) {
			if len(chunk) == 0 || len(chunk) > 20*SampleRate || &chunk[0] != &wave[offset] {
				t.Fatalf("%ds input has a missing, repeated, or oversized piece at offset %d", seconds, offset)
			}
			offset += len(chunk)
		}
		if offset != len(wave) {
			t.Fatalf("%ds input lost %d samples", seconds, len(wave)-offset)
		}
	}
}

func TestChunkQueueRetainsCutsWhileWorkerIsFull(t *testing.T) {
	session := &chunkSession{
		segmenter: NewDictationSegmenter(),
		jobs:      make(chan chunkJob, maxInFlightChunks),
	}
	tr := &Transcriber{chunks: session}
	session.inFlight.Store(maxInFlightChunks)
	// The brief initial silence sets the noise floor for the simulated speech.
	first := append(make([]float32, FrameSamples), synthTone(6*SampleRate, 0.25)...)
	first = append(first, make([]float32, SampleRate)...)
	tr.buf = append(tr.buf, first...)
	tr.observePauseChunks(first)
	if session.sealedEnd != 0 || len(session.pendingCuts) != 1 {
		t.Fatalf("the pending cut must survive a full queue, got %+v", session.pendingCuts)
	}
	session.inFlight.Store(0)
	next := synthTone(FrameSamples, 0.25)
	tr.buf = append(tr.buf, next...)
	tr.observePauseChunks(next)
	select {
	case job := <-session.jobs:
		if job.start != 0 || job.end != session.sealedEnd || !boundedOfflineInput(job.samples) {
			t.Fatalf("queued invalid span [%d:%d]", job.start, job.end)
		}
	default:
		t.Fatal("the saved cut was not queued when capacity returned")
	}
}

func TestOfflineInputLengthIncludesExactBoundary(t *testing.T) {
	wave := make([]float32, maxOfflineSamples+1)
	if !boundedOfflineInput(wave[:maxOfflineSamples]) ||
		boundedOfflineInput(wave) || boundedOfflineInput(wave[:minCommitSamples-1]) {
		t.Fatal("decoder input limits do not match the validated bounds")
	}
}

func TestQueuedTailKeepsKnownPauseBoundaries(t *testing.T) {
	wave := synthTone(49*SampleRate, 0.2)
	start := 13 * SampleRate
	cuts := []int{18 * SampleRate, 34 * SampleRate, 46 * SampleRate}
	pieces := queuedTailPieces(wave, start, cuts)
	ends := []int{cuts[0], cuts[1], cuts[2], len(wave)}
	if len(pieces) != len(ends) {
		t.Fatalf("expected all queued pieces and the final remainder, got %d", len(pieces))
	}
	for i, piece := range pieces {
		if len(piece) != ends[i]-start || &piece[0] != &wave[start] || !boundedOfflineInput(piece) {
			t.Fatalf("piece %d does not cover exactly [%d, %d)", i, start, ends[i])
		}
		start = ends[i]
	}
	pieces = queuedTailPieces(wave, cuts[2], []int{len(wave)})
	if len(pieces) != 1 || len(pieces[0]) != len(wave)-cuts[2] {
		t.Fatal("a cut at EOF must not create an empty piece")
	}
}

func TestSeamWindowsDetectsTrailingQuestions(t *testing.T) {
	// Chunk 0 asks with chunk 1 following; chunk 2 is final and allowed to ask.
	wins := SeamWindows([]string{"whether it finished?", "and send logs.", "are we ready?"}, false)
	if len(wins) != 1 || wins[0] != [2]int{0, 2} {
		t.Fatalf("unexpected seam windows: %v", wins)
	}

	// Single chunk followed by tail asks -> window merges [0, 2) reaching tail.
	tailWins := SeamWindows([]string{"should we deploy?"}, true)
	if len(tailWins) != 1 || tailWins[0] != [2]int{0, 2} {
		t.Fatalf("unexpected tail seam windows: %v", tailWins)
	}

	// Chained questions across chunks merge cleanly into [0, 3).
	chainWins := SeamWindows([]string{"can we?", "or should we?", "ship tomorrow."}, false)
	if len(chainWins) != 1 || chainWins[0] != [2]int{0, 3} {
		t.Fatalf("unexpected chained windows: %v", chainWins)
	}
}

func TestFindBestPauseSplitLocatesInteriorSilence(t *testing.T) {
	var wave []float32
	wave = append(wave, synthTone(SampleRate*3, 0.25)...)
	pauseStart := len(wave)
	wave = append(wave, make([]float32, SampleRate)...) // 1.0s silence
	pauseEnd := len(wave)
	wave = append(wave, synthTone(SampleRate*6, 0.25)...)

	splitAt, ok := FindBestPauseSplit(wave, SampleRate*3/2)
	if !ok {
		t.Fatal("expected FindBestPauseSplit to locate 1.0s interior silence")
	}
	if splitAt < pauseStart || splitAt > pauseEnd {
		t.Fatalf("split offset %d outside silence window [%d, %d]", splitAt, pauseStart, pauseEnd)
	}

	continuous := synthTone(SampleRate*8, 0.25)
	if _, ok := FindBestPauseSplit(continuous, SampleRate*3/2); ok {
		t.Fatal("continuous tone without pause must not report a split")
	}
}
