package integrationcatalog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

func manifestFor(t *testing.T, module string) modapi.Info {
	t.Helper()
	if module == "github" {
		return modapi.Info{ID: "github", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.github", Title: "GitHub", Categories: []string{"data"}, Tier: modapi.TierFeatured, HotReload: true, HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetConnector, ID: "github"}}
	}
	if module == "imessage" {
		// Messages has no module.json since #32124: server/internal/modules/all/imessage_standard.go reports this.
		return modapi.Info{ID: "imessage", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.imessage",
			Title: "Messages (iMessage)", Categories: []string{"channels"}, Tier: modapi.TierFeatured,
			HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetExtension, ID: "imessage"}}
	}
	if module == "mail" {
		// Mail has no module.json since #32285: server/internal/modules/all/mail.go reports this.
		return modapi.Info{ID: "mail", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.mail",
			Title: "Mail", Categories: []string{"data"}, Tier: modapi.TierFeatured,
			HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetService, ID: "mail"}}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "modules", module, "module.json"))
	if err != nil {
		t.Fatal(err)
	}
	var info modapi.Info
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatal(err)
	}
	return info
}

func capabilityDetail(t *testing.T, catalog *Capabilities, kind assistantwire.IntegrationKind, id assistantwire.IntegrationResourceID) assistantwire.CapabilityDetail {
	t.Helper()
	root, ok := catalog.Root(Resource(kind, id))
	if !ok {
		t.Fatalf("no detail for %s/%s", kind, id)
	}
	return catalog.Detail(root, []string{"advanced"}, nil)
}

func assertEffective(t *testing.T, item assistantwire.CapabilityCatalogItem, state assistantwire.CapabilityEffectiveStatus, code assistantwire.CapabilityReasonCode, action assistantwire.CapabilityNextAction) {
	t.Helper()
	got := item.Effective
	ready := state == assistantwire.CapabilityEffectiveStatusReady
	if got == nil || got.Usable != ready || got.State != state || got.ReasonCode != code || got.NextAction != action ||
		(got.Reason == "") != ready || !got.State.Valid() || !got.NextAction.Valid() || !ready && !got.ReasonCode.Valid() {
		t.Fatalf("%+v effective = %+v, want %s / %s / %s", item.Ref, got, state, code, action)
	}
}

func TestCapabilityEffectiveModuleAdmission(t *testing.T) {
	cold := manifestFor(t, "recording")
	hot := cold
	hot.HotReload = true
	for _, test := range []struct {
		name   string
		module ModuleState
		state  assistantwire.CapabilityEffectiveStatus
		code   assistantwire.CapabilityReasonCode
		action assistantwire.CapabilityNextAction
	}{
		{"loaded", NewModuleState(cold, true, true, false, false), "ready", "", "none"},
		{"off", NewModuleState(cold, false, false, true, false), "disabled", "disabled", "enable"},
		{"pending enable", NewModuleState(cold, true, false, true, false), "restart_required", "restart_required", "restart"},
		{"pending disable still running", NewModuleState(cold, false, true, false, false), "ready", "", "none"},
		{"hot off", NewModuleState(hot, false, false, true, false), "disabled", "disabled", "enable"},
		{"hot on", NewModuleState(hot, true, true, false, false), "ready", "", "none"},
		{"rejected", NewModuleState(cold, true, false, false, true), "unavailable", "module_load_failed", "inspect_error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog := NewCapabilities("assistant", Input{}, []ModuleState{test.module}, nil, i18n.En)
			item := capabilityDetail(t, catalog, builtinModuleKind, "recording").Item
			assertEffective(t, item, test.state, test.code, test.action)
			if test.module.manifest.HotReload && item.ModuleLifecycle.RestartRequired {
				t.Fatal("a live switch requires a restart")
			}
		})
	}
}

