package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

const (
	roleFull      = "full"
	roleExtension = "extension"
)

func integrationAvailable() assistantwire.IntegrationAvailability {
	return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateAvailable}
}

func integrationUnavailable(reason assistantwire.IntegrationReason) assistantwire.IntegrationAvailability {
	return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateUnavailable, Reason: reason}
}

func TestIntegrationProjectionSettingsAccess(t *testing.T) {
	s := assistant.New(assistant.Options{})
	for _, tt := range []struct {
		name, method, path, role string
		want                     int
	}{
		{"catalog", "GET", "/api/v1/assistant/integrations", roleFull, http.StatusOK},
		{"unknown detail", "GET", "/api/v1/assistant/integrations/unknown/example", roleFull, http.StatusNotFound},
		{"answer role", "GET", "/api/v1/assistant/integrations", "answer", http.StatusForbidden},
		{"verification role", "GET", "/api/v1/assistant/integrations/extension/example", "readonly", http.StatusForbidden},
		{"extension role", "GET", "/api/v1/assistant/integrations", roleExtension, http.StatusForbidden},
		{"write", "PUT", "/api/v1/assistant/integrations/service/mail", roleFull, http.StatusMethodNotAllowed},
		{"wrong manager", "GET", assistantwire.CapabilitiesCatalogPath + "?manager=m-other", roleFull, http.StatusForbidden},
		{"unknown capability kind", "GET", assistantwire.CapabilitiesCatalogPath + "/unknown/example", roleFull, http.StatusNotFound},
		{"unread catalog", "GET", assistantwire.CapabilitiesCatalogPath, roleFull, http.StatusServiceUnavailable},
		{"unread detail", "GET", assistantwire.CapabilitiesCatalogPath + "/extension/example", roleFull, http.StatusServiceUnavailable},
		{"answer catalog", "GET", assistantwire.CapabilitiesCatalogPath, "answer", http.StatusForbidden},
		{"extension detail", "GET", assistantwire.CapabilitiesCatalogPath + "/extension/example", roleExtension, http.StatusForbidden},
		{"verification detail", "GET", assistantwire.CapabilitiesCatalogPath + "/extension/example", "readonly", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tt.method, tt.path, nil)
			r.Header.Set(assistant.RoleHeader, tt.role)
			s.ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Fatalf("HTTP %d, want %d: %s", w.Code, tt.want, w.Body)
			}
		})
	}
}

type providerReads struct {
	extensions                                                  []assistantwire.IntegrationExtensionRead
	channels                                                    []channel.View
	connectors                                                  []assistantwire.IntegrationConnectorRead
	subscriptions                                               []assistantwire.IntegrationSubscriptionRead
	services                                                    []assistantwire.IntegrationServiceRead
	extensionsErr, channelsErr, connectorsErr, subscriptionsErr error
}

type integrationFixture struct {
	assistant.ExtensionTools
	input                providerReads
	configurationCalls   []string
	configurationFailure error
	configurationGroups  []string
	onRead               func(string)
}

func (f *integrationFixture) recordRead(source string) {
	if f.onRead != nil {
		f.onRead(source)
	}
}

func (f *integrationFixture) CapabilityExtensions(ctx context.Context) ([]assistantwire.IntegrationExtensionRead, error) {
	return f.IntegrationExtensions(ctx)
}

func (f *integrationFixture) CapabilityConnectors(ctx context.Context) ([]assistantwire.IntegrationConnectorRead, error) {
	return f.IntegrationConnectors(ctx)
}

func (f *integrationFixture) IntegrationExtensions(context.Context) ([]assistantwire.IntegrationExtensionRead, error) {
	f.recordRead("extensions")
	return f.input.extensions, f.input.extensionsErr
}

func (f *integrationFixture) IntegrationChannels(context.Context) ([]channel.View, error) {
	f.recordRead("channels")
	return f.input.channels, f.input.channelsErr
}

func (f *integrationFixture) IntegrationConnectors(context.Context) ([]assistantwire.IntegrationConnectorRead, error) {
	f.recordRead("connectors")
	return f.input.connectors, f.input.connectorsErr
}

func (f *integrationFixture) IntegrationSubscriptions(context.Context) ([]assistantwire.IntegrationSubscriptionRead, error) {
	f.recordRead("subscriptions")
	return f.input.subscriptions, f.input.subscriptionsErr
}

func (f *integrationFixture) IntegrationServices(context.Context) []assistantwire.IntegrationServiceRead {
	f.recordRead("services")
	return f.input.services
}

