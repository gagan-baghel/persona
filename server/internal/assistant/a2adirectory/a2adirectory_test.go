package a2adirectory

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestResolveScopeDefaults(t *testing.T) {
	cases := []struct {
		name        string
		callerSpace string
		requested   string
		want        string
		wantErr     bool
	}{
		{"space caller default closes to space", "qa-notes", "", ScopeSpace, false},
		{"space caller explicit space", "qa-notes", "space", ScopeSpace, false},
		{"main caller default keeps all", "", "", ScopeAll, false},
		{"runtime peer default keeps all", "  ", "", ScopeAll, false},
		{"explicit all from space", "qa-notes", "all", ScopeAll, false},
		{"explicit main", "qa-notes", "main", ScopeMain, false},
		{"unknown rejected", "qa-notes", "everything", "", true},
		{"case and space trimmed", "qa-notes", " All ", ScopeAll, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveScope(tc.callerSpace, tc.requested)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("scope = %q, want %q", got, tc.want)
			}
		})
	}
	if !strings.Contains(ErrInvalidScope.Error(), "scope") {
		t.Fatalf("invalid scope error should name the parameter: %v", ErrInvalidScope)
	}
}

func peer(machine, session, space, title string) assistantwire.A2ASessionPeer {
	return assistantwire.A2ASessionPeer{MachineID: machine, SessionID: session, Title: title, Status: "idle", Space: space}
}

func TestFilterScopeOrderLimit(t *testing.T) {
	peers := []assistantwire.A2ASessionPeer{
		peer("mac", "space-b", "qa-notes", "B"),
		peer("mac", "main-1", "", "Main"),
		peer("box", "peer-1", "", "Peer"),
		peer("mac", "space-a", "qa-notes", "A"),
		peer("mac", "other-space", "qa-other", "Other"),
	}
	kept, total, truncated := Filter(peers, "qa-notes", ScopeSpace, 0)
	if total != 2 || truncated || len(kept) != 2 {
		t.Fatalf("space filter = %d total %d trunc %v", len(kept), total, truncated)
	}
	if kept[0].SessionID != "space-a" || kept[1].SessionID != "space-b" {
		t.Fatalf("deterministic order = %s, %s", kept[0].SessionID, kept[1].SessionID)
	}

	mainOnly, total, _ := Filter(peers, "qa-notes", ScopeMain, 0)
	// Deterministic order is machine id first: box/peer-1 before mac/main-1.
	if total != 2 || mainOnly[0].SessionID != "peer-1" || mainOnly[1].SessionID != "main-1" {
		t.Fatalf("main scope = %+v total %d", mainOnly, total)
	}

	all, total, truncated := Filter(peers, "qa-notes", ScopeAll, 3)
	if total != 5 || !truncated || len(all) != 3 {
		t.Fatalf("all limit = len %d total %d trunc %v", len(all), total, truncated)
	}
	// session_limit above the hard cap is clamped, not honored beyond MaxSessionLimit.
	big := make([]assistantwire.A2ASessionPeer, MaxSessionLimit+50)
	for i := range big {
		big[i] = peer("m", "s", "", "t")
	}
	_, _, trunc := Filter(big, "", ScopeAll, 99999)
	if !trunc {
		t.Fatal("the hard session cap must truncate oversized requests")
	}
}