func TestCapabilityEffectiveOwnerAvailability(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   assistantwire.IntegrationAvailability
		blocker assistantwire.CapabilityReasonCode
		state   assistantwire.CapabilityEffectiveStatus
		code    assistantwire.CapabilityReasonCode
		action  assistantwire.CapabilityNextAction
	}{
		{"read-only settings", integrationReadOnly(), "", "ready", "", "none"},
		{"disabled before permissions", assistantwire.IntegrationAvailability{State: "disabled"}, "no_permission", "disabled", "disabled", "enable"},
		{"grant missing", integrationAvailable(), "no_permission", "permission_required", "no_permission", "grant_permission"},
		{"permission before setup", assistantwire.IntegrationAvailability{State: "needs_setup", Reason: "no_permission"}, "", "permission_required", "no_permission", "grant_permission"},
		{"setup", assistantwire.IntegrationAvailability{State: "needs_setup"}, "", "setup_required", "not_configured", "configure"},
		{"signed out", integrationUnavailable("signed_out"), "", "setup_required", "signed_out", "configure"},
		{"runtime failure", integrationUnavailable("runtime_error"), "", "unavailable", "runtime_error", "inspect_error"},
		{"all nodes offline", integrationAvailable(), "device_offline", "device_offline", "device_offline", "connect_device"},
		{"disconnected service", integrationUnavailable("not_connected"), "", "unavailable", "not_connected", "inspect_error"},
		{"missing program", integrationUnavailable("not_connected"), "missing_dependency", "unavailable", "missing_dependency", "install"},
		{"read failed", integrationUnavailable("read_failed"), "", "unavailable", "read_failed", "inspect_error"},
		{"incompatible", integrationUnavailable("incompatible"), "", "unavailable", "incompatible", "inspect_error"},
		{"rate limited", integrationUnavailable("rate_limited"), "", "unavailable", "rate_limited", "retry_later"},
		{"unknown state", assistantwire.IntegrationAvailability{State: "future"}, "", "unavailable", "read_failed", "inspect_error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := Input{extensions: Read([]assistantwire.IntegrationExtensionRead{{ID: "example", Availability: test.input, Blocker: test.blocker}}, nil)}
			catalog := NewCapabilities("assistant", input, nil, nil, i18n.En)
			item := catalog.Catalog().Items[0]
			assertEffective(t, item, test.state, test.code, test.action)
			if item.Availability != capabilityAvailability(test.input) {
				t.Fatalf("changed legacy availability: %+v", item.Availability)
			}
		})
	}
}

func TestCapabilityEffectiveOfficialProvider(t *testing.T) {
	provider := assistantwire.IntegrationExtensionRead{ID: "official", Origin: assistantwire.IntegrationOriginInstalledExtension,
		Availability: integrationAvailable(), Provider: assistantwire.IntegrationModuleProvider{Module: "imessage", Official: true, Loaded: true}}
	module := manifestFor(t, "imessage")
	project := func(modules ...ModuleState) assistantwire.CapabilityCatalogItem {
		input := Input{extensions: Read([]assistantwire.IntegrationExtensionRead{provider}, nil)}
		return capabilityDetail(t, NewCapabilities("assistant", input, modules, nil, i18n.En), "extension", provider.ID).Item
	}
	assertEffective(t, project(), "ready", "", "none")
	assertEffective(t, project(NewModuleState(module, true, false, false, true)), "ready", "", "none")
	provider.Availability = integrationUnavailable("runtime_error")
	assertEffective(t, project(NewModuleState(module, true, true, false, false)), "unavailable", "runtime_error", "inspect_error")
	provider.Provider.Loaded = false
	provider.Availability = integrationAvailable()
	assertEffective(t, project(NewModuleState(module, true, true, false, false)), "disabled", "disabled", "enable")
}

func TestCapabilityHotAliasUsesInstallationSwitch(t *testing.T) {
	alias := assistantwire.IntegrationExtensionRead{ID: "alias", Origin: assistantwire.IntegrationOriginBuiltinExtension,
		Provider: assistantwire.IntegrationModuleProvider{Module: "alias", Official: true, HotAlias: true}}
	project := func(enabled bool, legacyOff ...string) assistantwire.CapabilityCatalogItem {
		t.Helper()
		input := Input{extensions: Read([]assistantwire.IntegrationExtensionRead{alias}, nil)}
		item := capabilityDetail(t, NewCapabilities("assistant", input, nil, legacyOff, i18n.En), "extension", alias.ID).Item
		state := item.ModuleLifecycle
		if state == nil || !state.HotReload || state.RestartRequired || state.Enabled != enabled || state.Loaded != alias.Provider.Loaded {
			t.Fatalf("availability=%+v provider=%+v lifecycle=%+v", alias.Availability, alias.Provider, state)
		}
		return item
	}
	alias.Availability = integrationUnavailable("not_connected")
	assertEffective(t, project(true, "alias"), "unavailable", "not_connected", "inspect_error")
	alias.Availability = integrationUnavailable("runtime_error")
	assertEffective(t, project(true), "unavailable", "runtime_error", "inspect_error")
	alias.Availability = assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateDisabled}
	assertEffective(t, project(false), "disabled", "disabled", "enable")
	alias.Availability, alias.Provider.Loaded = integrationAvailable(), true
	alias.Blocker = assistantwire.CapabilityReasonCodeNoPermission
	assertEffective(t, project(true), "permission_required", "no_permission", "grant_permission")
	alias.Blocker = ""
	assertEffective(t, project(true, "alias"), "ready", "", "none")
}

