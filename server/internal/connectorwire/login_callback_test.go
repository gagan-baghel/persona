package connectorwire

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestLoginCallbackContext(t *testing.T) {
	parent := context.Background()
	if LoginCallbackURL(nil) != "" || LoginCallbackURL(parent) != "" {
		t.Fatal("missing callback must remain empty")
	}
	ctx := WithLoginCallbackURL(parent, "https://example.com/api/v1/auth/oauth/callback")
	if LoginCallbackURL(ctx) != "https://example.com/api/v1/auth/oauth/callback" || LoginCallbackURL(parent) != "" {
		t.Fatal("callback context leaked or was lost")
	}
}

func TestOAuthPromptRoundTrip(t *testing.T) {
	want := Prompt{Kind: PromptOAuth2, State: "synthetic-state", ExpiresAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Prompt
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Kind != want.Kind || got.State != want.State || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Fatalf("lost OAuth fields: %+v", got)
	}
}
