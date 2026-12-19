package program

import (
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
)

func TestDeviceGrantIsHostBoundAndRevokedInPlace(t *testing.T) {
	ctx := t.Context()
	f := newTwoAccounts(t)
	s := &checkpoints{data: []byte(`{"token":"` + tokenA + `"}`)}
	open := func(host string) *connector {
		t.Helper()
		c, _ := f.session(t, s)
		c.host = gh.Host(host)
		if _, err := c.setAuth(ctx, wire.ConnectorAuthSource{Source: gh.SourceDevice}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	check := func(c *connector, allowed bool) {
		t.Helper()
		_, err := gh.Resolve(ctx, false, gh.Ask, c.tokenNow, c.identify)
		if allowed && err != nil || !allowed && !errors.Is(err, gh.ErrUnauthorized) || c.current().Known() != allowed {
			t.Fatalf("access for %q should be %t, got %v", c.host, allowed, err)
		}
	}
	check(open("Code.Example.org"), true)
	check(open("github.com"), false)
	c := open("code.example.org")
	check(c, true)
	f.revoke(tokenA)
	check(c, false)
	check(open("code.example.org"), false)
	if strings.Contains(string(s.data), tokenA) || c.saved.Account == nil {
		t.Fatal("revocation should remove just the grant, retaining the account checkpoint")
	}

	s.data = []byte(`{"token":"` + tokenB + `","host":123}`)
	c, _ = f.session(t, s)
	if _, err := c.setAuth(ctx, wire.ConnectorAuthSource{Source: gh.SourceDevice}); err == nil || c.current().Known() {
		t.Fatal("a malformed host was treated as a legacy grant")
	}
}

func TestRefusedTokenIsFetchedAgainOnce(t *testing.T) {
	for _, next := range []string{tokenA, oldToken, ""} {
		name := map[string]string{tokenA: "rotated", oldToken: "still refused", "": "offline"}[next]
		t.Run(name, func(t *testing.T) {
			c, h := newTwoAccounts(t).session(t, nil, oldToken)
			var fetched atomic.Int32
			h.Answer("connector.credentials.gh_token", func(json.RawMessage) (any, error) {
				if fetched.Add(1) == 1 {
					return wire.ConnectorGhToken{Token: oldToken}, nil
				}
				if next == "" {
					return nil, errors.New("offline")
				}
				return wire.ConnectorGhToken{Token: next}, nil
			})
			a, err := gh.Resolve(t.Context(), false, gh.Ask, c.tokenNow, c.identify)
			if next == tokenA {
				if err != nil || a.Login() != loginA || accountStatus(c).LastSync.IsZero() {
					t.Fatal("the refreshed credential did not restore the login")
				}
				if _, err = c.tokenNow(t.Context()); err != nil || strings.Contains(string(h.Secret(id)), tokenA) {
					t.Fatal("machine credentials must stay in memory")
				}
			} else if err == nil || c.current().Known() || accountStatus(c).State != wire.ConnectorStateNotSignedIn {
				t.Fatal("a rejected credential retained account access")
			}
			if n := fetched.Load(); n != 2 {
				t.Fatalf("asked for a token %d times", n)
			}
		})
	}
}

func TestOfflineMachine(t *testing.T) {
	c, h := newTwoAccounts(t).session(t, nil, tokenA)
	checkLoginWithMachine := func() error {
		_, err := gh.Resolve(t.Context(), false, gh.Ask, c.tokenNow, c.identify)
		return err
	}
	if err := checkLoginWithMachine(); err != nil {
		t.Fatal(err)
	}
	h.Answer("connector.credentials.gh_token", func(json.RawMessage) (any, error) {
		return nil, errors.New("offline")
	})
	online := func(machine string) {
		t.Helper()
		if err := h.Call("connector.machines.online", wire.ConnectorMachineParams{Contribution: id, Machine: machine}, nil); err != nil {
			t.Fatal(err)
		}
	}
	online("other")
	if err := checkLoginWithMachine(); err != nil || len(c.wake) != 0 {
		t.Fatal("an unrelated computer invalidated the cached credential")
	}
	online("first")
	if len(c.wake) != 1 || checkLoginWithMachine() == nil || c.current().Known() {
		t.Fatal("the selected computer must refresh its credential on reconnect")
	}
}

func TestRateStatusLocalization(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		t.Run(lang, func(t *testing.T) {
			c := &connector{}
			p := c.program()
			h := exttest.StartWith(t, p.Manifest, exttest.Serve(t, p), func(init *wire.InitializeParams) { init.Hub.Locale = lang })
			c.pausedUntil = time.Now().Add(time.Hour)
			for _, tc := range []struct{ state, want, key string }{
				{wire.ConnectorStateOk, wire.ConnectorStateRateLimited, "rate_limited"},
				{wire.ConnectorStateNotSignedIn, wire.ConnectorStateNotSignedIn, "signed_out"},
				{wire.ConnectorStateError, wire.ConnectorStateError, "check_failed"},
			} {
				c.status = wire.ConnectorStatus{State: tc.state, Error: oldToken}
				var st wire.ConnectorStatus
				if err := h.Call("connector.status", wire.ConnectorParams{Contribution: id}, &st); err != nil {
					t.Fatal(err)
				}
				if st.State != tc.want || st.Error == "" || st.Error != translations[lang][tc.key] || strings.Contains(st.Error, oldToken) {
					t.Errorf("expected localized, redacted %s", tc.key)
				}
			}
		})
	}
}
