package extwire

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/jsonsubset"
)

// TestExtensionAlertCategoriesRoundTrip reads the case of spec/fixtures/extension-notifications/categories.json
// (#13402): expected.categories decodes into the generated ExtensionAlertCategories with unknown fields refused,
// marshals back as the same JSON values, and holds to schema/wire/extension-notifications.schema.json. The fixture
// pins two extensions, every priority (P0/P1/P2), one muted category (enabled false) and one category that cannot be
// disabled (can_disable false).
func TestExtensionAlertCategoriesRoundTrip(t *testing.T) {
	root := extensionNotificationsSchema(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "extension-notifications", "categories.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name     string `json:"name"`
			Expected struct {
				Categories json.RawMessage `json:"categories"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) != 1 {
		t.Fatalf("extension-notifications/categories.json has %d cases, want 1", len(doc.Cases))
	}

	seenPriority := map[ExtensionAlertPriority]bool{}
	seenExtensions := map[string]bool{}
	seenEnabledFalse := false
	seenCanDisableFalse := false

	for _, c := range doc.Cases {
		var categories ExtensionAlertCategories
		dec := json.NewDecoder(bytes.NewReader(c.Expected.Categories))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&categories); err != nil {
			t.Fatalf("%s: decode: %v", c.Name, err)
		}
		if len(categories.Categories) != 5 {
			t.Fatalf("%s: got %d categories, want 5", c.Name, len(categories.Categories))
		}
		for _, category := range categories.Categories {
			if !category.Priority.Valid() {
				t.Errorf("%s: invalid priority %q", c.Name, category.Priority)
			}
			seenPriority[category.Priority] = true
			seenExtensions[string(category.Extension)] = true
			if !category.Enabled {
				seenEnabledFalse = true
			}
			if !category.CanDisable {
				seenCanDisableFalse = true
			}
		}

		out, err := json.Marshal(categories)
		if err != nil {
			t.Fatalf("%s: marshal: %v", c.Name, err)
		}
		var want, got any
		if err := json.Unmarshal(c.Expected.Categories, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: round-trip mismatch\n want %s\n got  %s", c.Name, c.Expected.Categories, out)
		}
		if problem := checkExtensionNotificationsSchema(t, root, "ExtensionAlertCategories", out); problem != "" {
			t.Errorf("%s: schema violation: %s", c.Name, problem)
		}
	}

	for _, want := range []ExtensionAlertPriority{
		ExtensionAlertPriorityP0, ExtensionAlertPriorityP1, ExtensionAlertPriorityP2,
	} {
		if !seenPriority[want] {
			t.Errorf("extension-notifications/categories.json misses priority %q", want)
		}
	}
	if len(seenExtensions) != 2 {
		t.Errorf("categories.json uses %d extensions, want 2: %v", len(seenExtensions), seenExtensions)
	}
	if !seenEnabledFalse {
		t.Error("categories.json misses an enabled:false category")
	}
	if !seenCanDisableFalse {
		t.Error("categories.json misses a can_disable:false category")
	}
	for _, v := range ExtensionAlertPriorities {
		if !v.Valid() {
			t.Errorf("generated priority %q is not Valid", v)
		}
	}
}

// extensionNotificationsSchema compiles schema/wire/extension-notifications.schema.json for jsonsubset checks.
func extensionNotificationsSchema(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "wire", "extension-notifications.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := jsonsubset.Compile(data)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// checkExtensionNotificationsSchema reports what in raw does not hold to the named definition, "" when it all does.
func checkExtensionNotificationsSchema(t *testing.T, root map[string]any, def string, raw []byte) string {
	t.Helper()
	v, err := jsonsubset.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	schema, _ := root["$defs"].(map[string]any)[def].(map[string]any)
	if schema == nil {
		t.Fatalf("no definition %s", def)
	}
	return jsonsubset.ValidateAt(root, schema, v, "$", 0)
}
