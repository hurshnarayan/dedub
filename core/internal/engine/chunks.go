package engine

import (
	"math"
	"sort"
	"strings"
)

const (
	// One bound for all final routes because they can fall back to Whisper or
	// Qwen. This leaves room for their padding and decoder context.
	maxOfflineSeconds = 20
	maxOfflineSamples = maxOfflineSeconds * SampleRate

	dictationMinPieceSamples  = 5 * SampleRate
	dictationPauseSamples     = SampleRate * 500 / 1000
	dictationLongPieceSamples = 14 * SampleRate
	dictationLongPauseSamples = SampleRate * 350 / 1000
	dictationMaxPieceSamples  = maxOfflineSamples
	dictationMaxPauseSamples  = SampleRate * 160 / 1000

	chunkLeadInSamples = SampleRate * 250 / 1000
	chunkTailSamples   = SampleRate * 250 / 1000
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
	quietestAt   int
	quietestDB   float64
}

// NewDictationSegmenter constructs a pause segmenter tuned for dictation.
// The preferred pause shortens as a piece grows. If no suitable pause arrives,
// the segmenter chooses a low-energy frame just before the decoder limit.
func NewDictationSegmenter() *PauseSegmenter {
	return &PauseSegmenter{
		frame: make([]float32, 0, FrameSamples),
	}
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
	piece := ps.position - ps.pieceStart
	if ps.speech.IsSpeech(ps.frame) {
		ps.silentFrames = 0
		ps.heardSpeech = true
	} else {
		ps.silentFrames++
	}
	pause := dictationPauseSamples
	if piece >= dictationMaxPieceSamples {
		pause = dictationMaxPauseSamples
	} else if piece >= dictationLongPieceSamples {
		pause = dictationLongPauseSamples
	}
	limit := ps.pieceStart + maxOfflineSamples
	if ps.heardSpeech && piece >= dictationMinPieceSamples && ps.silentFrames*FrameSamples >= pause {
		return ps.cut(min(limit, ps.position-ps.silentFrames*FrameSamples/2)), true
	}
	if ps.heardSpeech && piece >= maxOfflineSamples-3*SampleRate/4 {
		level := LevelDB(ps.frame)
		if ps.quietestAt == 0 || level <= ps.quietestDB {
			ps.quietestAt = min(limit, ps.position-FrameSamples/2)
			ps.quietestDB = level
		}
	}
	if ps.position >= limit {
		if ps.quietestAt != 0 {
			return ps.cut(ps.quietestAt), true
		}
		return ps.cut(limit), true
	}
	return 0, false
}

func (ps *PauseSegmenter) cut(cut int) int {
	ps.pieceStart = cut
	ps.silentFrames = 0
	ps.heardSpeech = false
	ps.quietestAt = 0
	return cut
}

// queuedTailPieces reuses pause cuts that were made while the worker was full.
// The caller owns the waveform and the ordered, absolute cut offsets.
func queuedTailPieces(samples []float32, start int, cuts []int) [][]float32 {
	pieces := make([][]float32, 0, len(cuts)+1)
	for _, cut := range cuts {
		pieces = append(pieces, samples[start:cut])
		start = cut
	}
	if start < len(samples) {
		pieces = append(pieces, samples[start:])
	}
	return pieces
}

func computeQuietFrameThreshold(samples []float32) ([]float64, float64) {
	nFrames := len(samples) / FrameSamples
	if nFrames == 0 {
		return nil, -52.0
	}
	rmsDB := make([]float64, nFrames)
	for f := 0; f < nFrames; f++ {
		var e float64
		off := f * FrameSamples
		for i := 0; i < FrameSamples; i++ {
			v := float64(samples[off+i])
			e += v * v
		}
		e /= float64(FrameSamples)
		if e < 1e-12 {
			e = 1e-12
		}
		rmsDB[f] = 10 * math.Log10(e)
	}
	sorted := append([]float64(nil), rmsDB...)
	sort.Float64s(sorted)
	floor := sorted[int(float64(len(sorted))*0.03)]
	quietThresh := floor + 10.0
	if quietThresh < -52.0 {
		quietThresh = -52.0
	}
	if quietThresh > -32.0 {
		quietThresh = -32.0
	}
	return rmsDB, quietThresh
}

