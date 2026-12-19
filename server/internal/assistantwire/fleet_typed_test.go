package assistantwire_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// These assignments fail at compile time if a fleet wire field loses its
// named wire type.
var (
	_ wireids.InteractionID                    = assistantwire.FleetApprovalApply{}.InteractionID
	_ wireids.InteractionID                    = assistantwire.FleetApprovalDiscard{}.InteractionID
	_ assistantwire.FleetApprovalDiscardStatus = assistantwire.FleetApprovalDiscard{}.Status
	_ wireids.MachineID                        = assistantwire.FleetSessions{}.MachineID
	_ wireids.MachineID                        = assistantwire.FleetArchived{}.MachineID
	_ assistantwire.FleetResolvedID            = assistantwire.FleetResolved{}.ID
	_ wireids.MachineID                        = assistantwire.FleetSeen{}.MachineID
	_ wireids.SessionID                        = assistantwire.FleetSeen{}.SessionID
	_ wireids.InteractionID                    = assistantwire.FleetInteractionSeen{}.InteractionID
	_ assistantwire.FleetPhase                 = assistantwire.FleetState{}.Phase
	_ assistantwire.FleetLoadID                = assistantwire.FleetLoad{}.ID
	_ assistantwire.FleetItemID                = assistantwire.FleetItem{}.ID
	_ assistantwire.FleetItemKind              = assistantwire.FleetItem{}.Kind
	_ assistantwire.MachineUsageID             = assistantwire.MachineUsage{}.ID
)

func TestFleetEnumClosedSets(t *testing.T) {
	statuses := []assistantwire.FleetApprovalDiscardStatus{
		assistantwire.FleetApprovalDiscardStatusApproved,
		assistantwire.FleetApprovalDiscardStatusCancelled,
		assistantwire.FleetApprovalDiscardStatusCovered,
		assistantwire.FleetApprovalDiscardStatusDenied,
		assistantwire.FleetApprovalDiscardStatusDismissed,
		assistantwire.FleetApprovalDiscardStatusExpired,
		assistantwire.FleetApprovalDiscardStatusFailed,
		assistantwire.FleetApprovalDiscardStatusReplaced,
		assistantwire.FleetApprovalDiscardStatusResolved,
		assistantwire.FleetApprovalDiscardStatusStale,
	}
	if !reflect.DeepEqual(assistantwire.FleetApprovalDiscardStatuses, statuses) {
		t.Fatalf("statuses = %v, want %v", assistantwire.FleetApprovalDiscardStatuses, statuses)
	}
	for _, status := range statuses {
		if !status.Valid() {
			t.Errorf("%q is not Valid", status)
		}
	}
	for _, raw := range []string{"", "DENIED", "future_status"} {
		if assistantwire.FleetApprovalDiscardStatus(raw).Valid() {
			t.Errorf("unknown status %q is Valid", raw)
		}
	}

	phases := []assistantwire.FleetPhase{
		assistantwire.FleetPhaseIdle,
		assistantwire.FleetPhaseNeedsYou,
		assistantwire.FleetPhaseWorking,
		assistantwire.FleetPhaseDone,
	}
	if !reflect.DeepEqual(assistantwire.FleetPhases, phases) {
		t.Fatalf("phases = %v, want %v", assistantwire.FleetPhases, phases)
	}
	for _, phase := range phases {
		if !phase.Valid() {
			t.Errorf("%q is not Valid", phase)
		}
	}
	for _, raw := range []string{"IDLE", "future_phase"} {
		if assistantwire.FleetPhase(raw).Valid() {
			t.Errorf("unknown phase %q is Valid", raw)
		}
	}

	kinds := []assistantwire.FleetItemKind{
		assistantwire.FleetItemKindPermission,
		assistantwire.FleetItemKindPlan,
		assistantwire.FleetItemKindQuestion,
		assistantwire.FleetItemKindScreen,
		assistantwire.FleetItemKindWorking,
		assistantwire.FleetItemKindUnread,
	}
	if !reflect.DeepEqual(assistantwire.FleetItemKinds, kinds) {
		t.Fatalf("kinds = %v, want %v", assistantwire.FleetItemKinds, kinds)
	}
	for _, kind := range kinds {
		if !kind.Valid() {
			t.Errorf("%q is not Valid", kind)
		}
	}
	for _, raw := range []string{"", "PERMISSION", "future_kind"} {
		if assistantwire.FleetItemKind(raw).Valid() {
			t.Errorf("unknown kind %q is Valid", raw)
		}
	}
}

func TestFleetUnknownEnumPassthrough(t *testing.T) {
	discardWire := `{"interaction_id":"ix-unknown","status":"future_status"}`
	var discard assistantwire.FleetApprovalDiscard
	if err := json.Unmarshal([]byte(discardWire), &discard); err != nil {
		t.Fatal(err)
	}
	if string(discard.Status) != "future_status" || discard.Status.Valid() {
		t.Fatalf("discard status = %q, Valid=%v, want preserved unknown value", discard.Status, discard.Status.Valid())
	}
	assertMarshalRoundTrip(t, discardWire, &discard)

	stateWire := `{"phase":"future_phase","needsYou":1,"working":0,"unread":0,"items":[],"details":false}`
	var state assistantwire.FleetState
	if err := json.Unmarshal([]byte(stateWire), &state); err != nil {
		t.Fatal(err)
	}
	if string(state.Phase) != "future_phase" || state.Phase.Valid() {
		t.Fatalf("phase = %q, Valid=%v, want preserved unknown value", state.Phase, state.Phase.Valid())
	}
	assertMarshalRoundTrip(t, stateWire, &state)

	itemWire := `{"id":"machine/session","title":"Title","place":"Place","kind":"future_kind","detail":"Detail"}`
	var item assistantwire.FleetItem
	if err := json.Unmarshal([]byte(itemWire), &item); err != nil {
		t.Fatal(err)
	}
	if string(item.Kind) != "future_kind" || item.Kind.Valid() {
		t.Fatalf("kind = %q, Valid=%v, want preserved unknown value", item.Kind, item.Kind.Valid())
	}
	assertMarshalRoundTrip(t, itemWire, &item)
}

