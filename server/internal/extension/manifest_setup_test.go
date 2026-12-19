package extension

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestManifestSecretSection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		section json.RawMessage
		want    string
		bad     bool
	}{
		{name: "omitted"},
		{name: "empty", section: json.RawMessage(`""`)},
		{name: "connection", section: json.RawMessage(`"connection"`), want: SectionConnection},
		{name: "channel", section: json.RawMessage(`"channel"`), want: SectionChannel},
		{name: "inbox", section: json.RawMessage(`"inbox"`), want: SectionInbox},
		{name: "advanced", section: json.RawMessage(`"advanced"`), want: SectionAdvanced},
		{name: "unknown", section: json.RawMessage(`"general"`), bad: true},
		{name: "wrong case", section: json.RawMessage(`"Connection"`), bad: true},
		{name: "null", section: json.RawMessage(`null`), bad: true},
		{name: "number", section: json.RawMessage(`1`), bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := with(t, func(m map[string]any) {
				if tc.section != nil {
					m["secrets"].([]any)[0].(map[string]any)["section"] = tc.section
				}
			})
			m, err := Parse(data)
			if tc.bad {
				if err == nil || !strings.Contains(err.Error(), "section") {
					t.Fatalf("expected section error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(m.Secrets[0])
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if value, present := fields["section"]; present != (tc.want != "") || (present && value != tc.want) {
				t.Fatalf("section = %v, present = %t, want %q", value, present, tc.want)
			}
		})
	}
}

func TestManifestSetupGuide(t *testing.T) {
	steps := []any{
		map[string]any{"title": "Open Example Notes", "description": strings.Repeat("d", 1000),
			"url": "https://example.com/setup%20guide?tab=keys#start", "link_label": strings.Repeat("l", 80)},
		map[string]any{"title": "Save the key"},
		map[string]any{"title": "Read the guide", "url": "https://example.com/" + strings.Repeat("u", 2028)},
		map[string]any{"title": "Open the alternate guide", "url": "https://[2001:db8::1]:8443/setup"},
	}
	for len(steps) < 10 {
		steps = append(steps, map[string]any{"title": "Continue setup"})
	}
	guide := map[string]any{"title": strings.Repeat("\u754c", 120), "summary": strings.Repeat("s", 500), "steps": steps}
	m, err := Parse(with(t, func(m map[string]any) { m["setup_guide"] = guide }))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fields["setup_guide"], guide) {
		t.Fatal("setup guide was not preserved in manifest order")
	}
}