func TestCapabilityEffectiveRegisteredConnection(t *testing.T) {
	input := Input{
		extensions: Read([]assistantwire.IntegrationExtensionRead{
			{ID: "owner", Availability: integrationAvailable(), Contributions: map[string][]string{"connectors": {"source"}}},
			{ID: "other", Availability: integrationAvailable(), Contributions: map[string][]string{"connectors": {"source"}}},
		}, nil),
		connectors: Read([]assistantwire.IntegrationConnectorRead{
			{ID: "source", OwnerExtension: "owner", Availability: integrationUnavailable("not_connected"), Blocker: "device_offline"},
		}, nil),
	}
	catalog := NewCapabilities("assistant", input, nil, nil, i18n.En)
	assertEffective(t, capabilityDetail(t, catalog, "connector", "source").Item, "device_offline", "device_offline", "connect_device")
	assertEffective(t, capabilityDetail(t, catalog, "extension", "other").Item, "ready", "", "none")
	input.extensions.values[0].Contributions["mcp_tools"] = []string{"search"}
	catalog = NewCapabilities("assistant", input, nil, nil, i18n.En)
	assertEffective(t, capabilityDetail(t, catalog, "extension", "owner").Item, "ready", "", "none")
}

func TestCapabilityCatalogProjectHosts(t *testing.T) {
	ext := func(id assistantwire.IntegrationResourceID, module assistantwire.CapabilityModuleID) assistantwire.IntegrationExtensionRead {
		return assistantwire.IntegrationExtensionRead{ID: id, Origin: assistantwire.IntegrationOriginBuiltinExtension,
			Availability: integrationAvailable(), Provider: assistantwire.IntegrationModuleProvider{Module: module}}
	}
	input := NewInput(Read([]assistantwire.IntegrationExtensionRead{
		ext("imessage", "imessage"), ext("iphone", "phone-extra"), ext("custom-voice", "voice"),
	}, nil), Read([]channel.View{{ID: "voice", Source: channel.SourcePlugin, Plugin: "custom-voice", State: channel.StateConnected}}, nil),
		Read([]assistantwire.IntegrationConnectorRead{
			{ID: "imessage", OwnerExtension: "imessage", Availability: integrationAvailable()},
			{ID: "larkcli", Module: "lark", Builtin: true, Availability: integrationAvailable()},
			{ID: "mail", Module: "mail", Builtin: true, StoresData: true, Availability: integrationAvailable()},
			{ID: "github", Module: "github", Builtin: true, StoresData: true, Availability: integrationAvailable()},
		}, nil), Source[assistantwire.IntegrationSubscriptionRead]{}, []assistantwire.IntegrationServiceRead{
			{ID: "feishu-bot", ModuleFeature: "module.lark", Channel: channel.Feishu, Connector: "larkcli",
				Availability: integrationAvailable(), CredentialsReadOnly: true, Capability: assistantwire.IntegrationFilterCapabilityChannels},
			{ID: "lark", Connector: "lark", Availability: integrationAvailable(), LegacyConnectorAlias: true, Capability: assistantwire.IntegrationFilterCapabilityData},
			{ID: "mail", ModuleFeature: "module.mail", Connector: "mail", Availability: integrationAvailable(), Capability: assistantwire.IntegrationFilterCapabilityData},
		})
	hosts := []struct {
		module string
		kind   assistantwire.IntegrationKind
		id     assistantwire.IntegrationResourceID
	}{
		{"lark", "service", "feishu-bot"}, {"imessage", "extension", "imessage"}, {"mail", "service", "mail"},
		{"github", "connector", "github"}, {"phone-extra", "extension", "iphone"}, {"voice", "extension", "custom-voice"},
		{"recording", builtinModuleKind, "recording"},
	}
	var modules []ModuleState
	for _, host := range hosts {
		modules = append(modules, NewModuleState(manifestFor(t, host.module), true, true, false, false))
	}
	c := NewCapabilities("m-example", input, modules, nil, i18n.En)
	list := c.Catalog()
	if list.Total != len(hosts)+1 || len(list.Categories) != 9 {
		t.Fatalf("catalog counts include aliases: %+v", list)
	}
	for _, host := range hosts {
		detail := capabilityDetail(t, c, host.kind, host.id)
		lifecycle := detail.Item.ModuleLifecycle
		if lifecycle == nil || lifecycle.ModuleID.String() != host.module || !lifecycle.Compiled || !lifecycle.Loaded || !lifecycle.Enabled || lifecycle.RestartRequired {
			t.Errorf("%s/%s lifecycle = %+v", host.kind, host.id, lifecycle)
		}
		i := slices.IndexFunc(list.Items, func(item assistantwire.CapabilityCatalogItem) bool { return item.Ref == detail.Item.Ref })
		if i < 0 || detail.Item.Ref.Manager != "m-example" || list.Items[i].Name != detail.Item.Name || !slices.Equal(list.Items[i].Categories, detail.Item.Categories) {
			t.Errorf("canonical detail differs from catalog: %+v", detail.Item)
		}
	}
	for _, alias := range []struct {
		kind assistantwire.IntegrationKind
		id   assistantwire.IntegrationResourceID
		root assistantwire.CapabilityResourceID
	}{
		{"channel", "feishu", "feishu-bot"}, {"connector", "larkcli", "feishu-bot"}, {"connector", "lark", "lark"},
		{"connector", "imessage", "imessage"}, {"connector", "mail", "mail"}, {"channel", "voice", "custom-voice"},
	} {
		if item := capabilityDetail(t, c, alias.kind, alias.id).Item; item.Ref.ID != alias.root {
			t.Errorf("%s/%s resolved to %+v", alias.kind, alias.id, item.Ref)
		}
	}
	noMac := input
	noMac.connectors.values = slices.DeleteFunc(slices.Clone(input.connectors.values), func(c assistantwire.IntegrationConnectorRead) bool {
		return c.ID == "imessage"
	})
	waiting := NewCapabilities("m-example", noMac, modules, nil, i18n.En)
	if setup := capabilityDetail(t, waiting, "extension", "imessage"); setup.Item.ModuleLifecycle == nil || len(setup.Sections) == 0 {
		t.Fatalf("Messages has no setup entry before the Mac is selected: %+v", setup)
	}
	if _, ok := waiting.Root(Resource("connector", "imessage")); ok {
		t.Fatal("Messages exposes a connector before a Mac has been selected")
	}
	bot := capabilityDetail(t, c, "service", "feishu-bot")
	if !slices.ContainsFunc(bot.Sections, func(s assistantwire.CapabilitySection) bool {
		return s.Kind == assistantwire.CapabilitySectionKindConnection && s.Ref == bot.Item.Ref &&
			s.Edit == assistantwire.CapabilitySectionEditSettings && s.CredentialsEdit == assistantwire.CapabilitySectionEditReadOnly
	}) {
		t.Fatalf("bot sections lost file-managed credentials: %+v", bot.Sections)
	}
	if gateway := capabilityDetail(t, c, "service", "lark").Item; gateway.ModuleLifecycle != nil {
		t.Fatalf("gateway incorrectly owns bot lifecycle: %+v", gateway)
	}
}

