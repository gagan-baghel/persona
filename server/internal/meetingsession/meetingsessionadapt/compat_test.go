package meetingsessionadapt_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/meetingsession"
	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionadapt"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
)

// legacyTurn is the exact pre-domain meetingTurn JSON shape (server/internal/modules/recording/meeting_turns.go).
type legacyTurn struct {
	MachineID string    `json:"machine_id"`
	SessionID string    `json:"session_id"`
	Recording string    `json:"recording"`
	SentAt    time.Time `json:"sent_at"`
	Started   bool      `json:"started,omitempty"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	Persona   bool      `json:"persona,omitempty"`
}

// legacyJustMe is the exact pre-domain justMeTurn JSON shape.
type legacyJustMe struct {
	MachineID string    `json:"machine_id"`
	SessionID string    `json:"session_id"`
	SentAt    time.Time `json:"sent_at"`
	Started   bool      `json:"started,omitempty"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	Held      bool      `json:"held,omitempty"`
}

// legacyGuest is the exact pre-domain guestConv JSON shape (server/internal/assistant/guest.go).
type legacyGuest struct {
	MachineID      string    `json:"machine_id"`
	Tools          []string  `json:"tools"`
	At             time.Time `json:"at"`
	Kind           string    `json:"kind,omitempty"`
	Recording      string    `json:"recording,omitempty"`
	Handoff        string    `json:"handoff,omitempty"`
	Group          string    `json:"group,omitempty"`
	LarkxDM        string    `json:"larkx_dm,omitempty"`
	RuntimeSession string    `json:"runtime_session,omitempty"`
}

var sampleTime = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
var endTime = sampleTime.Add(3 * time.Minute)

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assertLegacyRoundTrip proves the new frozen record decodes a legacy row and re-emits byte-identical legacy JSON.
func assertLegacyRoundTrip(t *testing.T, legacy, newRecord any) {
	t.Helper()
	original := mustJSON(t, legacy)
	// Legacy bytes decode into the new record.
	if err := json.Unmarshal([]byte(original), newRecord); err != nil {
		t.Fatalf("legacy JSON did not decode into %T: %v", newRecord, err)
	}
	// The new record re-marshals to the same bytes the legacy struct produced.
	if got := mustJSON(t, newRecord); got != original {
		t.Fatalf("new record JSON differs from legacy\n got %s\nwant %s", got, original)
	}
}

func TestTurnRecordMatchesLegacyJSONShape(t *testing.T) {
	legacy := legacyTurn{
		MachineID: "mac-1", SessionID: "sess-1", Recording: "rec-9",
		SentAt: sampleTime, Started: true, EndedAt: endTime, Persona: true,
	}
	var got meetingsessionwire.TurnRecord
	assertLegacyRoundTrip(t, legacy, &got)

	if string(got.MachineID) != "mac-1" || string(got.SessionID) != "sess-1" ||
		string(got.DomainID) != "rec-9" || !got.SentAt.Equal(sampleTime) ||
		!got.Started || !got.EndedAt.Equal(endTime) || !got.Persona {
		t.Fatalf("decoded legacy row mismatch: %+v", got)
	}

	// The domain reference must still travel under the historical "recording" key, never "domain_id".
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(mustJSON(t, got)), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["recording"]; !ok {
		t.Error("turn JSON lost the historical recording key")
	}
	if _, ok := raw["domain_id"]; ok {
		t.Error("turn JSON must not introduce a domain_id key on the persisted record")
	}
}

func TestTurnRecordZeroValuesKeepRequiredKeysAndOmitOptional(t *testing.T) {
	// A brand-new awaiting agent row with no end must still emit machine/session/recording/sent_at and omit
	// started/ended_at/persona, exactly as the old struct did.
	rec := meetingsessionwire.TurnRecord{
		MachineID: "m", SessionID: "s", DomainID: "", SentAt: sampleTime,
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, rec)), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"machine_id", "session_id", "recording", "sent_at"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("required key %q missing from %s", key, mustJSON(t, rec))
		}
	}
	for _, key := range []string{"started", "ended_at", "persona"} {
		if _, ok := raw[key]; ok {
			t.Errorf("optional key %q must be omitted on the zero value", key)
		}
	}
	if raw["recording"] != "" {
		t.Errorf("recording must serialize as empty string, got %v", raw["recording"])
	}
}