// SplitAtQuietMidpoints splits long waveforms (> maxSec) at the longest
// quiet frame valleys near targetSec without clipping onset or offset phonemes.
func SplitAtQuietMidpoints(samples []float32, maxSec, targetSec float64) [][]float32 {
	maxSamp := int(maxSec * float64(SampleRate))
	if len(samples) <= maxSamp || maxSamp <= 0 {
		return [][]float32{samples}
	}
	targetSamp := int(targetSec * float64(SampleRate))
	minSamp := 4 * SampleRate

	rmsDB, quietThresh := computeQuietFrameThreshold(samples)
	nFrames := len(rmsDB)
	if nFrames == 0 {
		return [][]float32{samples}
	}

	findQuiet := func(loF, hiF int) (int, int) {
		bMid, bRun := -1, 0
		run := 0
		for f := loF; f <= hiF && f < nFrames; f++ {
			if rmsDB[f] <= quietThresh {
				run++
				if run > bRun {
					bRun = run
					bMid = (f - run/2) * FrameSamples
				}
			} else {
				run = 0
			}
		}
		return bMid, bRun
	}

	var chunks [][]float32
	start := 0
	for len(samples)-start > maxSamp {
		bestMid, bestRun := findQuiet((start+targetSamp)/FrameSamples, (start+maxSamp)/FrameSamples)
		if bestRun < 8 {
			bestMid, _ = findQuiet((start+minSamp)/FrameSamples, (start+maxSamp)/FrameSamples)
		}
		if bestMid <= start+minSamp {
			// Fall back to the single quietest 20ms frame inside [start+target, start+max].
			quietestF := (start + maxSamp) / FrameSamples
			minDB := 0.0
			for f := (start + targetSamp) / FrameSamples; f <= (start+maxSamp)/FrameSamples && f < nFrames; f++ {
				if rmsDB[f] < minDB {
					minDB = rmsDB[f]
					quietestF = f
				}
			}
			bestMid = quietestF * FrameSamples
			if bestMid <= start+minSamp {
				bestMid = start + maxSamp
			}
		}
		chunks = append(chunks, samples[start:bestMid])
		start = bestMid
	}
	if start < len(samples) {
		chunks = append(chunks, samples[start:])
	}
	return chunks
}

// FindBestPauseSplit locates the longest quiet pause inside
// [minMarginSamples, len(samples)-minMarginSamples] of at least 120ms so mixed-language
// chunks can be split cleanly between utterances without clipping speech.
func FindBestPauseSplit(samples []float32, minMarginSamples int) (int, bool) {
	if len(samples) <= minMarginSamples*2+FrameSamples*6 {
		return 0, false
	}
	rmsDB, quietThresh := computeQuietFrameThreshold(samples)
	nFrames := len(rmsDB)
	if nFrames == 0 {
		return 0, false
	}

	loF := minMarginSamples / FrameSamples
	hiF := (len(samples) - minMarginSamples) / FrameSamples
	if hiF >= nFrames {
		hiF = nFrames - 1
	}
	bestMid, bestRun := -1, 0
	run := 0
	for f := loF; f <= hiF; f++ {
		if rmsDB[f] <= quietThresh {
			run++
			if run > bestRun {
				bestRun = run
				bestMid = (f - run/2) * FrameSamples
			}
		} else {
			run = 0
		}
	}
	// Require at least 6 quiet 20ms frames (120ms) to avoid mid-word splits.
	if bestRun < 6 || bestMid <= minMarginSamples || bestMid >= len(samples)-minMarginSamples {
		return 0, false
	}
	return bestMid, true
}

// SplitAtPauses splits samples longer than maxClauseSamples at quiet pauses of
// at least minPauseFrames (20ms frames) while keeping every resulting clause at
// least minPieceSamples long (falling back to SplitAtQuietMidpoints if needed).
func SplitAtPauses(samples []float32, minPieceSamples, minPauseFrames, maxClauseSamples int) [][]float32 {
	if len(samples) <= maxClauseSamples || minPieceSamples <= 0 || minPauseFrames <= 0 {
		return [][]float32{samples}
	}
	rmsDB, quietThresh := computeQuietFrameThreshold(samples)
	nFrames := len(rmsDB)
	if nFrames == 0 {
		return [][]float32{samples}
	}
	var cuts []int
	lastCut := 0
	run := 0
	for f := 0; f < nFrames; f++ {
		if rmsDB[f] <= quietThresh {
			run++
			continue
		}
		if run >= minPauseFrames {
			mid := (f - run/2) * FrameSamples
			if mid-lastCut >= minPieceSamples && len(samples)-mid >= minPieceSamples {
				cuts = append(cuts, mid)
				lastCut = mid
			}
		}
		run = 0
	}
	if len(cuts) == 0 {
		return SplitAtQuietMidpoints(samples, float64(maxClauseSamples)/float64(SampleRate), 10)
	}
	var out [][]float32
	start := 0
	for _, cut := range cuts {
		piece := samples[start:cut]
		if len(piece) > maxOfflineSamples {
			out = append(out, SplitAtQuietMidpoints(piece, maxOfflineSeconds, 14)...)
		} else {
			out = append(out, piece)
		}
		start = cut
	}
	if start < len(samples) {
		tail := samples[start:]
		if len(tail) > maxOfflineSamples {
			out = append(out, SplitAtQuietMidpoints(tail, maxOfflineSeconds, 14)...)
		} else {
			out = append(out, tail)
		}
	}
	return out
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
