package extmgr

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestConnectorOAuthStoreSingleConsumption(t *testing.T) {
	// A denial consumes the state without invoking the provider or audit infrastructure.
	h := &Manager{}
	state := strings.Repeat("a", 43)
	if err := h.connectorOAuth.register(&connectorOAuthSession{id: "example", actor: "owner", state: state, step: "oauth", expires: time.Now().Add(time.Minute), prompt: connector.Prompt{Step: "oauth"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.connectorOAuth.poll("example", "other", "oauth"); ok {
		t.Fatal("another actor observed authorization")
	}
	var consumed atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, found := h.completeConnectorOAuth(context.Background(), extwire.LoopbackAuthCallbackParams{Token: state, State: wire.AuthPromptState(state), ErrorReason: "access_denied"})
			if !found {
				t.Error("missing session")
			}
			if res.Outcome == extwire.LoopbackOutcomeOAuthError {
				consumed.Add(1)
			}
		}()
	}
	wg.Wait()
	if consumed.Load() != 1 {
		t.Fatalf("consumed %d times", consumed.Load())
	}
	if p, ok := h.connectorOAuth.poll("example", "owner", "oauth"); !ok || p.Error == "" {
		t.Fatal("denial did not stop polling with an error")
	}
}

func TestConnectorOAuthDeliversCodeAndPollsCompletion(t *testing.T) {
	h := &Manager{}
	state := strings.Repeat("b", 43)
	calls := 0
	callback := "https://example.com/api/v1/auth/oauth/callback"
	err := h.connectorOAuth.register(&connectorOAuthSession{id: "extension:example", actor: "owner", state: state, step: "authorize", callback: callback, expires: time.Now().Add(time.Minute), prompt: connector.Prompt{Kind: "oauth2", Step: "authorize"}, complete: func(_ context.Context, values map[string]string) (connector.Prompt, error) {
		calls++
		if values["code"] != "synthetic-code" || values["state"] != state || values["callback_url"] != callback {
			t.Fatal("callback fields lost")
		}
		return connector.Prompt{Done: true, Account: "example"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	wrong, _ := h.completeConnectorOAuth(context.Background(), extwire.LoopbackAuthCallbackParams{Token: state, State: "wrong", Code: "synthetic-code"})
	if wrong.Outcome != extwire.LoopbackOutcomeInvalidOrExpired || calls != 0 {
		t.Fatal("mismatched state consumed authorization")
	}
	params := extwire.LoopbackAuthCallbackParams{Token: state, State: wire.AuthPromptState(state), Code: "synthetic-code"}
	result, found := h.completeConnectorOAuth(context.Background(), params)
	if !found || result.Outcome != extwire.LoopbackOutcomeCompleted || calls != 1 {
		t.Fatalf("completion %+v calls=%d", result, calls)
	}
	if prompt, ok := h.connectorOAuth.poll("extension:example", "owner", "authorize"); !ok || !prompt.Done || prompt.Account != "example" {
		t.Fatal("completed callback not delivered to polling actor")
	}
	h.completeConnectorOAuth(context.Background(), params)
	if calls != 1 {
		t.Fatal("callback replayed")
	}
}

func TestConnectorOAuthExpirationCapacityAndCancellation(t *testing.T) {
	store := &connectorOAuthStore{}
	for i := range 64 {
		if err := store.register(&connectorOAuthSession{id: fmt.Sprint(i), state: fmt.Sprintf("%043d", i), step: "authorize", actor: "owner", expires: time.Now().Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.register(&connectorOAuthSession{id: "extra", state: strings.Repeat("z", 43), expires: time.Now().Add(time.Minute)}); err == nil {
		t.Fatal("unbounded authorization sessions")
	}
	store.cancel("0")
	if _, ok := store.poll("0", "owner", "authorize"); ok {
		t.Fatal("cancelled session still polled")
	}
	store.mu.Lock()
	store.sessions[fmt.Sprintf("%043d", 1)].expires = time.Now().Add(-time.Second)
	store.mu.Unlock()
	prompt, ok := store.poll("1", "owner", "authorize")
	if !ok || prompt.Kind != "" || prompt.Error == "" {
		t.Fatal("expired session did not stop polling")
	}
	if err := store.register(&connectorOAuthSession{id: "expired", state: strings.Repeat("e", 43), expires: time.Now().Add(-time.Second)}); err == nil {
		t.Fatal("expired prompt registered")
	}
}
