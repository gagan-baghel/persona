// Package cardreport admits local Markdown/text report links on decision and acceptance
// cards, persists their bytes task-scoped, and serves the private report page. It is a
// library: it performs no Service state access itself; the root assistant package wires its
// Host implementation.
//
// It also owns the strict card-link policy shared by task_review and ask_escalate so the root
// package does not grow new admission code (the assistant root package only shrinks).
//
//persona:layer library
package cardreport

import (
	"errors"
	"net/url"
	"path"
	"strings"
	"unicode"
)

// MaxLinks mirrors the assistant card budget.
const MaxLinks = 4

// LabelMaxRunes mirrors visualevidence.LabelMaxRunes (the card link label budget).
const LabelMaxRunes = 60

// Report extensions a card may render as Markdown/plain text.
var ReportExtensions = map[string]bool{
	".md": true, ".markdown": true, ".txt": true,
}

// Stable caller-fixable reason codes (never shown with raw paths).
const (
	CodePath       = "invalid_report_path"
	CodeType       = "invalid_report_type"
	CodeTooLarge   = "report_too_large"
	CodeNotFound   = "not_found"
	CodeUnreadable = "local_unreadable"
)

// Classify inspects one card link reference before any filesystem access. It returns:
//   - local=true and a cleaned absolute path for a supported hub-local report reference;
//   - invalidCode set for a malformed/unsafe/unsupported local-looking reference;
//   - both false/""/"" for an ordinary http(s) link or an empty value.
//
// It deliberately returns booleans/strings rather than a named primitive enum to keep the
// domain-layer primitive baseline unchanged.
func Classify(raw string) (local bool, absPath, invalidCode string) {
	s := strings.TrimSpace(raw)
	if s == "" || IsHTTP(s) {
		return false, "", ""
	}
	lower := strings.ToLower(s)
	hasFileScheme := strings.HasPrefix(lower, "file://")
	isAbsPath := strings.HasPrefix(s, "/")
	if !hasFileScheme && !isAbsPath {
		if i := strings.IndexByte(s, ':'); i > 0 && !strings.ContainsRune(s[:i], '/') {
			return false, "", CodePath
		}
		return false, "", CodePath // relative references cannot be pinned to an allowed root
	}
	p := s
	if hasFileScheme {
		u, err := url.Parse(s)
		if err != nil {
			return false, "", CodePath
		}
		host := strings.ToLower(u.Hostname())
		if host != "" && host != "localhost" {
			return false, "", CodePath
		}
		p = u.Path
		if p == "" {
			return false, "", CodePath
		}
		if dec, err := url.PathUnescape(p); err == nil {
			p = dec
		}
	}
	if err := Hygiene(p); err != nil {
		return false, "", CodePath
	}
	if !ReportExtensions[strings.ToLower(path.Ext(p))] {
		return false, "", CodeType
	}
	return true, path.Clean(p), ""
}

// IsLocal reports whether raw is a supported local report reference.
func IsLocal(raw string) bool {
	local, _, code := Classify(raw)
	return local && code == ""
}

// Hygiene enforces path safety syntax without the extension allow-list.
func Hygiene(p string) error {
	if p == "" {
		return errors.New("path is empty")
	}
	if len(p) > 512 {
		return errors.New("path is too long")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return errors.New("path contains control characters")
		}
	}
	if strings.HasPrefix(p, "~") {
		return errors.New("home-relative paths are not allowed")
	}
	lower := strings.ToLower(p)
	for _, scheme := range []string{"http://", "https://", "javascript:", "data:"} {
		if strings.HasPrefix(lower, scheme) {
			return errors.New("local path must not carry a URL scheme")
		}
	}
	if strings.ContainsRune(p, '\\') {
		return errors.New("path must use forward slashes")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return errors.New("path traversal is not allowed")
		}
	}
	if !strings.HasPrefix(p, "/") {
		return errors.New("path must be absolute")
	}
	return nil
}

// IsHTTP reports a strict http(s) URL with a host.
func IsHTTP(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Hostname() != ""
}

// FixEnglish tells the caller how to repair a rejected report reference; it never includes a
// raw path, machine id or OS error.
func FixEnglish(code string) string {
	switch code {
	case CodePath:
		return "use an absolute .md, .markdown or .txt path strictly inside the manager scratch directory, the configured hub artifact root or the owner .scratch directory; symlinks cannot escape an allowed root"
	case CodeType:
		return "attach a Markdown or plain-text report (.md, .markdown, .txt), or pass a public http(s) preview URL"
	case CodeTooLarge:
		return "split or compress the report to at most 2 MiB, or pass a public http(s) preview URL"
	case CodeNotFound:
		return "create the report at that location, or pass a valid http(s) preview URL"
	case CodeUnreadable:
		return "make the report readable on the hub host, or pass a valid http(s) preview URL"
	default:
		return "pass an allowed local .md/.txt path or a valid http(s) report URL"
	}
}
