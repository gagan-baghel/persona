package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/repositorywire"
)

type listedNodeAdapters struct {
	NodeAdapters
	providers []ProviderInfo
}

func (n listedNodeAdapters) NodeProviders(context.Context) []ProviderInfo { return n.providers }

func TestRegistryPrefersOnlineNodeAdapterForCustomHost(t *testing.T) {
	const host = "code.example.com"
	const remote = "https://" + host + "/team/app"
	const nodeID = "node:acme-code"
	const extID = "ext:acme-code/repositories"
	listed := []ProviderInfo{
		{ID: nodeID, Name: "Acme Code", Hosts: []string{host}, Machines: []string{"computer-a"}, State: ProviderAvailable, SourceKind: repositorywire.ProviderSourceNodeAdapter},
	}
	registry := Registry{
		NodeAdapters: listedNodeAdapters{providers: listed},
		Extensions: &fakeExtensions{providers: []ProviderInfo{
			{ID: extID, Hosts: []string{host, "github.com"}, State: ProviderAvailable},
		}},
	}
	ctx := t.Context()
	if got, ok, err := registry.Provider(ctx, remote, ""); !ok || err != nil || got.ID != nodeID {
		t.Fatalf("automatic selection = %+v, %t, %v", got, ok, err)
	}
	if got, ok, err := registry.Provider(ctx, remote, extID); !ok || err != nil || got.ID != extID {
		t.Fatalf("explicit extension selection = %+v, %t, %v", got, ok, err)
	}
	if parsed, err := registry.Parse(ctx, "https://github.com/team/app", ""); err != nil || parsed.Identity.Provider != GitHub {
		t.Fatalf("built-in host = %+v, %v", parsed, err)
	}
	if parsed, err := registry.Parse(ctx, remote, GitLab); err != nil || parsed.Identity.Provider != GitLab {
		t.Fatalf("explicit built-in selection = %+v, %v", parsed, err)
	}
	if providers := registry.Providers(ctx); len(providers) != 4 || providers[0].SourceKind != repositorywire.ProviderSourceBuiltin ||
		providers[2].ID != nodeID || providers[3].SourceKind != repositorywire.ProviderSourceExtension || len(providers[3].Machines) != 0 {
		t.Fatalf("registry source inventory = %+v", providers)
	}
	listed[0].State, listed[0].Machines = ProviderOff, nil
	if got, ok, err := registry.Provider(ctx, remote, ""); !ok || err != nil || got.ID != extID {
		t.Fatalf("offline adapter selection = %+v, %t, %v", got, ok, err)
	}
	for provider, code := range map[string]string{nodeID: "provider_off", "node:unknown": "no_provider"} {
		var problem *ProviderError
		if _, _, err := registry.Provider(ctx, remote, provider); !errors.As(err, &problem) || problem.Code != code {
			t.Errorf("explicit %s: %v, want %s", provider, err, code)
		}
	}
}
