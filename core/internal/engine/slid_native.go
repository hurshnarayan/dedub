package engine

/*
#include <stdint.h>
#include <stdlib.h>

// SLID subset of the pinned sherpa-onnx v2.0.4 platform binding's c-api.h.
// The existing Go binding links the native library. Own the handles here
// because its Compute method does not release the native result.
typedef struct {
  const char *encoder;
  const char *decoder;
  int32_t tail_paddings;
} SherpaOnnxSpokenLanguageIdentificationWhisperConfig;

typedef struct {
  SherpaOnnxSpokenLanguageIdentificationWhisperConfig whisper;
  int32_t num_threads;
  int32_t debug;
  const char *provider;
} SherpaOnnxSpokenLanguageIdentificationConfig;

typedef struct SherpaOnnxSpokenLanguageIdentification SherpaOnnxSpokenLanguageIdentification;
typedef struct SherpaOnnxOfflineStream SherpaOnnxOfflineStream;
typedef struct { const char *lang; } SherpaOnnxSpokenLanguageIdentificationResult;

const SherpaOnnxSpokenLanguageIdentification *SherpaOnnxCreateSpokenLanguageIdentification(
    const SherpaOnnxSpokenLanguageIdentificationConfig *config);
void SherpaOnnxDestroySpokenLanguageIdentification(const SherpaOnnxSpokenLanguageIdentification *slid);
SherpaOnnxOfflineStream *SherpaOnnxSpokenLanguageIdentificationCreateOfflineStream(
    const SherpaOnnxSpokenLanguageIdentification *slid);
void SherpaOnnxDestroyOfflineStream(const SherpaOnnxOfflineStream *stream);
void SherpaOnnxAcceptWaveformOffline(const SherpaOnnxOfflineStream *stream,
    int32_t sample_rate, const float *samples, int32_t n);
const SherpaOnnxSpokenLanguageIdentificationResult *SherpaOnnxSpokenLanguageIdentificationCompute(
    const SherpaOnnxSpokenLanguageIdentification *slid, const SherpaOnnxOfflineStream *stream);
void SherpaOnnxDestroySpokenLanguageIdentificationResult(const SherpaOnnxSpokenLanguageIdentificationResult *result);
*/
import "C"

import "unsafe"

// nativeSLID is owned by Transcriber.slidMu, including stream and result use.
type nativeSLID struct {
	handle *C.SherpaOnnxSpokenLanguageIdentification
}

func newNativeSLID(encoder, decoder string, threads int) *nativeSLID {
	enc := C.CString(encoder)
	dec := C.CString(decoder)
	provider := C.CString("cpu")
	defer C.free(unsafe.Pointer(enc))
	defer C.free(unsafe.Pointer(dec))
	defer C.free(unsafe.Pointer(provider))
	cfg := C.SherpaOnnxSpokenLanguageIdentificationConfig{
		whisper:     C.SherpaOnnxSpokenLanguageIdentificationWhisperConfig{encoder: enc, decoder: dec},
		num_threads: C.int32_t(threads),
		provider:    provider,
	}
	handle := C.SherpaOnnxCreateSpokenLanguageIdentification(&cfg)
	if handle == nil {
		return nil
	}
	return &nativeSLID{handle: handle}
}

func (s *nativeSLID) close() {
	if s == nil || s.handle == nil {
		return
	}
	C.SherpaOnnxDestroySpokenLanguageIdentification(s.handle)
	s.handle = nil
}

func (s *nativeSLID) newStream(samples []float32) *C.SherpaOnnxOfflineStream {
	if s == nil || s.handle == nil || len(samples) == 0 {
		return nil
	}
	stream := C.SherpaOnnxSpokenLanguageIdentificationCreateOfflineStream(s.handle)
	if stream != nil {
		C.SherpaOnnxAcceptWaveformOffline(stream, SampleRate, (*C.float)(&samples[0]), C.int32_t(len(samples)))
	}
	return stream
}

func destroySLIDStream(stream *C.SherpaOnnxOfflineStream) {
	if stream == nil {
		return
	}
	C.SherpaOnnxDestroyOfflineStream(stream)
}

func (s *nativeSLID) compute(stream *C.SherpaOnnxOfflineStream) string {
	if s == nil || s.handle == nil || stream == nil {
		return ""
	}
	result := C.SherpaOnnxSpokenLanguageIdentificationCompute(s.handle, stream)
	if result == nil {
		return ""
	}
	defer C.SherpaOnnxDestroySpokenLanguageIdentificationResult(result)
	return C.GoString(result.lang)
}
