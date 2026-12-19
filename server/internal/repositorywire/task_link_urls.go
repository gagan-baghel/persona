package repositorywire

import (
	"net/url"
	"strconv"
	"strings"
)

// IsValidGitHubSegment reports whether a decoded GitHub owner or repository segment is valid.
func IsValidGitHubSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	return !strings.ContainsFunc(segment, func(char rune) bool {
		return !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.')
	})
}

// GitHubTaskRoot identifies a GitHub PR or issue and reports whether the path is its root.
func GitHubTaskRoot(parsed *url.URL) (canonical, kind string, rootPath bool) {
	if parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "github.com" && host != "www.github.com" {
		return "", "", false
	}
	path := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	if len(path) < 4 {
		return "", "", false
	}
	for index, raw := range path {
		segment, err := url.PathUnescape(raw)
		if err != nil || segment == "" || strings.ContainsAny(segment, "/\\\x00") {
			return "", "", false
		}
		path[index] = strings.ToLower(segment)
	}
	if !IsValidGitHubSegment(path[0]) || !IsValidGitHubSegment(path[1]) {
		return "", "", false
	}
	number, err := strconv.ParseUint(path[3], 10, 64)
	if err != nil || number == 0 {
		return "", "", false
	}
	switch path[2] {
	case "pull":
		kind = "pull_request"
		if len(path) > 4 {
			switch path[4] {
			case "files", "commits", "checks", "changes":
			default:
				return "", "", false
			}
		}
	case "issues":
		if len(path) != 4 {
			return "", "", false
		}
		kind = "issue"
	default:
		return "", "", false
	}
	authority := "https://github.com"
	port := parsed.Port()
	if port != "" && !(parsed.Scheme == "http" && port == "80" || parsed.Scheme == "https" && port == "443") {
		authority = parsed.Scheme + "://github.com:" + port
	}
	return authority + "/" + strings.Join(path[:3], "/") + "/" + strconv.FormatUint(number, 10), kind, len(path) == 4
}

func trimmedTaskLink(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), ".,;:!?)]}>\"'，。；：！）》」』") // i18n-ignore: URL punctuation, not displayed text
}

// NormalizeGitHubTaskURL returns the task root for a GitHub PR or issue URL.
func NormalizeGitHubTaskURL(raw string) (canonical, kind string, ok bool) {
	parsed, err := url.Parse(trimmedTaskLink(raw))
	if err != nil {
		return "", "", false
	}
	canonical, kind, _ = GitHubTaskRoot(parsed)
	return canonical, kind, canonical != ""
}

// NormalizeTaskLinkURL returns the task root for a PR, MR or issue across supported code hosts. A link it cannot read
// as written is read once more in lower case, so a segment in another case (…/PULL/12 on a self-hosted forge) names it.
func NormalizeTaskLinkURL(raw string) (canonical, kind string, ok bool) {
	if canonical, kind, ok = normalizeTaskLinkURL(raw); !ok && raw != strings.ToLower(raw) {
		return normalizeTaskLinkURL(strings.ToLower(raw))
	}
	return canonical, kind, ok
}

func normalizeTaskLinkURL(raw string) (canonical, kind string, ok bool) {
	if canonical, kind, ok := NormalizeGitHubTaskURL(raw); ok {
		return canonical, kind, true
	}
	trimmed := trimmedTaskLink(raw)
	if trimmed == "" || len(trimmed) > 2048 {
		return "", "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.User != nil || parsed.Host == "" {
		return "", "", false
	}
	parsed.RawQuery, parsed.ForceQuery = "", false
	parsed.Fragment, parsed.RawFragment = "", ""
	if port := parsed.Port(); parsed.Scheme == "https" && port == "443" || parsed.Scheme == "http" && port == "80" {
		parsed.Host = strings.TrimSuffix(parsed.Host, ":"+port)
	}
	if strings.EqualFold(parsed.Hostname(), "www.gitlab.com") && parsed.Port() == "" {
		parsed.Host = "gitlab.com"
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")
	if _, link, err := ParseTaskLink(parsed.String()); err == nil {
		return link.CanonicalURL, link.Kind, true
	}
	if parsed.RawPath != "" {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	for index := len(parts) - 1; index >= 3; index-- {
		switch strings.ToLower(parts[index-1]) {
		case "merge_requests", "pulls", "pull-requests", "pull":
		default:
			continue
		}
		if _, err := strconv.ParseUint(parts[index], 10, 64); err != nil {
			continue
		}
		if index+1 < len(parts) {
			switch strings.ToLower(parts[index+1]) {
			case "diffs", "diff", "commits", "pipelines", "checks", "changes", "files", "overview", "activity", "notes":
				parsed.Path = "/" + strings.Join(parts[:index+1], "/")
				if _, link, err := ParseTaskLink(parsed.String()); err == nil {
					return link.CanonicalURL, link.Kind, true
				}
			}
		}
		break
	}
	return "", "", false
}
