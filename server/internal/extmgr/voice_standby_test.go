package extmgr

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func standbyHello(t *testing.T, standby bool) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(assistantwire.Hello{
		Assistant: assistantwire.Placement{Standby: standby},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func startHealthCountingVoiceSocket(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	dir, err := os.MkdirTemp("", "pvs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "voice.sock")
	var healthHits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		healthHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"protocol": 2, "features": []string{"target"}})
	})
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock, &healthHits
}

// TestStandbyKeepsBuiltinVoiceExtensionWarm verifies that an enabled built-in voice extension stays running and
// ready across member standby transitions so the member hub can fall back to local voice immediately when the
// primary hub is unreachable or its voice extension is unavailable (Refs #21994).
func TestStandbyKeepsBuiltinVoiceExtensionWarm(t *testing.T) {
	needsVoiceModule(t)
	h := newTestManager(t)
	h.store = newExtensionStore()
	startTestExtensions(t, h, voiceEntry("voice"))
	mux := h.routes()
	master := h.cfg.Token

	waitLong(t, "built-in voice extension running", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info while active = %d %v, want 200", code, out)
	}
	procBefore := h.extensions.get("voice").proc

	// Entering member standby keeps the enabled voice process warm and serving /info for fallback.
	h.Hello(standbyHello(t, true))
	hp := h.extensions.get("voice")
	if hp == nil || hp.proc != procBefore || !hp.proc.Ready() {
		t.Fatalf("built-in voice extension disturbed on standby: %+v", hp)
	}
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info while standby = %d %v, want 200", code, out)
	}

	// Leaving standby keeps it running cleanly.
	h.Hello(standbyHello(t, false))
	hp = h.extensions.get("voice")
	if hp == nil || hp.proc != procBefore || !hp.proc.Ready() {
		t.Fatalf("built-in voice extension disturbed after leaving standby: %+v", hp)
	}
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info after leaving standby = %d %v, want 200", code, out)
	}
}

// TestStandbyKeepsHubJSONVoiceExtensionWarm verifies that enabled hub.json voice extensions stay warm across standby
// transitions while explicitly disabled voice extensions remain disabled.
func TestStandbyKeepsHubJSONVoiceExtensionWarm(t *testing.T) {
	sock, healthHits := startHealthCountingVoiceSocket(t)
	h := newTestManager(t)
	h.store = newExtensionStore()
	startTestExtensions(t, h,
		ExtensionConfig{ID: "voice", Name: "Voice", Kind: "voice", Socket: sock},
		ExtensionConfig{ID: "off", Name: "Off Voice", Kind: "voice", Socket: sock, Disabled: true},
	)
	mux := h.routes()
	master := h.cfg.Token

	waitLong(t, "hub.json voice extension ready", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc != nil && hp.proc.Ready() && healthHits.Load() > 0
	})

	h.Hello(standbyHello(t, true))
	if hp := h.extensions.get("voice"); hp == nil || hp.proc == nil || !hp.proc.Ready() {
		t.Fatalf("hub.json voice extension not ready in standby: %+v", hp)
	}
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info while standby = %d %v, want 200", code, out)
	}
	if off := h.extensions.get("off"); off == nil || off.proc != nil || off.status != extensionDisabled {
		t.Fatalf("disabled voice extension while standby = %+v, want disabled with nil proc", off)
	}

	h.Hello(standbyHello(t, false))
	if hp := h.extensions.get("voice"); hp == nil || hp.proc == nil || !hp.proc.Ready() {
		t.Fatalf("hub.json voice extension not ready after standby: %+v", hp)
	}
	if off := h.extensions.get("off"); off == nil || off.proc != nil || off.status != extensionDisabled {
		t.Fatalf("disabled voice extension after standby = %+v, want disabled with nil proc", off)
	}
}

// TestStandbyStartsVoiceOnStartAndEnable verifies that voice extensions configured or enabled while already in
// standby start immediately so fallback is ready without a cold start.
func TestStandbyStartsVoiceOnStartAndEnable(t *testing.T) {
	t.Run("starts_in_standby", func(t *testing.T) {
		sock, healthHits := startHealthCountingVoiceSocket(t)
		h := newTestManager(t)
		h.store = newExtensionStore()
		h.isMemberNow.Store(true)
		startTestExtensions(t, h, ExtensionConfig{ID: "voice", Name: "Voice", Kind: "voice", Socket: sock})

		waitLong(t, "voice ready while started in standby", func() bool {
			cur := h.extensions.get("voice")
			return cur != nil && cur.proc != nil && cur.proc.Ready() && healthHits.Load() > 0
		})
	})

	t.Run("enabled_while_in_standby", func(t *testing.T) {
		needsVoiceModule(t)
		h := newTestManager(t)
		h.store = newExtensionStore()
		h.isMemberNow.Store(true)
		startTestExtensions(t, h)

		if err := h.extensions.reg.SetEnabled(context.Background(), voiceExtensionID, true, "test"); err != nil {
			t.Fatal(err)
		}
		waitLong(t, "voice starts when enabled in standby", func() bool {
			cur := h.extensions.get(voiceExtensionID)
			return cur != nil && cur.proc != nil && cur.proc.Ready()
		})

		// Rapid standby toggles keep the local voice extension running cleanly.
		h.Hello(standbyHello(t, false))
		h.Hello(standbyHello(t, true))
		h.Hello(standbyHello(t, false))
		h.Hello(standbyHello(t, true))
		cur := h.extensions.get(voiceExtensionID)
		if cur == nil || cur.proc == nil || !cur.proc.Ready() {
			t.Fatalf("voice not ready after standby toggles: %+v", cur)
		}
	})
}
