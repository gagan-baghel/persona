package agentexec_test

import (
	"context"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
)

type catalog struct{ model string }

func (c catalog) Models(context.Context, agentexec.LaunchPlan) (proto.LauncherModels, error) {
	return proto.LauncherModels{Models: []proto.AgentModel{{ID: c.model}}}, nil
}

type invoker struct{}

func (invoker) Invoke(_ context.Context, req agentexec.ModelInvokeRequest) (proto.ModelRunAnswer, error) {
	return proto.ModelRunAnswer{Model: req.Params.Model, Text: req.Params.Prompt}, nil
}

func TestRegistryComposesCapabilitiesWithoutReplacingThem(t *testing.T) {
	var r agentexec.Registry
	key := agentexec.AdapterKey{Family: "codex", Protocol: "cli"}
	if got, ok := r.ModelCatalogs.Lookup(key); ok || got != nil || len(r.ModelCatalogs.Keys()) != 0 {
		t.Fatal("an empty table advertised a catalog")
	}
	if err := r.ModelCatalogs.Register(key, catalog{"first"}); err != nil {
		t.Fatal(err)
	}
	if err := r.ModelCatalogs.Register(key, catalog{"second"}); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
	if err := r.ModelInvokers.Register(key, invoker{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Starters.Lookup(key); ok {
		t.Fatal("model capabilities must not imply session support")
	}
	c, ok := r.ModelCatalogs.Lookup(key)
	if !ok {
		t.Fatal("lost model catalog")
	}
	m, ok := r.ModelInvokers.Lookup(key)
	if !ok {
		t.Fatal("lost model invoker")
	}
	plan := agentexec.LaunchPlan{Adapter: key}
	plan.Purpose = agentexec.ModelDiscovery
	models, err := c.Models(t.Context(), plan)
	if err != nil || len(models.Models) != 1 || models.Models[0].ID != "first" {
		t.Fatalf("original catalog = %+v, %v", models, err)
	}
	plan.Purpose = agentexec.ModelInvocation
	answer, err := m.Invoke(t.Context(), agentexec.ModelInvokeRequest{
		Plan:   plan,
		Params: proto.ModelRunParams{Model: models.Models[0].ID, Prompt: "hello"},
	})
	if err != nil || answer.Model != "first" || answer.Text != "hello" {
		t.Fatalf("invocation = %+v, %v", answer, err)
	}
}

func TestTableOrdersBothPartsAndReturnsIndependentKeys(t *testing.T) {
	want := []agentexec.AdapterKey{
		{Family: "agy", Protocol: "terminal"},
		{Family: "codex", Protocol: "app-server"},
		{Family: "codex", Protocol: "terminal"},
	}
	var table agentexec.Table[agentexec.ModelCatalog]
	for i, key := range slices.Backward(want) {
		if err := table.Register(key, catalog{model: string(key.Protocol)}); err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
	}
	for range 3 {
		got := table.Keys()
		if !slices.Equal(got, want) {
			t.Fatalf("keys = %v, want %v", got, want)
		}
		got[0] = agentexec.AdapterKey{}
	}
	if _, ok := table.Lookup(agentexec.AdapterKey{Family: "agy", Protocol: "app-server"}); ok {
		t.Fatal("lookup matched only one part of the key")
	}
}

func TestTableRejectsIncompleteKeys(t *testing.T) {
	var table agentexec.Table[agentexec.ModelCatalog]
	for _, key := range []agentexec.AdapterKey{{}, {Family: "pi"}, {Protocol: "terminal"}, {Family: " ", Protocol: "cli"}} {
		if err := table.Register(key, catalog{}); err == nil {
			t.Errorf("registered incomplete key %+v", key)
		}
	}
	if len(table.Keys()) != 0 {
		t.Fatal("rejected registrations changed the table")
	}
}
