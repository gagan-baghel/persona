package parkwatch

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/textfmt"
)

// ContactURL reports whether a park contact URL is a supported source link or a valid larkx deep
// link. It is pure validation shared by evidence admission and closeout.
func ContactURL(raw string) bool {
	if SourceURL(raw) {
		return true
	}
	u, err := url.Parse(raw)
	return len(raw) <= 2000 && err == nil && u.Scheme == "larkx" && u.Hostname() != "" &&
		strings.Trim(u.Path, "/") != "" && u.User == nil &&
		strings.IndexFunc(raw, unicode.IsSpace) < 0
}

// SourceURL reports whether raw is a non-root http(s) URL without whitespace or userinfo. It mirrors
// schedule.ParkSourceURL; parkwatch cannot import schedule because schedule reaches routinecheck,
// which reaches parkwatch.
func SourceURL(raw string) bool {
	if len(raw) > 2000 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil &&
		u.Path != "" && u.Path != "/"
}

// ReviewURL reports whether raw is a pull request or merge request URL.
func ReviewURL(raw string) bool {
	if !SourceURL(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) < 4 {
		return false
	}
	n, err := strconv.Atoi(p[len(p)-1])
	return err == nil && n > 0 && (p[len(p)-2] == "pull" ||
		p[len(p)-2] == "merge_requests" && (p[len(p)-3] != "-" || len(p) >= 5))
}

// ReportArtifact reports whether a progress artifact string is a web URL, a path, or a short
// qualified reference (pr/commit/branch/doc/build/url/file). Pure classification.
func ReportArtifact(s string) bool {
	if textfmt.ValidWebURL(s) != "" || strings.HasPrefix(s, "/") {
		return true
	}
	kind, ref, ok := strings.Cut(s, " ")
	if ok && strings.TrimSpace(ref) != "" && slices.Contains([]string{"pr", "commit", "branch", "doc", "build", "url", "file"}, strings.ToLower(kind)) {
		return true
	}
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}
