package extmgr

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
)

type identifiedTestConnector struct {
	id     string
	status connector.Status
	caps   []connector.Capability
	ident  connector.ExtensionIdentity
}

func (c *identifiedTestConnector) ID() string   { return c.id }
func (c *identifiedTestConnector) Name() string { return c.id }
func (c *identifiedTestConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: c.caps, Proxy: true}
}
func (c *identifiedTestConnector) Status(context.Context) connector.Status { return c.status }
func (c *identifiedTestConnector) ExtensionIdentity() (connector.ExtensionIdentity, bool) {
	return c.ident, c.ident.Extension != ""
}

func TestListedConnectorsConfigSourceAndAuthMode(t *testing.T) {
	h := newTestManager(t)
	st := &extensionStore{keepStore: newKeepStore(), rows: map[string]extension.Record{}, secrets: map[string]map[string]string{}}
	h.store = st
	h.connectors = connector.NewRegistry(nil)
	ps := newExtensions(h.dataDirOrTemp(), nil, h.logf)
	ps.reg = extension.NewRegistry(ps.root, st, nil, 0)
	ps.h = h
	h.extensions = ps

	makeManifest := func(id string, withAuth bool) (*extension.Manifest, json.RawMessage) {
		m := &extension.Manifest{
			ManifestVersion: extension.ManifestVersion,
			ID:              id,
			Name:            id,
			Version:         "1.0.0",
			Engines:         extension.Engines{ExtensionProtocol: extension.Protocol},
		}
		if withAuth {
			m.Auth = &extension.AuthSpec{Title: "Sign in"}
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return m, raw
	}

	ctx := context.Background()
	for _, spec := range []struct {
		id       string
		withAuth bool
	}{
		{"public-ext", false},
		{"hostauth-ext", true},
	} {
		_, raw := makeManifest(spec.id, spec.withAuth)
		if err := h.store.(extension.Store).PutExtension(ctx, extension.Record{
			ID:       spec.id,
			Source:   extension.SourceInstalled,
			Version:  "1.0.0",
			Enabled:  true,
			Manifest: raw,
		}); err != nil {
			t.Fatal(err)
		}
	}
	h.addStandardBuiltins(ps.reg)
	builtinM, _ := makeManifest("builtin-ext", false)
	if err := ps.reg.AddBuiltin(builtinM, "", true); err != nil {
		t.Fatal(err)
	}
	hubAuthM, _ := makeManifest("hubjson-auth", true)
	if err := ps.reg.AddHubJSON(hubAuthM, nil, true); err != nil {
		t.Fatal(err)
	}
	hubPubM, _ := makeManifest("hubjson-public", false)
	if err := ps.reg.AddHubJSON(hubPubM, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := ps.reg.Load(ctx); err != nil {
		t.Fatal(err)
	}

	connectors := []connector.Connector{
		&exampleConnector{},
		newTestIMessage(t),
		&identifiedTestConnector{
			id:     "publicstore",
			status: connector.Status{State: connector.StateOK, Via: "public-store"},
			caps:   []connector.Capability{connector.CapStatus},
			ident:  connector.ExtensionIdentity{Extension: "public-ext", Version: "1.0.0", Source: extension.SourceInstalled},
		},
		&identifiedTestConnector{
			id:     "hostauth",
			status: connector.Status{State: connector.StateOK, Via: "oauth"},
			caps:   []connector.Capability{connector.CapStatus},
			ident:  connector.ExtensionIdentity{Extension: "hostauth-ext", Version: "1.0.0", Source: extension.SourceInstalled},
		},
		&identifiedTestConnector{
			id:     "builtinpub",
			status: connector.Status{State: connector.StateOK, Via: "builtin"},
			caps:   []connector.Capability{connector.CapStatus},
			ident:  connector.ExtensionIdentity{Extension: "builtin-ext", Version: "1.0.0", Source: extension.SourceBuiltin},
		},
		&identifiedTestConnector{
			id:     "hubjsonauth",
			status: connector.Status{State: connector.StateOK, Via: "config"},
			caps:   []connector.Capability{connector.CapStatus},
			ident:  connector.ExtensionIdentity{Extension: "hubjson-auth", Version: "1.0.0", Source: extension.SourceHubJSON},
		},
		&identifiedTestConnector{
			id:     "hubjsonpub",
			status: connector.Status{State: connector.StateOK, Via: "public"},
			caps:   []connector.Capability{connector.CapStatus},
			ident:  connector.ExtensionIdentity{Extension: "hubjson-public", Version: "1.0.0", Source: extension.SourceHubJSON},
		},
	}
	for _, c := range connectors {
		if err := h.addConnector(c); err != nil {
			t.Fatalf("add %s: %v", c.ID(), err)
		}
	}

	got := map[string][2]string{}
	for _, info := range h.listedConnectors(ctx, true) {
		got[info.ID] = [2]string{info.ConfigSource, info.AuthMode}
	}

	want := map[string][2]string{
		"example":     {connector.ConfigSourceHubConfig, connector.AuthModeAccount},
		"imessage":    {connector.ConfigSourceExtension, connector.AuthModeNone},
		"publicstore": {connector.ConfigSourceExtension, connector.AuthModeNone},
		"hostauth":    {connector.ConfigSourceExtension, connector.AuthModeAccount},
		"builtinpub":  {connector.ConfigSourceExtension, connector.AuthModeNone},
		"hubjsonauth": {connector.ConfigSourceHubConfig, connector.AuthModeAccount},
		"hubjsonpub":  {connector.ConfigSourceHubConfig, connector.AuthModeNone},
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: got (config_source=%q, auth_mode=%q), want (%q, %q)", id, got[id][0], got[id][1], w[0], w[1])
		}
	}

	// Verify wire serialization on GET /api/v1/connectors includes config_source and auth_mode.
	code, out := call(t, h.routes(), "GET", "/api/v1/connectors", h.cfg.Token, "")
	if code != 200 {
		t.Fatalf("GET /api/v1/connectors: %d %v", code, out)
	}
	wire := map[string][2]string{}
	for _, raw := range out["connectors"].([]any) {
		m := raw.(map[string]any)
		wire[m["id"].(string)] = [2]string{m["config_source"].(string), m["auth_mode"].(string)}
	}
	for id, w := range want {
		if wire[id] != w {
			t.Errorf("wire %s: got %v, want %v", id, wire[id], w)
		}
	}
}
