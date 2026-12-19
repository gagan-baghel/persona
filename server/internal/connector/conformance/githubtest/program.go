package githubtest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// RunChild serves the registered program in a test process. Only this
// process redirects GitHub traffic to the synthetic upstream.
func RunChild() {
	if len(os.Args) != 4 || os.Args[1] != "github-fixture" {
		return
	}
	run, ok := builtinext.LookupProgram("github")
	http.DefaultTransport = upstream{os.Args[2], os.Args[3] == "inbox"}
	if !ok || run(context.Background(), "1.0.0") != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

type upstream struct {
	address string
	inbox   bool
}

func (u upstream) RoundTrip(r *http.Request) (*http.Response, error) {
	if !u.inbox && r.URL.Path == "/notifications" {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("[]"))}, nil
	}
	if r.URL.Host != "api.github.com" || !strings.HasPrefix(u.address, "127.0.0.1:") {
		return nil, errors.New("unexpected GitHub fixture destination")
	}
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host = "http", u.address
	return (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
}

type memory struct {
	mu   sync.Mutex
	data []byte
}

func (s *memory) Load(context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data, nil
}

func (s *memory) Save(_ context.Context, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = data
	return nil
}

func (s *memory) Delete(ctx context.Context) error { return s.Save(ctx, nil) }

// Start runs the real stdio program with the given owner store. The caller
// selects the source before starting the connector, just as the Manager does.
func Start(t *testing.T, apiRoot string, secrets connectorwire.Secrets, inbox bool) *proc.Conn {
	t.Helper()
	var m serve.Manifest
	for _, desc := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if desc.Module != "github" {
			continue
		}
		var manifest struct {
			Contributes struct{ Connectors []serve.Manifest }
		}
		if err := json.Unmarshal(desc.Manifest, &manifest); err != nil {
			t.Fatal(err)
		}
		if len(manifest.Contributes.Connectors) != 1 {
			t.Fatal("expected one GitHub connector")
		}
		m = manifest.Contributes.Connectors[0]
	}
	if m.ID != "github" {
		t.Fatal("GitHub program is not registered")
	}
	if secrets == nil {
		secrets = &memory{}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	link := &proc.Link{ID: m.ID}
	c := proc.New(proc.Config{ID: m.ID, Name: m.Name, Manifest: m.Of(), Link: link, Secrets: secrets,
		Identity: &connectorwire.ExtensionIdentity{Extension: m.ID, Source: extension.SourceBuiltin, Version: "1.0.0"},
		GhToken: func(_ context.Context, machine, host string) (string, error) {
			if machine == "read-only" {
				return "read-only", nil
			}
			return "example-token", nil
		}})
	mode := "read"
	if inbox {
		mode = "inbox"
	}
	link.Proc = host.Start(t.Context(), host.Spec{ID: m.ID, Command: self, Args: []string{"github-fixture", strings.TrimPrefix(apiRoot, "http://"), mode}, RPC: true, Startup: true,
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{Extension: extension.ExtensionInfo{ID: m.ID, Version: "1.0.0"}, Granted: extension.Permissions{GhLogin: true}, Active: map[string][]string{"connectors": {m.ID}}}, nil
		},
		Handle: func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
			return c.Handle(ctx, strings.TrimPrefix(method, "connector."), raw)
		},
		OnEvent: func(event string, params json.RawMessage) { c.Event(strings.TrimPrefix(event, "connector."), params) },
	})
	t.Cleanup(link.Proc.Stop)
	return c
}

// Open starts the registered program with a synthetic machine login.
func Open(t *testing.T, apiRoot string) *proc.Conn {
	t.Helper()
	return open(t, apiRoot, false)
}

func open(t *testing.T, apiRoot string, inbox bool) *proc.Conn {
	t.Helper()
	c := Start(t, apiRoot, nil, inbox)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := c.SetAuth(ctx, serve.AuthSource{Source: "machine", Machine: "mac"}); err != nil {
		t.Fatal(err)
	}
	go c.Run(t.Context())
	go c.Watch(ctx, func(connectorwire.Scope) {})
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if c.Status(ctx).State == connectorwire.StateOK && len(c.Actions()) == 2 {
			if !inbox {
				return c
			}
			if rows, err := c.Collect(ctx); err == nil && len(rows) > 0 {
				return c
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("GitHub sign-in: %+v", c.Status(ctx))
		case <-tick.C:
		}
	}
}