func TestCapabilityCatalogVoiceFollowsTheRegisteredChannel(t *testing.T) {
	input := Input{
		extensions: Read([]assistantwire.IntegrationExtensionRead{
			{ID: "talk", Origin: assistantwire.IntegrationOriginBuiltinExtension, Availability: integrationAvailable(),
				Provider: assistantwire.IntegrationModuleProvider{Module: "voice"}},
			{ID: "voice", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(),
				Provider: assistantwire.IntegrationModuleProvider{Module: "voice", Official: true, Loaded: true}},
		}, nil),
	}
	modules := []ModuleState{NewModuleState(manifestFor(t, "voice"), true, true, false, false)}
	for _, owner := range []string{"talk", "voice"} {
		input.channels = Read([]channel.View{{ID: "voice", Source: channel.SourcePlugin, Plugin: owner, State: channel.StateConnected}}, nil)
		c := NewCapabilities("assistant", input, modules, nil, i18n.En)
		alias := capabilityDetail(t, c, "channel", "voice").Item
		if alias.Ref.ID.String() != owner || alias.ModuleLifecycle == nil {
			t.Errorf("channel owned by %s resolves to %+v", owner, alias)
		}
		withLifecycle := 0
		for _, item := range c.Catalog().Items {
			if item.ModuleLifecycle != nil {
				withLifecycle++
			}
		}
		if withLifecycle != 1 {
			t.Errorf("voice appears under %d module controls", withLifecycle)
		}
	}
}

