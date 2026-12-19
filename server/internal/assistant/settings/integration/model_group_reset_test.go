package integration_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

func TestModelGroupResetApprovesTheInheritedTarget(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		edit     string
	}{
		{name: "screening", id: "inbox.triage"},
		{name: "delegation", id: "agent.delegate"},
		{name: "translation", id: "translate"},
		{name: "same row changed", id: "inbox.triage", edit: "inbox.triage"},
		{name: "ancestor changed", id: "translate", edit: "kb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			hub := newBatchTestHub("en", false, assistant.Device{ID: "server", Online: true})
			store := newDurableBatchMemStore()
			keyPath := filepath.Join(t.TempDir(), "secret.key")
			key, err := secretkey.New(keyPath).Seal("fixture-key")
			if err != nil {
				t.Fatal(err)
			}
			put := func(k string, value any) {
				t.Helper()
				if err := store.PutSetting(ctx, k, value); err != nil {
					t.Fatal(err)
				}
			}
			put("assistant", map[string]any{"main": "main-1", "machine_id": "server"})
			put(models.LaunchersManagedKey, []models.StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{
				Name: "background", Kind: "api", API: "responses", BaseURL: "https://models.example.invalid", Model: "background-default",
			}, KeySealed: key}})
			s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store },
				SecretKey: keyPath, Modules: []modapi.Module{}, Logf: safeBatchLogf(t)})
			background := assistantwire.ModelBinding{Provider: "launcher.background", Model: "background-model"}
			override := assistantwire.ModelBinding{Provider: "launcher.background", Model: "independent-model"}
			put(models.ModelRecordKey("kb"), models.ModelRecord{Revision: 1, Binding: background})
			put(models.ModelRecordKey(tc.id), models.ModelRecord{Revision: 1, Binding: override})
			record := func() models.ModelRecord {
				t.Helper()
				var r models.ModelRecord
				if _, err := store.Setting(ctx, models.ModelRecordKey(tc.id), &r); err != nil {
					t.Fatal(err)
				}
				return r
			}
			check := func(want models.ModelRecord) {
				t.Helper()
				got := record()
				if got.Revision != want.Revision || got.Binding != want.Binding {
					t.Fatalf("model record = %+v, want %+v", got, want)
				}
			}
			before := record()
			done := make(chan proto.ToolResult, 1)
			go func() {
				done <- callSettingsTool(ctx, s, "main-1", map[string]any{"action": "set", "key": models.ModelKey(tc.id), "value": nil})
			}()
			card := awaitBatchCard(t, hub)
			for _, want := range []string{"independent-model", "launcher.background", "background-model", "will follow its default"} {
				if !strings.Contains(card.Summary, want) {
					t.Fatalf("approval card missing %q: %s", want, card.Summary)
				}
			}
			check(before)
			if tc.edit != "" {
				changed := assistantwire.ModelBinding{Provider: "launcher.background", Model: "concurrent-model"}
				put(models.ModelRecordKey(tc.edit), models.ModelRecord{Revision: 2, Binding: changed})
			}
			current := record()
			answerCard(t, ctx, s, card.ID, true)
			select {
			case result := <-done:
				text := toolResultText(result)
				if tc.edit != "" {
					if !strings.Contains(text, "Nothing was applied") {
						t.Fatalf("stale reset was not refused: %s", text)
					}
					check(current)
					return
				}
				if result.IsError || !strings.Contains(text, `"model":"background-model"`) {
					t.Fatalf("approved reset did not return the inherited binding: %s", text)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("reset did not finish after approval")
			}
			check(models.ModelRecord{Revision: before.Revision + 1})
		})
	}
}
