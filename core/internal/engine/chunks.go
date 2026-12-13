package engine

import "strings"

const (
	dictationMinPieceSamples  = 5 * SampleRate
	dictationPauseSamples     = SampleRate * 650 / 1000
	dictationLongPieceSamples = 18 * SampleRate
	dictationLongPauseSamples = SampleRate * 480 / 1000

	chunkLeadInSamples = SampleRate * 100 / 1000
	chunkTailSamples   = SampleRate * 80 / 1000
	maxInFlightChunks  = 2
)

// PauseSegmenter scans streaming 16 kHz audio in 20ms frames and identifies
// natural inter-sentence pauses where completed chunks can pre-decode offline
// while the speaker continues talking.
type PauseSegmenter struct {
	speech       SpeechFrames
	frame        []float32
	position     int
	pieceStart   int
	silentFrames int
	heardSpeech  bool
}

// NewDictationSegmenter constructs a pause segmenter tuned for dictation.
// Utterances shorter than 5s stay whole; longer ones split on >=650ms pauses
// (or >=480ms once a chunk reaches 18s).
func NewDictationSegmenter() *PauseSegmenter {
	return &PauseSegmenter{
		frame: make([]float32, 0, FrameSamples),
	}
}

// SetPieceStart resets the active chunk start offset when a pause cut was
// skipped (for example because the background decode queue was full).
func (ps *PauseSegmenter) SetPieceStart(offset int) {
	if offset > ps.position {
		offset = ps.position
	}
	if offset < 0 {
		offset = 0
	}
	ps.pieceStart = offset
}

// Push consumes samples in 16 kHz space and returns any absolute sample offsets
// where a completed chunk cleanly ends.
func (ps *PauseSegmenter) Push(samples []float32) []int {
	var cuts []int
	for len(samples) > 0 {
		need := FrameSamples - len(ps.frame)
		if len(samples) < need {
			need = len(samples)
		}
		ps.frame = append(ps.frame, samples[:need]...)
		samples = samples[need:]
		if len(ps.frame) == FrameSamples {
			if cut, ok := ps.completeFrame(); ok {
				cuts = append(cuts, cut)
			}
			ps.frame = ps.frame[:0]
		}
	}
	return cuts
}

func (ps *PauseSegmenter) completeFrame() (int, bool) {
	ps.position += FrameSamples
	if ps.speech.IsSpeech(ps.frame) {
		ps.silentFrames = 0
		ps.heardSpeech = true
		return 0, false
	}
	ps.silentFrames++
	piece := ps.position - ps.pieceStart
	pause := dictationPauseSamples
	if piece >= dictationLongPieceSamples {
		pause = dictationLongPauseSamples
	}
	if !ps.heardSpeech || piece < dictationMinPieceSamples || ps.silentFrames*FrameSamples < pause {
		return 0, false
	}
	cut := ps.position - (ps.silentFrames*FrameSamples)/2
	ps.pieceStart = cut
	ps.silentFrames = 0
	ps.heardSpeech = false
	return cut, true
}

// TrimChunkEdges removes excessive leading and trailing quiet room audio from
// a sealed chunk while keeping natural onset/release margins so Whisper is
// neither clipped mid-phoneme nor biased by long silence.
func TrimChunkEdges(samples []float32) []float32 {
	if len(samples) < FrameSamples {
		return samples
	}
	var sf SpeechFrames
	firstNonQuiet := -1
	lastNonQuiet := 0
	for i := 0; i+FrameSamples <= len(samples); i += FrameSamples {
		lvl := sf.Classify(samples[i : i+FrameSamples])
		if !lvl.Quiet {
			if firstNonQuiet < 0 {
				firstNonQuiet = i
			}
			lastNonQuiet = i + FrameSamples
		}
	}
	if firstNonQuiet < 0 {
		return nil
	}
	start := firstNonQuiet - chunkLeadInSamples
	if start < 0 {
		start = 0
	}
	end := lastNonQuiet + chunkTailSamples
	if end > len(samples) {
		end = len(samples)
	}
	if start >= end {
		return nil
	}
	return samples[start:end]
}

// AsksAtSeam reports whether text ends on a question mark, ignoring trailing
// closing quotes or parentheses. When a pause cut bisected a clause, Whisper
// often emits a trailing "?" before the continuation chunk.
func AsksAtSeam(text string) bool {
	trimmed := strings.TrimSpace(text)
	trimmed = strings.TrimRight(trimmed, `"'”’)]}`)
	return strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "？")
}

// SeamWindows returns half-open index ranges [start, end) of pieces to
// re-decode together as one clip. Only chunks ending in "?" with another piece
// (chunk or non-empty tail) following them trigger seam re-decoding.
func SeamWindows(texts []string, tailFollows bool) [][2]int {
	total := len(texts)
	if tailFollows {
		total++
	}
	asks := func(idx int) bool {
		return idx+1 < total && idx < len(texts) && AsksAtSeam(texts[idx])
	}
	var windows [][2]int
	for i := 0; i < len(texts); {
		if !asks(i) {
			i++
			continue
		}
		last := i + 1
		for asks(last) {
			last++
		}
		windows = append(windows, [2]int{i, last + 1})
		i = last + 1
	}
	return windows
}
