package extmgr

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botport"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

type integrationMail struct {
	Mail
	accounts []mailwire.MailAccount
	err      error
	onRead   func()
}

func (m integrationMail) ListAccounts() ([]mailwire.MailAccount, error) {
	if m.onRead != nil {
		m.onRead()
	}
	return m.accounts, m.err
}

func TestIntegrationServiceRegistrationsDoNotReadMailAccounts(t *testing.T) {
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	reads := 0
	h.mail = integrationMail{accounts: []mailwire.MailAccount{{Status: "ok"}}, onRead: func() { reads++ }}
	registerMailFixture(t, h)
	services := h.IntegrationServiceRegistrations(t.Context())
	if reads != 0 {
		t.Fatalf("registration lookup read mail accounts %d times", reads)
	}
	for _, service := range services {
		if service.ID != "mail" {
			continue
		}
		if service.Connector != "mail" || service.Read(t.Context()).Availability != integrationAvailable() || reads != 1 {
			t.Fatalf("mail registration or probe failed, reads: %d", reads)
		}
		return
	}
	t.Fatal("mail registration is missing")
}

func TestIntegrationMailAccountErrorPreservesSources(t *testing.T) {
	h := New(Options{Dir: t.TempDir()})
	h.bots.loaded = true
	h.mail = integrationMail{accounts: []mailwire.MailAccount{{Status: "ok"}, {Status: "error"}}}
	registerMailFixture(t, h)
	close(h.started)
	for _, service := range h.IntegrationServices(t.Context()) {
		if service.ID == "mail" && service.ExternalSources && service.Availability == integrationUnavailable(assistantwire.IntegrationReasonRuntimeError) {
			return
		}
	}
	t.Fatal("expected a Mail error with the external-source settings still available")
}

func TestIntegrationServiceReadsFollowProviderSwitches(t *testing.T) {
	if !botport.InBuild() {
		t.Skip("Lark is outside this build")
	}
	for _, tt := range []struct {
		name     string
		off      []string
		failMail bool
		wantLark assistantwire.IntegrationState
		wantMail assistantwire.IntegrationState
	}{
		{"available providers need setup", nil, false, "needs_setup", "needs_setup"},
		{"mail read failed", nil, true, "needs_setup", "unavailable"},
		{"Lark switched off", []string{"lark"}, false, "module_off", "needs_setup"},
		{"mail switched off", []string{"mail"}, true, "needs_setup", "module_off"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := New(Options{Dir: t.TempDir(), Modules: moduleswitch.Off(tt.off...)})
			h.bots.loaded = true
			mail := integrationMail{}
			if tt.failMail {
				mail.err = errors.New("provider diagnostic")
			}
			h.mail = mail
			registerMailFixture(t, h)
			close(h.started)
			services := h.IntegrationServices(t.Context())
			if len(services) != 2 || services[0].ModuleFeature != "module.lark" || services[0].Availability.State != tt.wantLark ||
				services[1].ModuleFeature != "module.mail" || services[1].Availability.State != tt.wantMail {
				t.Fatalf("services %+v", services)
			}
			if tt.wantMail == assistantwire.IntegrationStateUnavailable &&
				services[1].Availability.Reason != assistantwire.IntegrationReasonReadFailed {
				t.Fatalf("mail failure %+v", services[1])
			}
		})
	}
}

