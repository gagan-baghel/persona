package recordingwire

import (
	"math"
	"strconv"
	"strings"
)

// AudioGapsTo is where a recording's gaps end: its end rounded to a sample once known, else the end of the latest
// audio held during the meeting.
func AudioGapsTo(held [][2]float64, end float64) float64 {
	if end > 0 {
		if math.IsInf(end, 0) || end >= float64(MaxAudioSeconds) {
			return float64(MaxAudioSeconds)
		}
		return SampleAt(AtSample(end))
	}
	if n := len(held); n > 0 {
		return held[n-1][1]
	}
	return 0
}

// CheckedAudioSample converts a recording timestamp in seconds to a sample index without overflowing int64. Finite
// timestamps past the supported day clamp just past AudioMost so writes report audio_full and reads EOF consistently.
func CheckedAudioSample(at float64) (int64, bool) {
	if math.IsNaN(at) || math.IsInf(at, 0) || at < 0 {
		return -1, false
	}
	if at >= float64(MaxAudioSeconds+1) {
		return int64(MaxAudioSeconds)*AudioRate + 1, true
	}
	return AtSample(at), true
}

// AudioChunkName is the PCM chunk file beginning at sample from.
func AudioChunkName(from int64) string { return strconv.FormatInt(from, 10) + ".pcm" }

// AudioChunkFrom is the first sample encoded in a PCM chunk file name.
func AudioChunkFrom(name string) (int64, bool) {
	digits, ok := strings.CutSuffix(name, ".pcm")
	if !ok || digits == "" || strings.TrimLeft(digits, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	return n, err == nil && AudioChunkName(n) == name
}

// SpeakerTimelineSupported reports whether the generic speaker layer accepts a recording: hub-transcribed meetings
// and all-day recordings, whose transcript usually comes from the phone.
func SpeakerTimelineSupported(r *Recording) bool {
	return r != nil && (r.Kind == RecordingDay || (r.IsMeeting() && r.HubTranscribed()))
}
