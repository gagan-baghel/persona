package models

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func familyAliasLauncher(models ...proto.ProviderModel) StoredLauncher {
	return StoredLauncher{
		ManagedLauncher: proto.ManagedLauncher{Name: "catalog", Kind: "api", API: "messages", BaseURL: "https://gateway.example.com"},
		GatewayCatalog:  &gatewayModelCatalog{Models: models, SyncedAt: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)},
	}
}

func TestFamilyAliasPassesConcreteIDThrough(t *testing.T) {
	l := familyAliasLauncher(proto.ProviderModel{ID: "claude-sonnet-5-6"})
	const id = "vendor/claude-sonnet-5-5-20251201[1m]"
	got, err := resolveAPITierAlias(l, id)
	if err != nil || got != id {
		t.Fatalf("resolveAPITierAlias(%q) = %q, %v; want unchanged", id, got, err)
	}
}

func TestFamilyAliasSelectsNewestVersionAndDate(t *testing.T) {
	models := []proto.ProviderModel{
		{ID: "claude-sonnet-5-9"},
		{ID: "claude-sonnet-5-10-20260101"},
		{ID: "claude-opus-6-0"},
		{ID: "claude-sonnet-5-10-20261201"},
		{ID: "claude-sonnet-5-9-20261220"},
	}
	const want = "claude-sonnet-5-10-20261201"
	for range 2 {
		l := familyAliasLauncher(models...)
		for range 20 {
			got, err := resolveAPITierAlias(l, "family:claude-sonnet")
			if err != nil || got != want {
				t.Fatalf("resolveAPITierAlias() = %q, %v; want %q", got, err, want)
			}
		}
		slices.Reverse(models)
	}
}

func TestFamilyAliasFollowsCatalogUpgrade(t *testing.T) {
	l := familyAliasLauncher(proto.ProviderModel{ID: "claude-sonnet-5-5"})
	const configured = "family:claude-sonnet"
	l.Model = configured
	got, err := resolveAPITierAlias(l, configured)
	if err != nil || got != "claude-sonnet-5-5" {
		t.Fatalf("first resolution = %q, %v", got, err)
	}
	l.GatewayCatalog = &gatewayModelCatalog{Models: []proto.ProviderModel{
		{ID: "claude-sonnet-5-5"},
		{ID: "claude-sonnet-5-6"},
	}}
	got, err = resolveAPITierAlias(l, configured)
	if err != nil || got != "claude-sonnet-5-6" {
		t.Fatalf("upgraded resolution = %q, %v", got, err)
	}
	if l.Model != configured {
		t.Fatalf("the configured alias was rewritten to %q", l.Model)
	}
}

func TestFamilyAliasFiltersCapabilities(t *testing.T) {
	l := familyAliasLauncher(
		proto.ProviderModel{ID: "claude-sonnet-5-4", ContextWindow: 200000, Efforts: []string{"low", "high"}},
		proto.ProviderModel{ID: "claude-sonnet-5-5", ContextWindow: 1000000, Efforts: []string{"low"}},
		proto.ProviderModel{ID: "claude-sonnet-5-6", ContextWindow: 500000, Efforts: []string{"low", "high"}},
	)
	got, err := resolveAPITierAlias(l, "family:claude-sonnet:min-context.400000:effort.high")
	if err != nil || got != "claude-sonnet-5-6" {
		t.Fatalf("constrained resolution = %q, %v; want claude-sonnet-5-6", got, err)
	}

	l = familyAliasLauncher(
		proto.ProviderModel{ID: "gemini-4-neon-low"},
		proto.ProviderModel{ID: "gemini-4-neon-high"},
	)
	got, err = resolveAPITierAlias(l, "family:gemini-4-neon:effort.high")
	if err != nil || got != "gemini-4-neon-high" {
		t.Fatalf("effort suffix resolution = %q, %v; want gemini-4-neon-high", got, err)
	}
}

func TestFamilyAliasReportsResolutionFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model string
		key   string
	}{
		{name: "invalid constraint", model: "family:claude-sonnet:min-context.many", key: "assistant-models.err_family_alias_invalid"},
		{name: "unknown constraint", model: "family:claude-sonnet:color.blue", key: "assistant-models.err_family_alias_invalid"},
		{name: "missing family", model: "family:", key: "assistant-models.err_family_alias_invalid"},
		{name: "missing catalog", model: "family:claude-sonnet", key: "assistant-models.err_family_alias_unresolved"},
		{name: "no matching capability", model: "family:claude-sonnet:min-context.2000000", key: "assistant-models.err_family_alias_unresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := familyAliasLauncher(proto.ProviderModel{ID: "claude-sonnet-5-5", ContextWindow: 200000})
			if tc.name == "missing catalog" {
				l.GatewayCatalog = nil
			}
			_, err := resolveAPITierAlias(l, tc.model)
			var message *i18n.Message
			if !errors.As(err, &message) || message.Key != tc.key {
				t.Fatalf("error = %v; want %s", err, tc.key)
			}
		})
	}
}

func TestFamilyAliasConcurrentResolution(t *testing.T) {
	l := familyAliasLauncher(
		proto.ProviderModel{ID: "claude-sonnet-5-5", ContextWindow: 200000, Efforts: []string{"low", "high"}},
		proto.ProviderModel{ID: "claude-sonnet-5-6", ContextWindow: 500000, Efforts: []string{"low", "high"}},
	)
	const want = "claude-sonnet-5-6"
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				got, err := resolveAPITierAlias(l, "family:claude-sonnet:min-context.400000:effort.high")
				if err != nil || got != want {
					errs <- fmt.Errorf("resolution = %q, %v; want %q", got, err, want)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestModelBindingsResolveFamilyAliases(t *testing.T) {
	s, _, _ := modelService(t)
	l := familyAliasLauncher(
		proto.ProviderModel{ID: "claude-sonnet-5-5", ContextWindow: 200000, Efforts: []string{"low", "high"}},
		proto.ProviderModel{ID: "claude-sonnet-5-6", ContextWindow: 500000, Efforts: []string{"low"}},
	)
	l.Model = "family:claude-sonnet"
	l.SonnetModel = "family:claude-sonnet:effort.high"
	putLaunchers(t, s, l)

	for _, tc := range []struct {
		name    string
		purpose string
		binding assistantwire.ModelBinding
		want    string
	}{
		{name: "default purpose", purpose: "agent.new", binding: assistantwire.ModelBinding{Provider: "launcher.catalog", Model: "family:claude-sonnet"}, want: "claude-sonnet-5-6"},
		{name: "background purpose", purpose: "kb", binding: assistantwire.ModelBinding{Provider: "launcher.catalog", Model: "family:claude-sonnet"}, want: "claude-sonnet-5-6"},
		{name: "provider default", purpose: "agent.new", binding: assistantwire.ModelBinding{Provider: "launcher.catalog"}, want: "claude-sonnet-5-6"},
		{name: "tier target", purpose: "agent.new", binding: assistantwire.ModelBinding{Provider: "launcher.catalog", Model: "sonnet"}, want: "claude-sonnet-5-5"},
		{name: "concrete ID", purpose: "agent.new", binding: assistantwire.ModelBinding{Provider: "launcher.catalog", Model: "vendor/claude-sonnet-5-4"}, want: "vendor/claude-sonnet-5-4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := &ModelRecord{Revision: 1, Binding: tc.binding}
			got, err := s.ResolveModelRecord(context.Background(), tc.purpose, record)
			if err != nil || got.Model != tc.want {
				t.Fatalf("ResolveModelRecord() = %+v, %v; want model %q", got, err, tc.want)
			}
			if record.Binding.Model != tc.binding.Model {
				t.Fatalf("stored binding changed from %+v to %+v", tc.binding, record.Binding)
			}
		})
	}
}

func TestAPIConfigResolvesFamilyAlias(t *testing.T) {
	s, _, _ := modelService(t)
	key, err := s.SealKey("synthetic-key")
	if err != nil {
		t.Fatal(err)
	}
	l := familyAliasLauncher(proto.ProviderModel{ID: "claude-sonnet-5-6"})
	l.KeySealed = key
	putLaunchers(t, s, l)
	config, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.catalog", Model: "family:claude-sonnet"})
	if err != nil || config.Model != "claude-sonnet-5-6" {
		t.Fatalf("ApiConfig() model = %q, %v; want claude-sonnet-5-6", config.Model, err)
	}
}