func (f *integrationFixture) IntegrationServiceRegistrations(context.Context) []assistantwire.IntegrationServiceRegistration {
	f.recordRead("service registrations")
	var out []assistantwire.IntegrationServiceRegistration
	for _, service := range f.input.services {
		out = append(out, assistantwire.IntegrationServiceRegistration{
			IntegrationServiceRead: service,
			Probe: func(context.Context) (assistantwire.IntegrationAvailability, bool) {
				f.recordRead("probe " + string(service.ID))
				return service.Availability, service.CredentialsReadOnly
			},
		})
	}
	return out
}

func (f *integrationFixture) IntegrationConfiguration(_ context.Context, extension string) ([]string, error) {
	f.recordRead("configuration")
	f.configurationCalls = append(f.configurationCalls, extension)
	if f.configurationGroups != nil {
		return f.configurationGroups, f.configurationFailure
	}
	return []string{"inbox", "connection", "channel", "advanced", "", "future"}, f.configurationFailure
}

func TestIntegrationDetailReadsOnlyRequiredSources(t *testing.T) {
	for _, tc := range []struct {
		path  string
		code  int
		reads []string
	}{
		{"/push_source/shortcut", 200, []string{"subscriptions"}},
		{"/push_source/missing", 404, []string{"subscriptions"}},
		{"/subscription/missing", 404, []string{"subscriptions"}},
		{"/extension/missing", 404, []string{"extensions"}},
		{"/channel/apps", 200, []string{"channels", "service registrations"}},
		{"/channel/feishu", 200, []string{"probe bot", "service registrations"}},
		{"/connector/archive", 200, []string{"connectors", "service registrations", "subscriptions"}},
		{"/subscription/archive-feed", 200, []string{"connectors", "service registrations", "subscriptions"}},
		{"/connector/gateway", 200, []string{"probe gateway", "service registrations", "subscriptions"}},
		{"/service/mail", 200, []string{"connectors", "probe mail", "service registrations", "subscriptions"}},
		{"/service/missing", 404, []string{"service registrations"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			s := assistant.New(assistant.Options{})
			s.SetExtensions(&integrationFixture{onRead: func(source string) {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, source)
			}, input: providerReads{
				channels:   []channel.View{{ID: "apps", Source: channel.SourceBuiltin, State: channel.StateConnected}},
				connectors: []assistantwire.IntegrationConnectorRead{{ID: "archive", Builtin: true, Availability: integrationAvailable()}},
				services: []assistantwire.IntegrationServiceRead{
					{ID: "mail", Connector: "mail", Availability: integrationAvailable()},
					{ID: "bot", Channel: channel.Feishu, Availability: integrationAvailable()},
					{ID: "gateway", Connector: "gateway", LegacyConnectorAlias: true, Availability: integrationAvailable()},
				},
				subscriptions: []assistantwire.IntegrationSubscriptionRead{
					{ID: "shortcut", Push: true, Availability: integrationAvailable()},
					{ID: "archive-feed", Connector: "archive", Availability: integrationAvailable()},
				},
			}})
			integrationGET(t, s, tc.path, tc.code, nil)
			slices.Sort(calls)
			if !slices.Equal(calls, tc.reads) {
				t.Fatalf("read %v, want %v", calls, tc.reads)
			}
		})
	}
}

func integrationGET(t *testing.T, target *assistant.Service, suffix string, status int, out any) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, assistantwire.IntegrationsCatalogPath+suffix, nil)
	// Manager identity comes from the service, even if the transport gets a contradictory header.
	r.Header.Set(assistantwire.ManagerHeader, "other-manager")
	r.Header.Set(assistant.RoleHeader, roleFull)
	w := httptest.NewRecorder()
	target.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: HTTP %d, want %d: %s", suffix, w.Code, status, w.Body)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("%s can be cached", suffix)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v", suffix, err)
		}
	}
	return w.Body.String()
}

