package program

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
)

const issuedCode = `{"device_code":"private-code","user_code":"EXMP-0001","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`

func deviceSession(t *testing.T, locale string, exchange http.HandlerFunc) (*connector, *exttest.Host) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/device/code", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_id") != gh.CLIClientID || r.FormValue("scope") != "repo" {
			t.Error("wrong device flow client or scope")
		}
		_, _ = w.Write([]byte(issuedCode))
	})
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("device_code") != "private-code" || r.FormValue("client_id") != gh.CLIClientID {
			t.Error("wrong device exchange")
		}
		exchange(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := &connector{}
	p := c.program()
	h := exttest.StartWith(t, p.Manifest, exttest.Serve(t, p), func(init *wire.InitializeParams) { init.Hub.Locale = locale })
	c.web = srv.URL
	if _, err := c.setAuth(t.Context(), wire.ConnectorAuthSource{Source: "device"}); err != nil {
		t.Fatal(err)
	}
	prompt, err := c.login(t.Context(), wire.ConnectorLoginParams{})
	if err != nil || prompt.UserCode != "EXMP-0001" || prompt.Interval != 5 || prompt.Hint == "" || prompt.Hint != translations[locale]["device_hint"] {
		t.Fatalf("unexpected device prompt %+v %v", prompt, err)
	}
	return c, h
}

func TestPollDeviceIgnoresSupersededFlow(t *testing.T) {
	for _, action := range []string{"logout", "another code", "machine"} {
		t.Run(action, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			c, h := deviceSession(t, "en", func(w http.ResponseWriter, r *http.Request) {
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"discard-me"}`))
			})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			ctx := t.Context()
			done := make(chan error, 1)
			go func() { _, err := c.login(ctx, wire.ConnectorLoginParams{Step: "device"}); done <- err }()
			await(t, started, "device exchange")
			var err error
			switch action {
			case "logout":
				_, err = c.logout(ctx, wire.ConnectorParams{})
			case "another code":
				_, err = c.login(ctx, wire.ConnectorLoginParams{})
			case "machine":
				_, err = c.setAuth(ctx, wire.ConnectorAuthSource{Source: "machine", Machine: "other"})
			}
			if err != nil {
				t.Fatal(err)
			}
			resume()
			if err := await(t, done, "stale login"); !errors.Is(err, gh.ErrAccountChanged) || c.current().Token() != "" || strings.Contains(string(h.Secret(id)), "discard-me") {
				t.Fatal("a superseded login was adopted")
			}
		})
	}
}

func TestDeviceLoginRefused(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		t.Run(lang, func(t *testing.T) {
			for _, reason := range []string{"expired_token", "access_denied"} {
				c, h := deviceSession(t, lang, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]string{"error": reason, "error_description": "private-code"})
				})
				p, err := c.login(t.Context(), wire.ConnectorLoginParams{Step: "device"})
				if err != nil || p.Done || p.UserCode == "" || p.Error == "" || p.Error != translations[lang][reason] || len(h.Secret(id)) != 0 {
					t.Fatalf("restart after %s: %+v %v", reason, p, err)
				}
			}
		})
	}
}

func TestPollDeviceConcurrentIntervalRace(t *testing.T) {
	c, _ := deviceSession(t, "en", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"error":"slow_down"}`)) })
	const attempts = 12
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			p, err := c.login(t.Context(), wire.ConnectorLoginParams{Step: "device"})
			if err != nil || p.Done || p.Interval < 10 {
				t.Errorf("poll: %+v %v", p, err)
			}
		})
	}
	wg.Wait()
	if _, _, interval := c.pending.Prompt(); interval != 5+attempts*5 {
		t.Errorf("backoff interval = %d", interval)
	}
}

func TestSaveDeviceFailureDoesNotPoisonInMemoryState(t *testing.T) {
	c, h := deviceSession(t, "en", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"access_token":"new-grant"}`)) })
	h.Answer("connector.secrets.save", func(json.RawMessage) (any, error) { return nil, errors.New("storage unavailable") })
	if _, err := c.login(t.Context(), wire.ConnectorLoginParams{Step: "device"}); err == nil || c.current().Token() != "" || c.saved.Token != "" {
		t.Fatal("failed save made a grant available")
	}
	h.Answer("connector.secrets.save", nil)
	if p, err := c.login(t.Context(), wire.ConnectorLoginParams{Step: "device"}); err != nil || !p.Done || c.current().Token() != "new-grant" {
		t.Fatalf("retry: %+v %v", p, err)
	}
	if _, err := c.logout(t.Context(), wire.ConnectorParams{}); err != nil || strings.Contains(string(h.Secret(id)), "new-grant") || c.current().Token() != "" {
		t.Fatal("logout retained a credential")
	}
}
