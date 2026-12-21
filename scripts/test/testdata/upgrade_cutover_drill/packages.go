package hub

import "strings"

// Count any fallback to the standalone Manager's origin separately from
// requests made by the Hub and its built-in Manager.
func init() {
	managerPackageSource = func(h *Hub, id string) (string, string) {
		url, proxy := h.nodePackages()
		if base, ok := strings.CutSuffix(url, "/package-origin"); ok && strings.HasPrefix(id, "m-") {
			url = base + "/standalone-manager-origin"
			h.logf("drill assigned the standalone Manager its package origin")
		}
		return url, proxy
	}
}
