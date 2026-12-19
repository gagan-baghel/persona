package artifactrules_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/hub/artifactrules"
)

func TestExactCSPHeadersPerNetworkLevel(t *testing.T) {
	const sitePrefix = "https://pages.example.com/s/testtoken123456789012345678901234567890123/"
	cdns := []string{"https://cdn.jsdelivr.net", "https://unpkg.com"}

	wantOffline := "default-src 'none'; script-src " + sitePrefix + " 'unsafe-inline'; style-src " + sitePrefix + " 'unsafe-inline'; img-src " + sitePrefix + " data: blob:; font-src " + sitePrefix + " data:; media-src " + sitePrefix + " data: blob:; connect-src " + sitePrefix + "; form-action " + sitePrefix + "; frame-src 'none'; object-src 'none'; base-uri " + sitePrefix + "; frame-ancestors 'none'; sandbox allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals"
	if got := artifactrules.BuildCSP(sitePrefix, artifactrules.CSPOffline, false, cdns, "'none'", false); got != wantOffline {
		t.Fatalf("offline CSP mismatch:\ngot:  %s\nwant: %s", got, wantOffline)
	}

	cdnStr := strings.Join(cdns, " ")
	wantStandard := "default-src 'none'; script-src " + sitePrefix + " 'unsafe-inline' " + cdnStr + "; style-src " + sitePrefix + " 'unsafe-inline' https://fonts.googleapis.com " + cdnStr + "; img-src " + sitePrefix + " data: blob: https:; font-src " + sitePrefix + " data: https://fonts.gstatic.com " + cdnStr + "; media-src " + sitePrefix + " data: blob: https:; connect-src " + sitePrefix + "; form-action " + sitePrefix + "; frame-src 'none'; object-src 'none'; base-uri " + sitePrefix + "; frame-ancestors 'none'; sandbox allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals"
	if got := artifactrules.BuildCSP(sitePrefix, artifactrules.CSPStandard, false, cdns, "'none'", false); got != wantStandard {
		t.Fatalf("standard CSP mismatch:\ngot:  %s\nwant: %s", got, wantStandard)
	}

	wantOpen := "default-src " + sitePrefix + " https: data: blob:; script-src " + sitePrefix + " 'unsafe-inline' 'unsafe-eval' https: data: blob:; style-src " + sitePrefix + " 'unsafe-inline' https: data:; img-src " + sitePrefix + " https: data: blob:; font-src " + sitePrefix + " https: data:; media-src " + sitePrefix + " https: data: blob:; connect-src " + sitePrefix + " https: wss:; form-action " + sitePrefix + " https:; frame-src https:; object-src 'none'; base-uri " + sitePrefix + "; frame-ancestors 'none'; sandbox allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals"
	if got := artifactrules.BuildCSP(sitePrefix, artifactrules.CSPOpen, false, cdns, "'none'", false); got != wantOpen {
		t.Fatalf("open CSP mismatch:\ngot:  %s\nwant: %s", got, wantOpen)
	}

	// Downloads toggle appends allow-downloads only when explicitly enabled.
	withDL := artifactrules.BuildCSP(sitePrefix, artifactrules.CSPStandard, true, cdns, "'none'", false)
	if !strings.HasSuffix(withDL, " allow-downloads") {
		t.Fatalf("expected allow-downloads suffix, got: %s", withDL)
	}
	// Pages have the publishing origin (page storage, #26565) but never navigate their opener's top window.
	if !strings.Contains(withDL, "sandbox allow-scripts allow-same-origin ") || strings.Contains(withDL, "allow-top-navigation") {
		t.Fatalf("CSP must include allow-same-origin and never allow-top-navigation: %s", withDL)
	}

	// Preview CSP restricts frame-ancestors to exact configured App origins and strips popups/downloads.
	previewPrefix := "https://pages.example.com/p/prevtoken123456789012345678901234567890123/"
	previewCSP := artifactrules.BuildCSP(previewPrefix, artifactrules.CSPStandard, true, cdns, "https://app.example.com https://hub.example.com:8443", true)
	if !strings.Contains(previewCSP, "frame-ancestors https://app.example.com https://hub.example.com:8443;") {
		t.Fatalf("preview CSP missing exact frame-ancestors: %s", previewCSP)
	}
	if strings.Contains(previewCSP, "allow-downloads") || strings.Contains(previewCSP, "allow-popups") || !strings.HasSuffix(previewCSP, "sandbox allow-scripts allow-same-origin allow-forms allow-modals") {
		t.Fatalf("preview CSP too permissive: %s", previewCSP)
	}
}