// The Web opens these responses through the catalog. Keep the fixture tied to the real HTTP projection.
func TestIntegrationProjectionBuiltinDetails(t *testing.T) {
	s := assistant.New(assistant.Options{})
	mailError := integrationUnavailable(assistantwire.IntegrationReasonRuntimeError)
	s.SetExtensions(&integrationFixture{configurationGroups: []string{""}, input: providerReads{
		extensions: []assistantwire.IntegrationExtensionRead{
			{ID: "imessage", Name: "Messages", Origin: assistantwire.IntegrationOriginBuiltinExtension, Availability: integrationAvailable()},
		},
		connectors: []assistantwire.IntegrationConnectorRead{
			{ID: "imessage", OwnerExtension: "imessage", Builtin: true, StoresData: true, Availability: integrationAvailable()},
			{ID: "mail", Builtin: true, StoresData: true, Availability: integrationAvailable()},
		},
		services: []assistantwire.IntegrationServiceRead{
			{ID: "mail", Name: "Mail", ModuleFeature: "module.mail", Connector: "mail", Capability: assistantwire.IntegrationFilterCapabilityData,
				Availability: mailError, ExternalSources: true},
			{ID: "lark", Name: "Lark", Connector: "lark", Capability: assistantwire.IntegrationFilterCapabilityData,
				Availability: integrationAvailable(), InboxAndSync: true, ExternalSources: true, LegacyConnectorAlias: true},
		},
	}})
	type projectionExpectation struct {
		Catalog json.RawMessage `json:"catalog,omitempty"`
		Detail  json.RawMessage `json:"detail,omitempty"`
	}
	type projectionCase struct {
		Name     string                `json:"name"`
		Expected projectionExpectation `json:"expected"`
	}
	catalog := integrationGET(t, s, "", http.StatusOK, nil)
	views := struct {
		Cases []projectionCase `json:"cases"`
	}{
		Cases: []projectionCase{{
			Name:     "built-in integrations catalog",
			Expected: projectionExpectation{Catalog: json.RawMessage(catalog)},
		}},
	}
	for _, path := range []string{"/extension/imessage", "/service/lark", "/service/mail"} {
		var detail assistantwire.IntegrationDetail
		body := integrationGET(t, s, path, http.StatusOK, &detail)
		views.Cases = append(views.Cases, projectionCase{
			Name:     path,
			Expected: projectionExpectation{Detail: json.RawMessage(body)},
		})
		if strings.HasPrefix(path, "/service/") && !slices.ContainsFunc(detail.Sections, func(section assistantwire.IntegrationSection) bool {
			return section.Ref == detail.Item.Ref && section.Kind == assistantwire.IntegrationSectionKindExternalSources
		}) {
			t.Fatalf("%s has no external-source settings: %+v", path, detail.Sections)
		}
	}
	for alias, canonical := range map[string]string{"/connector/lark": "/service/lark", "/connector/imessage": "/extension/imessage"} {
		if body := integrationGET(t, s, alias, http.StatusOK, nil); body != integrationGET(t, s, canonical, http.StatusOK, nil) {
			t.Fatalf("%s must resolve to the same detail as %s", alias, canonical)
		}
	}
	path := filepath.Join("..", "..", "..", "..", "..", "spec", "fixtures", "integrations-projection", "builtin-details.json")
	got, err := json.MarshalIndent(views, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if os.Getenv("PERSONA_UPDATE_INTEGRATION_FIXTURES") == "1" {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got) {
		t.Fatalf("projection fixture changed, regenerate with PERSONA_UPDATE_INTEGRATION_FIXTURES=1:\n%s", got)
	}
}

func TestIntegrationProjectionCatalogAndOwnedDetail(t *testing.T) {
	a, b := assistant.New(assistant.Options{}), assistant.New(assistant.Options{ID: "m-example"})
	fixture := &integrationFixture{input: providerReads{
		extensions: []assistantwire.IntegrationExtensionRead{
			{ID: "bridge", Name: "Bridge for personal use", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(), Contributions: map[string][]string{
				"channel": {"messages"}, "connectors": {"records"}, "tools": {"lookup"},
			}},
			{ID: "voice", Name: "Voice", Origin: assistantwire.IntegrationOriginBuiltinExtension, Availability: integrationAvailable(), Contributions: map[string][]string{"voice": {"voice"}}},
		},
		channels: []channel.View{
			{ID: "messages", Kind: channel.KindIM, Source: channel.SourcePlugin, Plugin: "bridge", State: channel.StateConnected, Account: &channel.Account{Name: "private-account-field"}},
			{ID: "voice", Kind: channel.KindVoice, Source: channel.SourcePlugin, Plugin: "voice", State: channel.StateConnected, ReadOnly: true},
			{ID: "uninstalled", Source: channel.SourceMarket},
		},
		connectors: []assistantwire.IntegrationConnectorRead{{ID: "records", OwnerExtension: "bridge", Availability: integrationAvailable(), StoresData: true}},
		subscriptions: []assistantwire.IntegrationSubscriptionRead{
			{ID: "sub-records", Connector: "records", Availability: integrationUnavailable(assistantwire.IntegrationReasonRateLimited)},
			{ID: "records", Name: "From Shortcuts", Connector: "records", Extension: "bridge", Push: true, Availability: integrationAvailable()},
		},
		services: []assistantwire.IntegrationServiceRead{
			{ID: "mail", Name: "Mail", Connector: "mail", ModuleFeature: "module.mail", Capability: assistantwire.IntegrationFilterCapabilityData,
				Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup}},
		},
	}}
	a.SetExtensions(fixture)
	b.SetExtensions(&integrationFixture{input: providerReads{extensions: []assistantwire.IntegrationExtensionRead{
		{ID: "bridge", Name: "Bridge for team use", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateDisabled}},
	}}})

	var list assistantwire.IntegrationCatalog
	body := integrationGET(t, a, "", 200, &list)
	if len(fixture.configurationCalls) != 0 || strings.Contains(body, `"sections"`) || strings.Contains(body, "private-account-field") {
		t.Fatalf("catalog performed a detail read or exposed settings values: %s", body)
	}
	if want := (assistantwire.IntegrationCounts{All: 4, Channels: 2, Data: 3, Tools: 1}); list.Counts != want {
		t.Fatalf("counts %+v, want %+v", list.Counts, want)
	}
	origins := []assistantwire.IntegrationOrigin{
		assistantwire.IntegrationOriginInstalledExtension, assistantwire.IntegrationOriginBuiltinExtension,
		assistantwire.IntegrationOriginStandalonePushSource, assistantwire.IntegrationOriginBuiltinService,
	}
	for i, item := range list.Items {
		if item.Ref.Manager != assistantwire.AssistantID || item.Origin != origins[i] {
			t.Fatalf("catalog ref or origin %v", item)
		}
	}
	bridge := list.Items[0]
	if !slices.Equal(bridge.Capabilities, assistantwire.IntegrationFilterCapabilities) || len(bridge.CapabilityAvailability) != 1 ||
		bridge.CapabilityAvailability[0] != (assistantwire.IntegrationCapabilityAvailability{
			Capability: assistantwire.IntegrationFilterCapabilityData, Availability: integrationUnavailable(assistantwire.IntegrationReasonRateLimited),
		}) {
		t.Fatalf("merged capabilities and status %+v", bridge)
	}
	var detail assistantwire.IntegrationDetail
	body = integrationGET(t, a, "/extension/bridge", 200, &detail)
	if !slices.Equal(fixture.configurationCalls, []string{"bridge"}) || detail.Item.Ref != bridge.Ref || strings.Contains(body, "private-account-field") {
		t.Fatalf("extension detail: %s", body)
	}
	sectionIDs := make(map[assistantwire.IntegrationSectionKind][]assistantwire.IntegrationResourceID)
	for _, section := range detail.Sections {
		if section.Ref.Manager != bridge.Ref.Manager || section.Ref.Kind == assistantwire.IntegrationKindPushSource {
			t.Fatalf("section outside its owner or resource: %+v", section)
		}
		sectionIDs[section.Kind] = append(sectionIDs[section.Kind], section.Ref.ID)
		if section.Kind == assistantwire.IntegrationSectionKindExtensionConfiguration &&
			!slices.Equal(section.ConfigurationGroups, []assistantwire.IntegrationConfigurationGroup{"advanced", "general"}) {
			t.Fatalf("settings groups: %+v", section)
		}
	}
	if !slices.Equal(sectionIDs[assistantwire.IntegrationSectionKindConversationAndPush], []assistantwire.IntegrationResourceID{"messages", "bridge"}) ||
		!slices.Equal(sectionIDs[assistantwire.IntegrationSectionKindInboxAndSync], []assistantwire.IntegrationResourceID{"records", "bridge", "sub-records"}) ||
		!slices.Equal(sectionIDs[assistantwire.IntegrationSectionKindInformationAccess], []assistantwire.IntegrationResourceID{"bridge"}) {
		t.Fatalf("section owners: %v", sectionIDs)
	}
	for _, alias := range []string{"/channel/messages", "/subscription/sub-records"} {
		if got := integrationGET(t, a, alias, 200, nil); got != body {
			t.Fatalf("%s did not return its owner's detail: %s", alias, got)
		}
	}
	var push assistantwire.IntegrationDetail
	integrationGET(t, a, "/push_source/records", 200, &push)
	if len(push.Sections) != 1 || push.Sections[0].Ref != push.Item.Ref {
		t.Fatalf("standalone push settings %+v", push)
	}
	var other assistantwire.IntegrationDetail
	integrationGET(t, b, "/extension/bridge", 200, &other)
	if other.Item.Ref.Manager != "m-example" || other.Item.Name != "Bridge for team use" || other.Item.Availability.State != assistantwire.IntegrationStateDisabled {
		t.Fatalf("same id from another assistant: %+v", other)
	}
	integrationGET(t, b, "/connector/records", 404, nil)
}

