package proto

import (
	"encoding/json"
	"testing"
	"time"
	"unsafe"
)

func TestSessionRoutesCopyOnWriteAndRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 28, 15, 4, 5, 0, time.UTC)
	routes := []SessionRoute{
		{Kind: SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true, Joined: true, LastActive: at},
		{Kind: SessionRouteRuntime, ID: "paseo/paseo-1", Live: true, LastActive: at},
	}

	var base Session
	base.SessionID = "paseo-1"
	if base.Routes() != nil || base.Hierarchy != nil {
		t.Fatalf("empty session unexpectedly allocated routes/hierarchy")
	}

	// Setting routes does not mutate a prior copy.
	copyBefore := base
	base.SetRoutes(routes)
	if copyBefore.Routes() != nil {
		t.Fatalf("prior copy mutated: %+v", copyBefore.Routes())
	}
	if !SameSessionRoutes(base.Routes(), routes) {
		t.Fatalf("Routes = %+v, want %+v", base.Routes(), routes)
	}

	// Mutating the caller's slice does not affect stored routes.
	routes[0].ID = "mutated"
	if base.Routes()[0].ID != "as-1" {
		t.Fatalf("stored routes aliased caller slice: %+v", base.Routes())
	}

	// Clearing routes releases the sparse hierarchy when nothing else is set.
	cleared := base
	cleared.SetRoutes(nil)
	if cleared.Routes() != nil || cleared.Hierarchy != nil {
		t.Fatalf("clearing routes left hierarchy: %+v", cleared.Hierarchy)
	}
	if len(base.Routes()) != 2 {
		t.Fatalf("clearing copy mutated original: %+v", base.Routes())
	}

	// Wire JSON carries top-level "routes" when present and omits it when absent.
	b, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Session
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if !SameSessionRoutes(decoded.Routes(), base.Routes()) {
		t.Fatalf("round-trip Routes = %+v, want %+v", decoded.Routes(), base.Routes())
	}
	bEmpty, err := json.Marshal(cleared)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bEmpty, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["routes"]; ok {
		t.Fatalf("single-route session unexpectedly serialized routes: %s", raw["routes"])
	}

	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(Session{}) > sessionSizeClass-mallocHeader {
		t.Fatalf("Session size %d exceeded %d", unsafe.Sizeof(Session{}), sessionSizeClass-mallocHeader)
	}
}

func TestSessionRouteLeaseCopyOnWriteAndRoundTrip(t *testing.T) {
	pinned := SessionRouteRef{Kind: SessionRouteAppServer, ID: "as-2"}
	lease := &SessionRouteLease{
		Holder:         SessionRouteRef{Kind: SessionRouteAppServer, ID: "as-1"},
		Epoch:          "boot1:3",
		Pinned:         &pinned,
		PinUnavailable: true,
	}

	var base Session
	base.SessionID = "s1"
	copyBefore := base
	base.SetRouteLease(lease)
	if copyBefore.RouteLease() != nil {
		t.Fatalf("prior copy mutated: %+v", copyBefore.RouteLease())
	}
	if !SameSessionRouteLease(base.RouteLease(), lease) {
		t.Fatalf("RouteLease = %+v, want %+v", base.RouteLease(), lease)
	}

	// Mutating caller's struct or nested pointer does not affect stored lease.
	lease.Holder.ID = "mutated"
	pinned.ID = "mutated-pin"
	if base.RouteLease().Holder.ID != "as-1" || base.RouteLease().Pinned.ID != "as-2" {
		t.Fatalf("stored lease aliased caller: %+v", base.RouteLease())
	}

	b, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Session
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if !SameSessionRouteLease(decoded.RouteLease(), base.RouteLease()) {
		t.Fatalf("round-trip RouteLease = %+v, want %+v", decoded.RouteLease(), base.RouteLease())
	}

	cleared := base
	cleared.SetRouteLease(nil)
	if cleared.RouteLease() != nil || cleared.Hierarchy != nil {
		t.Fatalf("clearing lease left hierarchy: %+v", cleared.Hierarchy)
	}
	bEmpty, err := json.Marshal(cleared)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bEmpty, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["route_lease"]; ok {
		t.Fatalf("cleared session unexpectedly serialized route_lease: %s", raw["route_lease"])
	}
}

func TestSessionGoalTurnCopyOnWriteAndRoundTrip(t *testing.T) {
	var base Session
	copyBefore := base
	base.SetGoalTurn(true)
	if copyBefore.GoalTurn() {
		t.Fatal("prior copy mutated")
	}
	b, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["goal_turn"]) != "true" {
		t.Fatalf("goal_turn missing from top-level wire row: %s", b)
	}
	var decoded Session
	if err := json.Unmarshal([]byte(`{"session_id":"s1","goal_turn":true}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.GoalTurn() {
		t.Fatal("top-level goal_turn did not decode")
	}
	cleared := decoded
	cleared.SetGoalTurn(false)
	if cleared.GoalTurn() || cleared.Hierarchy != nil || decoded.GoalTurn() != true {
		t.Fatalf("clear did not use an independent empty hierarchy: %+v", cleared.Hierarchy)
	}
}

func TestSessionExternalTurnCopyOnWriteAndRoundTrip(t *testing.T) {
	var base Session
	base.SessionID = "s1"
	copyBefore := base
	base.SetExternalTurn(true)
	if copyBefore.ExternalTurn() {
		t.Fatal("prior copy mutated")
	}
	if !base.ExternalTurn() {
		t.Fatal("ExternalTurn = false, want true")
	}

	b, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Session
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.ExternalTurn() {
		t.Fatal("round-trip ExternalTurn = false, want true")
	}

	cleared := base
	cleared.SetExternalTurn(false)
	if cleared.ExternalTurn() || cleared.Hierarchy != nil {
		t.Fatalf("clearing external turn left hierarchy: %+v", cleared.Hierarchy)
	}
	bEmpty, err := json.Marshal(cleared)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(bEmpty, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["external_turn"]; ok {
		t.Fatalf("cleared session unexpectedly serialized external_turn: %s", raw["external_turn"])
	}
}
