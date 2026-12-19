package hub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

func TestHTTPForwardedSource(t *testing.T) {
	h := newTestHub(t)
	for _, header := range []http.Header{
		{"X-Forwarded-For": {"198.51.100.23"}},
		{"X-Forwarded-For": {"127.0.0.1"}},
		{"X-Forwarded-For": {ip4(10, 0, 0, 3)}},
		{"X-Forwarded-For": {"unknown"}},
		{"X-Forwarded-For": {"", "198.51.100.23"}},
		{"X-Forwarded-For": {""}},
		{"Forwarded": {"for=unknown;proto=https"}},
		{"X-Real-Ip": {"::1"}},
		{"Via": {"1.1 proxy"}},
		{"X-Forwarded-Proto": {"https"}},
		{"X-Forwarded-Prefix": {"/persona"}},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr, r.Header = "127.0.0.1:1234", header
		if h.sourceOf(r) != sourcePublic || !h.httpProxyTransport(r) {
			t.Fatalf("forwarded loopback request retained local authorization or lost proxy transport: %v", header)
		}
		r.RemoteAddr = "198.51.100.23:1234"
		if h.httpProxyTransport(r) {
			t.Fatal("public peer spoofed proxy transport")
		}
	}
}

func TestHTTPForwardedPasswordLogin(t *testing.T) {
	h, _, admin, client := passwordTestHub(t)
	registerClientPassword(t, admin, "synthetic client password", "", false)
	h.cfg.Security.PlaintextLoopbackOnly = true
	h.cfg.Public.TLSListen = ":8443"
	client.h, client.remote, client.tls = h.routes(), "127.0.0.1:1234", false
	client.header = http.Header{"X-Forwarded-For": {"198.51.100.23"}, "X-Forwarded-Proto": {"https"}}
	for _, path := range []string{"/api/v1/machines", "/api/v1/todos", "/api/v1/ws", "/api/v1/machines/test/file/download", "/api/v1/machines/test/panes"} {
		passwordCall(t, client, "GET", path, nil, http.StatusUnauthorized)
	}
	passwordCall(t, client, "POST", "/api/v1/auth/pair-codes", nil, http.StatusUnauthorized)
	// Public health discovery stays available, but never returns the local version/build/features projection.
	health := passwordCall(t, client, "GET", "/api/v1/health", nil, http.StatusOK)
	if _, leaked := health["version"]; leaked {
		t.Fatal("forwarded request received local health details")
	}
	session, proof, err := passwordProof(t, client, "synthetic client password", "")
	if err != nil {
		t.Fatal(err)
	}
	result := passwordCall(t, client, "POST", "/api/v1/auth/password/finish", map[string]any{"session": session, "message": proof}, http.StatusOK)
	client.header.Set("Authorization", "Bearer "+result["token"].(string))
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusOK)
	// The same device credential still works directly over TLS, as native/VPN apps use it.
	direct := *client
	direct.tls, direct.remote = true, "198.51.100.23:1234"
	direct.header = http.Header{"Authorization": client.header.Values("Authorization")}
	passwordCall(t, &direct, "GET", "/api/v1/machines", nil, http.StatusOK)
	client.header.Set("Authorization", "Bearer "+h.cfg.Token)
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusForbidden)
	client.header.Del("X-Forwarded-For")
	client.header.Del("X-Forwarded-Proto")
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusOK)
}

func TestHTTPForwardedAdminDenied(t *testing.T) {
	h, _, admin, client := passwordTestHub(t)
	// Even an explicit public admin scope and a valid local admin cookie cannot open it through an HTTP proxy.
	setAdmin(h, AdminConfig{Access: accessAny})
	client.remote, client.tls, client.cookie = "127.0.0.1:1234", false, admin.cookie
	for _, claimed := range []string{"198.51.100.23", "127.0.0.1", "unknown"} {
		client.header = http.Header{"X-Forwarded-For": {claimed}, "Authorization": {"Bearer " + h.cfg.Token}}
		for _, path := range []string{"/admin", "/ADMIN/index.html", "/admin/devices", "/api/v1/admin/state", "/api/v1/admin/devices"} {
			passwordCall(t, client, "GET", path, nil, http.StatusNotFound)
		}
		for _, path := range []string{"/api/v1/admin/setup", "/api/v1/admin/login", "/api/v1/admin/setup-code", "/api/v1/admin/reload"} {
			passwordCall(t, client, "POST", path, nil, http.StatusNotFound)
		}
	}
	passwordCall(t, admin, "GET", "/api/v1/admin/state", nil, http.StatusOK)
}

