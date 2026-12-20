package httpauth

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestFixedOAuthCallbackNeverReflectsQuery(t *testing.T) {
	state := strings.Repeat("a", 43)
	req := httptest.NewRequest("GET", "https://example.com/api/v1/auth/oauth/callback?state="+state+"&code=synthetic-secret-code", nil)
	w := httptest.NewRecorder()
	OAuthCallback(w, req, i18n.Lang("en"), func(_ context.Context, p extwire.LoopbackAuthCallbackParams) extwire.LoopbackAuthOutcome {
		if p.Token != state || string(p.State) != state || p.Code != "synthetic-secret-code" {
			t.Fatal("callback values lost")
		}
		return extwire.LoopbackOutcomeCompleted
	})
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	if strings.Contains(w.Body.String(), state) || strings.Contains(w.Body.String(), "synthetic-secret-code") {
		t.Fatal("query reflected")
	}
	for key, want := range map[string]string{"Content-Security-Policy": "default-src 'none'", "Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY"} {
		if got := w.Header().Get(key); got != want {
			t.Errorf("%s: %q", key, got)
		}
	}
}
