package models

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func bgEditService(t *testing.T) *Component {
	t.Helper()
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, newMemStoreL3())
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "magpie", Kind: "api", API: "messages", BaseURL: "https://provider.invalid", Model: "codex/gpt-6-luna",
			Models: []proto.ProviderModel{
				{ID: "codex/gpt-6.1-terra", Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
				{ID: "codex/gpt-6-luna", Efforts: []string{"low", "medium", "high"}},
				{ID: "relay/no-effort", NoEffort: true},
			},
		}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "old-provider", Kind: "api", API: "messages", BaseURL: "https://old.invalid", Model: "old-default"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "incompatible", Kind: "launcher", Agent: "unsupported", API: "responses"}},
	)
	return s
}

func bgPatchRaw(t *testing.T, raw string) ModelPatch {
	t.Helper()
	var p ModelPatch
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrepareBackgroundGroupObjectSetsModelAndEffort(t *testing.T) {
	ctx := context.Background()
	s := bgEditService(t)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{
		Provider: "launcher.magpie", Model: "codex/gpt-6-luna", Effort: "low",
	}); err != nil {
		t.Fatal(err)
	}

	prep, err := s.PrepareModelGroupPatch(ctx, "kb",
		bgPatchRaw(t, `{"provider":"launcher.magpie","model":"codex/gpt-6.1-terra","effort":"low"}`), false, true)
	if err != nil {
		t.Fatalf("object prepare failed: %v", err)
	}
	if prep.Unchanged() {
		t.Fatal("a real model/effort edit reported unchanged")
	}
	if got := prep.Binding(); got.Model != "codex/gpt-6.1-terra" || got.Effort != "low" || got.Provider != "launcher.magpie" {
		t.Fatalf("prepared binding wrong: %+v", got)
	}
	if prep.Revision() != 1 {
		t.Fatalf("revision = %d, want 1", prep.Revision())
	}
	card := prep.Card("en")
	if !strings.Contains(card, "codex/gpt-6.1-terra") || !strings.Contains(card, "low") {
		t.Fatalf("card missing the new binding: %s", card)
	}

	text, err := s.ApplyModelGroupPatch(ctx, prep)
	if err != nil {
		t.Fatalf("apply failed: %v", err)
	}
	if !strings.Contains(text, `"model":"codex/gpt-6.1-terra"`) || !strings.Contains(text, `"effort":"low"`) {
		t.Fatalf("read-back text lacks the saved binding: %s", text)
	}
	rec, err := s.ModelRecord(ctx, "kb")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Binding.Model != "codex/gpt-6.1-terra" || rec.Binding.Effort != "low" {
		t.Fatalf("stored record wrong: %+v", rec.Binding)
	}

	// A sparse effort-only edit keeps provider and model.
	effortPrep, err := s.PrepareModelGroupPatch(ctx, "kb", bgPatchRaw(t, `{"effort":"high"}`), false, true)
	if err != nil {
		t.Fatalf("effort-only prepare failed: %v", err)
	}
	if got := effortPrep.Binding(); got.Model != "codex/gpt-6.1-terra" || got.Effort != "high" || got.Provider != "launcher.magpie" {
		t.Fatalf("effort-only patch changed other fields: %+v", got)
	}
}

func TestPrepareBackgroundGroupObjectRejectsInvalidChoices(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"unknown model lists choices", `{"model":"codex/gpt-9-nope"}`, "codex/gpt-6.1-terra"},
		{"effort outside model", `{"model":"codex/gpt-6-luna","effort":"xhigh"}`, "valid efforts: low, medium, high"},
		{"effort on no-effort model", `{"model":"relay/no-effort","effort":"low"}`, "does not take a reasoning effort"},
		{"incompatible provider", `{"provider":"launcher.incompatible","model":"x"}`, "not a valid provider"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := bgEditService(t)
			if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6-luna"}); err != nil {
				t.Fatal(err)
			}
			_, err := s.PrepareModelGroupPatch(ctx, "kb", bgPatchRaw(t, tc.raw), false, true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v does not contain %q", err, tc.want)
			}
			rec, _ := s.ModelRecord(ctx, "kb")
			if rec.Revision != 1 || rec.Binding.Model != "codex/gpt-6-luna" {
				t.Fatalf("refusal changed the record: %+v", rec)
			}
		})
	}
}

func TestPrepareBackgroundGroupProviderStringCompatible(t *testing.T) {
	ctx := context.Background()
	s := bgEditService(t)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{
		Provider: "launcher.magpie", Model: "codex/gpt-6-luna", Effort: "low",
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal("launcher.old-provider")
	patch := ModelPatch{Provider: raw}
	prep, err := s.PrepareModelGroupPatch(ctx, "kb", patch, true, false)
	if err != nil {
		t.Fatalf("provider string prepare failed: %v", err)
	}
	if prep.Unchanged() {
		t.Fatal("provider switch reported unchanged")
	}
	// PatchModel clears model/effort on a provider change; the resolved default fills the card.
	if got := prep.Binding(); got.Provider != "launcher.old-provider" || got.Model != "" || got.Effort != "" {
		t.Fatalf("provider switch binding wrong: %+v", got)
	}
	if _, err := s.ApplyModelGroupPatch(ctx, prep); err != nil {
		t.Fatalf("apply provider switch failed: %v", err)
	}
	rec, _ := s.ModelRecord(ctx, "kb")
	if rec.Binding.Provider != "launcher.old-provider" || rec.Binding.Model != "" || rec.Binding.Effort != "" {
		t.Fatalf("stored provider switch did not clear old fields: %+v", rec.Binding)
	}
}
