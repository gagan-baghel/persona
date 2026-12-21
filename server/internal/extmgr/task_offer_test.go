package extmgr

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func signedOfferMarket(t *testing.T, manager *Manager, id string, official bool, entries ...extension.MarketEntry) {
	t.Helper()
	key := newMarketKey(t)
	record := extension.MarketRecord{ID: id, Spec: "github:example/" + id, TrustedKeys: []string{key.text}}
	if official {
		useOfficialMarket(t, record.Spec, key.text)
		record.TrustedKeys = nil
	}
	for index := range entries {
		raw, err := json.Marshal(entries[index].Parsed)
		if err != nil {
			t.Fatal(err)
		}
		entries[index].Manifest = raw
	}
	raw, err := json.Marshal(extension.MarketIndex{MarketVersion: 1, Name: id, Extensions: entries})
	if err != nil {
		t.Fatal(err)
	}
	record, catalog, err := signedIndex(record, &extension.Fetched{Raw: key.sign(raw)}, time.Now(), 0)
	if err != nil || len(catalog.Extensions) != len(entries) {
		t.Fatalf("signed catalog: %v, warnings: %v", err, record.Warnings)
	}
	manager.marketsState().byID[id] = &marketState{rec: record, index: catalog}
}

func TestDiscoverTaskOffersForAssistant(t *testing.T) {
	manager := marketManager(t, i18n.En, marketManifest("ready"))
	manager.started = make(chan struct{})
	close(manager.started)
	manager.extensions.byID["ready"] = &hubExtension{status: host.StateRunning}
	forecast := marketManifest("forecast")
	forecast.Contributes["mcp_tools"] = json.RawMessage(`[{"id":"forecast_weather","description":"Get weather","access":"read","input_schema":{"type":"object"}}]`)
	signedOfferMarket(t, manager, "official", true, marketEntryOf(forecast))
	zero := true
	got, err := manager.DiscoverTaskOffers(t.Context(), "WEATHER", "tool", extwire.OfferAvailable, &zero, 1)
	if err != nil || len(got) != 1 || got[0].ID != "forecast" || got[0].Provenance != extwire.WebBundleOfficialSigned || !got[0].ZeroConfig || got[0].NextAction != extwire.OfferInstall {
		t.Fatalf("market: %+v, %v", got, err)
	}
	got, err = manager.DiscoverTaskOffers(t.Context(), "", "", "installed", nil, 5)
	if err != nil || len(got) != 1 || got[0].ID != "ready" || got[0].InstallState != extwire.OfferInstalledEnabled || got[0].NextAction != extwire.OfferUse {
		t.Fatalf("installed: %+v, %v", got, err)
	}
	manager.extensions.loadFailed.Store(true)
	if _, err := manager.DiscoverTaskOffers(t.Context(), "", "", "installed", nil, 5); err == nil {
		t.Fatal("a failed registry load must not look like an empty result")
	}
}

func TestTaskOfferSearchAndOrder(t *testing.T) {
	manager := marketManager(t, i18n.En)
	if got := manager.discover(t.Context(), offerQuery{}); got == nil || len(got) != 0 {
		t.Fatalf("empty discovery: %#v", got)
	}
	signedOfferMarket(t, manager, "official", true, marketEntryOf(marketManifest("officialentry")))
	signedOfferMarket(t, manager, "third", false, downloaded(marketEntryOf(marketManifest("privateentry")), 100))
	local := marketEntryOf(marketManifest("search", "sample_chat"))
	local.L10n = json.RawMessage(`{"zh-Hans":{"name":"本地查询","description":"天气预报","tags":["出行"]}}`)
	putMarket(manager, "local", 2, extension.SigUnsigned, local, marketEntryOf(marketManifest("beta")), marketEntryOf(marketManifest("alpha")))
	putMarket(manager, "invalid", 3, extension.SigInvalid, marketEntryOf(marketManifest("untrusted")))
	all := manager.discover(t.Context(), offerQuery{})
	if len(all) != 5 || all[0].Provenance != extwire.WebBundleOfficialSigned || all[1].Provenance != extwire.WebBundleThirdPartySigned ||
		all[2].Provenance != extwire.WebBundleUnsigned || all[2].ID != "alpha" || all[3].ID != "beta" || all[4].ID != "search" {
		t.Fatalf("catalog order and trust: %+v", all)
	}
	for range 10 {
		if again := manager.discover(t.Context(), offerQuery{}); !reflect.DeepEqual(again, all) {
			t.Fatalf("order changed: %+v", again)
		}
	}
	for _, keyword := range []string{"search", "本地查询", "预报", "出行", "sample_CHAT", "Example Search"} {
		got := manager.discover(t.Context(), offerQuery{keyword: keyword, limit: 1})
		if len(got) != 1 || got[0].ID != "search" || got[0].MarketID != "local" {
			t.Errorf("search %q: %+v", keyword, got)
		}
	}
}

