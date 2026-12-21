package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
)

func TestManagerProxyHTTPS(t *testing.T) {
	h := newTestHub(t)
	h.cfg.PublicURL = ""
	const local = "127.0.0.1:1234"
	https := http.Header{"X-Forwarded-Proto": {"https"}}
	for _, tc := range []struct {
		name, remote      string
		header            http.Header
		publicProxy, want bool
	}{
		{"loopback HTTPS", local, https, false, true},
		{"IPv6 loopback Forwarded", "[::1]:1234", http.Header{"Forwarded": {"for=unknown;proto=https"}}, false, true},
		{"missing scheme", local, http.Header{"X-Forwarded-For": {"198.51.100.23"}}, false, false},
		{"loopback HTTP", local, http.Header{"X-Forwarded-Proto": {"http"}}, false, false},
		{"public peer", "198.51.100.23:1234", https, false, false},
		{"LAN peer", "[fd00::21]:1234", https, false, false},
		{"public PROXY listener", local, https, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr, r.Header = tc.remote, tc.header
			if tc.publicProxy {
				r = r.WithContext(context.WithValue(r.Context(), publicProxyKey{}, true))
			}
			requireEqual(t, h.sourceOf(r), sourcePublic, "authorization source")
			requireEqual(t, h.managerProxyHTTPS(r), tc.want, "manager proxy transport")
			if tc.want {
				base, _ := h.managerAddress(r)
				requireEqual(t, base, "https://"+r.Host, "manager join address")
			}
		})
	}
}

// Fetch the script, trade the same code and authenticate the WebSocket through
// a TLS proxy. The hub sees plain HTTP over loopback on all three requests.
func TestManagerProxyInstallJoinAndBus(t *testing.T) {
	h, srv, _ := managersHub(t)
	upstream, err := url.Parse(srv.URL)
	requireNoError(t, err)
	proxy := httptest.NewTLSServer(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(upstream)
		pr.Out.Host = pr.In.Host
		pr.SetXForwarded()
	}})
	t.Cleanup(proxy.Close)
	client := proxy.Client()
	const id = "m-abc123"
	code, _, err := h.newInstallCode(t.Context(), id, "Work")
	requireNoError(t, err)
	script, err := client.Get(proxy.URL + "/i/" + code)
	requireNoError(t, err)
	defer script.Body.Close()
	requireEqual(t, script.StatusCode, http.StatusOK, "install script")
	body, err := io.ReadAll(script.Body)
	requireNoError(t, err)
	requireThat(t, strings.Contains(string(body), "HUB="+shellWord(proxy.URL)+"\n"), "script lost the HTTPS proxy address")

	resp, err := client.Post(proxy.URL+bus.JoinPath, "application/json", strings.NewReader(`{"code":"`+code+`"}`))
	requireNoError(t, err)
	defer resp.Body.Close()
	requireEqual(t, resp.StatusCode, http.StatusOK, "join after fetching the script")
	var joined struct{ ID, Token string }
	requireNoError(t, json.NewDecoder(resp.Body).Decode(&joined))
	requireEqual(t, joined.ID, id, "joined manager")
	ctx := ctxTimeout(t)
	ws, err := bus.Dial(ctx, proxy.URL, joined.Token, client)
	requireNoError(t, err)
	defer ws.CloseNow()
	hello := `{"id":"s1","method":"manager.hello","params":{"id":"` + id + `"}}`
	requireNoError(t, ws.Write(ctx, websocket.MessageText, []byte(hello)))
	_, reply, err := ws.Read(ctx)
	requireNoError(t, err)
	requireThat(t, strings.Contains(string(reply), `"result"`), "manager hello failed: %s", reply)
}

func TestManagerProxyPublicRestrictions(t *testing.T) {
	h, srv, _ := managersHub(t)
	forwarded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", "https")
		srv.Config.Handler.ServeHTTP(w, r)
	})
	// A public peer claiming HTTPS still exposes the code, so a later TLS join must fail.
	const public = "198.51.100.23:1234"
	for _, method := range []string{"GET", "POST"} {
		code, _, err := h.newInstallCode(t.Context(), "m-abc123", "Work")
		requireNoError(t, err)
		body := `{"code":"` + code + `"}`
		path, payload := bus.JoinPath, body
		if method == "GET" {
			path, payload = "/i/"+code, ""
		}
		requireCode(t, securityRequest(forwarded, method, path, "", payload, public, false), 403, "tls_required")
		requireCode(t, securityRequest(srv.Config.Handler, "POST", bus.JoinPath, "", body, public, true), 401, "bad_install_code")
	}
	requireCode(t, securityRequest(forwarded, "GET", bus.Path, "jb_wrong", "", public, false), 403, "tls_required")

	// TLS termination on this host grants no local privileges.
	const local = "127.0.0.1:1234"
	h.cfg.Assistant.Mode, h.cfg.Assistant.External = AssistantModeService, false
	code, _, err := h.newInstallCode(t.Context(), assistantwire.AssistantID, "Assistant")
	requireNoError(t, err)
	builtin := `{"code":"` + code + `","builtin":true}`
	requireCode(t, securityRequest(forwarded, "POST", bus.JoinPath, "", builtin, local, false), 403, "builtin_local_only")
	h.cfg.Security.AuthFailures = 1
	requireCode(t, securityRequest(forwarded, "GET", bus.Path, "jb_wrong", "", local, false), 401, "")
	requireCode(t, securityRequest(forwarded, "GET", bus.Path, "jb_wrong", "", local, false), 429, "rate_limited")
}
