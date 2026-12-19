package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestGitHubMachineGrantPostgres(t *testing.T) {
	ctx := t.Context()
	h := newTestManager(t)
	h.store = isolatedExtensionStore(t)
	h.connectors = connector.NewRegistry(nil)
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{Host: "GitHub.Example.org", FromMachine: "box"}}
	devices := &mockTokenDevices{online: true, token: "synthetic-machine"}
	m := newMachine(h, MachineConfig{ID: "box", Kind: "local"})
	m.peer = devicesPeer{d: devices, id: "box"}
	m.online = true
	h.byID["box"] = m
	request := func(host string, allowed bool) {
		t.Helper()
		got, err := h.ghTokenFor(ctx, "box", host)
		if (err == nil) != allowed || allowed && got != devices.token || !allowed && got != "" {
			t.Errorf("machine access for %q should be %t", host, allowed)
		}
	}
	request("github.example.org", true)
	devices.token = "synthetic-rotated"
	request("github.example.org", true)
	request("github.com", false)
	// The device changes source just before its reply reaches the manager.
	m.peer = devicesPeer{d: revokingGitHubDevices{devices, h}, id: "box"}
	request("github.example.org", false)
	for _, choice := range []githubAuth{{Source: "machine", Machine: "other"}, {Source: "device"}} {
		if err := h.store.PutSetting(ctx, githubAuthKey, choice); err != nil {
			t.Fatal(err)
		}
		request("github.example.org", false)
	}
	// A late machine response cannot repopulate the public reader's cache either.
	h.cfg.GitHub.Auth.Host = ""
	choice := githubAuth{Source: "machine", Machine: "box"}
	if err := h.store.PutSetting(ctx, githubAuthKey, choice); err != nil {
		t.Fatal(err)
	}
	if tok, _, ok, err := h.githubExtToken(ctx, choice, false); err != nil || ok || tok != "" {
		t.Fatal("cached a machine reply after the user switched to device login", err)
	}
	if devices.requests != 4 {
		t.Fatalf("asked the computer %d times", devices.requests)
	}
	if err := h.secretsFor(githubwire.ID).Save(ctx, []byte(`{"host":"github.example.org","token":"synthetic-private"}`)); err != nil {
		t.Fatal(err)
	}
	if tok, _, ok, err := h.githubExtToken(ctx, githubAuth{Source: "device"}, false); err != nil || ok || tok != "" {
		t.Fatal("public API received a private host's grant", err)
	}
}

type revokingGitHubDevices struct {
	*mockTokenDevices
	manager *Manager
}

func (d revokingGitHubDevices) CallNode(ctx context.Context, id, method string, input json.RawMessage) (json.RawMessage, error) {
	out, err := d.mockTokenDevices.CallNode(ctx, id, method, input)
	if err != nil {
		return nil, err
	}
	return out, d.manager.store.PutSetting(ctx, githubAuthKey, githubAuth{Source: "device"})
}

func TestGitHubMissingScopes(t *testing.T) {
	for _, c := range []struct {
		granted []string
		want    []string
	}{
		{[]string{"gist", "read:org", "repo", "workflow"}, nil}, // gh's default
		{[]string{"repo"}, nil},
		{[]string{"public_repo", "notifications"}, []string{"repo"}},
		{[]string{"read:org"}, []string{"repo", "notifications"}},
		{nil, []string{"repo", "notifications"}},
	} {
		var got []string
		for _, m := range githubMissingScopes(t.Context(), c.granted) {
			got = append(got, m.Scope)
			if len(m.Affects) == 0 {
				t.Errorf("%v: %s affects nothing", c.granted, m.Scope)
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: missing %v, want %v", c.granted, got, c.want)
		}
	}
	if m := githubMissingScopes(t.Context(), []string{"public_repo"}); m[0].Affects[2] != i18n.T(i18n.From(t.Context()), "connector-github.public_write") {
		t.Errorf("public_repo: %v", m[0].Affects)
	}
}

// A computer's gh login as GitHub sees it: who, what it may do, what is missing; and the machine's own failures.
func TestGitHubProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer full":
			w.Header().Set("X-OAuth-Scopes", "gist, read:org, repo, workflow")
		case "Bearer narrow":
			w.Header().Set("X-OAuth-Scopes", "read:org")
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"login":"example-user"}`))
	}))
	t.Cleanup(srv.Close)
	h := newTestManager(t)
	h.githubExt.apiRoot = srv.URL
	tok := func(t string, err error) githubwire.TokenSource {
		return func(context.Context, string) (string, error) { return t, err }
	}
	ctx := context.Background()
	if m := h.probeGitHubLogin(ctx, "", "", tok("full", nil)); m.State != "signed_in" || m.Account != "example-user" || len(m.Scopes) != 4 || m.Missing != nil {
		t.Errorf("full: %+v", m)
	}
	if m := h.probeGitHubLogin(ctx, "", "", tok("narrow", nil)); m.State != "signed_in" || len(m.Missing) != 2 {
		t.Errorf("narrow: %+v", m)
	}
	if m := h.probeGitHubLogin(ctx, "", "", tok("stale", nil)); m.State != "not_signed_in" {
		t.Errorf("stale: %+v", m)
	}
	for err, want := range map[error]string{githubwire.ErrOffline: "offline", githubwire.ErrNoMachine: "offline", githubwire.ErrNoGh: "no_gh", githubwire.ErrNodeTooOld: "too_old", githubwire.ErrNotSignedIn: "not_signed_in"} {
		if m := h.probeGitHubLogin(ctx, "", "", tok("", err)); m.State != want {
			t.Errorf("%v: %+v", err, m)
		}
	}
	for _, token := range []string{"gho_exampleaccounta00000000000000000000001", "ghp_abcdefghijklmnopqrstuvwxyz", "github_pat_11ABCDEFG0123456789_abcdef"} {
		m := h.probeGitHubLogin(ctx, "", "", tok("", errors.New("upstream echoed "+token)))
		if m.State != "error" || m.Error != "upstream echoed [token]" {
			t.Error("the computer login error was not redacted")
		}
	}
}
