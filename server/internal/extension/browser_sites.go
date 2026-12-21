package extension

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/browsersite"
)

// BrowserPermission is permissions.browser: the sites browser.run may open, the manifest's contract type. The zero
// value is no declaration; a nil Browser with a browser.run grant is the legacy all-site behavior kept for one
// compatibility release.
type BrowserPermission = wire.BrowserPermission

// validateBrowser holds a browser declaration to exact HTTPS origins and to the browser.run scope that uses it.
func validateBrowser(p *BrowserPermission, hub []string) error {
	if p == nil {
		return nil
	}
	var errs []error
	if !slices.Contains(hub, ScopeBrowserRun) {
		errs = append(errs, errors.New("permissions.browser.sites requires permissions.hub to name browser.run"))
	}
	if len(p.Sites) == 0 {
		errs = append(errs, errors.New("permissions.browser.sites: at least one HTTPS origin is required"))
	}
	if len(p.Sites) > 64 {
		errs = append(errs, errors.New("permissions.browser.sites: at most 64 origins"))
	}
	seen := map[string]bool{}
	for _, raw := range p.Sites {
		origin, err := ParseBrowserOrigin(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("permissions.browser.sites: %q: %w", raw, err))
			continue
		}
		if seen[origin] {
			errs = append(errs, fmt.Errorf("permissions.browser.sites: %q names the same origin twice", raw))
		}
		seen[origin] = true
	}
	return errors.Join(errs...)
}

// normalizedBrowser is p with its origins canonical, sorted and unique.
func normalizedBrowser(p *BrowserPermission) *BrowserPermission {
	if p == nil {
		return nil
	}
	out := &BrowserPermission{Sites: make([]string, 0, len(p.Sites))}
	for _, raw := range p.Sites {
		origin, err := ParseBrowserOrigin(raw)
		if err != nil {
			continue
		}
		out.Sites = append(out.Sites, origin)
	}
	out.Sites = slices.Compact(slices.Sorted(slices.Values(out.Sites)))
	return out
}

// ParseBrowserOrigin returns the canonical origin of an exact HTTPS origin declaration. The canonical rules live in
// the leaf browsersite package so the computer-use node module shares them; this keeps the extension package's name.
func ParseBrowserOrigin(raw string) (string, error) { return browsersite.ParseOrigin(raw) }

// BrowserOriginAllowed says whether raw is an HTTPS URL whose exact origin is one of sites.
func BrowserOriginAllowed(raw string, sites []string) bool {
	return browsersite.OriginAllowed(raw, sites)
}

// FillSiteMatches reports whether origin is on one of websites (see browsersite.Matches for the matching rule).
func FillSiteMatches(origin string, websites []string) bool {
	return browsersite.Matches(origin, websites)
}

// browserCovers says whether p granted at least q's browser site authority.
func (p Permissions) browserCovers(q Permissions) bool {
	qHasRun := slices.Contains(q.Hub, ScopeBrowserRun)
	pHasRun := slices.Contains(p.Hub, ScopeBrowserRun)
	if q.Browser != nil {
		if !pHasRun {
			return false
		}
		if p.Browser == nil {
			return true // a legacy all-site grant covers a narrowed declaration
		}
		for _, site := range normalizedBrowser(q.Browser).Sites {
			if !slices.Contains(normalizedBrowser(p.Browser).Sites, site) {
				return false
			}
		}
		return true
	}
	if !qHasRun {
		return true
	}
	if !pHasRun {
		return false
	}
	// p named sites and q dropped them: q widens back to the legacy all-site grant.
	return p.Browser == nil
}
