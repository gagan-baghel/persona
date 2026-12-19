package meetingsessionwire_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/meetingsessionwire"
)

func TestAttendanceRoleClosedSetAndParse(t *testing.T) {
	t.Parallel()
	if !meetingsessionwire.AttendanceParticipant.Valid() {
		t.Fatal("participant must be valid")
	}
	if !meetingsessionwire.AttendanceListener.Valid() {
		t.Fatal("listener must be valid")
	}
	var zero meetingsessionwire.AttendanceRole
	if zero.Valid() {
		t.Fatal("zero attendance role must be invalid")
	}
	if meetingsessionwire.AttendanceRole("off").Valid() {
		t.Fatal("off is outside the closed participant/listener set")
	}

	cases := map[string]meetingsessionwire.AttendanceRole{
		"participant":  meetingsessionwire.AttendanceParticipant,
		"listener":     meetingsessionwire.AttendanceListener,
		" PARTICIPANT": meetingsessionwire.AttendanceParticipant,
		"Listener":     meetingsessionwire.AttendanceListener,
	}
	for raw, want := range cases {
		got, ok := meetingsessionwire.ParseAttendanceRole(raw)
		if !ok || got != want {
			t.Fatalf("ParseAttendanceRole(%q) = %q, %v; want %q, true", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "off", "notes", "speaker", "unknown"} {
		if _, ok := meetingsessionwire.ParseAttendanceRole(raw); ok {
			t.Fatalf("ParseAttendanceRole(%q) must not resolve", raw)
		}
	}
}

func TestCaptureStateClosedSet(t *testing.T) {
	t.Parallel()
	if !meetingsessionwire.CaptureStateActive.Valid() {
		t.Fatal("active must be valid")
	}
	if !meetingsessionwire.CaptureStateEnded.Valid() {
		t.Fatal("ended must be valid")
	}
	var zero meetingsessionwire.CaptureState
	if zero.Valid() || meetingsessionwire.CaptureState("stopping").Valid() {
		t.Fatal("only active/ended are valid capture states")
	}
}

// TestCaptureProjectionJSONShape locks the projection's wire field names and the omitempty behavior so the hot read
// model stays stable for clients and the Snapshot aggregation.
func TestCaptureProjectionJSONShape(t *testing.T) {
	t.Parallel()
	p := meetingsessionwire.CaptureProjection{
		DomainID:       "rec-1",
		Source:         meetingsessionwire.CaptureSource("meeting-source"),
		ExternalID:     meetingsessionwire.CaptureExternalID("ext-42"),
		Title:          "Design review",
		Attendance:     meetingsessionwire.AttendanceParticipant,
		State:          meetingsessionwire.CaptureStateActive,
		LiveLineCount:  7,
		TopicCount:     2,
		HighlightCount: 3,
		ArtifactCount:  1,
		Revision:       4,
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]any
	if err := json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"domain_id":       "rec-1",
		"source":          "meeting-source",
		"external_id":     "ext-42",
		"title":           "Design review",
		"attendance":      "participant",
		"state":           "active",
		"live_line_count": float64(7),
		"topic_count":     float64(2),
		"highlight_count": float64(3),
		"artifact_count":  float64(1),
		"revision":        float64(4),
	} {
		if got := encoded[key]; got != want {
			t.Fatalf("JSON %s = %v, want %v", key, got, want)
		}
	}

	// A zero projection omits the optional fields but keeps the discriminator and revision.
	zeroRaw, err := json.Marshal(meetingsessionwire.CaptureProjection{DomainID: "rec-2", State: meetingsessionwire.CaptureStateActive})
	if err != nil {
		t.Fatal(err)
	}
	var zeroEncoded map[string]any
	if err := json.Unmarshal(zeroRaw, &zeroEncoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"source", "external_id", "title", "attendance", "live_line_count", "topic_count",
		"highlight_count", "artifact_count", "updated_at"} {
		if _, present := zeroEncoded[key]; present {
			t.Fatalf("zero projection must omit %s", key)
		}
	}
}

func TestSnapshotCarriesAttendanceAndCapture(t *testing.T) {
	t.Parallel()
	snap := meetingsessionwire.Snapshot{
		Key:        meetingsessionwire.SessionKey{Machine: "m", Session: "s"},
		Phase:      meetingsessionwire.PhaseRunning,
		DomainID:   "rec-1",
		Attendance: meetingsessionwire.AttendanceListener,
		Capture:    &meetingsessionwire.CaptureProjection{DomainID: "rec-1", State: meetingsessionwire.CaptureStateActive},
		Revision:   9,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]any
	if err := json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	if encoded["attendance"] != "listener" {
		t.Fatalf("snapshot attendance = %v, want listener", encoded["attendance"])
	}
	capture, ok := encoded["capture"].(map[string]any)
	if !ok || capture["domain_id"] != "rec-1" {
		t.Fatalf("snapshot capture = %#v", encoded["capture"])
	}

	// Without a capture the new fields are omitted.
	plain, err := json.Marshal(meetingsessionwire.Snapshot{Key: snap.Key, Phase: meetingsessionwire.PhaseIdle})
	if err != nil {
		t.Fatal(err)
	}
	var plainEncoded map[string]any
	if err := json.Unmarshal(plain, &plainEncoded); err != nil {
		t.Fatal(err)
	}
	if _, present := plainEncoded["attendance"]; present {
		t.Fatal("zero snapshot attendance must be omitted")
	}
	if _, present := plainEncoded["capture"]; present {
		t.Fatal("nil snapshot capture must be omitted")
	}
}