func TestHTTPForwardedFailureLimits(t *testing.T) {
	h, _, _, client := passwordTestHub(t)
	h.cfg.Security.AuthFailures = 2
	client.remote, client.tls = "127.0.0.1:1234", false
	client.header = http.Header{"X-Forwarded-For": {"198.51.100.23"}}
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
	client.header.Set("X-Forwarded-For", "198.51.100.24, 198.51.100.23")
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
	client.header.Set("X-Forwarded-For", "127.0.0.1, 198.51.100.23")
	status, _, response := client.do("GET", "/api/v1/machines", "")
	if status != http.StatusTooManyRequests || response.Header().Get("Retry-After") == "" {
		t.Fatal("changing a forged left address bypassed the rightmost source's failure budget")
	}
	// Password attempts share the same source grouping, in their own budget.
	passwordCall(t, client, "POST", "/api/v1/auth/password/start", map[string]any{}, http.StatusBadRequest)
	passwordCall(t, client, "POST", "/api/v1/auth/password/start", map[string]any{}, http.StatusBadRequest)
	passwordCall(t, client, "POST", "/api/v1/auth/password/start", map[string]any{}, http.StatusTooManyRequests)
	client.header.Set("X-Forwarded-For", "198.51.100.24")
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
	passwordCall(t, client, "POST", "/api/v1/auth/password/start", map[string]any{}, http.StatusBadRequest)
}

func TestHTTPForwardedValidDeviceSurvivesLimits(t *testing.T) {
	h, store, _, client := passwordTestHub(t)
	h.cfg.Security.AuthFailures = 2
	const token = "jd_synthetic_owner"
	store.tokens[hashToken(token)] = db.DeviceToken{ID: "dev_owner", Role: roleFull, Kind: "web"}
	client.remote, client.tls = "127.0.0.1:1234", false
	client.header = http.Header{"X-Forwarded-For": {"198.51.100.66"}, "Authorization": {"Bearer jd_wrong"}}
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusTooManyRequests)
	// Both the owner on a different source and a valid device on the blocked source keep working.
	client.header.Set("Authorization", "Bearer "+token)
	for _, source := range []string{"203.0.113.9", "198.51.100.66"} {
		client.header.Set("X-Forwarded-For", source)
		passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusOK)
	}
}

func TestHTTPForwardedPeerFailureLimit(t *testing.T) {
	h, store, _, client := passwordTestHub(t)
	h.cfg.Security.AuthFailures = 1
	const token = "jd_synthetic_owner"
	store.tokens[hashToken(token)] = db.DeviceToken{ID: "dev_owner", Role: roleFull, Kind: "web"}
	client.remote, client.tls = "127.0.0.1:1234", false
	client.header = http.Header{"Authorization": {"Bearer jd_wrong"}}
	// A proxy that does not append XFF lets the attacker vary the last address; the peer total still stops it.
	for i := 0; i < h.publicAdminLimits().failures(); i++ {
		client.header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
	}
	client.header.Set("X-Forwarded-For", "203.0.113.9")
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusTooManyRequests)
	client.header.Set("Authorization", "Bearer "+token)
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusOK)
	// The fallback budget belongs to the immediate peer, not every proxy combined.
	client.remote = "[::1]:1234"
	client.header.Set("Authorization", "Bearer jd_wrong")
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusUnauthorized)
}

func TestHTTPForwardedPasswordSourceLimits(t *testing.T) {
	h, _, admin, client := passwordTestHub(t)
	registerClientPassword(t, admin, "synthetic client password", "", false)
	h.cfg.Security.AuthFailures = 2
	client.remote, client.tls = "127.0.0.1:1234", false
	client.header = http.Header{"X-Forwarded-For": {"198.51.100.66"}}
	for i := 0; i < 2; i++ {
		if _, _, err := passwordProof(t, client, "wrong password", ""); err == nil {
			t.Fatal("incorrect password generated a valid proof")
		}
	}
	client.header.Set("X-Forwarded-For", "127.0.0.1, 198.51.100.66")
	passwordCall(t, client, "POST", "/api/v1/auth/password/start", map[string]any{}, http.StatusTooManyRequests)
	client.header.Set("X-Forwarded-For", "203.0.113.9")
	session, proof, err := passwordProof(t, client, "synthetic client password", "")
	if err != nil {
		t.Fatal(err)
	}
	result := passwordCall(t, client, "POST", "/api/v1/auth/password/finish", map[string]any{"session": session, "message": proof}, http.StatusOK)
	client.header.Set("Authorization", "Bearer "+result["token"].(string))
	passwordCall(t, client, "GET", "/api/v1/machines", nil, http.StatusOK)
}
