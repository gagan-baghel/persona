package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// homeAnswer is what the fake node answers panes.home with.
var homeAnswer = map[string]any{"pane": "w3:p1", "terminal": "pane:w3:p1", "tab_id": "w3:t1"}

// homeShellNode is a term node whose machine announces caps, answering panes.home with homeAnswer.
func homeShellNode(t *testing.T, caps ...string) *termNode {
	t.Helper()
	tn := newTermNode(t)
	tn.mu.Lock()
	tn.answers = map[string]any{nodeproto.MethodPanesHome: homeAnswer}
	tn.mu.Unlock()
	m := tn.where
	m.mu.Lock()
	m.info.Version, m.info.Protocol, m.info.Capabilities = "b1", 1, caps
	m.mu.Unlock()
	return tn
}

// postShell posts body to POST /machines/m1/panes as a full device and answers the status and body.
func postShell(h *Hub, m *Machine, body string) (int, map[string]any) {
	r := httptest.NewRequest("POST", "/api/v1/machines/m1/panes", strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleFull, ID: "dev"}))
	w := httptest.NewRecorder()
	h.newShell(w, r, m)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// sentTo is the params the fake node got for its last call of method, decoded.
func sentTo(t *testing.T, tn *termNode, method string) map[string]any {
	t.Helper()
	tn.mu.Lock()
	raw := tn.args[method]
	tn.mu.Unlock()
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("%s params %q: %v", method, raw, err)
	}
	return got
}

// home (#24420) goes to the node's panes.home with exactly reuse and cwd: whatever else the body names stays at the
// hub. It names no workspace, so workspace_id or new_space with it is a 400; a node without pane_home_space, or without
// pane_cwd for a folder, gets 409 node_outdated; neither reaches the node. A request without home is panes.new's as
// before.
func TestNewShellHomeIsGatedAndPassesOnlyReuseAndCwd(t *testing.T) {
	tn := homeShellNode(t, nodeproto.PaneCwd, nodeproto.PaneNewSpace, nodeproto.PaneHomeSpace)
	h, m := tn.hub, tn.where
	for _, body := range []string{
		`{"home":true,"workspace_id":"w1"}`, `{"home":true,"new_space":true}`,
		`{"home":true,"reuse":true,"workspace_id":"w1","cwd":"~"}`, `{"home":true,"new_space":true,"cwd":"~","kind":"herdr"}`,
		`{"home":"yes"}`,
	} {
		if code, out := postShell(h, m, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v, want 400", body, code, out)
		}
	}
	if got := tn.await(t, 0); len(got) != 0 {
		t.Fatalf("the node heard of a refused request: %q", got)
	}

	for i, tc := range []struct {
		body string
		want map[string]any
	}{
		{`{"home":true}`, map[string]any{"reuse": false, "cwd": ""}},
		{`{"home":true,"reuse":true,"kind":"herdr"}`, map[string]any{"reuse": true, "cwd": ""}},
		{`{"home":true,"cwd":"~/proj","command":"rm -rf ~","label":"x","focus":true}`, map[string]any{"reuse": false, "cwd": "~/proj"}},
	} {
		code, out := postShell(h, m, tc.body)
		if code != http.StatusOK || !reflect.DeepEqual(out, homeAnswer) {
			t.Fatalf("%s: %d %v", tc.body, code, out)
		}
		if got := tn.await(t, i+1); got[i] != nodeproto.MethodPanesHome {
			t.Fatalf("%s: node log %q", tc.body, got)
		}
		if got := sentTo(t, tn, nodeproto.MethodPanesHome); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: the node got %v, want exactly %v", tc.body, got, tc.want)
		}
	}

	// Without home: panes.new with the body it always had; reuse is not passed on.
	if code, _ := postShell(h, m, `{"workspace_id":"w1","reuse":true}`); code != http.StatusOK {
		t.Fatalf("panes.new: %d", code)
	}
	if got := tn.await(t, 4); got[3] != "panes.new" {
		t.Fatalf("node log %q", got)
	}
	if got := sentTo(t, tn, "panes.new"); !reflect.DeepEqual(got, map[string]any{"kind": "", "workspace_id": "w1"}) {
		t.Errorf("panes.new got %v", got)
	}

	for _, tc := range []struct {
		caps []string
		body string
	}{
		{[]string{nodeproto.PaneCwd, nodeproto.PaneNewSpace}, `{"home":true,"reuse":true}`}, // before the home space
		{[]string{nodeproto.PaneHomeSpace}, `{"home":true,"cwd":"~/proj"}`},                 // a folder needs pane_cwd too
		{nil, `{"home":true}`},
	} {
		m.mu.Lock()
		m.info.Capabilities = tc.caps
		m.mu.Unlock()
		if code, out := postShell(h, m, tc.body); code != http.StatusConflict || out["code"] != proto.CodeNodeOutdated {
			t.Errorf("%v %s: %d %v, want 409 %s", tc.caps, tc.body, code, out, proto.CodeNodeOutdated)
		}
	}
	m.mu.Lock()
	m.info.Protocol, m.info.Capabilities = 0, nil // a node from before the handshake
	m.mu.Unlock()
	if code, _ := postShell(h, m, `{"home":true}`); code != http.StatusConflict {
		t.Errorf("a node from before the handshake: %d, want 409", code)
	}
	if got := tn.await(t, 4); len(got) != 4 {
		t.Fatalf("the node heard of a refused request: %q", got)
	}

	// A node the hub has no word from yet (just after the hub restarts) counts as able, so the request reaches it: an
	// older node's unknown method is still 409 node_outdated, in the hub's words, not a failure in the node's.
	m.mu.Lock()
	m.info.Version, m.info.Protocol, m.info.Capabilities = "", 0, nil
	m.mu.Unlock()
	tn.mu.Lock()
	tn.answers[nodeproto.MethodPanesHome] = errors.New("unknown method " + nodeproto.MethodPanesHome)
	tn.mu.Unlock()
	code, out := postShell(h, m, `{"home":true,"reuse":true}`)
	if code != http.StatusConflict || out["code"] != proto.CodeNodeOutdated || strings.Contains(fmt.Sprint(out["error"]), "unknown method") {
		t.Errorf("an older node's unknown method: %d %v, want 409 %s", code, out, proto.CodeNodeOutdated)
	}
	if got := tn.await(t, 5); len(got) != 5 || got[4] != nodeproto.MethodPanesHome {
		t.Fatalf("node log %q", got)
	}
}

