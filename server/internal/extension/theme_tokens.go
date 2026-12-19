package extension

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
)

func checkTheme(raw json.RawMessage) (string, error) {
	// Keep the presence of an explicit null so the token schema can reject it.
	var th struct {
		ThemeItem
		Tokens json.RawMessage `json:"tokens"`
	}
	if err := strict(raw, &th); err != nil {
		return "", err
	}
	if !idPattern.MatchString(th.ID) {
		return th.ID, fmt.Errorf("theme id %q: a-z0-9_-", th.ID)
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(th.Name)); n == 0 || n > 20 {
		return th.ID, fmt.Errorf("theme %s: name: 1 to 20 characters", th.ID)
	}
	for _, scheme := range []struct {
		name   string
		colors map[string]string
	}{{"light", th.Light}, {"dark", th.Dark}} {
		if scheme.colors["accent"] == "" {
			return th.ID, fmt.Errorf("theme %s: %s.accent is required", th.ID, scheme.name)
		}
		for role, color := range scheme.colors {
			if !slices.Contains(ThemeRoles, role) {
				return th.ID, fmt.Errorf("theme %s: %s.%s: only %s", th.ID, scheme.name, role, strings.Join(ThemeRoles, ", "))
			}
			if !hexColor.MatchString(color) {
				return th.ID, fmt.Errorf("theme %s: %s.%s %q: #RRGGBB", th.ID, scheme.name, role, color)
			}
		}
	}
	if th.Tokens == nil {
		return th.ID, nil
	}
	// The closed schema reserves approval cards, identity chrome and recovery controls
	// for Persona. Token declarations contain no selectors, CSS, URLs or visibility controls.
	if err := wire.ValidateJSON("ThemeItem", raw); err != nil {
		return th.ID, fmt.Errorf("theme %s: %w", th.ID, err)
	}
	var tokens wire.ThemeTokens
	if err := json.Unmarshal(th.Tokens, &tokens); err != nil {
		return th.ID, fmt.Errorf("theme %s: %w", th.ID, err)
	}
	return th.ID, checkThemeTokenContrast(tokens.Colors)
}

// Theme pairs are applied together. Every text token must meet WCAG AA against
// the surface named in the same pair, including muted and bubble text.
func checkThemeTokenContrast(colors *wire.ThemeTokenColors) error {
	if colors == nil {
		return nil
	}
	for _, scheme := range []struct {
		name    string
		palette wire.ThemeTokenPalette
	}{{"light", colors.Light}, {"dark", colors.Dark}} {
		if err := checkThemeTextSurface(scheme.name+".content", scheme.palette.Content); err != nil {
			return err
		}
		if bubble := scheme.palette.Bubble; bubble != nil {
			if err := checkThemeTextSurface(scheme.name+".bubble", *bubble); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkThemeTextSurface(key string, pair wire.ThemeTextSurface) error {
	surface := luminance(pair.Surface)
	for _, text := range []struct{ name, color string }{{"text", pair.Text}, {"muted_text", pair.MutedText}} {
		if text.color == "" {
			continue
		}
		if ratio := contrast(luminance(text.color), surface); ratio < 4.5 {
			return fmt.Errorf("theme tokens colors.%s.%s: contrast %.3f:1 against its surface is below 4.5:1", key, text.name, ratio)
		}
	}
	return nil
}
