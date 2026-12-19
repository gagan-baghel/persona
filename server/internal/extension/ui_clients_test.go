package extension

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestUIForWebBundleCapabilities(t *testing.T) {
	manifest := Manifest{Clients: clientPlatforms{"web", "ios"}}
	page := UIItem{ID: "page", WebBundle: WebBundleSpec{Tier: wire.WebBundleTierStatic}}
	if _, ok := manifest.UIForCapabilities(nil, page, "web", extwire.UINone); ok {
		t.Fatal("a client without the renderer was offered a page with no fallback")
	}
	if _, ok := manifest.UIForCapabilities(nil, page, "android", extwire.UIWebBundle); ok {
		t.Fatal("capabilities bypassed the extension's client list")
	}
	page.Clients = clientPlatforms{"web"}
	page.FallbackUI = fallbackUIID{value: "list"}
	items := []UIItem{page, {ID: "list"}}
	if selected, ok := manifest.UIForCapabilities(items, page, "ios", extwire.UIWebBundle); !ok || selected.ID != "list" {
		t.Fatal("capabilities bypassed the page's client list")
	}
}

func TestManifestUIClients(t *testing.T) {
	const webPage = `{"id":"primary","title":"Primary","placement":"nav_page","clients":["web"],"fallback_ui":"fallback"}`
	const iosPage = `{"id":"fallback","title":"Fallback","placement":"plugin_page","clients":["ios"]}`
	const inheritedPage = `{"id":"inherited","title":"Inherited","placement":"extension_page"}`
	const webBundle = `,"web_bundle":{"tier":"static","entry":"index.html","files":[` +
		`{"path":"index.html","bytes":0,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"}]}}`
	const base = `"manifest_version":1,"id":"example","version":"1.0.0","name":"Example",` +
		`"runtime":{"command":"bin/example"},"engines":{"extension_protocol":1}`
	parse := func(clients, items string) (*Manifest, error) {
		return Parse([]byte(`{` + base + clients + `,"contributes":{"ui":[` + items + `]}}`))
	}
	for _, tt := range []struct{ name, clients, items, wantErr string }{
		{"omitted clients", "", inheritedPage, ""},
		{"inherit and narrow", `,"clients":["web","ios"]`, webPage + `,` + iosPage + `,` + inheritedPage, ""},
		{"page only", "", webPage + `,` + iosPage, ""},
		{"empty extension", `,"clients":[]`, inheritedPage, "clients"},
		{"null extension", `,"clients":null`, inheritedPage, "clients"},
		{"duplicate extension", `,"clients":["web","web"]`, inheritedPage, "clients"},
		{"unknown extension", `,"clients":["desktop"]`, inheritedPage, "clients"},
		{"page superset", `,"clients":["ios"]`, webPage + `,` + iosPage, "clients"},
		{"unknown page", "", strings.Replace(webPage, `"web"`, `"desktop"`, 1) + `,` + iosPage, "clients"},
		{"empty page", "", strings.Replace(webPage, `["web"]`, `[]`, 1) + `,` + iosPage, "clients"},
		{"null page", "", strings.Replace(webPage, `["web"]`, `null`, 1) + `,` + iosPage, "clients"},
		{"duplicate page", "", strings.Replace(webPage, `["web"]`, `["web","web"]`, 1) + `,` + iosPage, "clients"},
		{"missing fallback", "", webPage, "fallback_ui"},
		{"self fallback", "", strings.Replace(webPage, `"fallback_ui":"fallback"`, `"fallback_ui":"primary"`, 1), "fallback_ui"},
		{"empty fallback", "", strings.Replace(webPage, `"fallback_ui":"fallback"`, `"fallback_ui":""`, 1), "fallback_ui"},
		{"null fallback", "", strings.Replace(webPage, `"fallback_ui":"fallback"`, `"fallback_ui":null`, 1), "fallback_ui"},
		{"compact source", "", strings.Replace(webPage, `"nav_page"`, `"overview_card"`, 1) + `,` + iosPage, "fallback_ui"},
		{"compact target", "", webPage + `,` + strings.Replace(iosPage, `"plugin_page"`, `"overview_card"`, 1), "fallback_ui"},
		{"packaged source", "", strings.TrimSuffix(webPage, `}`) + webBundle + `,` + iosPage, ""},
		{"packaged target", "", webPage + `,` + strings.TrimSuffix(iosPage, `}`) + webBundle, "fallback_ui"},
		{"cycle", "", webPage + `,` + strings.TrimSuffix(iosPage, `}`) + `,"fallback_ui":"inherited"},` +
			strings.TrimSuffix(inheritedPage, `}`) + `,"fallback_ui":"primary"}`, "cycle"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parse(tt.clients, tt.items)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("Parse error = %v, want %q", err, tt.wantErr)
			}
		})
	}

	m, err := parse("", inheritedPage)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil || bytes.Contains(data, []byte(`"clients"`)) || bytes.Contains(data, []byte(`"fallback_ui"`)) {
		t.Fatalf("legacy manifest acquired new fields: %s, %v", data, err)
	}

	m, err = parse("", webPage+`,`+iosPage)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(m.UIs())
	if err != nil || bytes.Count(data, []byte(`"fallback_ui"`)) != 1 || !bytes.Contains(data, []byte(`"fallback_ui":"fallback"`)) {
		t.Fatalf("fallback must marshal as an optional ID string: %s, %v", data, err)
	}
}