func TestTaskOfferLiveInstallAndUpgrade(t *testing.T) {
	manager, mux, token, market, dir, marketID := upgradeHub(t)
	query := offerQuery{keyword: "example-ui", state: "installed"}
	check := func(state extwire.TaskOfferState, version string) {
		t.Helper()
		offers := manager.discover(t.Context(), query)
		if len(offers) != 1 || offers[0].InstallState != state || offers[0].MarketID != extwire.MarketID(marketID) || offers[0].Version != version ||
			offers[0].InstalledVersion != "1.0.0" || offers[0].Provenance != extwire.WebBundleUnsigned || len(offers[0].Contributes["ui"]) == 0 {
			t.Fatalf("expected %s at %s, got %+v", state, version, offers)
		}
	}
	check(extwire.OfferInstalledEnabled, "1.0.0")
	setUIVersion(t, dir, "1.1.0")
	market.publish(dir)
	if _, err := manager.marketRead(t.Context(), marketID); err != nil {
		t.Fatal(err)
	}
	check(extwire.OfferUpgradable, "1.1.0")
	if code, body := call(t, mux, "PUT", "/api/v1/extensions/example-ui/-/enabled", token, `{"enabled":false}`); code != 200 {
		t.Fatalf("disable: %d %v", code, body)
	}
	check(extwire.OfferInstalledDisabled, "1.1.0")
	if code, body := call(t, mux, "DELETE", "/api/v1/extensions/-/markets/"+marketID, token, ""); code != 200 {
		t.Fatalf("remove market: %d %v", code, body)
	}
	check(extwire.OfferInstalledDisabled, "1.0.0")
	putMarket(manager, "shadow", 1, extension.SigUnsigned, marketEntryOf(marketManifest("example-ui")))
	check(extwire.OfferInstalledDisabled, "1.0.0")
}

func TestTaskOfferRanksLiveCapabilitiesBeforeMarket(t *testing.T) {
	manager := marketManager(t, i18n.En, marketManifest("ready"), marketManifest("idle"), marketManifest("setup"))
	manager.extensions.byID["ready"] = &hubExtension{status: host.StateRunning}
	manager.extensions.byID["idle"] = &hubExtension{status: host.StateStopped}
	manager.extensions.byID["setup"] = &hubExtension{status: extensionNeedsSetup}
	signedOfferMarket(t, manager, "official", true, marketEntryOf(marketManifest("candidate")))
	offers := manager.discover(t.Context(), offerQuery{})
	var actions []extwire.TaskOfferAction
	for _, offer := range offers {
		actions = append(actions, offer.NextAction)
	}
	if !slices.Equal(actions, []extwire.TaskOfferAction{extwire.OfferUse, extwire.OfferLoad, extwire.OfferConfigure, extwire.OfferInstall}) {
		t.Fatalf("actions: %+v", offers)
	}
	got := manager.discover(t.Context(), offerQuery{keyword: "Candidate", limit: 1})
	if len(got) != 1 || got[0].MatchScore != 3 || got[0].ID != "candidate" {
		t.Fatalf("exact match: %+v", got)
	}
}

