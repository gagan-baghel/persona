package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type auditHookStore struct {
	*extensionStore
	mu      sync.Mutex
	onAudit func(id, action string)
}

func (s *auditHookStore) AddExtensionAudit(ctx context.Context, id, action, actor string, detail json.RawMessage) error {
	err := s.extensionStore.AddExtensionAudit(ctx, id, action, actor, detail)
	s.mu.Lock()
	hook := s.onAudit
	s.mu.Unlock()
	if hook != nil {
		hook(id, action)
	}
	return err
}

func installHelperForRouteTest(t *testing.T, h *Manager) {
	t.Helper()
	ctx := context.Background()
	reg := h.extensions.reg
	pv, err := reg.Preview(ctx, "dir:"+helperPackage(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatal(err)
	}
}

func ownerRouteRequest(handler http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestExtensionRoutesConcurrentReadAndMutateRaceFree(t *testing.T) {
	h, _, admin := adminExtensionHub(t)
	installHelperForRouteTest(t, h)
	api := h.routes()
	reg := h.extensions.reg

	const iterations = 40
	errCh := make(chan error, 4)
	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		ctx := context.Background()
		for i := range iterations {
			if err := reg.SetEnabled(ctx, "example-helper", i%2 == 0, "test"); err != nil {
				errCh <- err
				return
			}
			cfg := json.RawMessage(`{"computers":["box-a"]}`)
			if i%2 == 1 {
				cfg = json.RawMessage(`{"computers":["box-b"]}`)
			}
			if err := reg.SetConfig(ctx, "example-helper", cfg, "test"); err != nil {
				errCh <- err
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		for range iterations {
			w := ownerRouteRequest(api, h.cfg.Token, http.MethodGet, "/api/v1/extensions", "")
			if w.Code != http.StatusOK {
				errCh <- errUnexpectedStatus(w.Code, w.Body.String())
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		for range iterations {
			code, _, w := admin.do(http.MethodGet, "/api/v1/admin/extensions", "")
			if code != http.StatusOK {
				errCh <- errUnexpectedStatus(code, w.Body.String())
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		for range iterations {
			code, _, w := admin.do(http.MethodGet, "/api/v1/admin/extensions/example-helper", "")
			if code != http.StatusOK {
				errCh <- errUnexpectedStatus(code, w.Body.String())
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

type statusError struct {
	code int
	body string
}

func (e statusError) Error() string { return e.body }

func errUnexpectedStatus(code int, body string) error {
	return statusError{code: code, body: body}
}

func TestExtensionRoutesConcurrentUninstallReturnsNotFound(t *testing.T) {
	cases := []struct {
		name        string
		auditAction string
		admin       bool
		method      string
		path        string
		body        string
		setup       func(t *testing.T, h *Manager)
	}{
		{
			name:        "extension restart",
			auditAction: "restart",
			method:      http.MethodPost,
			path:        "/api/v1/extensions/example-helper/-/restart",
		},
		{
			name:        "extension enabled",
			auditAction: "disabled",
			method:      http.MethodPut,
			path:        "/api/v1/extensions/example-helper/-/enabled",
			body:        `{"enabled":false}`,
		},
		{
			name:        "extension secret set",
			auditAction: "secret_set",
			method:      http.MethodPut,
			path:        "/api/v1/extensions/example-helper/-/secrets/api_key",
			body:        `{"value":"secret-value"}`,
		},
		{
			name:        "extension secret delete",
			auditAction: "secret_delete",
			method:      http.MethodDelete,
			path:        "/api/v1/extensions/example-helper/-/secrets/api_key",
			setup: func(t *testing.T, h *Manager) {
				if err := h.extensions.reg.SetSecret(context.Background(), "example-helper", "api_key", "secret-value", "test"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:        "extension contribution toggle",
			auditAction: "contribution",
			method:      http.MethodPut,
			path:        "/api/v1/extensions/example-helper/-/contributions/providers/example-ai",
			body:        `{"enabled":false}`,
		},
		{
			name:        "admin restart",
			auditAction: "restart",
			admin:       true,
			method:      http.MethodPost,
			path:        "/api/v1/admin/extensions/example-helper/restart",
			body:        `{}`,
		},
		{
			name:        "admin enabled",
			auditAction: "disabled",
			admin:       true,
			method:      http.MethodPut,
			path:        "/api/v1/admin/extensions/example-helper/enabled",
			body:        `{"enabled":false}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestManager(t)
			store := &auditHookStore{extensionStore: newExtensionStore()}
			h.store = store
			startTestExtensions(t, h)
			admin := b1SignedIn(t, h)
			api := h.routes()
			installHelperForRouteTest(t, h)
			if tc.setup != nil {
				tc.setup(t, h)
			}

			var once sync.Once
			var uninstalled bool
			var uninstallErr error
			store.mu.Lock()
			store.onAudit = func(id, action string) {
				if id == "example-helper" && action == tc.auditAction {
					once.Do(func() {
						uninstalled = true
						uninstallErr = h.extensions.reg.Uninstall(context.Background(), id, false, "concurrent-uninstall")
					})
				}
			}
			store.mu.Unlock()

			var code int
			var body string
			if tc.admin {
				var w *httptest.ResponseRecorder
				code, _, w = admin.do(tc.method, tc.path, tc.body)
				body = w.Body.String()
			} else {
				w := ownerRouteRequest(api, h.cfg.Token, tc.method, tc.path, tc.body)
				code, body = w.Code, w.Body.String()
			}
			if !uninstalled {
				t.Fatalf("audit hook %q never fired (status=%d body=%s)", tc.auditAction, code, body)
			}
			if uninstallErr != nil {
				t.Fatalf("concurrent uninstall failed: %v", uninstallErr)
			}
			if code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (body: %s)", code, body)
			}
		})
	}
}
