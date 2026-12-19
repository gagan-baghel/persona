package repositorywire

import (
	"net/url"
	"strings"
)

// GenericProvider identifies a repository derived from a standard Git forge link
// layout (such as /merge_requests/, /pulls/, or /pull-requests/) on a host that
// does not use GitHub's or GitLab's built-in canonical path.
const GenericProvider = "git"

type codeHostLinkLayout struct {
	segment string
	kind    string
}

var (
	githubLinkLayouts = []codeHostLinkLayout{
		{segment: "issues", kind: "issue"},
		{segment: "pull", kind: "pull_request"},
	}
	gitlabLinkLayouts = []codeHostLinkLayout{
		{segment: "-/issues", kind: "issue"},
		{segment: "-/merge_requests", kind: "pull_request"},
	}
	genericLinkLayouts = []codeHostLinkLayout{
		{segment: "merge_requests", kind: "pull_request"},
		{segment: "pulls", kind: "pull_request"},
		{segment: "pull-requests", kind: "pull_request"},
		{segment: "pull", kind: "pull_request"},
		{segment: "issues", kind: "issue"},
	}
)

func linkLayoutsForProvider(provider string) []codeHostLinkLayout {
	switch provider {
	case "github":
		return githubLinkLayouts
	case "gitlab":
		return gitlabLinkLayouts
	case GenericProvider:
		return genericLinkLayouts
	default:
		return nil
	}
}

func isGenericLinkSegment(seg string) bool {
	lower := strings.ToLower(seg)
	for _, layout := range genericLinkLayouts {
		if layout.segment == lower {
			return true
		}
	}
	return false
}

// inferTaskLinkProvider selects the built-in or generic provider for an exact
// issue or review-request URL without network calls. Public GitLab legacy routes
// canonicalize to /-/...; other hosts keep their own path layout intact.
func inferTaskLinkProvider(u *url.URL, raw string) (provider, resolved string, ok bool) {
	resolved = raw
	end := strings.LastIndexByte(u.Path, '/')
	if end < 0 {
		return "github", resolved, true
	}
	route := u.Path[:end]
	lowerRoute := strings.ToLower(route)
	switch {
	case strings.HasSuffix(lowerRoute, "/-/merge_requests"), strings.HasSuffix(lowerRoute, "/-/issues"):
		return "gitlab", resolved, true
	case strings.EqualFold(u.Hostname(), "gitlab.com") && strings.HasSuffix(lowerRoute, "/merge_requests"):
		if u.RawPath != "" {
			return "", "", false
		}
		prefix := route[:len(route)-len("/merge_requests")]
		u.Path = prefix + "/-/merge_requests" + u.Path[end:]
		return "gitlab", u.String(), true
	case strings.EqualFold(u.Hostname(), "gitlab.com") && strings.HasSuffix(lowerRoute, "/issues"):
		if u.RawPath != "" {
			return "", "", false
		}
		prefix := route[:len(route)-len("/issues")]
		u.Path = prefix + "/-/issues" + u.Path[end:]
		return "gitlab", u.String(), true
	case strings.HasSuffix(lowerRoute, "/merge_requests"),
		strings.HasSuffix(lowerRoute, "/pulls"),
		strings.HasSuffix(lowerRoute, "/pull-requests"):
		return GenericProvider, resolved, true
	case strings.HasSuffix(lowerRoute, "/pull"), strings.HasSuffix(lowerRoute, "/issues"):
		suffixLen := len("/pull")
		if strings.HasSuffix(lowerRoute, "/issues") {
			suffixLen = len("/issues")
		}
		repoPath := strings.Trim(route[:len(route)-suffixLen], "/")
		if repoPath != "" && strings.Count(repoPath, "/") > 1 {
			return GenericProvider, resolved, true
		}
		return "github", resolved, true
	default:
		return "github", resolved, true
	}
}