func TestIntegrationProjectionCountsOnlyOwnedSubscriptionAlerts(t *testing.T) {
	s := assistant.New(assistant.Options{ID: "m-example"})
	s.SetExtensions(&integrationFixture{input: providerReads{
		extensions: []assistantwire.IntegrationExtensionRead{
			{ID: "bridge", Availability: integrationAvailable()},
			{ID: "other", Availability: integrationAvailable()},
		},
		services: []assistantwire.IntegrationServiceRead{
			{ID: "mail", Connector: "mail", Capability: assistantwire.IntegrationFilterCapabilityData, Availability: integrationAvailable()},
		},
		connectors: []assistantwire.IntegrationConnectorRead{
			{ID: "records", OwnerExtension: "bridge", StoresData: true, Availability: integrationAvailable()},
		},
		subscriptions: []assistantwire.IntegrationSubscriptionRead{
			{ID: "disconnected", Connector: "records", AlertState: assistantwire.IntegrationSubscriptionAlertStateNotConnected},
			{ID: "recipe", Connector: "records", Extension: "bridge", AlertState: assistantwire.IntegrationSubscriptionAlertStateNeedsRecipe},
			{ID: "rate", Connector: "records", AlertState: assistantwire.IntegrationSubscriptionAlertStateRateLimited},
			{ID: "older-failure", Connector: "records", AlertState: assistantwire.IntegrationSubscriptionAlertStateFailing,
				Name: "Daily records", AlertMessage: "The source could not be read."},
			{ID: "another-failure", Connector: "records", AlertState: assistantwire.IntegrationSubscriptionAlertStateFailing},
			{ID: "healthy", Connector: "records", Availability: integrationAvailable()},
			{ID: "disabled", Connector: "records", Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateDisabled}},
			{ID: "mail-rate", Connector: "mail", AlertState: assistantwire.IntegrationSubscriptionAlertStateRateLimited},
			{ID: "mail-recipe", Connector: "mail", AlertState: assistantwire.IntegrationSubscriptionAlertStateNeedsRecipe},
			{ID: "conflicting-owner", Connector: "records", Extension: "other", AlertState: assistantwire.IntegrationSubscriptionAlertStateNeedsRecipe},
			{ID: "shortcut", Connector: "records", Extension: "bridge", Push: true, Availability: integrationAvailable()},
		},
	}})
	bridgeAlert := assistantwire.IntegrationSubscriptionAlert{
		Count: 5, State: assistantwire.IntegrationSubscriptionAlertStateFailing, Label: "Daily records", Message: "The source could not be read.",
	}
	want := map[assistantwire.IntegrationResourceID]assistantwire.IntegrationSubscriptionAlert{
		"bridge":            bridgeAlert,
		"mail":              {Count: 2, State: assistantwire.IntegrationSubscriptionAlertStateNeedsRecipe},
		"conflicting-owner": {Count: 1, State: assistantwire.IntegrationSubscriptionAlertStateNeedsRecipe},
	}
	var catalog assistantwire.IntegrationCatalog
	integrationGET(t, s, "", http.StatusOK, &catalog)
	if len(catalog.Items) != 5 {
		t.Fatalf("catalog items: %+v", catalog.Items)
	}
	for _, item := range catalog.Items {
		alert, ok := want[item.Ref.ID]
		if !ok {
			if item.SubscriptionAlert != nil {
				t.Errorf("%s has an unrelated alert: %+v", item.Ref.ID, item.SubscriptionAlert)
			}
			continue
		}
		if item.SubscriptionAlert == nil || *item.SubscriptionAlert != alert {
			t.Errorf("%s alert %+v, want %+v", item.Ref.ID, item.SubscriptionAlert, alert)
		}
		delete(want, item.Ref.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing catalog rows: %v", want)
	}
	var detail assistantwire.IntegrationDetail
	integrationGET(t, s, "/connector/records", http.StatusOK, &detail)
	if detail.Item.Ref.ID != "bridge" || detail.Item.Ref.Manager != "m-example" ||
		detail.Item.SubscriptionAlert == nil || *detail.Item.SubscriptionAlert != bridgeAlert {
		t.Fatalf("canonical detail does not match its catalog row: %+v", detail.Item)
	}
}

