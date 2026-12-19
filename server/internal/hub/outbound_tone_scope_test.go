package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestOutboundToneAdaptRouteRequiresFullUserDevice(t *testing.T) {
	h := newTestHub(t)
	store := newPairStore()
	h.store = store

	future := time.Now().Add(time.Hour)
	for _, entry := range []struct {
		dt    db.DeviceToken
		token string
	}{
		{db.DeviceToken{ID: "dev_full", Name: "Web", Kind: "web", Role: roleFull}, "jd_full_tone"},
		{db.DeviceToken{ID: "dev_watch", Name: "Watch", Kind: "watch", Role: roleAnswer}, "jd_answer_tone"},
		{db.DeviceToken{ID: "dev_ro", Name: "RO", Kind: tokenKindReadOnly, Role: roleReadOnly, ExpiresAt: &future}, "jd_ro_tone"},
		{db.DeviceToken{ID: "dev_scoped", Name: "Scoped", Kind: "other", Role: roleScoped, Scopes: []string{"agents.read"}}, "jd_scoped_tone"},
		{db.DeviceToken{ID: "dev_link", Name: "Link", Kind: "link", Role: roleLink, MachineID: "box-1"}, "jd_link_tone"},
		{db.DeviceToken{ID: "dev_peer", Name: "Peer", Kind: "peer", Role: rolePeer, MachineID: "hub-1"}, "jd_peer_tone"},
	} {
		if err := store.CreateDeviceToken(t.Context(), entry.dt, hashToken(entry.token)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreatePairToken(t.Context(), hashToken("jp_pair_tone"), future, ""); err != nil {
		t.Fatal(err)
	}
	mgr, _ := connectInboxManager(t, h)
	var forwarded atomic.Int32
	mgr.mu.Lock()
	mgr.http = func(_ context.Context, r assistantwire.HTTPRequest) (any, error) {
		forwarded.Add(1)
		body, _ := json.Marshal(assistantwire.OutboundToneAdaptResponse{Text: "I will follow up."})
		return assistantwire.HTTPResponse{Status: http.StatusOK, Header: map[string][]string{"Content-Type": {"application/json"}}, Body: body}, nil
	}
	mgr.mu.Unlock()
	mux := h.routes()
	const payload = `{"text":"Example Owner will follow up.","from_identity":"bot","to_identity":"user"}`
	rejected := []struct{ name, token string }{
		{"master_token", h.cfg.Token}, {"pairing_token", "jp_pair_tone"}, {"answer_only_watch", "jd_answer_tone"},
		{"readonly_token", "jd_ro_tone"}, {"scoped_token", "jd_scoped_tone"}, {"link_token", "jd_link_tone"}, {"peer_token", "jd_peer_tone"},
	}
	for _, path := range []string{"/api/v1/assistant/outbound/adapt-tone", "/api/v1/assistant/outbound/doc-brief"} {
		forwarded.Store(0)
		for _, tc := range rejected {
			if code, _ := call(t, mux, http.MethodPost, path, tc.token, payload); code != http.StatusForbidden {
				t.Fatalf("%s %s: status=%d, want 403", path, tc.name, code)
			}
		}
		if forwarded.Load() != 0 {
			t.Fatalf("%s unauthorized callers reached manager %d times", path, forwarded.Load())
		}
		if code, out := call(t, mux, http.MethodPost, path, "jd_full_tone", payload); code != http.StatusOK || out["text"] != "I will follow up." || forwarded.Load() != 1 {
			t.Fatalf("%s full registered device: status=%d out=%v forwarded=%d", path, code, out, forwarded.Load())
		}
	}
}
