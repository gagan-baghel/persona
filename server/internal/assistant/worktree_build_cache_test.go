//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestWorktreeBuildCacheSettingsAndNodeSync(t *testing.T) {
	ctx := t.Context()
	st := &memStore{}
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, st)
	s.id = "example-manager"
	d := newFleetDevs()
	d.add("server", "Computer")
	s.devs = d

	// Default is off.
	w, view := permissionSettingsRequest(t, s, http.MethodGet, "/api/v1/assistant", s.id, "full", "")
	if w.Code != http.StatusOK || view.WorktreeBuildCache {
		t.Fatalf("default worktree_build_cache: code=%d on=%t body=%s", w.Code, view.WorktreeBuildCache, w.Body.String())
	}
	decodeConfigure := func(raw json.RawMessage) (bool, bool) {
		var p struct {
			WorktreeBuildCache *bool `json:"worktree_build_cache"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.WorktreeBuildCache == nil {
			return false, false
		}
		return *p.WorktreeBuildCache, true
	}
	if call, ok := s.agyNodeConfigureCall(ctx, "server"); !ok {
		t.Fatal("expected agyNodeConfigureCall to return a call")
	} else if got, present := decodeConfigure(call.Params); !present || got {
		t.Fatalf("connect node.configure worktree_build_cache = (%t, %t), want (false, true)", got, present)
	}

	// Prime the node push dedup state at false before toggling worktree_build_cache alone.
	s.syncAgyIdleCompactionToNodes(ctx)
	waitFor(t, "initial node.configure push", func() bool {
		return len(d.callsTo("server", "node.configure")) > 0
	})

	// Stale expected_worktree_build_cache returns 409 configuration_conflict without mutating stored preference.
	w, _ = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full", `{"worktree_build_cache":true,"expected_worktree_build_cache":true}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale expected_worktree_build_cache: got %d, want 409: %s", w.Code, w.Body.String())
	}
	var conflict struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil || conflict.Code != "configuration_conflict" {
		t.Fatalf("unexpected conflict body: %s", w.Body.String())
	}

	// Enable with matching expected_worktree_build_cache=false -> persists, broadcasts assistant_settings, and pushes node.configure.
	f.mu.Lock()
	beforeEvents := len(f.events)
	f.mu.Unlock()
	w, view = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full", `{"worktree_build_cache":true,"expected_worktree_build_cache":false}`)
	if w.Code != http.StatusOK || !view.WorktreeBuildCache {
		t.Fatalf("enable worktree_build_cache: code=%d on=%t body=%s", w.Code, view.WorktreeBuildCache, w.Body.String())
	}
	f.mu.Lock()
	emitted := append([]string(nil), f.events[beforeEvents:]...)
	f.mu.Unlock()
	if !slices.Contains(emitted, string(assistantwire.SettingsChangedEventType)) {
		t.Fatalf("expected %s broadcast after enabling worktree_build_cache, events=%+v", assistantwire.SettingsChangedEventType, emitted)
	}
	waitFor(t, "node.configure worktree_build_cache=true push", func() bool {
		calls := d.callsTo("server", "node.configure")
		if len(calls) == 0 {
			return false
		}
		got, present := decodeConfigure(calls[len(calls)-1])
		return present && got
	})
	if call, ok := s.agyNodeConfigureCall(ctx, "server"); !ok {
		t.Fatal("expected agyNodeConfigureCall after enable")
	} else if got, present := decodeConfigure(call.Params); !present || !got {
		t.Fatalf("connect node.configure after enable = (%t, %t), want (true, true)", got, present)
	}

	// Reload on a fresh Service verifies persistence.
	reloaded := newServiceOn(t, f, st)
	reloaded.id = s.id
	w, view = permissionSettingsRequest(t, reloaded, http.MethodGet, "/api/v1/assistant", s.id, "full", "")
	if w.Code != http.StatusOK || !view.WorktreeBuildCache {
		t.Fatalf("lost worktree_build_cache=true on reload: code=%d on=%t", w.Code, view.WorktreeBuildCache)
	}

	// Disable again -> persists off and pushes worktree_build_cache=false.
	w, view = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full", `{"worktree_build_cache":false,"expected_worktree_build_cache":true}`)
	if w.Code != http.StatusOK || view.WorktreeBuildCache {
		t.Fatalf("disable worktree_build_cache: code=%d on=%t body=%s", w.Code, view.WorktreeBuildCache, w.Body.String())
	}
	waitFor(t, "node.configure worktree_build_cache=false push", func() bool {
		calls := d.callsTo("server", "node.configure")
		if len(calls) == 0 {
			return false
		}
		got, present := decodeConfigure(calls[len(calls)-1])
		return present && !got
	})
}