func TestJustMeRecordMatchesLegacyJSONShape(t *testing.T) {
	legacy := legacyJustMe{
		MachineID: "mac-1", SessionID: "sess-2", SentAt: sampleTime,
		Started: true, EndedAt: endTime, Held: true,
	}
	var got meetingsessionwire.JustMeRecord
	assertLegacyRoundTrip(t, legacy, &got)
	if string(got.MachineID) != "mac-1" || string(got.SessionID) != "sess-2" ||
		!got.Started || !got.EndedAt.Equal(endTime) || !got.Held {
		t.Fatalf("legacy just-me row mismatch: %+v", got)
	}
}

func TestGuestRecordMatchesLegacyJSONShape(t *testing.T) {
	legacy := legacyGuest{
		MachineID: "mac-1", Tools: []string{"tools.mcp", "meeting.read"}, At: sampleTime,
		Kind: "meeting", Recording: "rec-7", Handoff: "h-1", Group: "g-1",
		LarkxDM: "dm-1", RuntimeSession: "rt-1",
	}
	var got meetingsessionwire.GuestRecord
	assertLegacyRoundTrip(t, legacy, &got)
	if string(got.MachineID) != "mac-1" || len(got.Tools) != 2 || got.Kind != "meeting" ||
		string(got.DomainID) != "rec-7" || got.Handoff != "h-1" || got.Group != "g-1" ||
		got.LarkxDM != "dm-1" || got.RuntimeSession != "rt-1" || !got.At.Equal(sampleTime) {
		t.Fatalf("legacy guest row mismatch: %+v", got)
	}

	// Tools has no omitempty in the legacy struct, so a nil tools list must serialize as null and stay present.
	empty := meetingsessionwire.GuestRecord{MachineID: "m", At: sampleTime}
	var raw map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, empty)), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["tools"]; !ok {
		t.Errorf("tools key must always be present (no omitempty): %s", mustJSON(t, empty))
	}
}

// TestForensicLegacyMapSamples decodes full map values exactly as the settings store hands them to the book:
// a map keyed by "machine/session" whose values are the historical rows.
func TestForensicLegacyMapSamples(t *testing.T) {
	turnMapJSON := `{
		"mac-1/sess-1": {"machine_id":"mac-1","session_id":"sess-1","recording":"rec-1",
			"sent_at":"2026-12-18T11:50:00Z","started":true,"ended_at":"2026-12-18T12:00:00Z","persona":false},
		"mac-1/sess-2": {"machine_id":"mac-1","session_id":"sess-2","recording":"",
			"sent_at":"2026-12-18T11:59:00Z"}
	}`
	var turns map[string]*meetingsessionwire.TurnRecord
	if err := json.Unmarshal([]byte(turnMapJSON), &turns); err != nil {
		t.Fatal(err)
	}
	ended := domaintest.Ok(t, meetingsessionadapt.TurnFromRecord(*turns["mac-1/sess-1"]))
	if !ended.HasStarted() || !ended.HasEnded() || ended.IsPersona() {
		t.Fatalf("forensic ended agent turn wrong: started=%v ended=%v persona=%v",
			ended.HasStarted(), ended.HasEnded(), ended.IsPersona())
	}
	awaiting := domaintest.Ok(t, meetingsessionadapt.TurnFromRecord(*turns["mac-1/sess-2"]))
	if !awaiting.AwaitingStart() || awaiting.HasEnded() {
		t.Fatal("empty-recording awaiting row must reconstruct cleanly")
	}
	if rec := meetingsessionadapt.TurnToRecord(awaiting); string(rec.DomainID) != "" {
		t.Fatalf("empty recording link round trip = %q, want empty", rec.DomainID)
	}

	justMeMapJSON := `{
		"mac-1/sess-3": {"machine_id":"mac-1","session_id":"sess-3",
			"sent_at":"2026-12-18T11:58:00Z","started":true,"ended_at":"2026-12-18T12:00:30Z","held":true}
	}`
	var justMes map[string]*meetingsessionwire.JustMeRecord
	if err := json.Unmarshal([]byte(justMeMapJSON), &justMes); err != nil {
		t.Fatal(err)
	}
	jm := domaintest.Ok(t, meetingsessionadapt.JustMeFromRecord(*justMes["mac-1/sess-3"]))
	if !jm.HasStarted() || !jm.HasEnded() || !jm.IsHeld() {
		t.Fatalf("forensic held just-me row wrong: %+v", justMes["mac-1/sess-3"])
	}

	guestMapJSON := `{
		"room-9": {"machine_id":"mac-1","tools":["a"],"at":"2026-12-17T12:00:00Z",
			"kind":"meeting","recording":"rec-9","runtime_session":"rt-9"}
	}`
	var guests map[string]*meetingsessionwire.GuestRecord
	if err := json.Unmarshal([]byte(guestMapJSON), &guests); err != nil {
		t.Fatal(err)
	}
	if g := guests["room-9"]; g.Kind != meetingsessionwire.GuestKindMeeting || string(g.DomainID) != "rec-9" {
		t.Fatalf("forensic room guest wrong: %+v", g)
	}
}

