package undelivered

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Regression test for #33481: an Antigravity session/resume auth_required refusal must never
// trigger rapid retries or show misleading "will retry automatically" startup copy. Instead,
// the pending message is retained once as UndeliveredFailed (DeleteOnly=false) with zero
// automatic retries, names the affected launcher without leaking paths or secrets, and delivers
// safely once when the owner clicks Retry after signing back in.
func TestAuthRequiredKeptAsFailedZeroAutoRetriesAndSafeOwnerRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		keepCode string
		keepErr  string
		launcher string
		lang     i18n.Lang
		wantWord string
	}{
		{
			name:     "coded agy_not_logged_in english",
			keepCode: proto.CodeAgyNotLoggedIn,
			keepErr:  "Authentication required",
			launcher: "agy@work",
			lang:     i18n.En,
			wantWord: "agy@work",
		},
		{
			name:     "coded agy_not_logged_in zh-Hans",
			keepCode: proto.CodeAgyNotLoggedIn,
			keepErr:  "Authentication required",
			launcher: "agy",
			lang:     i18n.ZhHans,
			wantWord: "agy",
		},
		{
			name:     "coded agy_not_logged_in ja",
			keepCode: proto.CodeAgyNotLoggedIn,
			keepErr:  "Authentication required",
			launcher: "agy",
			lang:     i18n.Ja,
			wantWord: "agy",
		},
		{
			name:     "legacy first send without recognizable auth text",
			keepCode: "auth_required",
			keepErr:  "provider detail private-value",
			launcher: "/private/private-value",
			lang:     i18n.En,
			wantWord: "Antigravity",
		},
		{
			name:     "rolling upgrade older hub 502 internal Authentication required",
			keepCode: "internal",
			keepErr:  "Authentication required",
			launcher: "",
			lang:     i18n.En,
			wantWord: "Antigravity",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newBook(t)
			var mu sync.Mutex
			tries, sent := 0, 0
			refuse := true
			h.HandleCalls(func(_ context.Context, _, method string, _ any) (any, error) {
				if method != assistantwire.DeviceSessionSend {
					return nil, nil
				}
				mu.Lock()
				defer mu.Unlock()
				tries++
				if refuse {
					return nil, &rpc.Error{
						Code:    tc.keepCode,
						Message: tc.keepErr,
						Data:    json.RawMessage(`{"delivered":"none","retryable":false,"launcher":"agy@work"}`),
					}
				}
				sent++
				return nil, nil
			})

			shown, err := c.KeepUndelivered(context.Background(), assistantwire.KeepUndeliveredParams{
				MachineID: "server",
				SessionID: "conv1",
				Params:    map[string]any{"client_msg_id": "msg-auth-1", "text": "keep my message"},
				Code:      tc.keepCode,
				Error:     tc.keepErr,
				Launcher:  tc.launcher,
				Lang:      string(tc.lang),
			})
			if err != nil {
				t.Fatalf("KeepUndelivered: %v", err)
			}
			if shown.State != proto.UndeliveredFailed || shown.DeleteOnly || shown.NextAt != nil {
				t.Fatalf("initial shown = %+v, want state=failed delete_only=false next_at=nil", shown)
			}
			initial, _ := c.Views(t.Context())
			if q := initial["conv1"]; len(q) != 1 || !q[0].TriedAt.IsZero() || !q[0].NextAt.IsZero() || q[0].Shown().Text != "keep my message" {
				t.Fatalf("expected one retained message with no retry pending, got %+v", q)
			}
			if !strings.Contains(shown.Error, tc.wantWord) || strings.Contains(shown.Error, "private-value") {
				t.Fatalf("error copy = %q, want launcher/name %q", shown.Error, tc.wantWord)
			}
			if shown.Error == i18n.T(tc.lang, "assistant-undelivered.not_started") {
				t.Fatalf("error copy must not fall back to transient startup copy: %q", shown.Error)
			}

			// Simulate runQueue immediately publishing idle and 50 working/idle flips + backoff ticks across 24h.
			now := time.Now().UTC()
			for range 50 {
				c.Seen(assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: proto.StatusWorking}}})
				c.undeliveredPass(context.Background(), now)
				c.Seen(assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: proto.StatusIdle}}})
				c.undeliveredPass(context.Background(), now)
			}
			for _, delta := range []time.Duration{15 * time.Second, time.Minute, 10 * time.Minute, time.Hour, 24 * time.Hour} {
				c.undeliveredPass(context.Background(), now.Add(delta))
			}
			mu.Lock()
			autoTries := tries
			mu.Unlock()
			if autoTries != 0 {
				t.Fatalf("automatic retries = %d, want 0", autoTries)
			}

			// Owner taps Retry before signing in: tries exactly once and returns to failed with 0 follow-up retries.
			c.Routes()
			retryRoute := h.Route("POST /api/v1/assistant/conversations/{id}/undelivered/{msg}/retry")
			invokeRetry := func() {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/conv1/undelivered/msg-auth-1/retry", nil)
				req.SetPathValue("id", "conv1")
				req.SetPathValue("msg", "msg-auth-1")
				rec := httptest.NewRecorder()
				retryRoute(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("Retry status = %d: %s", rec.Code, rec.Body)
				}
			}
			invokeRetry()
			c.undeliveredPass(context.Background(), time.Now().UTC())
			c.Seen(assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: proto.StatusIdle}}})
			c.undeliveredPass(context.Background(), time.Now().UTC().Add(time.Hour))
			mu.Lock()
			afterFailedRetry := tries
			mu.Unlock()
			if afterFailedRetry != 1 {
				t.Fatalf("tries after still-signed-out Retry = %d, want 1", afterFailedRetry)
			}
			views, _ := c.Views(context.Background())
			if q := views["conv1"]; len(q) != 1 || q[0].State != proto.UndeliveredFailed || q[0].SignedOut || strings.Contains(q[0].Error, "private-value") || !strings.Contains(q[0].Error, "agy@work") {
				t.Fatalf("row after failed owner retry = %+v, want failed retryable row naming agy@work", q)
			}

			// Owner signs in and taps Retry: delivered exactly once under original client_msg_id and removed.
			mu.Lock()
			refuse = false
			mu.Unlock()
			invokeRetry()
			c.undeliveredPass(context.Background(), time.Now().UTC())
			mu.Lock()
			finalTries, finalSent := tries, sent
			mu.Unlock()
			if finalTries != 2 || finalSent != 1 {
				t.Fatalf("after recovery Retry: tries=%d sent=%d, want 2 and 1", finalTries, finalSent)
			}
			if c.HasKept(context.Background(), "conv1", "msg-auth-1") {
				t.Fatal("kept message remained after successful owner Retry")
			}
		})
	}
}

