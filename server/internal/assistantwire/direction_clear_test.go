package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDirectionClearWireShape(t *testing.T) {
	var state DirectionClearTurn
	if err := json.Unmarshal([]byte(`{"status":"working","turn_id":"turn","expires_at":"2026-12-02T12:00:00.123456Z"}`), &state); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 12, 0, 0, 123456000, time.UTC)
	if !state.Status.Valid() || state.Status != DirectionClearTurnWorking || state.TurnID != "turn" || !state.ExpiresAt.Equal(at) {
		t.Fatalf("Node observation changed: %+v", state)
	}
	floor := 0
	result := DirectionClearResponse{OperationID: "operation", Phase: DirectionClearAccepted, ClearFloorAt: at, ClearFloorSeq: &floor}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"operation_id":"operation","phase":"accepted","clear_floor_at":"2026-12-02T12:00:00.123456Z","clear_floor_seq":0}`
	if string(raw) != want {
		t.Fatalf("clear receipt: %s, want %s", raw, want)
	}
	raw, err = json.Marshal(DirectionClearResponse{OperationID: "operation", State: &DirectionClearTurn{Status: DirectionClearTurnUnknown}})
	if err != nil || strings.Contains(string(raw), "expires_at") || strings.Contains(string(raw), "clear_floor_at") || strings.Contains(string(raw), "phase") {
		t.Fatalf("absent state and timestamps must remain omitted: %s (%v)", raw, err)
	}
	if DirectionClearTurnStatus("new-node-status").Valid() || DirectionClearPhase("new-switch-phase").Valid() {
		t.Fatal("unknown values passed enum validation")
	}
}
