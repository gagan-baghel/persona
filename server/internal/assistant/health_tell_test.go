//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestHealthTellReceiptBeforeModelWork(t *testing.T) {
	s, f, st := healthTellService(t)
	gate := make(chan struct{})
	defer close(gate)
	f.beforeAssistantSend = func() { <-gate }
	f.beforeSend = func() { <-gate }
	start := time.Now()
	r := tellHealth(t, s, "receipt-client", "  private\u0000 note\n\tkept  ")
	if time.Since(start) >= time.Second || r.Status != "received" {
		t.Fatalf("slow or incorrect receipt: %+v", r)
	}
	if got := st.Row(t, r.ID); got.Text != "private note\n\tkept" || got.Source != "shortcut" {
		t.Fatalf("stored: %+v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Method == DeviceAssistantSend || c.Method == assistantwire.DeviceSessionSendOnce {
			t.Fatalf("node work before receipt: %+v", c)
		}
	}
}
func TestHealthTellRoles(t *testing.T) {
	for _, tc := range []struct {
		role, body string
		code       int
	}{
		{"full", `{"client_id":"full-client","text":"note"}`, 202},
		{"answer", `{"client_id":"watch-client","text":"note"}`, 202},
		{"extension", `{"client_id":"extension-client","text":"note"}`, 403},
		{"scoped", `{"client_id":"scoped-client","text":"note"}`, 403},
		{"answer", `{"client_id":"empty-client","text":" \u0000 "}`, 400},
		{"answer", `{"client_id":"bad","text":"note"}`, 400},
		{"answer", `{"client_id":"large-client","text":"` + strings.Repeat("a", 8193) + `"}`, 400},
		{"answer", `{"client_id":"body-client","text":"` + strings.Repeat("a", 17000) + `"}`, 400},
		{"answer", `{`, 400},
	} {
		t.Run(tc.role+"/"+http.StatusText(tc.code), func(t *testing.T) {
			s, _, _ := healthTellService(t)
			w := intakeHTTP(s, "POST", "/api/v1/assistant/health/tell", tc.body, tc.role)
			if w.Code != tc.code {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	s, _, st := healthTellService(t)
	st.FailWrites = true
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/tell", `{"client_id":"fail-client","text":"note"}`, "answer"); w.Code != 500 {
		t.Fatalf("write failure: %d", w.Code)
	}
	s2 := newServiceOn(t, healthHub(), &memStore{})
	if w := intakeHTTP(s2, "POST", "/api/v1/assistant/health/tell", `{"client_id":"no-store","text":"note"}`, "answer"); w.Code != 503 {
		t.Fatalf("no store: %d", w.Code)
	}
}
func TestHealthTellRetryReceipt(t *testing.T) {
	s, _, st := healthTellService(t)
	a := tellHealth(t, s, "retry-client", "first")
	b := tellHealth(t, s, "retry-client", "different")
	if a.ID != b.ID || a.Duplicate || !b.Duplicate || len(st.Rows) != 1 || st.Row(t, a.ID).Text != "first" {
		t.Fatalf("receipts: %+v %+v", a, b)
	}
}
