package repository

import (
	"errors"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

var (
	planURL                 = lazyre.New(`https?://[^\s<>"\x60]+`)
	unsafePlanRepositoryURL = errors.New("unsafe repository issue/PR URL: remove credentials or invalid query parameters; nothing was dispatched")
	// A malformed authority, path or fragment may keep net/url from exposing the link's route.
	planRepositoryURLShape = lazyre.New(`(?i)^https?://[^/]+/(?:[^/]+/[^/]+/(?:issues|pull)|(?:[^/]+/){2,}(?:-/)?merge_requests|(?:[^/]+/){2,}-/issues)/[1-9][0-9]{0,19}/?$`)
)

// PlanReferences validates and canonicalizes issue and pull request URLs found in a proposed task.
func PlanReferences(text string) (map[string]bool, error) {
	refs := map[string]bool{}
	for _, raw := range planURL.FindAllString(text, -1) {
		raw = strings.TrimRight(raw, ".,;:!?)]}，。；：！）》」』") // i18n-ignore: URL punctuation, not displayed text
		u, err := url.Parse(raw)
		if err != nil {
			address := raw
			if i := strings.IndexAny(raw, "?#"); i >= 0 {
				address = raw[:i]
			}
			if planRepositoryURLShape.MatchString(address) {
				return nil, unsafePlanRepositoryURL
			}
			continue
		}
		// Identify the link without credentials, then validate the original before admitting it.
		u.User = nil
		u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
		u.Path = strings.TrimRight(u.Path, "/")
		identity, link, err := ParseTaskLink(u.String())
		if err != nil {
			continue
		}
		if _, err := Parse(raw, identity.Provider); err != nil {
			return nil, unsafePlanRepositoryURL
		}
		refs[link.CanonicalURL] = true
	}
	return refs, nil
}
