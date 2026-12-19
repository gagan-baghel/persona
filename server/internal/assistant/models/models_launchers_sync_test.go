package models

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestGatewayCatalogOffers(t *testing.T) {
	l := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "example-gateway", BaseURL: "https://gateway.example.test/deployment", Model: "former-default",
		Models: []proto.ProviderModel{{ID: "former-model"}, {ID: "typed-model", Manual: true}},
	}, GatewayCatalog: &gatewayModelCatalog{Models: []proto.ProviderModel{{ID: "new-model"}}}}
	if !canSyncGatewayModels(l) {
		t.Fatal("the saved gateway should support discovery")
	}
	for _, id := range []string{"new-model", "former-default", "typed-model"} {
		if !providerOffers(l, id) {
			t.Errorf("expected %s to stay offered", id)
		}
	}
	if providerOffers(l, "former-model") {
		t.Error("a retired model was still offered to automatic candidates")
	}
	rows, unlisted := reconcileGatewayCatalog(l, []string{"former-model"})
	if len(rows) != 4 || !slices.Equal(unlisted, []string{"former-default", "former-model"}) {
		t.Fatalf("active bindings were lost: %v, %v", rows, unlisted)
	}
	l.ChannelAlias = "channel-owned"
	if canSyncGatewayModels(l) {
		t.Error("channel aliases use their channel's own catalog refresh")
	}
	l.ChannelAlias, l.BaseURL = "", ""
	if canSyncGatewayModels(l) {
		t.Error("a launcher without a gateway should not attempt discovery")
	}
}