func TestIntegrationFeishuFileCredentialsKeepBotControls(t *testing.T) {
	needsLarkModule(t)
	h := newTestManager(t)
	store := newBotStore()
	h.store = store
	api := newFakeOpenAPI(t)
	h.cfg.Bots.Feishu = FeishuBotConfig{AppID: "cli_fixture", AppSecret: "fixture-secret", Domain: api.srv.URL}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h.startBots(ctx)
	mux := http.NewServeMux()
	h.botRoutes(mux)
	w := &botWorld{h: h, st: store, api: api, a: withAssistant(h), mux: mux, ctx: ctx}
	check := func(wantState assistantwire.IntegrationState) {
		t.Helper()
		bot := h.IntegrationServices(ctx)[0]
		if bot.ID != "feishu-bot" || bot.Availability.State != wantState || !bot.CredentialsReadOnly {
			t.Fatalf("expected file-managed credentials and bot state %s: %+v", wantState, bot)
		}
	}
	check(assistantwire.IntegrationStateNeedsSetup)
	const path = "/api/v1/bots/feishu"
	if status, out := w.do(t, http.MethodPut, path, `{"enabled":true}`); status != http.StatusOK ||
		out["enabled"] != true || out["from_config"] != true {
		t.Fatalf("enable file-configured bot: %d %v", status, out)
	}
	w.botStarted(t)
	w.pair(t)
	if status, out := w.do(t, http.MethodPut, path, `{"enabled":false}`); status != http.StatusOK ||
		out["enabled"] != false || out["owner"] == nil || out["from_config"] != true {
		t.Fatalf("disable paired bot: %d %v", status, out)
	}
	check(assistantwire.IntegrationStateDisabled)
	if status, out := w.do(t, http.MethodDelete, path+"/owner", ""); status != http.StatusOK ||
		out["owner"] != nil || out["from_config"] != true {
		t.Fatalf("unbind file-configured bot: %d %v", status, out)
	}
	check(assistantwire.IntegrationStateNeedsSetup)
}

func TestIntegrationSubscriptionsUseEffectiveAlertState(t *testing.T) {
	h := newTestManager(t)
	store := subscriptions.NewMemStore()
	h.subs = subscriptions.New(h.subscriptionOptions(store))
	cases := []struct {
		id, runState string
		on           bool
		want         assistantwire.IntegrationSubscriptionAlertState
	}{
		{"failing", subscriptions.StateFailing, true, assistantwire.IntegrationSubscriptionAlertStateFailing},
		{"recipe", subscriptions.StateNeedsRecipe, true, assistantwire.IntegrationSubscriptionAlertStateNeedsRecipe},
		{"limited", subscriptions.StateRateLimited, true, assistantwire.IntegrationSubscriptionAlertStateRateLimited},
		{"disconnected", subscriptions.StateNotConnected, true, assistantwire.IntegrationSubscriptionAlertStateNotConnected},
		{"off", subscriptions.StateFailing, false, ""},
		{"healthy", subscriptions.StateOK, true, ""},
		{"future", "future_state", true, ""},
	}
	for _, tc := range cases {
		sub := subscriptions.Subscription{ID: tc.id, RunState: tc.runState, ToInbox: tc.on,
			Label: "Example source", Error: &subscriptions.Problem{Message: "  The source could not be read.  "}}
		if err := store.CreateSubscription(t.Context(), sub); err != nil {
			t.Fatal(err)
		}
	}
	got, err := h.IntegrationSubscriptions(t.Context())
	if err != nil || len(got) != len(cases) {
		t.Fatalf("subscription reads %+v: %v", got, err)
	}
	byID := make(map[string]assistantwire.IntegrationSubscriptionRead, len(got))
	for _, sub := range got {
		byID[string(sub.ID)] = sub
	}
	for _, tc := range cases {
		wantMessage := ""
		if tc.want != "" {
			wantMessage = "The source could not be read."
		}
		sub, ok := byID[tc.id]
		if !ok || sub.AlertState != tc.want || sub.AlertMessage != wantMessage {
			t.Errorf("%s: got %q and %q, want %q and %q", tc.id, sub.AlertState, sub.AlertMessage, tc.want, wantMessage)
		}
	}
}

func TestConnectorIntegrationStateStarting(t *testing.T) {
	got := connectorIntegrationState(connector.Status{State: connector.StateStarting})
	want := integrationUnavailable(assistantwire.IntegrationReasonNotConnected)
	if got != want {
		t.Fatalf("connectorIntegrationState(StateStarting) = %+v, want %+v", got, want)
	}
	errGot := connectorIntegrationState(connector.Status{State: connector.StateError})
	errWant := integrationUnavailable(assistantwire.IntegrationReasonRuntimeError)
	if errGot != errWant {
		t.Fatalf("connectorIntegrationState(StateError) = %+v, want %+v", errGot, errWant)
	}
}

