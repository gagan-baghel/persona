package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
)

const adminManagersPath = "/api/v1/admin/managers"

func requireAdminManagerRoster(t *testing.T, client *adminClient, want string) {
	t.Helper()
	status, _, w := client.do(http.MethodGet, adminManagersPath, "")
	if got := strings.TrimSpace(w.Body.String()); status != http.StatusOK || got != want {
		t.Fatalf("GET managers = %d %s, want 200 %s", status, got, want)
	}
}

func TestAdminManagersRoster(t *testing.T) {
	const builtin = assistantwire.AssistantID
	const other = "m-1a2b3c"
	h, _, mux := adminTestHub(t)
	store := newMemManagerStore()
	h.bus.idents = store
	if err := store.SaveBusIdentity(t.Context(), db.BusIdentity{ID: builtin, Role: bus.RoleManager, Name: "Local assistant"}, "local-hash"); err != nil {
		t.Fatal(err)
	}
	// Seed the accepted hello and app-only inbox count without opening a socket.
	h.bus.current = map[string]*busConn{builtin: {
		presence:      busPresence{ID: builtin, Role: bus.RoleManager, Host: "local.example.org", Version: "1.2.3"},
		inboxNeedsYou: inboxCounts{Count: new(3)},
	}}
	in := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")
	requireAdminManagerRoster(t, in, `{"managers":[`+
		`{"id":"assistant","name":"Local assistant","online":true,"default":true,"builtin":true,"host":"local.example.org","version":"1.2.3"}`+
		`],"default":"assistant"}`)

	lastSeen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := store.SaveBusIdentity(t.Context(), db.BusIdentity{
		ID: other, Role: bus.RoleManager, Name: "Work assistant", Host: "work.example.org", Version: "2.0.0", LastSeen: &lastSeen,
	}, "work-hash"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(t.Context(), managerDefaultKey, other); err != nil {
		t.Fatal(err)
	}
	h.ownersChanged()
	requireAdminManagerRoster(t, in, `{"managers":[`+
		`{"id":"m-1a2b3c","name":"Work assistant","online":false,"default":true,"host":"work.example.org","version":"2.0.0","last_seen":"2026-01-02T03:04:05Z"},`+
		`{"id":"assistant","name":"Local assistant","online":true,"builtin":true,"host":"local.example.org","version":"1.2.3"}`+
		`],"default":"m-1a2b3c"}`)
}

func TestAdminManagersWithoutRosterStore(t *testing.T) {
	h, _, mux := adminTestHub(t) // admin sessions in memory, no manager store
	h.bus.current = map[string]*busConn{
		"m-1a2b3c":  {presence: busPresence{ID: "m-1a2b3c", Role: bus.RoleManager, Name: "Work assistant", Host: "work.example.org", Version: "2.0.0"}},
		"component": {presence: busPresence{ID: "component", Role: bus.RoleComponent, Name: "A component"}},
	}
	in := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")
	in.header = http.Header{"Accept-Language": {"en"}}
	requireAdminManagerRoster(t, in, `{"managers":[`+
		`{"id":"assistant","name":"Assistant","online":false,"default":true,"builtin":true},`+
		`{"id":"m-1a2b3c","name":"Work assistant","online":true,"host":"work.example.org","version":"2.0.0"}`+
		`],"default":"assistant"}`)

	h.bus.current[assistantwire.AssistantID] = &busConn{presence: busPresence{
		ID: assistantwire.AssistantID, Role: bus.RoleManager, Name: defaultBuiltinMgrName, Version: "1.2.3",
	}}
	requireAdminManagerRoster(t, in, `{"managers":[`+
		`{"id":"assistant","name":"Assistant","online":true,"default":true,"builtin":true,"version":"1.2.3"},`+
		`{"id":"m-1a2b3c","name":"Work assistant","online":true,"host":"work.example.org","version":"2.0.0"}`+
		`],"default":"assistant"}`)
}

func TestAdminManagersEmptyRoster(t *testing.T) {
	h, _, mux := adminTestHub(t)
	h.cfg.Assistant.External = true
	in := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")
	requireAdminManagerRoster(t, in, `{"managers":[],"default":"assistant"}`)
}

func TestAdminManagersAccess(t *testing.T) {
	h, _, mux := adminTestHub(t)
	setAdmin(h, AdminConfig{Access: accessLAN})
	inside := ip4(192, 168, 1, 20) + ":1"
	appAuth := http.Header{"Authorization": {"Bearer " + h.cfg.Token}}
	out := &adminClient{t: t, h: mux, remote: inside, header: appAuth}
	if status, body, _ := out.do(http.MethodGet, adminManagersPath, ""); status != http.StatusUnauthorized || body["code"] != "login_required" {
		t.Fatalf("without admin cookie = %d %v, want 401 login_required", status, body)
	}

	in := signedIn(t, mux, inside)
	if status, body, _ := in.do(http.MethodPost, adminManagersPath, `{}`); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST managers = %d %v, want 405", status, body)
	}
	in.header = appAuth
	in.remote = ip4(192, 168, 2, 20) + ":1"
	if status, body, _ := in.do(http.MethodGet, adminManagersPath, ""); status != http.StatusNotFound {
		t.Fatalf("outside scope with admin cookie = %d %v, want app API 404", status, body)
	}

	setAdmin(h, AdminConfig{Access: accessCIDRs, CIDRs: []string{"198.51.100.0/24"}})
	in.remote = "198.51.100.7:1"
	if status, body, _ := in.do(http.MethodGet, adminManagersPath, ""); status != http.StatusForbidden || body["code"] != "tls_required" {
		t.Fatalf("public plaintext = %d %v, want 403 tls_required", status, body)
	}
}

func TestAdminManagersRosterReadError(t *testing.T) {
	h, _, mux := adminTestHub(t)
	h.bus.idents = &rosterReadErrorStore{newMemManagerStore()}
	in := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")
	if status, body, _ := in.do(http.MethodGet, adminManagersPath, ""); status != http.StatusServiceUnavailable {
		t.Fatalf("roster store error = %d %v, want 503", status, body)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, adminManagersPath, nil)
	r.RemoteAddr = in.remote
	r.AddCookie(in.cookie)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != statusClientClosedRequest {
		t.Fatalf("canceled request = %d %s, want 499", w.Code, w.Body)
	}
}