func TestCapabilityCatalogKeepsIndependentOwners(t *testing.T) {
	manifest := extension.Manifest{Categories: []assistantwire.IntegrationCategoryID{"study_notes", "data", "study_notes"}}
	input := NewInput(Read([]assistantwire.IntegrationExtensionRead{
		{ID: "imessage", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(),
			Categories: manifest.CatalogCategories(), Contributions: map[string][]string{"mcp_tools": {"notes", "notes", "find"}}},
		{ID: "github", Origin: assistantwire.IntegrationOriginConfiguredExtension, Availability: integrationAvailable(),
			ReadOnly: true, Contributions: map[string][]string{"connectors": {"github"}}},
	}, nil), Source[channel.View]{}, Read([]assistantwire.IntegrationConnectorRead{
		{ID: "github", OwnerExtension: "github", Availability: integrationAvailable()},
		{ID: "imessage", Availability: integrationAvailable()},
		{ID: "mail", OwnerExtension: "imessage", Availability: integrationAvailable(), StoresData: true},
	}, nil), Source[assistantwire.IntegrationSubscriptionRead]{}, []assistantwire.IntegrationServiceRead{
		{ID: "mail", ModuleFeature: "module.mail", Connector: "mail", Availability: integrationAvailable()},
	})
	c := NewCapabilities("assistant", input, []ModuleState{
		NewModuleState(manifestFor(t, "github"), true, true, false, false),
		NewModuleState(manifestFor(t, "imessage"), false, false, true, false),
		NewModuleState(manifestFor(t, "mail"), false, true, false, false),
	}, []string{"imessage", "mail"}, i18n.Ja)
	github := capabilityDetail(t, c, "connector", "github")
	if github.Item.Origin != assistantwire.CapabilityOriginConfiguredExtension || github.Item.ModuleLifecycle != nil || github.Item.Ref.Kind != "extension" {
		t.Fatalf("configured GitHub was replaced by a module: %+v", github.Item)
	}
	if slices.ContainsFunc(github.Sections, func(s assistantwire.CapabilitySection) bool {
		return s.Edit != assistantwire.CapabilitySectionEditReadOnly
	}) {
		t.Fatalf("configured extension has an editable section: %+v", github.Sections)
	}
	if item := capabilityDetail(t, c, "connector", "imessage").Item; item.Ref.Kind != "connector" ||
		item.RelationshipIssue != assistantwire.CapabilityRelationshipIssueOwnerMissing || item.ModuleLifecycle != nil {
		t.Fatalf("connector guessed a same-name owner: %+v", item)
	}
	notes := capabilityDetail(t, c, "connector", "mail")
	if notes.Item.Ref.ID != "imessage" || notes.Item.ModuleLifecycle != nil || !slices.Equal(notes.Item.Categories, []assistantwire.IntegrationCategoryID{"study_notes", "data"}) ||
		len(notes.Item.Contributions) != 1 || !slices.Equal(notes.Item.Contributions[0].Names, []string{"find", "notes"}) {
		t.Fatalf("extension-owned mail did not keep its owner: %+v", notes.Item)
	}
	if item := capabilityDetail(t, c, "service", "mail").Item; item.ModuleLifecycle == nil || !item.ModuleLifecycle.RestartRequired {
		t.Fatalf("mail lost its pending disable: %+v", item)
	}
	cat := c.Catalog()
	for _, item := range cat.Items {
		if item.Ref == notes.Item.Ref && (len(item.Contributions) != 1 || item.Contributions[0].Count != 2 || len(item.Contributions[0].Names) != 0) {
			t.Fatalf("list should carry only the declaration count: %+v", item)
		}
	}
	if got := cat.Categories[9]; got.ID != "study_notes" || got.Count != 1 || got.Label != "Study notes" ||
		cat.Categories[0].Label != i18n.T(i18n.Ja, "extension-catalog.channels") {
		t.Fatalf("catalog categories %+v", cat.Categories)
	}
}