func TestFleetTypedJSONWireBytes(t *testing.T) {
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	allow := true
	cases := []struct {
		name  string
		want  string
		value any
	}{
		{
			name: "approval apply",
			want: `{"interaction_id":"ix-apply","resolution":{"allow":true}}`,
			value: &assistantwire.FleetApprovalApply{
				InteractionID: wireids.InteractionID("ix-apply"),
				Resolution:    proto.Resolution{Allow: &allow},
			},
		},
		{
			name: "approval discard",
			want: `{"interaction_id":"ix-discard","status":"denied"}`,
			value: &assistantwire.FleetApprovalDiscard{
				InteractionID: wireids.InteractionID("ix-discard"),
				Status:        assistantwire.FleetApprovalDiscardStatusDenied,
			},
		},
		{
			name: "sessions",
			want: `{"machine_id":"machine-sessions","sessions":[],"muted":["session-muted"]}`,
			value: &assistantwire.FleetSessions{
				MachineID: wireids.MachineID("machine-sessions"),
				Sessions:  []proto.Session{},
				Muted:     []string{"session-muted"},
			},
		},
		{
			name: "archived",
			want: `{"machine_id":"machine-archived","sessions":[]}`,
			value: &assistantwire.FleetArchived{
				MachineID: wireids.MachineID("machine-archived"),
				Sessions:  []proto.Session{},
			},
		},
		{
			name: "resolved",
			want: `{"id":"ix-resolved","created_at":"2026-01-02T03:04:05Z","answered_by":"assistant"}`,
			value: &assistantwire.FleetResolved{
				ID:         assistantwire.FleetResolvedID("ix-resolved"),
				CreatedAt:  createdAt,
				AnsweredBy: "assistant",
			},
		},
		{
			name: "seen",
			want: `{"machine_id":"machine-seen","session_id":"session-seen"}`,
			value: &assistantwire.FleetSeen{
				MachineID: wireids.MachineID("machine-seen"),
				SessionID: wireids.SessionID("session-seen"),
			},
		},
		{
			name: "interaction seen",
			want: `{"interaction_id":"ix-seen"}`,
			value: &assistantwire.FleetInteractionSeen{
				InteractionID: wireids.InteractionID("ix-seen"),
			},
		},
		{
			name: "state",
			want: `{"phase":"needsYou","needsYou":1,"working":0,"unread":0,"items":[],"details":false}`,
			value: &assistantwire.FleetState{
				Phase:    assistantwire.FleetPhaseNeedsYou,
				NeedsYou: 1,
				Items:    []assistantwire.FleetItem{},
			},
		},
		{
			name: "load",
			want: `{"id":"machine-load","name":"Machine","percent":40}`,
			value: &assistantwire.FleetLoad{
				ID:      assistantwire.FleetLoadID("machine-load"),
				Name:    "Machine",
				Percent: 40,
			},
		},
		{
			name: "item",
			want: `{"id":"machine-item/session-item","title":"Title","place":"Place","kind":"permission","detail":"Detail"}`,
			value: &assistantwire.FleetItem{
				ID:     assistantwire.FleetItemID("machine-item/session-item"),
				Title:  "Title",
				Place:  "Place",
				Kind:   assistantwire.FleetItemKindPermission,
				Detail: "Detail",
			},
		},
		{
			name: "machine usage",
			want: `{"id":"machine-usage","tpm":1,"tokens":2,"load":3}`,
			value: &assistantwire.MachineUsage{
				ID:     assistantwire.MachineUsageID("machine-usage"),
				TPM:    1,
				Tokens: 2,
				Load:   3,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertMarshalRoundTrip(t, tc.want, tc.value)
		})
	}
}

func TestFleetTypedScalarNull(t *testing.T) {
	nullKeepsValue(t, assistantwire.FleetResolvedID("resolved"))
	nullKeepsValue(t, assistantwire.FleetLoadID("load"))
	nullKeepsValue(t, assistantwire.FleetItemID("item"))
	nullKeepsValue(t, assistantwire.MachineUsageID("usage"))
	nullKeepsValue(t, assistantwire.FleetApprovalDiscardStatusDenied)
	nullKeepsValue(t, assistantwire.FleetPhaseNeedsYou)
	nullKeepsValue(t, assistantwire.FleetItemKindPermission)
	nullKeepsValue(t, wireids.InteractionID("interaction"))
	nullKeepsValue(t, wireids.MachineID("machine"))
	nullKeepsValue(t, wireids.SessionID("session"))
}

func assertMarshalRoundTrip(t *testing.T, want string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != want {
		t.Fatalf("marshal = %s, want %s", raw, want)
	}
	decoded := reflect.New(reflect.TypeOf(value).Elem()).Interface()
	if err := json.Unmarshal(raw, decoded); err != nil {
		t.Fatal(err)
	}
	roundTrip, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if string(roundTrip) != want {
		t.Fatalf("round trip = %s, want %s", roundTrip, want)
	}
}

func nullKeepsValue[T ~string](t *testing.T, before T) {
	t.Helper()
	value := before
	if err := json.Unmarshal([]byte("null"), &value); err != nil {
		t.Fatalf("null decode failed: %v", err)
	}
	if value != before {
		t.Fatalf("null changed %q to %q", before, value)
	}
}
