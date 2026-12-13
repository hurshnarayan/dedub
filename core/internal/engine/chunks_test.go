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
