package extension

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func themeTokenManifest(theme string) []byte {
	return []byte(`{"manifest_version":1,"id":"sample","name":"Sample","version":"1.0.0","contributes":{"themes":[` + theme + `]}}`)
}

const themeWithTokens = `{"id":"paper","name":"Paper","light":{"accent":"#111111"},"dark":{"accent":"#CCCCCC"},"tokens":`

func TestThemeTokensManifest(t *testing.T) {
	theme := themeWithTokens + `{
		"colors":{"light":{"content":{"text":"#767676","surface":"#FFFFFF","muted_text":"#6B6B6B"}},
		          "dark":{"content":{"text":"#EDEDED","surface":"#161616"},"bubble":{"text":"#FFFFFF","surface":"#333333"}}},
		"radii":{"panel":0,"bubble":24},"shadow":"subtle","border_strength":"strong",
		"density":"comfortable","typography":"system","bubble_style":"outlined"}}`
	raw := themeTokenManifest(theme)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := wire.ValidateJSON("Manifest", raw); err != nil {
		t.Fatal(err)
	}
	got := m.Themes()
	if len(got) != 1 || got[0].Tokens == nil {
		t.Fatalf("themes: %+v", got)
	}
	tokens := got[0].Tokens
	if tokens.Radii == nil || tokens.Radii.Panel != 0 || tokens.Radii.Bubble != 24 || tokens.Colors.Dark.Bubble.Text != "#FFFFFF" {
		t.Fatalf("tokens: %+v", tokens)
	}

	legacy := themeTokenManifest(`{"id":"color","name":"Color","light":{"accent":"#777777"},"dark":{"accent":"#FFFFFF"}}`)
	m, err = Parse(legacy)
	if err != nil || len(m.Themes()) != 1 || m.Themes()[0].Tokens != nil {
		t.Fatalf("legacy theme: %v, %v", m, err)
	}
}

func TestThemeTokensRejectInvalidValues(t *testing.T) {
	for _, tc := range []struct{ name, tokens string }{
		{"null", `null`},
		{"empty", `{}`},
		{"css", `{"css":"body { display:none }"}`},
		{"selector", `{"selector":"[data-approval-card]"}`},
		{"approval", `{"colors":{"light":{"content":{"text":"#000000","surface":"#FFFFFF"},"approval_card":{"text":"#000000","surface":"#FFFFFF"}},"dark":{"content":{"text":"#FFFFFF","surface":"#000000"}}}}`},
		{"identity", `{"radii":{"panel":1,"bubble":2,"identity_chrome":0}}`},
		{"recovery", `{"recovery_controls":false}`},
		{"occlusion", `{"density":"compact","z_index":999}`},
		{"case alias", `{"Density":"compact"}`},
		{"url", `{"typography":"url(https://example.com/font.woff2)"}`},
		{"unbounded shadow", `{"shadow":"0 0 1000px black"}`},
		{"border", `{"border_strength":"invisible"}`},
		{"density", `{"density":0}`},
		{"bubble style", `{"bubble_style":"hidden"}`},
		{"negative radius", `{"radii":{"panel":-1,"bubble":24}}`},
		{"large radius", `{"radii":{"panel":0,"bubble":25}}`},
		{"fractional radius", `{"radii":{"panel":0.5,"bubble":8}}`},
		{"css unit", `{"radii":{"panel":"0px","bubble":8}}`},
		{"missing dark scheme", `{"colors":{"light":{"content":{"text":"#000000","surface":"#FFFFFF"}}}}`},
		{"missing surface", `{"colors":{"light":{"content":{"text":"#000000"}},"dark":{"content":{"text":"#FFFFFF","surface":"#000000"}}}}`},
		{"non-opaque color", `{"colors":{"light":{"content":{"text":"#00000080","surface":"#FFFFFF"}},"dark":{"content":{"text":"#FFFFFF","surface":"#000000"}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := themeTokenManifest(themeWithTokens + tc.tokens + `}`)
			if _, err := Parse(raw); err == nil {
				t.Fatal("hub accepted an invalid theme")
			}
			if err := wire.ValidateJSON("Manifest", raw); err == nil {
				t.Fatal("schema accepted an invalid theme")
			}
		})
	}
}

func TestThemeTokensRequireAAContrast(t *testing.T) {
	const theme = themeWithTokens + `{"colors":{
		"light":{"content":{"text":"#767676","surface":"#FFFFFF","muted_text":"#333333"}},
		"dark":{"content":{"text":"#FFFFFF","surface":"#000000"},"bubble":{"text":"#EEEEEE","surface":"#444444"}}
	}}}`
	for _, tc := range []struct{ from, to, pair string }{
		{"#767676", "#777777", "light.content.text"},
		{"#333333", "#AAAAAA", "light.content.muted_text"},
		{"#EEEEEE", "#666666", "dark.bubble.text"},
		{"#000000", "#DDDDDD", "dark.content.text"},
	} {
		t.Run(tc.pair, func(t *testing.T) {
			_, err := Parse(themeTokenManifest(strings.Replace(theme, tc.from, tc.to, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.pair) || !strings.Contains(err.Error(), "4.5:1") {
				t.Fatalf("contrast error: %v", err)
			}
		})
	}
}
