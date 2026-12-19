//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// #19323: the manager keeps one consistent native pin order per computer, whatever its catalog was merged from.
func TestNumberNativePins(t *testing.T) {
	order := func(rows []proto.Workspace, kept map[string]bool) map[string]int {
		numberNativePins(rows, kept)
		got := map[string]int{}
		for _, w := range rows {
			if w.PinOrder != 0 {
				got[w.ID] = w.PinOrder
			}
		}
		return got
	}
	// A current node's numbers stand as they are: numbering again changes nothing.
	current := []proto.Workspace{{ID: "a", PinOrder: 2}, {ID: "b"}, {ID: "c", PinOrder: 1, PinnedAt: "2026-11-15T10:00:00Z"}}
	if got := order(current, nil); !maps.Equal(got, map[string]int{"c": 1, "a": 2}) {
		t.Errorf("a current node's order: %v", got)
	}
	if got := order(current, nil); !maps.Equal(got, map[string]int{"c": 1, "a": 2}) {
		t.Errorf("numbering twice: %v", got)
	}
	// An older node gives Paseo's pins only a time: numbered newest first; an invalid time is no pin.
	legacy := []proto.Workspace{{ID: "old", PinnedAt: "2026-11-15T10:00:00Z"}, {ID: "bad", PinnedAt: "soon"},
		{ID: "new", PinnedAt: "2026-11-16T10:00:00Z"}, {ID: "negative", PinOrder: -3}}
	if got := order(legacy, nil); !maps.Equal(got, map[string]int{"new": 1, "old": 2}) {
		t.Errorf("an older node's pins: %v", got)
	}
	// The rows a failed source kept from the snapshot follow the rows listed now, each keeping its order, without a
	// number twice.
	merged := []proto.Workspace{{ID: "paseo", PinOrder: 1}, {ID: "orca-b", PinOrder: 2}, {ID: "orca-a", PinOrder: 1},
		{ID: "paseo-legacy", PinnedAt: "2026-11-16T10:00:00Z"}}
	got := order(merged, map[string]bool{"orca-a": true, "orca-b": true})
	if want := map[string]int{"paseo": 1, "paseo-legacy": 2, "orca-a": 3, "orca-b": 4}; !maps.Equal(got, want) {
		t.Errorf("kept rows: %v, want %v", got, want)
	}
}

// Orca's pins reach the API, stay while the computer is unreachable (from its snapshot) and while Orca's catalog fails
// (kept rows, after the pins listed now), and clear at the next successful read.
func TestOrcaWorkspacePinsSurviveSnapshotsAndFailures(t *testing.T) {
	store := newMemoryBoardStore()
	d := newBoardDevs()
	var mu sync.Mutex
	orcaFails := false
	orca := []proto.Workspace{
		{ID: "second", Source: "orca", SourceID: "second", Cwd: "/w/second", PinOrder: 1, Available: true},
		{ID: "first", Source: "orca", SourceID: "first", Cwd: "/w/first", PinOrder: 3, Available: true},
		{ID: "plain", Source: "orca", SourceID: "plain", Cwd: "/w/plain", Available: true},
	}
	paseo := proto.Workspace{ID: "paseo", Source: "paseo", SourceID: "paseo", Cwd: "/w/paseo", PinnedAt: "2026-11-16T10:00:00Z",
		PinOrder: 2, Available: true}
	d.add("laptop", func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method != "workspaces.list" {
			return nil, errors.New("unexpected request: " + method)
		}
		mu.Lock()
		defer mu.Unlock()
		if orcaFails {
			only := paseo
			only.PinOrder = 1
			return proto.WorkspacesResponse{Workspaces: []proto.Workspace{only},
				Errors: []proto.WorkspaceSourceError{{Source: "orca", Error: "catalog unavailable"}}}, nil
		}
		return proto.WorkspacesResponse{Workspaces: append(append([]proto.Workspace(nil), orca...), paseo)}, nil
	})
	s, _ := newBoardService(t, store, d)
	read := func(service *Service) map[string]int {
		t.Helper()
		w := discoverBoardCatalog(service)
		var result proto.WorkspacesResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Workspaces) != 4 {
			t.Fatalf("workspace catalog: %d %s", w.Code, w.Body)
		}
		got := map[string]int{}
		for _, row := range result.Workspaces {
			if row.MachineID != "laptop" {
				t.Fatalf("row of another computer: %+v", row)
			}
			got[row.SourceID] = row.PinOrder
		}
		return got
	}
	listed := map[string]int{"second": 1, "paseo": 2, "first": 3, "plain": 0}
	if got := read(s); !maps.Equal(got, listed) {
		t.Fatalf("listed: %v, want %v", got, listed)
	}
	d.setOnline("laptop", false)
	restarted, _ := newBoardService(t, store, d)
	if got := read(restarted); !maps.Equal(got, listed) {
		t.Fatalf("unreachable computer, from its snapshot: %v, want %v", got, listed)
	}
	d.setOnline("laptop", true)
	mu.Lock()
	orcaFails = true
	mu.Unlock()
	if got, want := read(restarted), map[string]int{"paseo": 1, "second": 2, "first": 3, "plain": 0}; !maps.Equal(got, want) {
		t.Fatalf("Orca's catalog failing: %v, want %v", got, want)
	}
	mu.Lock()
	orcaFails = false
	for i := range orca {
		orca[i].PinOrder = 0
	}
	paseo.PinOrder = 1
	mu.Unlock()
	if got, want := read(restarted), map[string]int{"paseo": 1, "second": 0, "first": 0, "plain": 0}; !maps.Equal(got, want) {
		t.Fatalf("unpinned in Orca: %v, want %v", got, want)
	}
}
