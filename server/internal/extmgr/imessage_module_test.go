package extmgr

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance/imessagetest"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func needsIMessageModule(t *testing.T) {
	t.Helper()
	if _, ok := builtinext.LookupProgram(imessagewire.ID); !ok {
		t.Skip("Messages is not in this build")
	}
}

// Start only the Messages slot. Fence tests need a registered connector but
// deliberately run without any external process inside synctest.
func startTestMessages(t *testing.T, h *Manager, machine string, run bool) {
	t.Helper()
	h.cfg.IMessage = &imessagewire.Config{Machine: machine}
	ps := newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	h.extensions = ps
	ps.ctx = t.Context()
	h.addStandardBuiltins(ps.reg)
	ps.apply(t.Context(), imessagewire.ID)
	t.Cleanup(func() {
		h.stopIMessageProviderForShutdown()
		if hp := ps.get(imessagewire.ID); hp != nil && hp.proc != nil {
			hp.proc.Stop()
		}
	})
	if h.imessageSurface() == nil {
		t.Fatal("Messages did not start")
	}
	if run {
		h.connectors.Start(t.Context(), h.connectorChanged, h.logf)
	}
}

func newTestIMessage(t *testing.T) connector.Connector {
	t.Helper()
	needsIMessageModule(t)
	return imessagetest.Open(t)
}

// imessagePersonKey is a person's id in the knowledge base as the module makes it: a hash of their number or address.
func imessagePersonKey(handle string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(handle))))
	return hex.EncodeToString(sum[:6])
}

// Without the iMessage module (persona_without_imessage, persona_core_only), or with it switched off in the `modules`
// setting the manager started with, the manager has no Messages connector, even with manager.json's imessage.machine
// set: none is registered, there is no built-in Messages extension, and /api/v1/imessage answers that it is not
// configured.
func TestIMessageManagerWithoutBuiltin(t *testing.T) {
	h := newTestManager(t)
	if _, ok := builtinext.LookupProgram("imessage"); ok { // built in: switched off at run time, absent the same way
		h.SyncModules(moduleswitch.Off("imessage"))
	}
	h.connectors = connector.NewRegistry(nil)
	h.cfg.IMessage = &imessagewire.Config{Machine: "mac"}
	h.attachExtensions(t.Context())
	h.applyIMessage()
	if h.connectors.Get(imessagewire.ID) != nil || h.imessageSurface() != nil || h.imessageRow() != nil {
		t.Fatal("Messages exposed without the built-in")
	}
	mux := http.NewServeMux()
	h.imessageRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/imessage", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/imessage: %d, want 404", rec.Code)
	}
}