func TestIntegrationProjectionKeepsFeishuControlsSeparateFromCredentials(t *testing.T) {
	s := assistant.New(assistant.Options{})
	for _, tc := range []struct {
		name                string
		availability        assistantwire.IntegrationAvailability
		credentialsReadOnly bool
		edit                assistantwire.IntegrationSectionEdit
	}{
		{"unpaired file credentials", assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup}, true, assistantwire.IntegrationSectionEditSettings},
		{"paired file credentials", integrationAvailable(), true, assistantwire.IntegrationSectionEditSettings},
		{"settings-managed credentials", integrationAvailable(), false, assistantwire.IntegrationSectionEditSettings},
		{"service read failed", integrationUnavailable(assistantwire.IntegrationReasonReadFailed), false, assistantwire.IntegrationSectionEditReadOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.SetExtensions(&integrationFixture{input: providerReads{
				services: []assistantwire.IntegrationServiceRead{
					{ID: "feishu-bot", Channel: channel.Feishu, Connector: "larkcli", Capability: assistantwire.IntegrationFilterCapabilityChannels,
						Availability: tc.availability, CredentialsReadOnly: tc.credentialsReadOnly},
				},
				connectors: []assistantwire.IntegrationConnectorRead{{ID: "larkcli", Builtin: true, Availability: integrationAvailable()}},
			}})
			var detail assistantwire.IntegrationDetail
			body := integrationGET(t, s, "/service/feishu-bot", http.StatusOK, &detail)
			control := slices.IndexFunc(detail.Sections, func(section assistantwire.IntegrationSection) bool {
				return section.Kind == assistantwire.IntegrationSectionKindConnection && section.Ref == detail.Item.Ref
			})
			if control == -1 {
				t.Fatalf("missing service connection: %s", body)
			}
			for i, section := range detail.Sections {
				if want := tc.credentialsReadOnly && i == control; section.CredentialsReadOnly != want {
					t.Errorf("%+v: credentials_read_only, want %v", section, want)
				}
			}
			if connection := detail.Sections[control]; connection.Edit != tc.edit || connection.Availability != tc.availability {
				t.Errorf("service controls: %+v, want %q and %+v", connection, tc.edit, tc.availability)
			}
			if strings.Contains(body, `"credentials_read_only"`) != tc.credentialsReadOnly {
				t.Errorf("unexpected optional field presence: %s", body)
			}
		})
	}
}