func TestTaskOfferFiltersAndClientTiers(t *testing.T) {
	manager := marketManager(t, i18n.En)
	page := marketManifest("pages", "forecast")
	page.Clients = []string{"web", "ios"}
	page.Contributes["ui"] = json.RawMessage(`[{"id":"extended","title":"Detailed view","placement":"nav_page","fallback_ui":"compact",
		"web_bundle":{"tier":"static","entry":"index.html","files":[{"path":"index.html","bytes":0,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"}]}},
		{"id":"compact","title":"Compact view","placement":"extension_page"}]`)
	tool := marketManifest("tools")
	tool.Contributes["mcp_tools"] = json.RawMessage(`[{"id":"tools_forecast","description":"Get forecast","access":"read","input_schema":{"type":"object"}}]`)
	tool.Secrets = []extension.SecretSpec{{Name: "key", Required: true}}
	blocked := marketEntryOf(marketManifest("blocked"))
	blocked.Packages[0].Platforms = []string{"other-cpu"}
	putMarket(manager, "local", 1, extension.SigUnsigned, marketEntryOf(page), marketEntryOf(tool), blocked)
	zero := true
	query := offerQuery{keyword: "forecast", category: "channels", kind: "channel", state: "available", client: "web", zeroConfig: &zero}
	offers := manager.discover(t.Context(), query)
	if len(offers) != 1 || offers[0].ID != "pages" || offers[0].ClientTier != extwire.OfferWebBundle || !slices.Equal(offers[0].Contributes["web_bundle"], []string{"extended"}) {
		t.Fatalf("web: %+v", offers)
	}
	query.client = "ios"
	if got := manager.discover(t.Context(), query); len(got) != 1 || got[0].ClientTier != extwire.OfferDeclarative || !slices.Equal(got[0].Contributes["ui"], []string{"compact"}) {
		t.Fatalf("fallback: %+v", got)
	}
	for _, test := range []struct {
		client, caps string
		custom       bool
	}{{"ios", "web_bundle", true}, {"desktop", "none", false}, {"", "none", false}, {"android", "web_bundle", false}} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/extensions/-/discover?kind=web_bundle&client="+test.client, nil)
		req.Header.Set(extwire.HeaderRole, roleFull)
		req.Header.Set(extwire.HeaderUICapabilities, test.caps)
		reply := httptest.NewRecorder()
		manager.discoverExtensions(reply, req.WithContext(withPrincipal(req.Context(), principalFrom(req))))
		var result extwire.TaskOffers
		if reply.Code != http.StatusOK || json.Unmarshal(reply.Body.Bytes(), &result) != nil || (len(result.Offers) == 1) != test.custom {
			t.Errorf("%s %s: got %d %s", test.client, test.caps, reply.Code, reply.Body)
		}
	}
	for _, excluded := range []offerQuery{{client: "ios", kind: "web_bundle"}, {client: "android", kind: "ui"}, {category: "channels", kind: "tool"}, {kind: "tool", zeroConfig: &zero}, {state: "installed"}} {
		if got := manager.discover(t.Context(), excluded); len(got) != 0 {
			t.Errorf("%+v returned %+v", excluded, got)
		}
	}
	if got := manager.discover(t.Context(), offerQuery{kind: "tool"}); len(got) != 1 || got[0].ZeroConfig || got[0].ClientTier != extwire.OfferHeadless {
		t.Fatalf("tools: %+v", got)
	}
	if got := manager.discover(t.Context(), offerQuery{state: "incompatible"}); len(got) != 1 || got[0].Problem == "" || got[0].NextAction != "" {
		t.Fatalf("blocked: %+v", got)
	}
}

func TestTaskOfferDiscoveryRoute(t *testing.T) {
	manager, full, reader := marketDevices(t)
	if err := manager.marketsLoad(t.Context()); err != nil {
		t.Fatal(err)
	}
	entries := make([]extension.MarketEntry, maxTaskOffers+1)
	for index := range entries {
		entries[index] = marketEntryOf(marketManifest(fmt.Sprintf("sample%03d", index), fmt.Sprintf("chat%03d", index)))
	}
	putMarket(manager, "test", 1, extension.SigUnsigned, entries...)
	mux := manager.routes()
	const path = "/api/v1/extensions/-/discover"
	for _, token := range []string{reader, manager.extTokens.issueAll("caller", "Caller")} {
		if code, _ := call(t, mux, http.MethodGet, path, token, ""); code != http.StatusForbidden {
			t.Fatalf("restricted reader got %d", code)
		}
	}
	if code, _ := call(t, mux, http.MethodPost, path, full, ""); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("POST got %d", code)
	}
	for _, invalid := range []string{"limit=-1", "limit=NaN", "zero_config=maybe", "platform=unknown", "state=missing"} {
		if code, _ := call(t, mux, http.MethodGet, path+"?"+invalid, full, ""); code != http.StatusBadRequest {
			t.Errorf("%s: status %d", invalid, code)
		}
	}
	get := func(params string) []extwire.TaskOffer {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path+"?"+params, nil)
		req.Header.Set("Authorization", "Bearer "+full)
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, req)
		var result extwire.TaskOffers
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &result) != nil || result.Offers == nil || recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("discovery: %d %s", recorder.Code, recorder.Body)
		}
		return result.Offers
	}
	if got := get("q=sample&limit=10000"); len(got) != maxTaskOffers {
		t.Fatalf("large limit returned %d offers", len(got))
	}
	if got := get("q=%20CHAT100%20&contribution=channel&category=channels&state=available&zero_config=true&platform=desktop&limit=1"); len(got) != 1 || got[0].ID != "sample100" || !got[0].ZeroConfig {
		t.Fatalf("combined query: %+v", got)
	}
	if got := get("kind=channel&client=ios&zero_config=false&q=sample"); len(got) != 0 {
		t.Fatalf("expected no matches, got %d", len(got))
	}
}