// The large-directory contract: a large directory of long-titled historical sessions, after the
// default scope/limit and byte cap, serializes well under the budget that used to blow the
// tool output (~85,000 characters).
func TestDefaultResponseStaysUnderByteBudget(t *testing.T) {
	peers := make([]assistantwire.A2ASessionPeer, 250)
	for i := range peers {
		peers[i] = assistantwire.A2ASessionPeer{
			MachineID: "machine-" + string(rune('a'+i%4)),
			SessionID: "historical-session-id-" + strings.Repeat("x", 24) + "-" + strconv.Itoa(i),
			Title:     "A very long historical conversation title with lots of context " + strings.Repeat("y", 120),
			Agent:     "claude",
			Status:    "idle",
			Space:     "",
		}
	}
	kept, total, truncated := Filter(peers, "", ScopeAll, DefaultSessionLimit)
	if total != 250 || !truncated || len(kept) != DefaultSessionLimit {
		t.Fatalf("default limit: kept=%d total=%d trunc=%v", len(kept), total, truncated)
	}
	kept, bytes := CapToBytes(kept, MaxPeerJSONBytes)
	if bytes > MaxPeerJSONBytes {
		t.Fatalf("peer array is %d bytes, over budget %d", bytes, MaxPeerJSONBytes)
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxPeerJSONBytes {
		t.Fatalf("marshaled peers %d bytes over budget", len(raw))
	}
	if len(raw) > 20000 {
		t.Fatalf("default session payload still too large: %d bytes", len(raw))
	}
}

func TestCapToBytesKeepsPrefixAndFits(t *testing.T) {
	peers := make([]assistantwire.A2ASessionPeer, 100)
	for i := range peers {
		peers[i] = peer("m", "s-"+strconv.Itoa(i), "", strings.Repeat("t", 200))
	}
	kept, n := CapToBytes(peers, 2000)
	if n > 2000 {
		t.Fatalf("capped encoding %d > 2000", n)
	}
	if len(kept) == 0 || len(kept) == len(peers) {
		t.Fatalf("cap should trim the prefix: kept %d of %d", len(kept), len(peers))
	}
}

func TestRoundRobinRepresentsEveryOnlineMachine(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	machines := []string{"alpha", "beta", "gamma", "delta", "epsilon", "theta", "zeta"}
	var peers []assistantwire.A2ASessionPeer
	// Front-load >200 sessions across 7 online machines; the alphabetically late machine
	// ("zeta") holds antigravity-desktop sessions that used to be dropped completely.
	counts := []int{80, 70, 25, 20, 15, 10, 5}
	for mi, mid := range machines {
		for i := range counts[mi] {
			agent := "claude"
			status := assistantwire.A2ASessionIdle
			if i%5 == 0 {
				status = assistantwire.A2ASessionWorking
			} else if i%5 == 4 {
				status = assistantwire.A2ASessionDone
			}
			if mid == "zeta" {
				agent = "antigravity-desktop"
			}
			peers = append(peers, assistantwire.A2ASessionPeer{
				MachineID: mid,
				SessionID: mid + "-s-" + strconv.Itoa(i),
				Title:     "Session " + strconv.Itoa(i),
				Agent:     agent,
				Status:    status,
				UpdatedAt: now.Add(time.Duration(i) * time.Minute),
			})
		}
	}
	// Add an offline machine that alphabetically precedes all online machines; it must not
	// displace online machines from the initial rounds.
	for i := range 20 {
		peers = append(peers, assistantwire.A2ASessionPeer{
			MachineID:      "00-offline",
			SessionID:      "off-" + strconv.Itoa(i),
			Title:          "Offline " + strconv.Itoa(i),
			Status:         assistantwire.A2ASessionOffline,
			UpdatedAt:      now.Add(10 * time.Hour),
			MachineOffline: true,
		})
	}

	kept, total, truncated := Select(peers, "", ScopeAll, DefaultSessionLimit, MaxPeerJSONBytes)
	if total != 245 || !truncated {
		t.Fatalf("Select total=%d truncated=%v, want 245 true", total, truncated)
	}
	seen := map[string]int{}
	sawZetaAgy := false
	for _, p := range kept {
		seen[p.MachineID]++
		if p.MachineID == "zeta" && p.Agent == "antigravity-desktop" {
			sawZetaAgy = true
		}
	}
	for _, mid := range machines {
		if seen[mid] == 0 {
			t.Errorf("online machine %q missing from round-robin selection (seen=%v)", mid, seen)
		}
	}
	if !sawZetaAgy {
		t.Fatalf("expected antigravity-desktop session on late machine zeta in %+v", kept)
	}
	if seen["00-offline"] != 0 {
		t.Fatalf("offline machine displaced online sessions: seen=%v", seen)
	}
	// First 7 slots must contain one session from each online machine, and each must pick its
	// highest-priority (working, most recent) session first.
	firstSeven := map[string]bool{}
	for i := range len(machines) {
		p := kept[i]
		firstSeven[p.MachineID] = true
		if p.Status != assistantwire.A2ASessionWorking {
			t.Errorf("round 0 slot %d (%s/%s) status = %q, want working", i, p.MachineID, p.SessionID, p.Status)
		}
	}
	if len(firstSeven) != len(machines) {
		t.Fatalf("first %d entries covered only %d online machines: %v", len(machines), len(firstSeven), firstSeven)
	}
	// Stable and deterministic across repeated calls.
	kept2, _, _ := Select(peers, "", ScopeAll, DefaultSessionLimit, MaxPeerJSONBytes)
	if len(kept2) != len(kept) {
		t.Fatalf("non-deterministic length: %d vs %d", len(kept), len(kept2))
	}
	for i := range kept {
		if kept[i] != kept2[i] {
			t.Fatalf("non-deterministic order at %d: %+v vs %+v", i, kept[i], kept2[i])
		}
	}
}

func TestWithinMachineOrdersActivityAndRecency(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	peers := []assistantwire.A2ASessionPeer{
		{MachineID: "box", SessionID: "s-offline", Status: assistantwire.A2ASessionOffline, UpdatedAt: now.Add(10 * time.Minute)},
		{MachineID: "box", SessionID: "s-done", Status: assistantwire.A2ASessionDone, UpdatedAt: now.Add(9 * time.Minute)},
		{MachineID: "box", SessionID: "s-idle-old", Status: assistantwire.A2ASessionIdle, UpdatedAt: now.Add(1 * time.Minute)},
		{MachineID: "box", SessionID: "s-idle-new", Status: assistantwire.A2ASessionIdle, UpdatedAt: now.Add(5 * time.Minute)},
		{MachineID: "box", SessionID: "s-working-old", Status: assistantwire.A2ASessionWorking, UpdatedAt: now.Add(2 * time.Minute)},
		{MachineID: "box", SessionID: "s-working-new", Status: assistantwire.A2ASessionWorking, UpdatedAt: now.Add(4 * time.Minute)},
	}
	kept, total, truncated := Filter(peers, "", ScopeAll, 0)
	if total != len(peers) || truncated {
		t.Fatalf("total=%d truncated=%v", total, truncated)
	}
	want := []string{"s-working-new", "s-working-old", "s-idle-new", "s-idle-old", "s-done", "s-offline"}
	for i, id := range want {
		if kept[i].SessionID != id {
			t.Fatalf("pos %d = %q, want %q (all=%+v)", i, kept[i].SessionID, id, kept)
		}
	}
}

func TestSelectPropagatesByteCapTruncationAndResponseShapes(t *testing.T) {
	// 25 sessions (< DefaultSessionLimit=50) with long titles exceed MaxPeerJSONBytes (12000).
	peers := make([]assistantwire.A2ASessionPeer, 25)
	for i := range peers {
		peers[i] = assistantwire.A2ASessionPeer{
			MachineID: "node-" + string(rune('a'+i%5)),
			SessionID: "sess-" + strconv.Itoa(i),
			Title:     strings.Repeat("long-title-", 60),
			Status:    assistantwire.A2ASessionIdle,
		}
	}
	kept, total, truncated := Select(peers, "", ScopeAll, DefaultSessionLimit, MaxPeerJSONBytes)
	if total != 25 || !truncated || len(kept) >= 25 {
		t.Fatalf("byte cap must set truncated=true: kept=%d total=%d truncated=%v", len(kept), total, truncated)
	}

	// All truncated shapes (non-presets, presets, catalog_only) carry session_truncated and truncation_hint.
	for _, tc := range []struct {
		name        string
		catalogOnly bool
		presets     bool
	}{
		{"non-presets truncated", false, false},
		{"presets truncated", false, true},
		{"catalog_only truncated", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := SessionsResponse(tc.catalogOnly, tc.presets, ScopeAll, kept, total, len(kept), true, nil, 3)
			raw, err := json.Marshal(resp)
			if err != nil {
				t.Fatal(err)
			}
			var env struct {
				Sessions  []assistantwire.A2ASessionPeer `json:"sessions"`
				Total     int                            `json:"session_total"`
				Returned  int                            `json:"session_returned"`
				Truncated bool                           `json:"session_truncated"`
				Hint      string                         `json:"truncation_hint"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatalf("expected envelope JSON for %s, got %s: %v", tc.name, raw, err)
			}
			if !env.Truncated || env.Total != 25 || !strings.Contains(env.Hint, "machine_id") || !strings.Contains(env.Hint, "session_limit") {
				t.Fatalf("unexpected envelope for %s: %+v", tc.name, env)
			}
		})
	}

	// Non-presets and NOT truncated keeps the bare array shape.
	bare := SessionsResponse(false, false, ScopeAll, kept[:2], 2, 2, false, nil, 3)
	rawBare, err := json.Marshal(bare)
	if err != nil {
		t.Fatal(err)
	}
	var arr []assistantwire.A2ASessionPeer
	if err := json.Unmarshal(rawBare, &arr); err != nil || len(arr) != 2 {
		t.Fatalf("non-truncated non-presets must stay a bare array, got %s (%v)", rawBare, err)
	}
}