func TestWaitingMessageHittingAuthRequiredStopsRetrying(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{
			name: "coded agy_not_logged_in",
			err:  &rpc.Error{Code: proto.CodeAgyNotLoggedIn, Message: "Authentication required", Data: json.RawMessage(`{"delivered":"none","retryable":false,"launcher":"agy"}`)},
		},
		{
			name: "legacy auth_required",
			err:  &rpc.Error{Code: "auth_required", Message: "Native Antigravity authentication refresh failed."},
		},
		{
			name: "legacy uncoded Authentication required",
			err:  &rpc.Error{Code: "", Message: "Authentication required"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newBook(t)
			keep(t, c, "msg-wait-1", "queued while offline")
			tries := 0
			h.HandleCalls(func(_ context.Context, _, method string, _ any) (any, error) {
				if method == assistantwire.DeviceSessionSend {
					tries++
					return nil, tc.err
				}
				return nil, nil
			})
			c.Seen(assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: proto.StatusIdle}}})
			now := time.Now().UTC()
			c.undeliveredPass(context.Background(), now)
			c.Seen(assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: proto.StatusWorking}}})
			c.undeliveredPass(context.Background(), now)
			c.Seen(assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: proto.StatusIdle}}})
			c.undeliveredPass(context.Background(), now.Add(time.Hour))
			if tries != 1 {
				t.Fatalf("tries = %d, want 1 (must stop retrying once auth_required is seen)", tries)
			}
			views, _ := c.Views(context.Background())
			if q := views["conv1"]; len(q) != 1 || q[0].State != proto.UndeliveredFailed || q[0].SignedOut {
				t.Fatalf("row = %+v, want single failed retryable row", q)
			}
		})
	}
}
