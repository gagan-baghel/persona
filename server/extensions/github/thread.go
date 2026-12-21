package github

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

var subjectURL = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`/repos/([^/]+/[^/]+)/(?:issues|pulls)/(\d+)$`)
})

// Subject parses GitHub's notification URL, preserving the repository and number as received.
func Subject(raw string) (repo, number string, ok bool) {
	m := subjectURL().FindStringSubmatch(raw)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

func NotificationThread(raw, id string) string {
	if repo, number, ok := Subject(raw); ok {
		return ThreadRef(repo, number)
	}
	return "notification:" + id
}

// ThreadRef joins an API number verbatim. ThreadID formats a numeric ID.
func ThreadRef(repo, number string) string    { return repo + "#" + number }
func ThreadID(repo string, number int) string { return ThreadRef(repo, strconv.Itoa(number)) }

// ParseThread preserves leading zeros and arbitrarily long digit strings on reads.
// The caller supplies the same repository policy used for all API paths.
func ParseThread(thread string, validRepo func(string) bool) (repo, number string, ok bool) {
	repo, number, ok = strings.Cut(thread, "#")
	if !ok || number == "" || !validRepo(repo) {
		return "", "", false
	}
	for _, c := range number {
		if c < '0' || c > '9' {
			return "", "", false
		}
	}
	return repo, number, true
}

// CanonicalThread additionally requires a positive number that round-trips for writes and recalls.
func CanonicalThread(thread string, validRepo func(string) bool) (string, int, bool) {
	repo, digits, ok := ParseThread(thread, validRepo)
	if !ok {
		return "", 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 || strconv.Itoa(n) != digits {
		return "", 0, false
	}
	return repo, n, true
}

func DecodeBody(path string, body []byte, out any) error {
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("GitHub GET %s: %v", path, err)
	}
	return nil
}

// ListPage keeps the original endpoint and any filters on it.
func ListPage(u url.URL, page int) string {
	q := u.Query()
	q.Set("per_page", "100")
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()
	return u.String()
}

// ListLastPage reads only page numbers from GitHub's Link header. Link targets may use
// canonical repository paths; requests always keep the caller's original endpoint.
func ListLastPage(link string) (int, error) {
	last, next := 1, false
	for _, part := range strings.Split(link, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		end := strings.IndexByte(part, '>')
		if !strings.HasPrefix(part, "<") || end < 1 {
			return 0, errors.New("GitHub list has malformed pagination")
		}
		_, params, err := mime.ParseMediaType("link" + part[end+1:])
		if err != nil {
			return 0, errors.New("GitHub list has malformed pagination")
		}
		rels := strings.Fields(params["rel"])
		if slices.Contains(rels, "next") {
			next = true
		}
		if !slices.Contains(rels, "last") {
			continue
		}
		u, err := url.Parse(part[1:end])
		if err != nil {
			return 0, errors.New("GitHub list has malformed last page")
		}
		pages := u.Query()["page"]
		if len(pages) != 1 {
			return 0, errors.New("GitHub list has malformed last page")
		}
		n, err := strconv.Atoi(pages[0])
		if err != nil || n < 1 {
			return 0, errors.New("GitHub list has malformed last page")
		}
		last = max(last, n)
	}
	if next && last == 1 {
		return 0, errors.New("GitHub list pagination has no last page")
	}
	return last, nil
}

// AvatarRef keeps GitHub's version when present, even if the URL was relative.
func AvatarRef(login, address string) string {
	if login == "" || address == "" {
		return ""
	}
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return "avatar:" + login + ":" + cmp.Or(u.Query().Get("v"), "1")
}

// AvatarLogin accepts old refs with an empty version.
func AvatarLogin(ref string) (string, bool) {
	parts := strings.Split(ref, ":")
	if len(parts) != 3 || parts[0] != "avatar" || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}
