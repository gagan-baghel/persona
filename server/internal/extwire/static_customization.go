package extwire

import "github.com/nwverse/persona/sdk/go/wire"

// The manager owns these live reads. KeptRoutes excludes them so a manager
// that is offline cannot expose an earlier enabled state.
const (
	RouteThemeTokens       = "GET /api/v1/extensions/-/theme-tokens"
	RouteWebSurfaces       = "GET /api/v1/extensions/-/web-surfaces"
	RouteWebSurfacePayload = "GET /api/v1/extensions/{id}/-/web-surfaces/{surface}"

	WebSurfaceContractVersion = 1
)

// ThemeTokenID identifies a token theme within its extension.
type ThemeTokenID string

type ThemeTokenView struct {
	Extension     string           `json:"extension"`
	ExtensionName string           `json:"extension_name"`
	ID            ThemeTokenID     `json:"id"`
	Name          string           `json:"name"`
	Tokens        wire.ThemeTokens `json:"tokens"`
}

type ThemeTokensResponse struct {
	Themes []ThemeTokenView `json:"themes"`
}

type WebSurfaceView struct {
	Extension     string            `json:"extension"`
	ExtensionName string            `json:"extension_name"`
	ID            wire.WebSurfaceID `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	Version       int               `json:"version"`
}

type WebSurfacesResponse struct {
	WebSurfaces []WebSurfaceView `json:"web_surfaces"`
}

// WebSurfacePayload supplies local document resources to the credential-free
// HTML runtime. The read-only contract has no action bridge or host grant.
type WebSurfacePayload struct {
	Entry     string             `json:"entry"`
	HTML      string             `json:"html"`
	Assets    map[string]string  `json:"assets"`
	Resources WebBundleResources `json:"resources,omitzero"`
}