func TestIntegrationProjectionIsolatesFailedReads(t *testing.T) {
	s := assistant.New(assistant.Options{})
	readError := errors.New("private diagnostic from the provider")
	fixture := &integrationFixture{
		input: providerReads{
			extensions: []assistantwire.IntegrationExtensionRead{
				{ID: "example", Availability: integrationAvailable(), Contributions: map[string][]string{"connector": {"one"}, "channel": {"chat"}}},
			},
			channels:      []channel.View{{ID: "chat", Source: channel.SourcePlugin, Plugin: "example", State: channel.StateConnected}},
			connectorsErr: readError,
			subscriptions: []assistantwire.IntegrationSubscriptionRead{{ID: "shortcuts", Push: true, Availability: integrationAvailable()}},
		},
		configurationFailure: readError,
	}
	s.SetExtensions(fixture)
	var catalog assistantwire.IntegrationCatalog
	body := integrationGET(t, s, "", 200, &catalog)
	if strings.Contains(body, readError.Error()) || catalog.Counts.All != 2 || catalog.Counts.Channels != 1 ||
		catalog.Availability[2].Source != assistantwire.IntegrationSourceConnectors ||
		catalog.Availability[2].Availability.Reason != assistantwire.IntegrationReasonReadFailed ||
		len(catalog.Items[0].CapabilityAvailability) != 1 ||
		catalog.Items[0].CapabilityAvailability[0].Capability != assistantwire.IntegrationFilterCapabilityData {
		t.Fatalf("mixed read: %s", body)
	}
	var detail assistantwire.IntegrationDetail
	body = integrationGET(t, s, "/extension/example", 200, &detail)
	if strings.Contains(body, readError.Error()) {
		t.Fatalf("provider diagnostics escaped: %s", body)
	}
	if !slices.ContainsFunc(detail.Sections, func(section assistantwire.IntegrationSection) bool {
		return section.Ref.Kind == assistantwire.IntegrationKindChannel && section.Edit == assistantwire.IntegrationSectionEditSettings
	}) || !slices.ContainsFunc(detail.Sections, func(section assistantwire.IntegrationSection) bool {
		return section.Kind == assistantwire.IntegrationSectionKindExtensionConfiguration && section.Availability.Reason == assistantwire.IntegrationReasonReadFailed
	}) {
		t.Fatalf("detail sections: %+v", detail.Sections)
	}
	if body := integrationGET(t, s, "/connector/one", 503, nil); !strings.Contains(body, `"code":"unavailable"`) || strings.Contains(body, readError.Error()) {
		t.Fatalf("failed connector read: %s", body)
	}
	if !slices.ContainsFunc(detail.Availability, func(v assistantwire.IntegrationSourceAvailability) bool {
		return v.Source == assistantwire.IntegrationSourceConnectors && v.Availability.Reason == assistantwire.IntegrationReasonReadFailed
	}) {
		t.Fatalf("missing failure from an extension dependency: %+v", detail.Availability)
	}
	integrationGET(t, s, "/push_source/shortcuts", 200, &detail)
	if len(detail.Availability) != 1 || detail.Availability[0].Source != assistantwire.IntegrationSourceSubscriptions ||
		detail.Availability[0].Availability != integrationAvailable() {
		t.Fatalf("push source detail included unrelated availability: %+v", detail.Availability)
	}
	integrationGET(t, s, "/extension/missing", 404, nil)
}