func TestCapabilityCatalogDormantAndUncompiled(t *testing.T) {
	input := Input{services: []assistantwire.IntegrationServiceRead{
		{ID: "mail", ModuleFeature: "module.mail", Availability: assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateModuleOff}},
	}}
	mods := []ModuleState{
		NewModuleState(manifestFor(t, "mail"), true, false, true, false),
		NewModuleState(manifestFor(t, "github"), false, false, true, false),
		NewModuleState(manifestFor(t, "imessage"), false, false, true, false),
	}
	c := NewCapabilities("assistant", input, mods, []string{"imessage", "github"}, i18n.En)
	for _, target := range []struct {
		kind    assistantwire.IntegrationKind
		id      assistantwire.IntegrationResourceID
		restart bool
	}{{"service", "mail", true}, {"extension", "imessage", false}, {"connector", "github", false}} {
		detail := capabilityDetail(t, c, target.kind, target.id)
		if m := detail.Item.ModuleLifecycle; m == nil || m.Enabled != target.restart || m.Loaded || m.RestartRequired != target.restart ||
			detail.Item.Availability.State != assistantwire.CapabilityStateModuleOff || len(detail.Sections) != 0 {
			t.Fatalf("dormant %s/%s: %+v, sections %+v", target.kind, target.id, m, detail.Sections)
		}
	}
	input.extensions = Read([]assistantwire.IntegrationExtensionRead{
		{ID: "imessage", Origin: assistantwire.IntegrationOriginInstalledExtension, Availability: integrationAvailable(),
			Provider: assistantwire.IntegrationModuleProvider{Module: "imessage", Official: true, Loaded: true}},
		{ID: "iphone", Origin: assistantwire.IntegrationOriginBuiltinExtension, Availability: integrationAvailable()},
	}, nil)
	failed := NewCapabilities("assistant", input, []ModuleState{
		NewModuleState(manifestFor(t, "recording"), true, false, false, true),
	}, nil, i18n.En)
	if item := capabilityDetail(t, failed, builtinModuleKind, "recording").Item; item.ModuleLifecycle == nil ||
		item.ModuleLifecycle.RestartRequired || item.ModuleLifecycle.Reason == "" || item.Availability.State != "unavailable" {
		t.Fatalf("a failed registration was treated as a pending switch: %+v", item)
	}
	core := NewCapabilities("assistant", input, nil, nil, i18n.En)
	if list := core.Catalog(); list.Total != 2 {
		t.Fatalf("build exclusion invented built-in objects: %+v", list)
	}
	provider := capabilityDetail(t, core, "extension", "imessage").Item
	if got := provider.ModuleLifecycle; got == nil || got.Compiled || !got.Loaded || got.RestartRequired || got.Reason == "" ||
		provider.Origin != assistantwire.CapabilityOriginInstalledExtension {
		t.Fatalf("official provider in a build without the module: %+v", provider)
	}
}

func TestCapabilityCatalogReadFailurePreservesOwnershipBoundary(t *testing.T) {
	input := Input{
		extensions: Read[assistantwire.IntegrationExtensionRead](nil, errors.New("registry unavailable")),
		connectors: Read([]assistantwire.IntegrationConnectorRead{
			{ID: "imessage", OwnerExtension: "imessage", Availability: integrationAvailable()},
		}, nil),
	}
	c := NewCapabilities("assistant", input, []ModuleState{
		NewModuleState(manifestFor(t, "imessage"), true, true, false, false),
	}, nil, i18n.En)
	key := Resource("extension", "imessage")
	if _, ok := c.Root(key); ok || !c.Incomplete() || !c.MissingSourceFailed(key) {
		t.Fatal("failed extension read must not fabricate a root or a catalog count")
	}
	detail := capabilityDetail(t, c, "connector", "imessage")
	assertEffective(t, detail.Item, "unavailable", "read_failed", "inspect_error")
	want := assistantwire.CapabilityAvailability{State: assistantwire.CapabilityStateUnavailable, Reason: assistantwire.CapabilityAvailabilityReasonReadFailed}
	if detail.Item.Availability != want || detail.Item.RelationshipIssue != assistantwire.CapabilityRelationshipIssueOwnerUnavailable ||
		detail.Item.ModuleLifecycle != nil || len(detail.Sections) == 0 || detail.Sections[0].Edit != assistantwire.CapabilitySectionEditReadOnly {
		t.Fatalf("unread owner gained settings: %+v", detail)
	}
}