// The real middleware, with real credentials: only a full device opens a home shell or reads the listing that marks
// the home space. The watch (answer), an extension's token with agents.read, a scoped token with agents.read, a
// read-only session and a revoked device are refused before the handler, and the node hears only the full device.
func TestNewShellHomeThroughTheMiddleware(t *testing.T) {
	tn := homeShellNode(t, nodeproto.PaneCwd, nodeproto.PaneHomeSpace)
	h := newTestHub(t)
	h.store = &tokenStore{memStore: *newMemStore(), rows: map[string]db.DeviceToken{}, rev: map[string]bool{}}
	h.setAllowReadOnlySessions(true) // so a read-only session meets its own allowlist, not the switch
	m := newMachine(h, MachineConfig{ID: "m1", Name: "m1"})
	m.peer = tn.where.peer
	m.info = tn.where.info
	h.byID["m1"] = m
	h.machines = append(h.machines, m)
	ctx := t.Context()
	later := time.Now().Add(time.Hour)
	for tok, dt := range map[string]db.DeviceToken{
		"jd_synthetic-phone":   {ID: "dev_phone", Name: "Phone", Kind: "phone", Role: roleFull},
		"jd_synthetic-watch":   {ID: "dev_watch", Name: "Watch", Kind: "watch", Role: roleAnswer},
		"jd_synthetic-scoped":  {ID: "dev_scoped", Name: "Reader", Kind: "other", Role: roleScoped, Scopes: []string{"agents.read"}},
		"jd_synthetic-ro":      {ID: "dev_ro", Name: "Viewer", Kind: tokenKindReadOnly, Role: roleReadOnly, ExpiresAt: &later},
		"jd_synthetic-revoked": {ID: "dev_old", Name: "Old phone", Kind: "phone", Role: roleFull},
	} {
		if err := h.store.CreateDeviceToken(ctx, dt, hashToken(tok)); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := h.store.RevokeDeviceToken(ctx, "dev_old"); !ok || err != nil {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	h.revoked("dev_old")
	extTok := extTokensOf(t, h).issue("example-reader", "Example reader", []string{extension.ScopeAgentsRead})

	api := http.NewServeMux()
	h.paneRoutes(api)
	handler := h.auth(api)
	do := func(method, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		return securityRequest(handler, method, "/api/v1/machines/m1/panes", token, body, "127.0.0.1:1", false)
	}
	for who, tc := range map[string]struct {
		token string
		code  int
	}{
		"the watch":            {"jd_synthetic-watch", http.StatusForbidden},
		"an extension":         {extTok, http.StatusForbidden},
		"a scoped agents.read": {"jd_synthetic-scoped", http.StatusForbidden},
		"a read-only session":  {"jd_synthetic-ro", http.StatusForbidden},
		"a revoked device":     {"jd_synthetic-revoked", http.StatusUnauthorized},
	} {
		for _, req := range [][2]string{{"POST", `{"home":true,"reuse":true}`}, {"POST", `{"home":true}`}, {"GET", ""}} {
			if w := do(req[0], tc.token, req[1]); w.Code != tc.code {
				t.Errorf("%s %s %s: %d %s, want %d", who, req[0], req[1], w.Code, w.Body.String(), tc.code)
			}
		}
	}
	if got := tn.await(t, 0); len(got) != 0 {
		t.Fatalf("the node heard of a refused request: %q", got)
	}

	w := do("POST", "jd_synthetic-phone", `{"home":true,"reuse":true}`)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != http.StatusOK || !reflect.DeepEqual(out, homeAnswer) {
		t.Fatalf("the phone: %d %s", w.Code, w.Body.String())
	}
	if got := tn.await(t, 1); len(got) != 1 || got[0] != nodeproto.MethodPanesHome {
		t.Fatalf("node log %q", got)
	}
	if got := sentTo(t, tn, nodeproto.MethodPanesHome); !reflect.DeepEqual(got, map[string]any{"reuse": true, "cwd": ""}) {
		t.Errorf("the node got %v", got)
	}
}
