package hub

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The hub's Codex inventory loses the homes the manager's patterns block (devices/codexdirs.go keeps them, under the
// same settings key): a report that still names one, and the inventory handed back on reconnect. The patterns reach
// the node from the manager, not in the hub's part of the connection.
func TestCodexInventoryKeepsBlockedHomesOut(t *testing.T) {
	h := newTestHub(t)
	h.store = &settingsStore{vals: map[string][]byte{}}
	ctx := context.Background()
	const home = "/home/user"
	defaultCodex := "/home/user/.codex"
	ephemeralA := "/home/user/multica_workspaces_1/ws1/issue-10/codex-home"
	ephemeralB := "/home/user/multica_workspaces_2/ws2/issue-11/codex-home"
	workCodex := "/home/user/.codex-work"

	m := newMachine(h, MachineConfig{ID: "box", Name: "Box", CodexHomes: []string{workCodex}})
	m.info.Home = home
	h.byID["box"] = m
	h.machines = []*Machine{m}
	if err := h.store.PutSetting(ctx, codexDirsBlockedKey("box"), []string{"~/multica_workspaces_*/**/codex-home", "~/.codex"}); err != nil {
		t.Fatal(err)
	}

	// A report that still names the blocked homes (an older node's) keeps none of them.
	seed, _ := json.Marshal(proto.CodexConfig{
		LegacyHome: defaultCodex,
		Homes:      []string{defaultCodex, workCodex, ephemeralA, ephemeralB},
		Servers: []proto.CodexServer{
			{ID: "srv-work", Home: workCodex, Endpoint: "unix:///home/user/.codex-work/srv.sock"},
			{ID: "srv-eph", Home: ephemeralA, Endpoint: "unix://" + ephemeralA + "/srv.sock"},
		},
		Joined: map[string]string{
			"c0de-11111111111111111111111111111111": "srv-work",
			"c0de-22222222222222222222222222222222": "srv-eph",
		},
	})
	m.rememberCodexInventory(seed)
	cfg := m.codexConfig(ctx)
	if slices.Contains(cfg.Homes, ephemeralA) || slices.Contains(cfg.Homes, ephemeralB) {
		t.Fatalf("inventory kept blocked homes: %v", cfg.Homes)
	}
	if !slices.Contains(cfg.Homes, defaultCodex) || !slices.Contains(cfg.Homes, workCodex) {
		t.Fatalf("default or work home lost (the default is never blocked): %v", cfg.Homes)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].ID != "srv-work" || len(cfg.Joined) != 1 {
		t.Fatalf("servers/joined not pruned cleanly: servers=%+v joined=%+v", cfg.Servers, cfg.Joined)
	}

	// The inventory handed back on reconnect is the pruned one; the patterns are the manager's to hand.
	reply := h.machineConnected(ctx, m, time.Now())
	if strings.Contains(string(reply.Configure["codex"]), "multica_workspaces") {
		t.Fatalf("machineConnected codex leaked a blocked home: %s", reply.Configure["codex"])
	}
	if b, ok := reply.Configure["codex_dirs_blocked"]; ok {
		t.Fatalf("machineConnected hands codex_dirs_blocked %s: the manager does (devices/codexdirs.go)", b)
	}

	// The routes the manager answers stay full-credentials only.
	data, err := os.ReadFile(filepath.Join("testdata", "route_scopes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"-                    GET /api/v1/machines/{mid}/codex-dirs",
		"-                    PUT /api/v1/machines/{mid}/codex-dirs/blocked",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("route_scopes.txt missing full-credentials-only row %q", want)
		}
	}
}

// persona_settings (the hub's own tool) blocks a Codex home directory on a machine through the manager, whose setting
// it is, only after the phone approves: the manager keeps the pattern and hands it to the node at once, and removes it
// the same way.
func TestSelfSettingsBlocksCodexDirsThroughTheManager(t *testing.T) {
	box := newMeshNode("uid-box", "box", "s1")
	box.resident = true
	mh := startTestHub(t, hubA, "Dev", []MachineConfig{{ID: "box", Name: "Box", Kind: "ssh"}}, []*meshNode{box})
	h := mh.h
	eventually(t, 10*time.Second, "box online", func() bool { m := h.machineByID("box"); return m != nil && m.isOnline() })
	m := h.machineByID("box")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	run := func(args string) string {
		t.Helper()
		done := make(chan string, 1)
		go func() {
			out, err := h.toolPersonaSettings(ctx, assistantwire.AssistantID, m, "s1", json.RawMessage(args), nil)
			if err != nil {
				out = "error: " + err.Error()
			}
			done <- out
		}()
		for ctx.Err() == nil {
			if pending := h.pendingInteractions(); len(pending) == 1 {
				allow := true
				_ = h.resolve(pending[0].ID, proto.Resolution{Allow: &allow})
				break
			}
			select {
			case out := <-done:
				return out
			case <-time.After(5 * time.Millisecond):
			}
		}
		return <-done
	}
	lastBlocked := func() ([]string, int) {
		box.mu.Lock()
		defer box.mu.Unlock()
		if len(box.codexBlocked) == 0 {
			return nil, 0
		}
		return box.codexBlocked[len(box.codexBlocked)-1], len(box.codexBlocked)
	}
	const ephemeral = "/home/user/multica_workspaces_1/w/i/codex-home"
	const pattern = "~/multica_workspaces_*/**/codex-home"

	if out := run(`{"action":"get","key":"agents.blocked_codex_dirs"}`); !strings.Contains(out, ephemeral+" (listed") {
		t.Fatalf("get: %s", out)
	}
	for _, bad := range []string{`~/**`, `relative/path`, `~/`} {
		if out := run(`{"action":"add","key":"agents.blocked_codex_dirs","value":{"machine":"box","pattern":"` + bad + `"}}`); !strings.HasPrefix(out, "error:") {
			t.Fatalf("add accepted bad pattern %q: %s", bad, out)
		}
	}
	_, before := lastBlocked()
	if out := run(`{"action":"add","key":"agents.blocked_codex_dirs","value":{"machine":"box","pattern":"` + pattern + `"}}`); !strings.HasPrefix(out, "Blocked "+pattern+" on box.") {
		t.Fatalf("add: %s", out)
	}
	if got := m.codexDirsState(ctx).Blocked; !slices.Equal(got, []string{pattern}) {
		t.Fatalf("the manager keeps %v", got)
	}
	if got, n := lastBlocked(); n <= before || !slices.Equal(got, []string{pattern}) {
		t.Fatalf("node told %v (%d configures, %d before), want the pattern by the time the add answers", got, n, before)
	}
	if out := run(`{"action":"get","key":"agents.blocked_codex_dirs"}`); !strings.Contains(out, ephemeral+" (blocked") {
		t.Fatalf("get after add: %s", out)
	}
	if out := run(`{"action":"remove","key":"agents.blocked_codex_dirs","id":"box:` + pattern + `"}`); !strings.HasPrefix(out, "Unblocked "+pattern+" on box.") {
		t.Fatalf("remove: %s", out)
	}
	if got := m.codexDirsState(ctx).Blocked; len(got) != 0 {
		t.Fatalf("still blocked: %v", got)
	}
	if got, _ := lastBlocked(); got == nil || len(got) != 0 {
		t.Fatalf("node told %v after remove, want []", got)
	}
}
