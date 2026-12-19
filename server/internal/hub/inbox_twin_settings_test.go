package hub

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestInboxTwinSettingsRelayRequiresFullAccess(t *testing.T) {
	const path = "/api/v1/settings/inbox-twin"
	var calls atomic.Int32
	h, fx, srv := relayTestHubServing(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != path || r.Header.Get(extwire.HeaderRole) != roleFull {
			t.Errorf("unexpected relayed settings request: %s role %q", r.URL.Path, r.Header.Get(extwire.HeaderRole))
		}
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if r.Method == http.MethodPut && (json.NewDecoder(r.Body).Decode(&in) != nil || !in.Enabled) {
			t.Error("hub did not relay the switch value")
		}
		writeJSON(w, in)
	}))
	_, phone := relayDevice(t, srv, h.cfg.Token, "Example browser", "phone")
	_, answerOnly := relayDevice(t, srv, h.cfg.Token, "Example watch", "watch")
	addOn := fx.issue("example", "Example", []string{extension.ScopeInboxRead})
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, token := range []string{answerOnly, addOn} {
			if code, _ := call(t, srv.Config.Handler, method, path, token, `{"enabled":true}`); code != http.StatusForbidden {
				t.Errorf("%s with limited access: %d, want 403", method, code)
			}
		}
		code, out := call(t, srv.Config.Handler, method, path, phone, `{"enabled":true}`)
		if code != http.StatusOK || out["enabled"] != (method == http.MethodPut) {
			t.Errorf("%s with full access: %d %v", method, code, out)
		}
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("relayed requests: %d, want 2", got)
	}
}
