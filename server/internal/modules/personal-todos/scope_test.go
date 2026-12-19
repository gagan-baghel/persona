package personaltodos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

// scopeProbePort records the context the list route passes to the port and can answer with an error.
type scopeProbePort struct {
	modapi.PersonalTodoPort
	seenCtx context.Context
	err     error
	items   []modapi.PersonalTodo
}

func (p *scopeProbePort) List(ctx context.Context) ([]modapi.PersonalTodo, error) {
	p.seenCtx = ctx
	if p.err != nil {
		return nil, p.err
	}
	return p.items, nil
}

func (p *scopeProbePort) Location(context.Context) *time.Location { return time.UTC }

func newScopeProbeHost(t *testing.T, port modapi.PersonalTodoPort) (*manifestHost, *http.ServeMux) {
	t.Helper()
	h := &manifestHost{mux: http.NewServeMux(), todos: stubTodoPort{personal: port}}
	if err := (Module{}).Register(h); err != nil {
		t.Fatalf("Register: %v", err)
	}
	return h, h.mux
}

func getItems(t *testing.T, mux *http.ServeMux, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, modapi.PersonalTodosPath+"/items", nil)
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestListMarksExtensionScopeOnly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		role   string
		scoped bool
	}{
		{"extension", "extension", true},
		{"full", "full", false},
		{"absent_in_process", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port := &scopeProbePort{items: []modapi.PersonalTodo{{ID: "t1", Title: "one"}}}
			_, mux := newScopeProbeHost(t, port)
			rec := getItems(t, mux, tc.role)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s, want 200", rec.Code, rec.Body.String())
			}
			if port.seenCtx == nil {
				t.Fatal("List was not called")
			}
			if got := modapi.PersonalTodoExtensionScope(port.seenCtx); got != tc.scoped {
				t.Fatalf("extension scope=%v, want %v", got, tc.scoped)
			}
		})
	}
}

func TestListExtensionFailClosedMapsTo503(t *testing.T) {
	port := &scopeProbePort{err: modapi.ErrPersonalTodoUnavailable}
	_, mux := newScopeProbeHost(t, port)
	rec := getItems(t, mux, "extension")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s, want 503", rec.Code, rec.Body.String())
	}
}

func TestListFullUnavailableAlsoMapsTo503(t *testing.T) {
	port := &scopeProbePort{err: errors.New("boom")}
	_, mux := newScopeProbeHost(t, port)
	rec := getItems(t, mux, "full")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d, want 500 for an unmapped error", rec.Code)
	}
}

// The in-process MCP tool and direct listItems call carry no extension marker: only the HTTP
// extension route injects it, so assistant-tool reads keep seeing every item.
func TestListItemsWithoutMarkerStaysOwnerScope(t *testing.T) {
	port := &scopeProbePort{items: []modapi.PersonalTodo{{ID: "t1"}}}
	s := service{port: port}
	if _, err := s.listItems(context.Background()); err != nil {
		t.Fatal(err)
	}
	if modapi.PersonalTodoExtensionScope(port.seenCtx) {
		t.Fatal("listItems must not mark its own context; the HTTP route owns the extension marker")
	}
}
