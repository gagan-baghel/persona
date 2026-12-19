package extmgr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestCoreSocketRelayIndependentOfHost(test *testing.T) {
	for _, state := range []string{"missing", "starting", "panic"} {
		test.Run(state, func(test *testing.T) {
			options := Options{Config: &Config{}, Dir: test.TempDir(), Logf: test.Logf}
			options.AssistantSocket = func(out http.ResponseWriter, req *http.Request) {
				if principalOf(req.Context()).Role != roleFull || out.Header().Get("Cache-Control") != "no-store" {
					test.Error("lost the relay principal or cache policy")
				}
				out.WriteHeader(http.StatusNoContent)
			}
			var manager *Manager
			if state != "missing" {
				manager = New(options)
			}
			if state == "panic" {
				manager.cfg = nil
				func() {
					defer func() {
						if recover() == nil {
							test.Fatal("host did not abort during startup")
						}
					}()
					_ = manager.Run(test.Context())
				}()
				select {
				case <-manager.Stopped():
				default:
					test.Fatal("early abort did not signal stop")
				}
				select {
				case <-manager.Started():
					test.Fatal("aborted host advertised readiness")
				default:
				}
			}
			relay := manager.SocketRelay(options)
			client := newRelayHub(test, relay).client()
			ctx, cancel := context.WithTimeout(test.Context(), 10*time.Second)
			defer cancel()
			for _, pattern := range assistantwire.SocketRoutes {
				method, path, _ := strings.Cut(pattern, " ")
				path = strings.NewReplacer("{id}", "recording", "{mid}", "machine", "{sid}", "session").Replace(path)
				req := relayedFromPhone(ctx, "http://manager"+path)
				req.Method = method
				response, err := client.Do(req)
				if err != nil {
					test.Fatalf("%s: %v", pattern, err)
				}
				response.Body.Close()
				if response.StatusCode != http.StatusNoContent || relay.Serving() != 0 {
					test.Fatalf("%s: %d, serving %d", pattern, response.StatusCode, relay.Serving())
				}
			}
			cancel()
			out := httptest.NewRecorder()
			relay.ServeHTTP(out, httptest.NewRequestWithContext(ctx, "PUT", "/api/v1/recordings/recording/audio", nil))
			if out.Code != http.StatusServiceUnavailable {
				test.Fatalf("non-socket bypassed the gate: %d", out.Code)
			}
		})
	}
}
