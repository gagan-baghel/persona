package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const refreshRef = "exv://Example/item/gw"

type refreshProvider struct {
	*fakeLauncherSecrets
	refresh func() (string, error)
}

func (p refreshProvider) ChannelSecret(context.Context, string, string) (string, error) {
	return p.refresh()
}

func (p refreshProvider) RefreshLauncherSecret(context.Context, string, string, string) error {
	_, err := p.refresh()
	return err
}

func refreshService(t *testing.T) (*Component, *serviceHost, *fakeLauncherSecrets) {
	t.Helper()
	s, h, _ := modelService(t)
	vault := &fakeLauncherSecrets{values: map[string]string{refreshRef: fakeKey}}
	h.refs = vault
	body := `{"base_url":"https://gw.example.com","api_key_reference":"` + refreshRef + `",
		"endpoints":["anthropic_messages"],"bindings":[{"runtime":"claude","alias":"gw-claude"}]}`
	if status, _ := launcherCall(t, h, "PUT", "/api/v1/execution/channels/gw", body); status != 200 {
		t.Fatalf("save channel: %d", status)
	}
	return s, h, vault
}

func TestSecretRefreshProtocol(t *testing.T) {
	s, h, vault := refreshService(t)
	if status, _ := launcherCall(t, h, "POST", "/api/v1/launchers", `{"name":"own","base_url":"https://own.example.com","model":"m1","api_key_reference":"`+refreshRef+`"}`); status != 200 {
		t.Fatalf("save launcher: %d", status)
	}
	check := func(t *testing.T, code string, provider LauncherSecrets) {
		t.Helper()
		h.mu.Lock()
		h.refs = provider
		h.mu.Unlock()
		want := http.StatusServiceUnavailable
		switch code {
		case "not_found", "refused", "no_provider", "not_reference":
			want = http.StatusConflict
		}
		for _, path := range []string{"launchers/own/refresh-key", "execution/channels/gw/rotate-key"} {
			status, body := launcherCall(t, h, "POST", "/api/v1/"+path, "")
			var response struct {
				Code       string `json:"code"`
				SecretCode string `json:"secret_code"`
				Kept       *bool  `json:"kept"`
			}
			kept := want == 503 || strings.HasPrefix(path, "execution/")
			if json.Unmarshal([]byte(body), &response) != nil || status != want || response.Code != proto.CodeLauncherKeyUnresolved ||
				response.SecretCode != code || response.Kept == nil || *response.Kept != kept ||
				strings.Contains(body, fakeKey) || strings.Contains(body, refreshRef) {
				t.Errorf("%s: unsafe or unexpected response, status %d, want %d kept=%t", path, status, want, kept)
			}
		}
	}
	for _, code := range []string{"not_found", "refused", "no_provider", "not_reference", "not_signed_in", "provider_off", "rate_limited", "failed", "too_long", "future_code"} {
		t.Run(code, func(t *testing.T) {
			check(t, code, refreshProvider{vault, func() (string, error) {
				failure := NewSecretResolutionError(code, 2.75, i18n.Err("extension-status.failed"), errors.New(fakeKey))
				return "", fmt.Errorf("%s: %w", refreshRef, failure)
			}})
		})
	}
	t.Run("missing provider", func(t *testing.T) { check(t, "no_provider", nil) })
	assertChannelKey(t, s, fakeKey)
}

func assertChannelKey(t *testing.T, s *Component, expected string) {
	t.Helper()
	catalog, err := s.ReadChannelCatalog(t.Context())
	if err != nil || len(catalog) != 1 {
		t.Fatal("cannot read channel")
	}
	if value, err := s.OpenKey(catalog[0].KeySealed); err != nil || value != expected {
		t.Fatal("stored channel key changed unexpectedly")
	}
}

func TestConcurrentChannelRotationKeepsNewerKey(t *testing.T) {
	s, h, vault := refreshService(t)
	started, resume := make(chan struct{}), make(chan struct{})
	provider := refreshProvider{vault, func() (string, error) {
		select {
		case <-started:
			return "newer-value", nil
		default:
			close(started)
			<-resume
			return "stale-value", nil
		}
	}}
	h.mu.Lock()
	h.refs = provider
	h.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := s.rotateChannelKey(t.Context(), "gw", nil)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("rotation did not call the provider: %v", err)
	}
	_, err := s.rotateChannelKey(t.Context(), "gw", nil)
	close(resume)
	if stale := <-done; err != nil || !errors.Is(stale, ErrChannelRevision) {
		t.Fatal("a late provider answer must conflict even with the same reference and no explicit revision")
	}
	assertChannelKey(t, s, "newer-value")
}
