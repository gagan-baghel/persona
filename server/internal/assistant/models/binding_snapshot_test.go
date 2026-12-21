package models

import (
	"errors"
	"maps"
	"testing"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBindingSnapshotTracksBothParents(t *testing.T) {
	s, _, st := modelService(t)
	ctx := WithSettingsMemo(t.Context())
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "chosen"})
	setModel(t, s, "agent.new", assistantwire.ModelBinding{PermissionMode: "plan"})
	values, puts := profileStoreSnapshot(st)
	before, err := s.ReadBinding(ctx, PurposeLarkAgent)
	if err != nil {
		t.Fatal(err)
	}
	want := assistantwire.ModelBinding{Provider: "launcher.claude", Model: "chosen", PermissionMode: "plan"}
	if before.Effective() != want || before.Revision() != 0 || !maps.Equal(before.Revisions(), map[string]int64{PurposeLarkAgent: 0, "assistant": 1, "agent.new": 1}) {
		t.Fatalf("binding = %+v, revisions = %v", before.Effective(), before.Revisions())
	}
	delete(before.Revisions(), "agent.new")
	if before.Revisions()["agent.new"] != 1 {
		t.Fatal("caller changed the snapshot")
	}
	requireProfileStoreUnchanged(t, st, values, puts)
	setModel(t, s, "kb", assistantwire.ModelBinding{Model: "unrelated"})
	if err := s.CheckBinding(ctx, before); err != nil {
		t.Fatal(err)
	}
	// A change and reversal still invalidate the plan. The caller's old memo cannot hide either write.
	if _, err := s.ResolveModel(ctx, PurposeLarkAgent); err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Model: "other"})
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "chosen"})
	if !errors.Is(s.CheckBinding(ctx, before), ErrModelConflict) {
		t.Fatal("reused an outdated parent revision")
	}
}

