package taskapp

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

var (
	inboxTaskURLRe        = lazyre.New(`https?://[^\s<>"\x60]+`)
	inboxRepoRefRe        = lazyre.New(`(?:^|[^\w./-])([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([1-9][0-9]*)\b`)
	inboxBareRefRe        = lazyre.New(`(?:^|[^\w./#&-])#([1-9][0-9]*)\b`)
	inboxRepoThreadRe     = lazyre.New(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#[0-9]+$`)
	inboxClosesRe         = lazyre.New(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?)\s*:?\s+(?:https://github\.com/([\w.-]+/[\w.-]+)/issues/|([\w.-]+/[\w.-]+)?#)([1-9][0-9]*)\b`)
	githubMailMessageIDRe = lazyre.New(`(?i)([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/(pull|issues)/([1-9][0-9]*)(?:[/+@]|$)`)
)

// ExtractClosingIssues returns canonical GitHub issue refs in repo that pull request pr says it closes.
func ExtractClosingIssues(repo string, pr uint64, text string) []string {
	var out []string
	for _, m := range inboxClosesRe.FindAllStringSubmatch(text, -1) {
		if r := cmp.Or(m[1], m[2], repo); !strings.EqualFold(r, repo) {
			continue
		}
		n, err := strconv.ParseUint(m[3], 10, 64)
		if err != nil || n == pr {
			continue
		}
		if ref := GitHubRef(repo, n); !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// GitHubRef builds the canonical shared-sequence identifier for a GitHub issue or pull request.
func GitHubRef(repo string, n uint64) string {
	return "github.com/" + strings.ToLower(repo) + "#" + strconv.FormatUint(n, 10)
}

// InboxLinkRef normalizes a URL for deterministic Inbox-to-Task matching: a GitHub PR or issue by its repository and
// number (they share one sequence), any other PR, MR or issue as its NormalizeTaskLinkURL root, lower case, so a
// comment anchor, query, trailing slash, page below it or case changes nothing.
func InboxLinkRef(raw string) (string, string) {
	u, err := url.Parse(strings.TrimRight(raw, ".,;:!?)]}，。；：！）》」』")) // i18n-ignore: URL punctuation, not displayed text
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
		return "", ""
	}
	path := strings.Trim(u.EscapedPath(), "/")
	parts := strings.Split(path, "/")
	if host := strings.ToLower(u.Hostname()); (host == "github.com" || host == "www.github.com") && len(parts) >= 4 && parts[0] != "" && parts[1] != "" {
		if kind := map[string]string{"pull": "pull_request", "issues": "issue"}[strings.ToLower(parts[2])]; kind != "" {
			if n, err := strconv.ParseUint(parts[3], 10, 64); err == nil && n != 0 {
				return GitHubRef(parts[0]+"/"+parts[1], n), kind
			}
		}
	}
	if canonical, kind, ok := NormalizeTaskLinkURL(raw); ok {
		return strings.ToLower(canonical), kind
	}
	return u.Scheme + "://" + strings.ToLower(u.Host) + "/" + path, ""
}

// ForwardSourceLinks is the ForwardLink of each object link an Inbox item carries, once each: its connector's links, and
// the GitHub PR or issue its mail's Message-ID names.
func ForwardSourceLinks(connectorLinks []string, mailMessageID string) []string {
	var links []string
	if m := githubMailMessageIDRe.FindStringSubmatch(mailMessageID); m != nil {
		connectorLinks = append(connectorLinks, fmt.Sprintf("https://github.com/%s/%s/%s", m[1], strings.ToLower(m[2]), m[3]))
	}
	for _, raw := range connectorLinks {
		if key := ForwardLink(raw); key != "" && !slices.Contains(links, key) {
			links = append(links, key)
		}
	}
	return links
}

// PRKey is the one comparison key of a pull or merge request (NormalizePRURL's): the same for its comment anchors,
// query, trailing slash, the pages below it (/files, /diffs, /commits…) and the case of its host and path; "" when raw
// names no PR or MR.
func PRKey(raw string) string {
	if canonical, kind, ok := NormalizeTaskLinkURL(raw); ok && kind == "pull_request" {
		return strings.ToLower(canonical)
	}
	return ""
}

// PRKeys is the PRKey of each link in raws that names a PR or MR, once each.
func PRKeys(raws []string) []string {
	var keys []string
	for _, raw := range raws {
		if key := PRKey(raw); key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// InboxItemPRs is which pull or merge requests an Inbox item is about, as PRKey keys. An item about one object decides
// by it alone, own reporting whether that object is a PR: the first of its connector's links (its address, its open
// link, then its object, MR and PR tags) naming a PR, MR or issue, or for a mail with no connector the GitHub PR or
// issue its Message-ID names. Only an item about no such object counts the PRs and MRs its mail text links, all of
// them; a link in the text never moves an item about one object.
func InboxItemPRs(connectorLinks []string, mailMessageID string, mailTexts []string) (prs []string, own bool) {
	if m := githubMailMessageIDRe.FindStringSubmatch(mailMessageID); m != nil {
		connectorLinks = append(connectorLinks, fmt.Sprintf("https://github.com/%s/%s/%s", m[1], strings.ToLower(m[2]), m[3]))
	}
	for _, raw := range connectorLinks {
		if canonical, kind, ok := NormalizeTaskLinkURL(raw); ok && kind == "pull_request" {
			return []string{strings.ToLower(canonical)}, true
		} else if ok {
			return nil, false // an issue's thread is the issue's
		}
	}
	for _, text := range mailTexts {
		prs = append(prs, inboxTaskURLRe.FindAllString(text, -1)...)
	}
	return PRKeys(prs), false
}

// WaitsOnPR says a task whose wait (its parked or runtime wait link) is wait waits on one of prs, the PRs an Inbox item
// of kind kind is about (InboxItemPRs): a PR it has not made a reference or removed (excluded, by PRKey). A merge
// conflict notice is never a wait's: it is the delivering task's alone.
func WaitsOnPR(wait, kind string, prs []string, excluded map[string]bool) bool {
	pr := PRKey(wait)
	return kind != "review_conflict" && slices.Contains(prs, pr) && !WaitExcluded(wait, excluded)
}

// WaitExcluded says wait names a PR its task made a reference or removed (excluded, by PRKey): nothing reaches the
// task through that wait. A wait on anything else is never excluded.
func WaitExcluded(wait string, excluded map[string]bool) bool {
	pr := PRKey(wait)
	return pr != "" && excluded[pr]
}

// InboxRefs reads normalized task references from prose.
func InboxRefs(text string, issuesOnly bool) []string {
	var refs []string
	for _, raw := range inboxTaskURLRe.FindAllString(text, -1) {
		if ref, kind := InboxLinkRef(raw); ref != "" && (!issuesOnly || kind == "issue") {
			refs = append(refs, ref)
		}
	}
	for _, m := range inboxRepoRefRe.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.ParseUint(m[2], 10, 64); err == nil {
			refs = append(refs, GitHubRef(m[1], n))
		}
	}
	return refs
}

// InboxBareRefs extracts unique bare #N issue/PR numbers from text.
func InboxBareRefs(text string) []uint64 {
	var out []uint64
	for _, m := range inboxBareRefRe.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.ParseUint(m[1], 10, 64); err == nil && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// IsValidGitHubSegment reports whether a decoded GitHub owner or repository segment is safe and valid.
func IsValidGitHubSegment(s string) bool {
	return repositorywire.IsValidGitHubSegment(s)
}

// NormalizeGitHubTaskURL normalizes a GitHub PR or Issue URL to canonical form.
func NormalizeGitHubTaskURL(raw string) (canonical, kind string, ok bool) {
	return repositorywire.NormalizeGitHubTaskURL(raw)
}

// GitHubCanonicalRepoNum extracts "owner/repo#num" from a canonical GitHub PR/Issue URL.
func GitHubCanonicalRepoNum(canonical string) string {
	parsed, err := url.Parse(canonical)
	if err != nil {
		return ""
	}
	root, _, rootPath := repositorywire.GitHubTaskRoot(parsed)
	if !rootPath || root != canonical {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	return parts[0] + "/" + parts[1] + "#" + parts[3]
}

// NormalizeTaskLinkURL normalizes a PR, MR, or Issue URL across supported code hosts.
func NormalizeTaskLinkURL(raw string) (canonical, kind string, ok bool) {
	return repositorywire.NormalizeTaskLinkURL(raw)
}

// NormalizePRURL canonicalizes a pull-request or merge-request URL for triage and status comparisons,
// delegating supported code-host URLs (including GitLab MR subpaths and legacy gitlab.com routes) to
// NormalizeTaskLinkURL and falling back to a lowercase query/fragment/slash strip.
func NormalizePRURL(raw string) string {
	if canonical, _, ok := NormalizeTaskLinkURL(raw); ok {
		return strings.ToLower(canonical)
	}
	return PRObjectURL(raw)
}

// PRObjectURL is raw as written, lowercased, without its query, fragment and trailing slash. Unlike NormalizePRURL it
// keeps any path below the PR (…/pull/12/files stays that), for a link that must name the PR itself: the evidence a
// park records (#24499).
func PRObjectURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexAny(raw, "#?"); i >= 0 {
		raw = raw[:i]
	}
	return strings.ToLower(strings.TrimRight(raw, "/"))
}

// ForwardLink canonicalizes an object URL for deterministic forwarding registration and matching.
func ForwardLink(raw string) string {
	if link, _, ok := NormalizeTaskLinkURL(raw); ok {
		return link
	}
	if raw = SourceURL(strings.TrimSpace(raw)); raw != "" {
		if _, link, err := repository.ParseTaskLink(raw); err == nil {
			return link.CanonicalURL
		}
		u, _ := url.Parse(raw)
		u.Host = strings.ToLower(u.Host)
		u.Fragment, u.RawFragment = "", ""
		return u.String()
	}
	return ""
}

// ExtractInboxTaskURLs deterministically extracts canonical PR/MR and Issue URLs and fallback GitHub owner/repo#N refs.
func ExtractInboxTaskURLs(directURLs []string, mailMessageID string, texts []string, githubThread string, githubOnly bool) (prs, issues, fallbackRepoNums []string) {
	seenPR := map[string]bool{}
	seenIssue := map[string]bool{}
	seenFallback := map[string]bool{}
	normalize := NormalizeTaskLinkURL
	if githubOnly {
		normalize = NormalizeGitHubTaskURL
	}
	addURL := func(raw string) {
		canonical, kind, ok := normalize(raw)
		if !ok {
			return
		}
		switch kind {
		case "pull_request":
			if !seenPR[canonical] {
				seenPR[canonical] = true
				prs = append(prs, canonical)
			}
		case "issue":
			if !seenIssue[canonical] {
				seenIssue[canonical] = true
				issues = append(issues, canonical)
			}
		}
	}
	for _, raw := range directURLs {
		addURL(raw)
	}
	if mailMessageID != "" {
		if m := githubMailMessageIDRe.FindStringSubmatch(mailMessageID); m != nil {
			addURL(fmt.Sprintf("https://github.com/%s/%s/%s", m[1], strings.ToLower(m[2]), m[3]))
		}
	}
	for _, text := range texts {
		if text == "" {
			continue
		}
		for _, raw := range inboxTaskURLRe.FindAllString(text, -1) {
			addURL(raw)
		}
	}
	if thread := strings.TrimSpace(githubThread); thread != "" && inboxRepoThreadRe.MatchString(thread) {
		if repo, num, ok := strings.Cut(thread, "#"); ok && repo != "" {
			if n, err := strconv.ParseUint(num, 10, 64); err == nil && n > 0 {
				repoNum := fmt.Sprintf("%s#%d", strings.ToLower(repo), n)
				if !seenFallback[repoNum] {
					seenFallback[repoNum] = true
					fallbackRepoNums = append(fallbackRepoNums, repoNum)
				}
			}
		}
	}
	return prs, issues, fallbackRepoNums
}
