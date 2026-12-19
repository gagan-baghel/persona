package assistantwire

import (
	"strings"
	"unicode/utf16"
)

// The web font settings are manager-owned; the hub only relays requests.
func init() {
	Routes = append(Routes,
		"GET /api/v1/settings/web-fonts",
		"PUT /api/v1/settings/web-fonts",
	)
}

// WebFontPresets names selectable presets for a settings change. Clients may
// still store newer choices through the ordinary Web preferences endpoint.
func WebFontPresets(role string) []string {
	switch role {
	case "sans":
		return []string{"default", "inter", "jetbrains", "system", "serif", "georgia", "sourceHan"}
	case "mono":
		return []string{"default", "jetbrains", "system", "sfMono", "fira", "cascadia", "menlo", "consolas"}
	}
	return nil
}

// NormalizeWebFontFamily validates one installed family by the Web client’s rules.
func NormalizeWebFontFamily(family string) (string, bool) {
	if strings.ContainsAny(family, ",;{}<>") || strings.ContainsFunc(family, func(r rune) bool { return r < 32 || r == 127 }) {
		return "", false
	}
	family = strings.TrimSpace(family)
	return family, family != "" && len(utf16.Encode([]rune(family))) <= 100
}
