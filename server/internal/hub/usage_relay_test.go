package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
)

// The usage windows and the usage sources page are the manager's (internal/devices, docs/server/usage-windows.md); the hub
// only relays them: the sidebar's route from the apps' API, the page from the admin UI with a signed-in session.

func TestAdminUsageSourcesNeedAnAdminSession(t *testing.T) {
	h, _, mux := adminTestHub(t)
	// not signed in; and the hub's own token, which opens the app's API, does not open these
	anon := &adminClient{t: t, h: mux, remote: ip4(192, 168, 1, 20) + ":1"}
	token := &adminClient{t: t, h: mux, remote: ip4(192, 168, 1, 20) + ":1", header: http.Header{"Authorization": {"Bearer " + h.cfg.Token}}}
	for _, c := range []*adminClient{anon, token} {
		for _, r := range [][2]string{
			{"GET", "/api/v1/admin/usage-sources"}, {"PUT", "/api/v1/admin/usage-sources"}, {"POST", "/api/v1/admin/usage-sources"},
			{"PUT", "/api/v1/admin/usage-sources/x"}, {"DELETE", "/api/v1/admin/usage-sources/x"}, {"POST", "/api/v1/admin/usage-sources/test"},
		} {
			if status, out, _ := c.do(r[0], r[1], `{}`); status != 401 || out["code"] != "login_required" {
				t.Errorf("%s %s: %d %v", r[0], r[1], status, out)
			}
		}
	}
	// signed in but without the CSRF token: no write
	in := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")
	in.csrf = ""
	if status, out, _ := in.do("POST", "/api/v1/admin/usage-sources", `{"type":"generic","url":"https://gw.example.com","name":"g"}`); status != 403 || out["code"] != "csrf" {
		t.Errorf("csrf: %d %v", status, out)
	}
	// from outside the admin's scope the page does not exist
	outside := &adminClient{t: t, h: mux, remote: "203.0.113.9:1"}
	if status, _, _ := outside.do("GET", "/api/v1/admin/usage-sources", ""); status == 200 {
		t.Errorf("out of scope: %d", status)
	}
	// signed in, the manager away: the page answers 503 assistant_offline, as the manager's other routes
	if status, out, _ := in.do("GET", "/api/v1/admin/usage-sources", ""); status != 503 || out["code"] != "assistant_offline" {
		t.Errorf("manager away: %d %v", status, out)
	}
}

// The relayed page carries the hub's word that an admin session asks (a client's own header is dropped); the
// sidebar's route does not, whatever the client sends.
func TestUsageRoutesReachTheManager(t *testing.T) {
	h, srv, _ := newBusHub(t)
	got := make(chan assistantwire.HTTPRequest, 4)
	helloAssistant(t, h, srv, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method == assistantwire.MethodTools {
			return map[string]any{"tools": []any{}}, nil
		}
		var req assistantwire.HTTPRequest
		if method != assistantwire.MethodHTTP || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("unexpected " + method)
		}
		got <- req
		return assistantwire.HTTPResponse{Status: 200, Header: map[string][]string{"Content-Type": {"application/json"}}, Body: []byte(`{"accounts":[]}`)}, nil
	})
	app := &adminClient{t: t, h: srv.Config.Handler, remote: "127.0.0.1:1", header: http.Header{"Authorization": {"Bearer " + h.cfg.Token}, assistantwire.AdminHeader: {"1"}}}
	for _, route := range []string{"/api/v1/usage/windows", "/api/v1/usage/directions?range=8h"} {
		path, query, _ := strings.Cut(route, "?")
		for _, role := range []string{roleFull, roleAnswer, roleLink, roleLinkPair, rolePeer, rolePeerPair} {
			if allowed(principal{Role: role}, http.MethodGet, path) != (role == roleFull) {
				t.Errorf("%s access to %s", role, path)
			}
		}
		if status, _, _ := app.do("GET", route, ""); status != 200 {
			t.Fatalf("%s: %d", route, status)
		}
		if req := <-got; req.Path != path || req.Query != query || req.Header[assistantwire.AdminHeader] != nil {
			t.Fatalf("%s reached the manager as %+v", route, req)
		}
	}
	// the admin's signed-in routes (the session is checked before them: TestAdminUsageSourcesNeedAnAdminSession)
	signedInMux := http.NewServeMux()
	h.adminUsageRoutesRelayed(signedInMux)
	admin := &adminClient{t: t, h: signedInMux, remote: "127.0.0.1:1", header: http.Header{assistantwire.AdminHeader: {"0"}}}
	if status, _, _ := admin.do("GET", "/api/v1/admin/usage-sources", ""); status != 200 {
		t.Fatalf("page: %d", status)
	}
	if req := <-got; req.Path != "/api/v1/admin/usage-sources" || len(req.Header[assistantwire.AdminHeader]) != 1 || req.Header[assistantwire.AdminHeader][0] != "1" {
		t.Fatalf("page reached the manager as %+v", req)
	}
}

// The usage dialog's account details and Refresh now answer only one of the user's own signed-in devices (the details
// name accounts; a refresh runs collectors on the computers): the hub's token, which any process that read hub.json
// has, a pairing code and an answer-only device are refused before the manager is asked (an extension's token is no
// device either: userDeviceWrite, TestMessagingWriteGate). The
// user's phone passes the gate (and finds the manager away here), and the ordinary windows stay as they were.
func TestUsageDetailsAndRefreshAreForTheUsersDevices(t *testing.T) {
	h := newTestHub(t)
	store := newPairStore()
	h.store = store
	h.cfg.Token = "synthetic-master"
	ctx := t.Context()
	if err := store.CreateDeviceToken(ctx, db.DeviceToken{ID: "dev_phone", Name: "Phone", Role: roleFull}, hashToken("synthetic-phone")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDeviceToken(ctx, db.DeviceToken{ID: "dev_watch", Name: "Watch", Role: roleAnswer}, hashToken("synthetic-watch")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreatePairToken(ctx, hashToken("jp_synthetic-pair"), time.Now().Add(time.Hour), ""); err != nil {
		t.Fatal(err)
	}
	routes := h.routes()
	for _, r := range [][2]string{{"GET", "/api/v1/usage/windows/details"}, {"POST", "/api/v1/usage/windows/refresh"}} {
		for _, token := range []string{"synthetic-master", "jp_synthetic-pair", "synthetic-watch"} {
			w := securityRequest(routes, r[0], r[1], token, "", "127.0.0.1:1", false)
			if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "assistant_offline") {
				t.Errorf("%s %s with %.12s…: %d %s", r[0], r[1], token, w.Code, w.Body.String())
			}
		}
		requireCode(t, securityRequest(routes, r[0], r[1], "synthetic-phone", "", "127.0.0.1:1", false), http.StatusServiceUnavailable, "assistant_offline")
	}
	requireCode(t, securityRequest(routes, "GET", "/api/v1/usage/windows", "synthetic-master", "", "127.0.0.1:1", false), http.StatusServiceUnavailable, "assistant_offline")
	token := extTokensOf(t, h).issue("example-extension", "Example", extension.HubScopes)
	requireCode(t, securityRequest(routes, "GET", "/api/v1/usage/directions?range=7d", token, "", "127.0.0.1:1", false), http.StatusForbidden, "permission_denied")
}