func TestBindingEditRequiresFreshApproval(t *testing.T) {
	s, _, st := modelService(t)
	ctx := WithSettingsMemo(t.Context())
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude"})
	setModel(t, s, "agent.new", assistantwire.ModelBinding{PermissionMode: "plan"})
	setModel(t, s, PurposeLarkAgent, assistantwire.ModelBinding{Model: "override"})
	prepare := func() ModelGroupPreparation {
		t.Helper()
		p, err := s.PrepareModelGroupPatch(ctx, PurposeLarkAgent, ModelPatch{Model: []byte("null")}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	approved := prepare()
	setModel(t, s, "agent.new", assistantwire.ModelBinding{PermissionMode: "bypassPermissions"})
	values, puts := profileStoreSnapshot(st)
	if _, err := s.ApplyModelGroupPatch(ctx, approved); !errors.Is(err, approvalops.ErrStale) || !errors.Is(err, ErrModelConflict) {
		t.Fatalf("permission expansion needs a new confirmation, got %v", err)
	}
	requireProfileStoreUnchanged(t, st, values, puts)
	fresh := prepare()
	if fresh.After().PermissionMode != "bypassPermissions" || fresh.Digest() == approved.Digest() {
		t.Fatal("new proposal did not bind the expanded permission")
	}
	if _, err := s.ApplyModelGroupPatch(ctx, fresh); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentBindingEditHasOneWinner(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := t.Context()
	setModel(t, s, PurposeLarkAgent, assistantwire.ModelBinding{Model: "override"})
	p, err := s.PrepareModelGroupPatch(ctx, PurposeLarkAgent, ModelPatch{Model: []byte("null")}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.ApplyModelGroupPatch(ctx, p)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrModelConflict) || modelRecordOf(t, s, PurposeLarkAgent).Revision != 2 {
		t.Fatalf("commit outcomes %v and %v", first, second)
	}
}

func TestProfileSwitchAndRollbackRecheckLiveBinding(t *testing.T) {
	s, _, st := modelServiceL3(t)
	ctx := WithSettingsMemo(t.Context())
	key, err := s.SealKey(fakeKey)
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", API: "messages", Model: "default", BaseURL: "https://gw.example.com"}, KeySealed: key})
	const id = "daily"
	live := assistantwire.ModelBinding{Provider: "launcher.gw", Model: "original"}
	setModel(t, s, "agent.new", live)
	storeProfiles(t, st, ModelProfile{ID: id, Name: "Daily", Purposes: map[string]assistantwire.ModelBinding{
		"agent.new": {Provider: "launcher.gw", Model: "new-model"},
	}})
	by := ProfileActor{Kind: "assistant"}
	apply := func(p ModelProfileApproval) error {
		_, err := s.ApplyApprovedModelProfileSwitch(ctx, id, by, &p.Revision, p.Display, p.Digest())
		return err
	}
	values, puts := profileStoreSnapshot(st)
	preview, err := s.PrepareModelProfileSwitch(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	requireProfileStoreUnchanged(t, st, values, puts)
	setModel(t, s, "agent.new", live)
	values, puts = profileStoreSnapshot(st)
	if err := apply(preview); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("stale switch: %v", err)
	}
	requireProfileStoreUnchanged(t, st, values, puts)
	fresh, err := s.PrepareModelProfileSwitch(ctx, id)
	if err != nil || fresh.Display != preview.Display || fresh.Revision != preview.Revision || fresh.Digest() == preview.Digest() {
		t.Fatal("identical card and catalog revision must still distinguish a new live revision")
	}
	if err := apply(fresh); err != nil {
		t.Fatal(err)
	}
	rollback, err := s.PrepareModelProfileRollback(ctx)
	if err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "agent.new", modelRecordOf(t, s, "agent.new").Binding)
	values, puts = profileStoreSnapshot(st)
	if _, err := s.ApplyApprovedModelProfileRollback(ctx, by, &rollback.Revision, rollback.Display, rollback.Digest()); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("stale rollback: %v", err)
	}
	requireProfileStoreUnchanged(t, st, values, puts)
}

func TestProfileEditRejectsWiderProviderScope(t *testing.T) {
	s, _, st := modelServiceL3(t)
	ctx := t.Context()
	l := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", API: "messages", Model: "default", BaseURL: "https://gw.example.com"}, Share: ShareSelected, ScopeMachines: []string{"server"}}
	putLaunchers(t, s, l)
	storeProfiles(t, st, ModelProfile{ID: "daily", Name: "Daily"})
	p, err := s.PrepareModelProfileEdit(ctx, "daily", false, map[string]assistantwire.ModelBinding{"agent.new": {Provider: "launcher.gw"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	delete(p.After().Purposes, "agent.new")
	if p.After().Purposes["agent.new"].Provider != "launcher.gw" {
		t.Fatal("caller mutated the approved image")
	}
	l.Share, l.ScopeMachines = ShareAll, nil
	putLaunchers(t, s, l)
	values, puts := profileStoreSnapshot(st)
	if err := s.ApplyModelProfileEdit(ctx, p); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("provider scope expanded: %v", err)
	}
	requireProfileStoreUnchanged(t, st, values, puts)
}

func TestDefaultLauncherChangeAfterProbe(t *testing.T) {
	s, _, st := modelService(t)
	ctx := t.Context()
	before, err := s.PrepareDefaultLauncher(ctx, "server", "chosen")
	if err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.recent", ConfigDir: AssistantConfigDirLegacy})
	values, puts := profileStoreSnapshot(st)
	if err := s.ChangeDefaultLauncher(ctx, before); !errors.Is(err, ErrModelConflict) {
		t.Fatalf("discarded a choice made during the probe: %v", err)
	}
	requireProfileStoreUnchanged(t, st, values, puts)
	current, err := s.PrepareDefaultLauncher(ctx, "server", "chosen")
	if err != nil {
		t.Fatal(err)
	}
	if current.Before().Revision() != 1 {
		t.Fatal("missing current binding revision")
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "chosen", Agent: "claude"}, Share: ShareAll})
	if err := s.ChangeDefaultLauncher(ctx, current); !errors.Is(err, ErrModelConflict) {
		t.Fatalf("target changed during the probe: %v", err)
	}
	fresh, err := s.PrepareDefaultLauncher(ctx, "server", "chosen")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeDefaultLauncher(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	if got := modelRecordOf(t, s, "assistant"); got.Revision != 2 || got.Binding.Provider != "launcher.chosen" || got.Binding.ConfigDir != AssistantConfigDirLegacy {
		t.Fatalf("unexpected launcher edit: %+v", got)
	}
}
