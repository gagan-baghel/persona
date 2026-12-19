package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestMachineSection(t *testing.T) {
	viewer, err := url.Parse("https://hub.example.com/api/rdp-viewer/?theme=system")
	if err != nil {
		t.Fatal(err)
	}
	const machine = "example-desktop"
	cfg := config{ViewerURL: viewer, Targets: map[string]rdpTarget{machine: {}}}
	host := exttest.Start(t, manifest, exttest.Serve(t, ext.Program{
		ID: extensionID, Version: "0.1.0", Manifest: manifest,
		UI: map[string]ext.Page{extensionID: {Render: func(_ context.Context, r *ext.UIRequest) (*wire.View, error) {
			return machineSection(cfg, "m-abc123", r)
		}}},
	}))
	req := wire.UIParams{Contribution: extensionID, Placement: wire.PlacementMachineSection, Platform: wire.PlatformWeb,
		Locale: "zh-Hans-CN", Size: wire.SizeFull, UIVersion: 2, Machine: &wire.UIMachine{ID: machine, Online: true}}
	render := func(t *testing.T) wire.Component {
		t.Helper()
		var view wire.View
		if err := host.Call("ui.render", req, &view); err != nil {
			t.Fatal(err)
		}
		if err := wire.CheckView(&view); err != nil {
			t.Fatal(err)
		}
		if len(view.Sections) != 1 || len(view.Sections[0].Items) != 1 || view.RefreshAfter < 30 {
			t.Fatalf("unexpected view: %+v", view)
		}
		return view.Sections[0].Items[0]
	}

	t.Run("configured online machine", func(t *testing.T) {
		for _, test := range []struct {
			locale, language, title string
		}{
			{"en-US", "en", "Open remote desktop"},
			{"zh-Hans-CN", "zh-Hans", "打开远程桌面"},
			{"ja-JP", "ja", "リモートデスクトップを開く"},
		} {
			req.Locale = test.locale
			item := render(t)
			link, err := url.Parse(item.URL)
			if err != nil {
				t.Fatal(err)
			}
			query := link.Query()
			if item.Type != wire.ComponentLink || item.Title != test.title || link.Scheme != "https" ||
				link.Host != viewer.Host || link.Path != viewer.Path || query.Get("machine") != machine ||
				query.Get("lang") != test.language || query.Get("manager") != "m-abc123" ||
				query.Get("theme") != "system" || len(query) != 4 {
				t.Fatalf("%s: unexpected launch link: %+v", test.locale, item)
			}
		}
		if viewer.RawQuery != "theme=system" {
			t.Fatalf("configured viewer URL was changed: %s", viewer)
		}
	})

	t.Run("configured offline machine", func(t *testing.T) {
		req.Machine.Online = false
		req.Locale = "en-US"
		item := render(t)
		if item.Type != wire.ComponentText || item.Text != "This computer is offline." || item.URL != "" || item.Action != nil {
			t.Fatalf("unexpected offline row: %+v", item)
		}
		req.Machine.Online = true
	})

	t.Run("unmapped and unsupported contexts", func(t *testing.T) {
		for _, change := range []func(*wire.UIParams){
			func(r *wire.UIParams) { r.Machine = &wire.UIMachine{ID: "another-desktop", Online: true} },
			func(r *wire.UIParams) { r.Machine = nil },
			func(r *wire.UIParams) { r.Platform = wire.PlatformIos },
			func(r *wire.UIParams) { r.Platform = "" },
			func(r *wire.UIParams) { r.Placement = wire.PlacementExtensionPage },
		} {
			request := req
			change(&request)
			assertUnsupported(t, host.Call("ui.render", request, nil))
		}
	})
}

func TestUnconfiguredProgram(t *testing.T) {
	t.Setenv("PERSONA_EXTENSION_DATA", t.TempDir())
	p := program("")
	host := exttest.Start(t, manifest, exttest.Serve(t, p))
	params := wire.UIParams{Contribution: extensionID, Placement: wire.PlacementMachineSection, Platform: wire.PlatformWeb,
		Size: wire.SizeFull, UIVersion: 2, Machine: &wire.UIMachine{ID: "example-desktop", Online: true}}
	assertUnsupported(t, host.Call("ui.render", params, nil))
	rec := httptest.NewRecorder()
	p.HTTP.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/launch", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured launch status = %d", rec.Code)
	}

	p = program(filepath.Join(t.TempDir(), "missing.json"))
	if _, err := p.Init(context.Background(), &ext.Init{}, nil); err == nil {
		t.Fatal("explicit missing configuration was accepted")
	}
}

func TestMachineOnlineUsesCurrentHubStatus(t *testing.T) {
	hubReady := make(chan *ext.Hub, 1)
	host := exttest.Start(t, manifest, exttest.Serve(t, ext.Program{
		ID: extensionID, Version: "0.1.0", Manifest: manifest,
		Init: func(_ context.Context, _ *ext.Init, hub *ext.Hub) (map[string]any, error) {
			hubReady <- hub
			return nil, nil
		},
	}))
	hub := <-hubReady
	const machine = "example-desktop"
	results := make(chan wire.MachinesStatusResult, 1)
	host.Answer("machines.status", func(raw json.RawMessage) (any, error) {
		var req wire.MachinesStatusParams
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.MachineID != machine {
			return nil, errors.New("unexpected machine ID")
		}
		return <-results, nil
	})
	for _, test := range []struct {
		result wire.MachinesStatusResult
		online bool
	}{
		{wire.MachinesStatusResult{MachineID: machine, Exists: true, Online: true}, true},
		{wire.MachinesStatusResult{MachineID: machine, Exists: true}, false},
		{wire.MachinesStatusResult{MachineID: machine, Online: true}, false},
		{wire.MachinesStatusResult{MachineID: machine, Exists: true, Online: true, Pending: true}, false},
		{wire.MachinesStatusResult{MachineID: "another-desktop", Exists: true, Online: true}, false},
	} {
		results <- test.result
		online, err := machineOnline(context.Background(), hub, machine)
		if err != nil || online != test.online {
			t.Fatalf("machine initialized with %+v: got %v, %v", test.result, online, err)
		}
	}
}

func assertUnsupported(t *testing.T, err error) {
	t.Helper()
	var rpcErr *ext.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != wire.ErrorCodeUnsupported {
		t.Fatalf("expected unsupported, got %v", err)
	}
}
