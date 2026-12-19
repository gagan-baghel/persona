package extmgr

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector/conformance/githubtest"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { githubtest.RunChild() }

func signedInGitHub(t *testing.T) *proc.Conn {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"login":"tester"}`))
	}))
	t.Cleanup(srv.Close)
	return githubtest.Open(t, srv.URL)
}

// A fresh manager with GitHub omitted or disabled exposes no connector,
// account endpoint or tools. A separately admitted installation is independent.
func TestManagerWithoutGitHub(t *testing.T) {
	h := newTestManager(t)
	if _, ok := builtinext.LookupProgram(githubwire.ID); ok { // built in: switched off at run time, absent the same way
		h.SyncModules(moduleswitch.Off("github"))
	}
	h.ctx = t.Context()
	h.connectors = h.newConnectors(nil)
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	h.startConnectors(t.Context())
	t.Cleanup(h.connectors.Stop)
	if c := h.connectors.Get(githubwire.ID); c != nil {
		t.Fatalf("a GitHub connector without the module: %v", c)
	}
	for _, tool := range []string{"github_read", "github_search", "github_comment"} {
		if h.connectors.Owner(tool) != nil || h.connectors.Offers(tool) {
			t.Errorf("%s has an owner without the GitHub module", tool)
		}
	}
	mux := http.NewServeMux()
	h.githubAuthRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/connectors/github/auth", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/connectors/github/auth: %d, want 404", rec.Code)
	}
}
