// csp.go builds the exact Content-Security-Policy header of a published static page and of its pre-publish preview
// (docs/server/web-publishing.md "Threat Model"): a pure function of the page's prefix, the network level and its
// switches. It moved here from the one-file hub/artifactcsp package in Lane H7 (#34788).

package artifactrules

import "strings"

// The network levels a publishing configuration names.
const (
	CSPOffline  = "offline"
	CSPStandard = "standard"
	CSPOpen     = "open"
)

// BuildCSP builds the exact per-page Content-Security-Policy header for
// published static sites (/s/<token>/) and pre-publish previews (/p/<preview_token>/).
//
// Invariant:
//   - Always enforces CSP sandbox WITH allow-same-origin (pages get the publishing origin, so
//     localStorage, sessionStorage and IndexedDB work and the page storage routes see a real
//     Origin; #26565) and WITHOUT allow-top-navigation. The sandbox stays so downloads, popups
//     and modals remain per-page switches.
//   - Pages on one publishing origin are NOT isolated from each other: they share the origin's
//     browser storage, which the injected page runtime prefixes per page only to keep pages from
//     overwriting each other, not as a security boundary. Every page on a hub is made by its one
//     owner or the owner's Agents (docs/server/web-publishing.md "Threat Model").
//   - Every site directive is scoped to the exact sitePrefix (<public_origin>/s/<token>/
//     or <public_origin>/p/<preview_token>/), which also covers the page's own
//     __state/ and __persona/ routes.
//   - At network level "standard", connect-src and form-action remain strictly inside sitePrefix.
//   - Pre-publish previews (isPreview=true) omit allow-popups, allow-popups-to-escape-sandbox,
//     and allow-downloads, and set frame-ancestors strictly to the configured App origins.
func BuildCSP(sitePrefix, networkLevel string, allowDownloads bool, cdnHosts []string, frameAncestors string, isPreview bool) string {
	if frameAncestors == "" {
		frameAncestors = "'none'"
	}

	sandboxTokens := []string{"allow-scripts", "allow-same-origin", "allow-forms"}
	if !isPreview {
		sandboxTokens = append(sandboxTokens, "allow-popups", "allow-popups-to-escape-sandbox")
	}
	sandboxTokens = append(sandboxTokens, "allow-modals")
	if !isPreview && allowDownloads {
		sandboxTokens = append(sandboxTokens, "allow-downloads")
	}
	sandboxDirective := "sandbox " + strings.Join(sandboxTokens, " ")

	switch networkLevel {
	case CSPOffline:
		return strings.Join([]string{
			"default-src 'none'",
			"script-src " + sitePrefix + " 'unsafe-inline'",
			"style-src " + sitePrefix + " 'unsafe-inline'",
			"img-src " + sitePrefix + " data: blob:",
			"font-src " + sitePrefix + " data:",
			"media-src " + sitePrefix + " data: blob:",
			"connect-src " + sitePrefix,
			"form-action " + sitePrefix,
			"frame-src 'none'",
			"object-src 'none'",
			"base-uri " + sitePrefix,
			"frame-ancestors " + frameAncestors,
			sandboxDirective,
		}, "; ")
	case CSPOpen:
		return strings.Join([]string{
			"default-src " + sitePrefix + " https: data: blob:",
			"script-src " + sitePrefix + " 'unsafe-inline' 'unsafe-eval' https: data: blob:",
			"style-src " + sitePrefix + " 'unsafe-inline' https: data:",
			"img-src " + sitePrefix + " https: data: blob:",
			"font-src " + sitePrefix + " https: data:",
			"media-src " + sitePrefix + " https: data: blob:",
			"connect-src " + sitePrefix + " https: wss:",
			"form-action " + sitePrefix + " https:",
			"frame-src https:",
			"object-src 'none'",
			"base-uri " + sitePrefix,
			"frame-ancestors " + frameAncestors,
			sandboxDirective,
		}, "; ")
	default: // CSPStandard
		cdnPart := ""
		if len(cdnHosts) > 0 {
			cdnPart = " " + strings.Join(cdnHosts, " ")
		}
		return strings.Join([]string{
			"default-src 'none'",
			"script-src " + sitePrefix + " 'unsafe-inline'" + cdnPart,
			"style-src " + sitePrefix + " 'unsafe-inline' https://fonts.googleapis.com" + cdnPart,
			"img-src " + sitePrefix + " data: blob: https:",
			"font-src " + sitePrefix + " data: https://fonts.gstatic.com" + cdnPart,
			"media-src " + sitePrefix + " data: blob: https:",
			"connect-src " + sitePrefix,
			"form-action " + sitePrefix,
			"frame-src 'none'",
			"object-src 'none'",
			"base-uri " + sitePrefix,
			"frame-ancestors " + frameAncestors,
			sandboxDirective,
		}, "; ")
	}
}
