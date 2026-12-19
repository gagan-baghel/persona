package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestManagerMigratesTriageAfterMergingConfigAndHello(t *testing.T) {
	for _, source := range []string{"manager file", "older hub models", "legacy config handoff", "global AI only"} {
		t.Run(source, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "manager.json")
			const defaults = `"ai":{"api":"responses","base_url":"https://models.example.invalid","api_key_file":"fixture-key","model":"global-model"},
				"kb":{"ai":{"model":"background-model"}}`
			const triage = `"inbox":{"triage_ai":{"model":"old-screening"}}`
			config := "{" + defaults + "}"
			var hello assistantwire.Hello
			switch source {
			case "manager file":
				config = "{" + defaults + "," + triage + "}"
			case "older hub models":
				hello.Models.TriageAI = &aiwire.Config{Model: "old-screening"}
			case "legacy config handoff":
				hello.LegacyConfig = json.RawMessage("{" + triage + "}")
			}
			if err := os.WriteFile(file, []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				conn := bus.NewConn(r.Context(), ws)
				peer := rpc.New("test-hub", conn)
				peer.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
					if method == assistantwire.MethodHello {
						return hello, nil
					}
					return struct{}{}, nil
				}
				_ = peer.Serve(r.Context(), conn)
			}))
			defer srv.Close()
			st := &platformtest.MemStore{}
			const path = "/api/v1/model-config/purposes/inbox.triage"
			request := func(ctx context.Context, s *assistant.Service, method, body string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				return w
			}
			read := func(ctx context.Context, s *assistant.Service) (models.ModelRecord, assistantwire.ModelBinding) {
				t.Helper()
				var rec models.ModelRecord
				if _, err := st.Setting(ctx, models.ModelRecordKey("inbox.triage"), &rec); err != nil {
					t.Fatal(err)
				}
				w := request(ctx, s, http.MethodGet, "")
				var view struct{ Purpose models.ModelPurpose }
				if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != http.StatusOK {
					t.Fatalf("read screening after hello: %d %s, %v", w.Code, w.Body, err)
				}
				return rec, view.Purpose.Effective
			}
			run := func(check func(*assistant.Service, context.Context)) {
				b := assistant.NewBusHub(assistant.BusOptions{Hub: srv.URL, Token: "fixture-token", ConfigFile: file})
				s := assistant.New(assistant.Options{Hub: b, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}})
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				done := make(chan error, 1)
				go func() { done <- b.Serve(ctx, s) }()
				defer func() {
					cancel()
					<-done
				}()
				if err := b.Wait(ctx); err != nil {
					t.Fatal(err)
				}
				check(s, ctx)
			}
			explicit := source != "global AI only"
			run(func(s *assistant.Service, ctx context.Context) {
				rec, binding := read(ctx, s)
				if !explicit {
					if rec.Revision != 0 || rec.Binding != (assistantwire.ModelBinding{}) || binding.Provider != "legacy.kb" || binding.Model != "background-model" {
						t.Fatalf("global AI was treated as a separate selection: %+v, %+v", rec, binding)
					}
					return
				}
				if rec.Revision != 1 || rec.Binding != (assistantwire.ModelBinding{Provider: "legacy.triage"}) || binding.Model != "old-screening" {
					t.Fatalf("explicit legacy screening was lost at hello: %+v, %+v", rec, binding)
				}
				res := request(ctx, s, http.MethodPatch, `{"revision":1,"provider":null,"model":null,"effort":null}`)
				if res.Code != http.StatusOK {
					t.Fatalf("follow KB: %d %s", res.Code, res.Body)
				}
			})
			run(func(s *assistant.Service, ctx context.Context) {
				rec, binding := read(ctx, s)
				wantRevision := int64(0)
				if explicit {
					wantRevision = 2
				}
				if rec.Binding != (assistantwire.ModelBinding{}) || rec.Revision != wantRevision {
					t.Fatalf("screening override resurfaced after restart: %+v", rec)
				}
				if binding.Provider != "legacy.kb" || binding.Model != "background-model" {
					t.Fatalf("after restart screening did not follow KB: %+v", binding)
				}
			})
		})
	}
}
