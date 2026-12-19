package factbooks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestParseConfigsStrict(t *testing.T) {
	raw := json.RawMessage(`[{"slug":"book-a","title":"A","extension_self_write":true,"allowed_extensions":["ext-a"]}]`)
	got, err := ParseConfigs(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got) != 1 || got[0].Slug != "book-a" || !got[0].ExtensionSelfWrite ||
		len(got[0].AllowedExtensions) != 1 || got[0].AllowedExtensions[0] != "ext-a" {
		t.Fatalf("parsed: %+v", got)
	}
	for name, raw := range map[string]json.RawMessage{
		"unknown field": json.RawMessage(`[{"slug":"book-a","bogus":true}]`),
		"bad slug":      json.RawMessage(`[{"slug":"Bad Slug"}]`),
		"not a list":    json.RawMessage(`{"slug":"book-a"}`),
		"bad json":      json.RawMessage(`[{`),
	} {
		if _, err := ParseConfigs(raw); err == nil {
			t.Errorf("%s: accepted invalid settings", name)
		}
	}
}

func TestSameConfigs(t *testing.T) {
	a := []assistantwire.FactbookConfig{{Slug: "a", ExtensionSelfWrite: true, AllowedExtensions: []string{"x"}}}
	b := []assistantwire.FactbookConfig{{Slug: "a", Title: "a", ExtensionSelfWrite: true, AllowedExtensions: []string{"x"}}}
	// Cleaned configs default the title to the slug, so compare normalized forms.
	cleanA, _ := CleanConfigs(a)
	cleanB, _ := CleanConfigs(b)
	if !SameConfigs(cleanA, cleanB) {
		t.Error("equivalent cleaned lists differ")
	}
	if SameConfigs(cleanA, []assistantwire.FactbookConfig{{Slug: "b"}}) {
		t.Error("different lists compare equal")
	}
}

func TestMessageBuilders(t *testing.T) {
	books := testConfigs()
	card := ChangeCardText(i18n.En, books[:1], books[1:2])
	if !strings.Contains(card, "open-book") || !strings.Contains(card, "closed-book") {
		t.Errorf("card text missing slugs: %s", card)
	}
	saved := SavedMessage(i18n.En, books[:1])
	if !strings.Contains(saved, "open-book") {
		t.Errorf("saved message missing slug: %s", saved)
	}
	if got := UnchangedSummary(i18n.En); got == "" || strings.Contains(got, "{") {
		t.Errorf("unchanged summary not localized: %q", got)
	}
	if got := SlugList(i18n.En, nil); got == "" {
		t.Error("empty slug list should use the localized none word")
	}
	if err := BadSettingsError(assertErr("boom")); err == nil {
		t.Error("BadSettingsError should return an error")
	}
}

type assertErr string

func (e assertErr) Error() string { return string(e) }