func TestIntegrationProjectionModuleOffPreservesLegacyMailLink(t *testing.T) {
	s := assistant.New(assistant.Options{})
	fixture := &integrationFixture{input: providerReads{
		services: []assistantwire.IntegrationServiceRead{
			{ID: "mail", Connector: "mail", ModuleFeature: "module.mail", Capability: assistantwire.IntegrationFilterCapabilityData,
				Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateModuleOff}},
			{ID: "feishu-bot", Channel: channel.Feishu, Connector: "larkcli", ModuleFeature: "module.lark", Capability: assistantwire.IntegrationFilterCapabilityChannels,
				Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateModuleOff}},
		},
		extensions: []assistantwire.IntegrationExtensionRead{
			{ID: "gateway", Availability: integrationAvailable(), Contributions: map[string][]string{"channel": {"gateway-chat"}, "connector": {"lark"}}},
		},
		channels: []channel.View{{ID: "gateway-chat", Source: channel.SourcePlugin, Plugin: "gateway", State: channel.StateConnected}},
		connectors: []assistantwire.IntegrationConnectorRead{
			{ID: "larkcli", Builtin: true, StoresData: true}, {ID: "lark", OwnerExtension: "gateway", StoresData: true, Availability: integrationAvailable()},
		},
		subscriptions: []assistantwire.IntegrationSubscriptionRead{{ID: "saved-mail", Connector: "mail", Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateDisabled}}},
	}}
	s.SetExtensions(fixture)
	var catalog assistantwire.IntegrationCatalog
	integrationGET(t, s, "", 200, &catalog)
	if want := (assistantwire.IntegrationCounts{All: 1, Channels: 1, Data: 1}); catalog.Counts != want ||
		catalog.Items[0].Ref.ID != "gateway" {
		t.Fatalf("module-off catalog produced %+v", catalog)
	}
	for _, entry := range catalog.Availability[4:] {
		if entry.Ref == nil || entry.Availability.State != assistantwire.IntegrationStateModuleOff {
			t.Fatalf("module state %+v", entry)
		}
	}
	var mail assistantwire.IntegrationDetail
	integrationGET(t, s, "/service/mail", 200, &mail)
	if mail.Item.Availability.State != assistantwire.IntegrationStateModuleOff || len(mail.Sections) != 1 ||
		mail.Sections[0].Ref.Kind != assistantwire.IntegrationKindSubscription || mail.Sections[0].Ref.ID != "saved-mail" {
		t.Fatalf("dormant mail settings %+v", mail)
	}
	var feishu assistantwire.IntegrationDetail
	integrationGET(t, s, "/service/feishu-bot", 200, &feishu)
	if feishu.Item.Availability.State != assistantwire.IntegrationStateModuleOff || len(feishu.Sections) != 0 {
		t.Fatalf("dormant Lark settings %+v", feishu)
	}
}

func TestCapabilityCatalogHTTPAndLegacyProjection(t *testing.T) {
	s := assistant.New(assistant.Options{ID: "m-example"})
	s.SetExtensions(&integrationFixture{input: providerReads{channels: []channel.View{
		{ID: "example", Name: "Example channel", State: channel.StateConnected},
	}}})
	prior := integrationGET(t, s, "", http.StatusOK, nil)
	for _, suffix := range []string{"", "/channel/example"} {
		r := httptest.NewRequest(http.MethodGet, assistantwire.CapabilitiesCatalogPath+suffix+"?manager=m-example&lang=ja", nil)
		r.Header.Set("Accept-Language", "en")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, `"manager":"m-example"`) || strings.Contains(body, `"guest_conversations"`) {
			t.Fatalf("catalog%s: HTTP %d %s", suffix, w.Code, body)
		}
		if suffix == "" && (!strings.Contains(body, `"label":"チャネルとメッセージ"`) || strings.Contains(body, `"counts"`)) {
			t.Fatalf("catalog did not use the requested language and contract: %s", body)
		}
	}
	if got := integrationGET(t, s, "", http.StatusOK, nil); got != prior {
		t.Fatalf("capability reads changed the legacy response: %s", got)
	}
}

type catalogModule modapi.Info

func (module catalogModule) Info() modapi.Info   { return modapi.Info(module) }
func (catalogModule) Register(modapi.Host) error { return nil }