func TestTurnAdapterRoundTripPreservesState(t *testing.T) {
	ref := domaintest.Ok(t, meetingsession.ParseRef("mac", "sess"))
	domain := domaintest.Ok(t, meetingsession.ParseDomainID("rec"))
	turn := meetingsession.NewTurn(ref, domain, instant.At(sampleTime), meetingsession.AudiencePersona()).
		MarkStarted().
		EndAt(instant.At(endTime))

	rec := meetingsessionadapt.TurnToRecord(turn)
	back := domaintest.Ok(t, meetingsessionadapt.TurnFromRecord(rec))
	if back.IsOpen() || !back.HasStarted() || !back.HasEnded() || !back.IsPersona() {
		t.Fatal("round trip lost started/ended/persona or the end")
	}
	if got := meetingsessionadapt.TurnToRecord(back); got != rec {
		t.Fatalf("double round trip differs:\n got %+v\nwant %+v", got, rec)
	}
}

func TestJustMeAdapterRoundTripPreservesHold(t *testing.T) {
	ref := domaintest.Ok(t, meetingsession.ParseRef("mac", "sess"))
	j := meetingsession.NewJustMe(ref, instant.At(sampleTime)).
		MarkStarted().
		EndAt(instant.At(endTime), meetingsession.HoldHeld())
	rec := meetingsessionadapt.JustMeToRecord(j)
	back := domaintest.Ok(t, meetingsessionadapt.JustMeFromRecord(rec))
	if !back.HasStarted() || !back.HasEnded() || !back.IsHeld() {
		t.Fatal("round trip lost started/ended/hold")
	}
	if got := meetingsessionadapt.JustMeToRecord(back); got != rec {
		t.Fatalf("double round trip differs:\n got %+v\nwant %+v", got, rec)
	}
}

func TestAdapterRejectsRowsWithoutIDs(t *testing.T) {
	bad := meetingsessionwire.TurnRecord{SessionID: "s", SentAt: sampleTime}
	if got := domaintest.Fails(t, meetingsessionadapt.TurnFromRecord(bad)); got != "invalid meetingsession.machine.empty machine" {
		t.Errorf("machine-only error = %q", got)
	}
	badJustMe := meetingsessionwire.JustMeRecord{MachineID: "m", SentAt: sampleTime}
	if got := domaintest.Fails(t, meetingsessionadapt.JustMeFromRecord(badJustMe)); got != "invalid meetingsession.session.empty session" {
		t.Errorf("session-only error = %q", got)
	}
}
