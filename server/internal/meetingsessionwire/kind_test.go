package meetingsessionwire_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/meetingsessionwire"
)

// TestGuestKindKeepsHistoricalJSONValues locks the assistant.guests "kind" strings to their historical bytes. The
// named type must marshal and unmarshal exactly like the old plain string field.
func TestGuestKindKeepsHistoricalJSONValues(t *testing.T) {
	cases := []struct {
		name string
		kind meetingsessionwire.GuestKind
		want any // the JSON "kind" value; nil means the field must be omitted
	}{
		{name: "plain zero", kind: meetingsessionwire.GuestKindPlain, want: nil},
		{name: "meeting", kind: meetingsessionwire.GuestKindMeeting, want: "meeting"},
		{name: "bot_handoff", kind: meetingsessionwire.GuestKindBotHandoff, want: "bot_handoff"},
		{name: "bot_group", kind: meetingsessionwire.GuestKindBotGroup, want: "bot_group"},
		{name: "larkx_dm", kind: meetingsessionwire.GuestKindLarkXDM, want: "larkx_dm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := meetingsessionwire.GuestRecord{Kind: tc.kind}
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			var encoded map[string]any
			if err := json.Unmarshal(raw, &encoded); err != nil {
				t.Fatal(err)
			}
			got, present := encoded["kind"]
			if tc.want == nil {
				if present {
					t.Fatalf("zero plain kind must be omitted by omitempty, got %v", got)
				}
				return
			}
			if !present || got != tc.want {
				t.Fatalf("kind JSON = %v (present=%v), want %v", got, present, tc.want)
			}

			// And the literal decodes back into the named constant.
			var back meetingsessionwire.GuestRecord
			if err := json.Unmarshal([]byte(`{"kind":"`+tc.want.(string)+`"}`), &back); err != nil {
				t.Fatal(err)
			}
			if back.Kind != tc.kind {
				t.Fatalf("decoded kind = %q, want %q", back.Kind, tc.kind)
			}
		})
	}
}

// TestGuestKindPreservesUnknownValuesOpaquely confirms a kind written by a newer peer is carried as the named string
// and re-emitted unchanged, so the persisted guest map round-trips even for a value this build does not enumerate.
func TestGuestKindPreservesUnknownValuesOpaquely(t *testing.T) {
	const newer = "some_future_guest_kind"
	var rec meetingsessionwire.GuestRecord
	if err := json.Unmarshal([]byte(`{"kind":"`+newer+`"}`), &rec); err != nil {
		t.Fatal(err)
	}
	if string(rec.Kind) != newer {
		t.Fatalf("unknown kind decoded as %q, want %q", rec.Kind, newer)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]any
	if err := json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	if encoded["kind"] != newer {
		t.Fatalf("unknown kind re-encoded as %v, want %q", encoded["kind"], newer)
	}
}

// TestRoomKindMeetingJSON locks the room read-model kind to the same historical "meeting" literal.
func TestRoomKindMeetingJSON(t *testing.T) {
	room := meetingsessionwire.RoomBinding{Kind: meetingsessionwire.RoomKindMeeting}
	raw, err := json.Marshal(room)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]any
	if err := json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	if encoded["kind"] != "meeting" {
		t.Fatalf("room kind JSON = %v, want \"meeting\"", encoded["kind"])
	}

	var zero meetingsessionwire.RoomBinding
	rawZero, err := json.Marshal(zero)
	if err != nil {
		t.Fatal(err)
	}
	var zeroEncoded map[string]any
	if err := json.Unmarshal(rawZero, &zeroEncoded); err != nil {
		t.Fatal(err)
	}
	if _, present := zeroEncoded["kind"]; present {
		t.Fatal("zero RoomKind must be omitted by omitempty")
	}
}