// TestConnectorIntegrationStateNeverConfiguredOnly checks that only a source the connector marks as never
// configured is neutral setup; every configured-but-broken GitHub condition stays an outage the Inbox banner shows.
func TestConnectorIntegrationStateNeverConfiguredOnly(t *testing.T) {
	setup := assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup, Reason: assistantwire.IntegrationReasonNotConfigured}
	cases := []struct {
		name string
		st   connector.Status
		want assistantwire.IntegrationAvailability
	}{
		{"never connected device flow", connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonNeverConfigured}, setup},
		{"never configured state", connector.Status{State: connector.StateNotConfigured, Reason: connector.ReasonNeverConfigured}, setup},
		{"configured computer offline", connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonOffline}, integrationUnavailable(assistantwire.IntegrationReasonNotConnected)},
		{"authorization revoked after setup", connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonUnauthorized}, integrationUnavailable(assistantwire.IntegrationReasonSignedOut)},
		{"gh signed out after setup", connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonSignedOut}, integrationUnavailable(assistantwire.IntegrationReasonNotConnected)},
		{"gh missing after setup", connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonMissingDependency}, integrationUnavailable(assistantwire.IntegrationReasonNotConnected)},
		{"configured machine removed", connector.Status{State: connector.StateNotConfigured, Reason: connector.ReasonMissingMachine}, integrationUnavailable(assistantwire.IntegrationReasonNotConnected)},
		{"bad configuration", connector.Status{State: connector.StateNotConfigured, Reason: connector.ReasonBadConfiguration}, integrationUnavailable(assistantwire.IntegrationReasonNotConnected)},
		{"missing permission", connector.Status{State: connector.StateNoPermission, Reason: connector.ReasonNoPermission}, assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup, Reason: assistantwire.IntegrationReasonNoPermission}},
		// A connector that has not adopted a granular reason keeps the historic coarse setup state (no reason), so
		// clients that only suppress reason=not_configured do not hide it by accident.
		{"legacy coarse signed out", connector.Status{State: connector.StateNotSignedIn}, assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup}},
		{"legacy coarse not configured", connector.Status{State: connector.StateNotConfigured}, assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup}},
		{"legacy coarse no permission", connector.Status{State: connector.StateNoPermission}, assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := connectorIntegrationState(tc.st); got != tc.want {
				t.Fatalf("connectorIntegrationState(%+v) = %+v, want %+v", tc.st, got, tc.want)
			}
		})
	}
}

func capabilityExtensionAt(t *testing.T, h *Manager, id string) assistantwire.IntegrationExtensionRead {
	t.Helper()
	rows, err := h.CapabilityExtensions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if string(row.ID) == id {
			return row
		}
	}
	t.Fatalf("capability projection did not read extension %q", id)
	return assistantwire.IntegrationExtensionRead{}
}

func TestCapabilityCatalogRegistryFailure(t *testing.T) {
	h := newTestManager(t)
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	h.extensions.loadFailed.Store(true)
	if rows, err := h.CapabilityExtensions(t.Context()); err == nil || len(rows) != 0 {
		t.Fatalf("partial registry returned as catalog truth: %+v, %v", rows, err)
	}
	if rows, err := h.IntegrationExtensions(t.Context()); err != nil || len(rows) == 0 {
		t.Fatalf("legacy read lost the existing registrations: %+v, %v", rows, err)
	}
}

func TestCapabilityCatalogExtensionFacts(t *testing.T) {
	manager, _ := extensionTestHub(t)
	manifest := &extension.Manifest{Permissions: extension.Permissions{Hub: []string{extension.ScopeInboxRead}}}
	installed := &extension.Extension{Record: extension.Record{Source: extension.SourceInstalled, Enabled: true}, Full: manifest}
	_, offline, _ := nodeStatus([]ExtensionNodeView{{State: "offline"}})
	if got := manager.extensions.capabilityBlocker(installed, &offline); got != "no_permission" || len(installed.Record.Granted.Hub) != 0 {
		t.Fatalf("a missing grant must be reported, not granted: %q", got)
	}
	installed.Record.Granted = manifest.Permissions
	if got := manager.extensions.capabilityBlocker(installed, &offline); got != "device_offline" {
		t.Fatalf("all nodes offline: %q", got)
	}
	_, mixed, _ := nodeStatus([]ExtensionNodeView{{State: "offline"}, {State: "running"}})
	for _, nodes := range []*ExtensionNodeStatusView{nil, &mixed} {
		if got := manager.extensions.capabilityBlocker(installed, nodes); got != "" {
			t.Fatalf("no node requirement or a running node: %q", got)
		}
	}
}

