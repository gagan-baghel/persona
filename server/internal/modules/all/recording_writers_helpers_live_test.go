//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// attendedUpload is the upload an attending phone sends when the meeting starts: a meeting, no text yet.
func attendedUpload(rev int64, start time.Time, role string) recordingwire.RecordingUpload {
	u := recUpload(rev, start, false)
	u.Kind, u.Attendance = recordingwire.RecordingMeeting, role
	return u
}