func TestManifestSetupGuideRefusesInvalidDeclarations(t *testing.T) {
	step := func(fields map[string]any) map[string]any {
		return map[string]any{"title": "Set up Example Notes", "steps": []any{fields}}
	}
	tooMany := make([]any, 11)
	for i := range tooMany {
		tooMany[i] = map[string]any{"title": "A step"}
	}
	for _, tc := range []struct {
		name  string
		guide any
		field string
	}{
		{"null guide", nil, "setup_guide"},
		{"missing title", map[string]any{"steps": []any{map[string]any{"title": "A step"}}}, "title"},
		{"blank title", map[string]any{"title": "\u3000", "steps": []any{map[string]any{"title": "A step"}}}, "title"},
		{"long title", map[string]any{"title": strings.Repeat("\u754c", 121), "steps": []any{map[string]any{"title": "A step"}}}, "title"},
		{"long summary", map[string]any{"title": "Guide", "summary": strings.Repeat("s", 501), "steps": []any{map[string]any{"title": "A step"}}}, "summary"},
		{"missing steps", map[string]any{"title": "Guide"}, "steps"},
		{"no steps", map[string]any{"title": "Guide", "steps": []any{}}, "steps"},
		{"null step", map[string]any{"title": "Guide", "steps": []any{nil}}, "steps"},
		{"too many steps", map[string]any{"title": "Guide", "steps": tooMany}, "steps"},
		{"missing step title", step(map[string]any{"description": "Click Save"}), "title"},
		{"blank step title", step(map[string]any{"title": "\t "}), "title"},
		{"long step title", step(map[string]any{"title": strings.Repeat("t", 121)}), "title"},
		{"long description", step(map[string]any{"title": "A step", "description": strings.Repeat("d", 1001)}), "description"},
		{"long label", step(map[string]any{"title": "A step", "link_label": strings.Repeat("l", 81)}), "link_label"},
		{"unknown field", step(map[string]any{"title": "A step", "unexpected": true}), "setup_guide"},
		{"duplicate link", json.RawMessage(`{"title":"Guide","steps":[{"title":"A step","url":"https://example.com/one","url":"https://example.com/two"}]}`), "url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(with(t, func(m map[string]any) { m["setup_guide"] = tc.guide }))
			if err == nil || !strings.Contains(err.Error(), "setup_guide") || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("expected setup_guide %s error, got %v", tc.field, err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		url  any
	}{
		{"empty", ""}, {"null", nil}, {"non-string", 123},
		{"javascript", "javascript:void(0)"}, {"data", "data:text/plain,example"}, {"http", "http://example.com/setup"},
		{"relative", "/setup"}, {"protocol relative", "//example.com/setup"},
		{"missing host", "https:///setup"}, {"port without host", "https://:443/setup"},
		{"invalid port", "https://example.com:65536/setup"}, {"invalid address", "https://[example.com]/setup"},
		{"space", "https://example.com/a b"}, {"newline", "https://example.com/setup\n"},
		{"Unicode space", "https://example.com/a\u00a0b"}, {"backslash", `https://example.com/a\b`},
		{"credentials", "https://user@example.com/setup"}, {"bad escape", "https://example.com/%zz"},
		{"too long", "https://example.com/" + strings.Repeat("u", 2029)},
	} {
		t.Run("url/"+tc.name, func(t *testing.T) {
			_, err := Parse(with(t, func(m map[string]any) {
				m["setup_guide"] = step(map[string]any{"title": "A step", "url": tc.url})
			}))
			if err == nil || !strings.Contains(err.Error(), "setup_guide") || !strings.Contains(err.Error(), "url") {
				t.Fatalf("expected setup_guide URL error, got %v", err)
			}
		})
	}
}

func TestRegistryRecoveryOmitsInvalidSetupGuide(t *testing.T) {
	r := NewRegistry(t.TempDir(), nil, nil, 0)
	row := Record{ID: "example-notes", Manifest: with(t, func(m map[string]any) {
		m["setup_guide"] = json.RawMessage(`{"title":"Guide","steps":[{"title":"A step","url":"http://example.com/setup"}]}`)
	})}
	p := r.fromRow(row)
	if p.Problem == "" || p.Full.SetupGuide.Spec() != nil {
		t.Fatal("registry recovery retained an invalid setup guide")
	}
}

func TestLegacyManifestOmitsSetupMetadata(t *testing.T) {
	m, err := Parse([]byte(exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"setup_guide"`, `"section"`} {
		if strings.Contains(string(raw), field) {
			t.Fatalf("legacy manifest unexpectedly contains %s", field)
		}
	}
}

func TestManifestZeroConfig(t *testing.T) {
	for _, test := range []struct {
		name     string
		manifest Manifest
		want     bool
	}{
		{"none", Manifest{}, true},
		{"optional secret", Manifest{Secrets: []SecretSpec{{Name: "key"}}}, true},
		{"required secret", Manifest{Secrets: []SecretSpec{{Name: "key", Required: true}}}, false},
		{"sign in", Manifest{Auth: &AuthSpec{Title: "Sign in"}}, false},
		{"required setting", Manifest{Configuration: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`)}, false},
		{"defaulted setting", Manifest{Configuration: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string","default":"Example"}},"required":["city"]}`)}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.manifest.ZeroConfig(); got != test.want {
				t.Fatalf("zero config = %v, want %v", got, test.want)
			}
		})
	}
}