func TestCapabilityCatalogConnectorFacts(t *testing.T) {
	manager, _ := extensionTestHub(t)
	source := &toggleStatusConnector{}
	if err := manager.addConnector(source); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		status connector.Status
		want   assistantwire.CapabilityReasonCode
	}{
		{connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonOffline}, "device_offline"},
		{connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonSignedOut}, "signed_out"},
		{connector.Status{State: connector.StateNotSignedIn, Reason: connector.ReasonMissingDependency}, "missing_dependency"},
		{connector.Status{State: connector.StateNotConfigured, Reason: connector.ReasonMissingMachine}, "not_configured"},
		{connector.Status{State: connector.StateNoPermission}, "no_permission"},
		{connector.Status{State: connector.StateStarting}, ""},
	} {
		source.setStatus(test.status)
		rows, err := manager.CapabilityConnectors(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range rows {
			if row.ID == "sample" {
				found = true
				if row.Blocker != test.want || row.Availability != connectorIntegrationState(test.status) {
					t.Fatalf("status %+v: got %+v, want blocker %q and unchanged availability", test.status, row, test.want)
				}
			}
		}
		if !found {
			t.Fatal("missing registered connector")
		}
	}
}

type identifiedCatalogConnector struct{ toolConnector }

func (identifiedCatalogConnector) ExtensionIdentity() (connector.ExtensionIdentity, bool) {
	return connector.ExtensionIdentity{Extension: "example-provider", Source: extension.SourceHubJSON}, true
}

func TestCapabilityCatalogStandardModuleConnectors(t *testing.T) {
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	installForTest(t, h, notesPackage(t, "1.0.0"))
	for _, id := range []string{"github", mailID} {
		if _, compiled := builtinext.LookupProgram(id); compiled {
			checkModuleConnectorCatalog(t, h, id, extension.SourceBuiltin)
		}
	}
	if row := capabilityExtensionAt(t, h, "example-notes"); row.Origin != assistantwire.IntegrationOriginInstalledExtension {
		t.Fatalf("ordinary connector extension lost its catalog entry: %+v", row)
	}
}

// The connector keeps its settings address. Only a built-in program shares
// that card. A separately installed package keeps its own extension entry.
func checkModuleConnectorCatalog(t *testing.T, h *Manager, id, source string) {
	t.Helper()
	connectors, err := h.CapabilityConnectors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	extensions, err := h.CapabilityExtensions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var cards, packages int
	for _, row := range connectors {
		if row.ID.String() == id {
			cards++
			if !row.Builtin || row.Module.String() != id || row.OwnerExtension != "" {
				t.Fatalf("%s connector lost its module address: %+v", source, row)
			}
		}
	}
	for _, row := range extensions {
		if row.ID.String() == id {
			packages++
			if row.Origin != assistantwire.IntegrationOriginInstalledExtension || row.Dormant {
				t.Fatalf("unexpected %s extension projection: %+v", source, row)
			}
		}
	}
	wantPackages := 0
	if source == extension.SourceInstalled {
		wantPackages = 1
	}
	if cards != 1 || packages != wantPackages {
		t.Fatalf("%s (%s): got %d connector and %d extension entries, want 1 and %d", id, source, cards, packages, wantPackages)
	}
}

func TestCapabilityCatalogGitHubProvenance(t *testing.T) {
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	startTestExtensions(t, h)
	readGitHub := func() assistantwire.IntegrationConnectorRead {
		t.Helper()
		rows, err := h.CapabilityConnectors(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == "github" {
				return row
			}
		}
		t.Fatal("GitHub connector is absent")
		return assistantwire.IntegrationConnectorRead{}
	}
	_, compiled := builtinext.LookupProgram("github")
	if compiled {
		if row := readGitHub(); !row.Builtin || row.OwnerExtension != "" || row.Module != "github" {
			t.Fatalf("built-in GitHub was not recognized: %+v", row)
		}
	}
	if err := h.replaceConnector(identifiedCatalogConnector{toolConnector{id: "github"}}); err != nil {
		t.Fatal(err)
	}
	if row := readGitHub(); row.OwnerExtension != "example-provider" || row.Module != "" || row.Builtin {
		t.Fatalf("the live extension registration was mistaken for the built-in: %+v", row)
	}
	if compiled {
		capabilityExtensionAt(t, h, "github")
	}
}