func TestCapabilityEffectiveHTTP(t *testing.T) {
	store := &platformtest.MemStore{}
	saved := assistant.ModuleSwitch{Disabled: []string{"live"}, Enabled: []string{"cold", "hosted"}}
	if err := store.PutSetting(t.Context(), "modules", saved); err != nil {
		t.Fatal(err)
	}
	service := assistant.New(assistant.Options{ID: "selected", Store: func() assistant.Store { return store },
		ModulesOff: []string{"live", "cold", "hosted"}, Modules: []modapi.Module{
			catalogModule{ID: "live", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.live", HotReload: true},
			catalogModule{ID: "cold", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.cold"},
			catalogModule{ID: "hosted", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.hosted",
				HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetExtension, ID: "builtin"}},
		}})
	service.SetExtensions(&integrationFixture{input: providerReads{
		extensions: []assistantwire.IntegrationExtensionRead{
			{ID: "official", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(),
				Provider: assistantwire.IntegrationModuleProvider{Module: "hosted", Official: true, Loaded: true}},
			{ID: "paused", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: assistantwire.IntegrationAvailability{State: "disabled"}},
			{ID: "permission", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(), Blocker: "no_permission"},
			{ID: "nodes", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(), Blocker: "device_offline"},
			{ID: "failure", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationUnavailable("runtime_error")},
		},
		connectors: []assistantwire.IntegrationConnectorRead{
			{ID: "alias", OwnerExtension: "official", Availability: integrationAvailable()},
			{ID: "computer", Builtin: true, Availability: integrationUnavailable("not_connected"), Blocker: "device_offline"},
			{ID: "scopes", Builtin: true, Availability: assistantwire.IntegrationAvailability{State: "needs_setup", Reason: "no_permission"}},
		},
		services: []assistantwire.IntegrationServiceRead{
			{ID: "account", Availability: assistantwire.IntegrationAvailability{State: "needs_setup", Reason: "not_configured"}},
			{ID: "disconnected", Availability: integrationUnavailable("not_connected")},
		},
	}})
	get := func(path string) []byte {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, assistantwire.CapabilitiesCatalogPath+path+"?manager=selected&lang=ja", nil)
		request.Header.Set("Accept-Language", "en")
		response := httptest.NewRecorder()
		service.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("GET %s: %d %s", path, response.Code, response.Body)
		}
		return response.Body.Bytes()
	}
	writes, raw := store.PutsAndRaw("modules")
	var catalog assistantwire.CapabilityCatalog
	if err := json.Unmarshal(get(""), &catalog); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path   string
		state  assistantwire.CapabilityEffectiveStatus
		code   assistantwire.CapabilityReasonCode
		action assistantwire.CapabilityNextAction
	}{
		{"/builtin_module/live", "disabled", "disabled", "enable"},
		{"/builtin_module/cold", "restart_required", "restart_required", "restart"},
		{"/connector/alias", "ready", "", "none"},
		{"/extension/paused", "disabled", "disabled", "enable"},
		{"/extension/permission", "permission_required", "no_permission", "grant_permission"},
		{"/extension/nodes", "device_offline", "device_offline", "connect_device"},
		{"/extension/failure", "unavailable", "runtime_error", "inspect_error"},
		{"/connector/computer", "device_offline", "device_offline", "connect_device"},
		{"/connector/scopes", "permission_required", "no_permission", "grant_permission"},
		{"/service/account", "setup_required", "not_configured", "configure"},
		{"/service/disconnected", "unavailable", "not_connected", "inspect_error"},
	} {
		t.Run(test.path, func(t *testing.T) {
			var detail assistantwire.CapabilityDetail
			if err := json.Unmarshal(get(test.path), &detail); err != nil {
				t.Fatal(err)
			}
			item := detail.Item
			want := assistantwire.CapabilityEffectiveState{Usable: test.state == "ready", State: test.state, ReasonCode: test.code, NextAction: test.action}
			if test.code != "" {
				want.Reason = assistantwire.CapabilityReasonText(i18n.T(i18n.Ja, "extension-catalog."+string(test.code)))
			}
			if item.Ref.Manager != "selected" || item.Effective == nil || *item.Effective != want {
				t.Fatalf("detail %+v: got %+v, want %+v", item.Ref, item.Effective, want)
			}
			if test.path == "/connector/alias" && (item.Ref.ID != "official" || item.ModuleLifecycle == nil || !item.ModuleLifecycle.Loaded) {
				t.Fatalf("alias lost official provider: %+v", item)
			}
			if !slices.ContainsFunc(catalog.Items, func(row assistantwire.CapabilityCatalogItem) bool {
				return row.Ref == item.Ref && row.Availability == item.Availability && row.Effective != nil && *row.Effective == want
			}) {
				t.Fatalf("catalog does not match detail for %+v", item.Ref)
			}
		})
	}
	if after, current := store.PutsAndRaw("modules"); after != writes || !bytes.Equal(current, raw) {
		t.Fatal("capability reads wrote settings or changed saved module choices")
	}
}
