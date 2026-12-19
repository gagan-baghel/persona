package extension

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestCatalogClassificationCoversEveryContributionPoint(t *testing.T) {
	mapped := make(map[string]bool)
	for _, category := range catalogCategoryRules {
		for _, point := range category.points {
			if _, ok := Points[point]; !ok {
				t.Errorf("classification lists unknown point %q", point)
			}
			if mapped[point] {
				t.Errorf("classification lists point %q twice", point)
			}
			mapped[point] = true
		}
	}
	for point := range Points {
		if !mapped[point] {
			t.Errorf("classification omits point %q", point)
		}
	}
}

func TestCatalogClassificationUsesStableOrder(t *testing.T) {
	m := &Manifest{Contributes: map[string]json.RawMessage{
		"voice": nil, "ui": nil, "channel": nil, "messaging": nil, "api": nil,
	}}
	want := []assistantwire.IntegrationCategoryID{"channels", "apps", "skills_tools", "voice_media"}
	if got := m.CatalogCategories(); !slices.Equal(got, want) {
		t.Fatalf("inferred categories = %v, want %v", got, want)
	}
}

func TestManifestCategories(t *testing.T) {
	withField := func(name, value string) []byte {
		return []byte(strings.Replace(exampleManifest, `"manifest_version": 1,`, `"manifest_version": 1, "`+name+`": `+value+`,`, 1))
	}
	m, err := Parse(withField("categories", `["custom-tools", "data", "custom-tools", "a0", "a`+strings.Repeat("x", 31)+`"]`))
	if err != nil {
		t.Fatal(err)
	}
	want := []assistantwire.IntegrationCategoryID{"custom-tools", "data", "a0", assistantwire.IntegrationCategoryID("a" + strings.Repeat("x", 31))}
	if got := m.CatalogCategories(); !slices.Equal(got, want) {
		t.Fatalf("explicit categories = %v, want %v", got, want)
	}
	for _, invalid := range []string{`["a"]`, `["9apps"]`, `["Media"]`, `["some/tools"]`, `["apps "]`, `["` + strings.Repeat("x", 33) + `"]`, `"apps"`} {
		if _, err := Parse(withField("categories", invalid)); err == nil {
			t.Errorf("accepted categories %s", invalid)
		}
	}
	if _, err := Parse(withField("host_target", `{"kind":"service","id":"sample"}`)); err == nil || !strings.Contains(err.Error(), `unknown field "host_target"`) {
		t.Fatalf("an extension declared a host target: %v", err)
	}
	pack, err := Parse([]byte(`{"manifest_version":1,"id":"sample-pack","name":"Sample pack","version":"1.0.0","extension_pack":[{"id":"example-notes"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := pack.CatalogCategories(); !slices.Equal(got, []assistantwire.IntegrationCategoryID{"skills_tools"}) {
		t.Fatalf("pack categories = %v, want skills_tools", got)
	}
}

func TestStandardCatalogCategoriesAreLocalized(t *testing.T) {
	want := []assistantwire.IntegrationCategoryID{"channels", "data", "apps", "skills_tools", "voice_media", "models_engines", "appearance", "devices_infra", "governance_ops"}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		categories := StandardCatalogCategories(lang)
		if len(categories) != len(want) {
			t.Fatalf("%s has %d standard categories, want %d", lang, len(categories), len(want))
		}
		for i, category := range categories {
			if category.ID != want[i] || category.Order != i || category.Icon == "" || category.Label == "" ||
				strings.HasPrefix(category.Label, "extension-catalog.") {
				t.Errorf("%s category %d = %+v, want %s with display metadata", lang, i, category, want[i])
			}
		}
	}
}
