//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const (
	recID  = "0f8fad5b-d9cb-469f-a165-70867728950e"
	recID2 = "1a2b3c4d-0000-4000-8000-000000000002"
)

func recUpload(rev int64, start time.Time, complete bool, texts ...string) recordingwire.RecordingUpload {
	u := recordingwire.RecordingUpload{Revision: rev, StartedAt: start, Duration: float64(10 * len(texts)), Language: "zh-CN", Device: "phone", Complete: complete}
	for i, t := range texts {
		u.Segments = append(u.Segments, kbwire.RecordingSegment{Start: float64(10 * i), End: float64(10*i + 9), Text: t})
	}
	return u
}
