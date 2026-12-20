// Package inboxpolicy is the pure Inbox path/secret isolation rule engine extracted from the
// node root. It owns path normalization that preserves symlink-and-".." ordering, fail-closed
// candidate expansion, deny-pattern matching and glob validation, the tool-payload path
// collector, and the runtime permission decision orchestration.
//
// The node root supplies the Node-bound environment (home, symlink resolution, off-limits
// checks and the assembled secret/memory pattern lists) through Environment; this package
// never imports internal/node and declares //persona:layer library.
//
//persona:layer library
package inboxpolicy

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/shellcmd"
)

// TruncatedNoteRe matches the runtime's "command output truncated" marker appended to a note.
// A path-bearing note carrying this marker is untrustworthy and fails closed. The node root
// aliases its own historical variable to this canonical definition.
var TruncatedNoteRe = lazyre.New(`\n…（已截断，共 [0-9]+ 字节）$`)

// foldPath compares paths as macOS's default file system does: case-insensitively.
func foldPath(p string) string { return strings.ToLower(filepath.ToSlash(p)) }

// absPath makes a path absolute against the process working directory, spelling Windows short
// names out (longPath). It mirrors the node root's package-level absPath.
func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return localpath.LongPath(a)
	}
	return p
}

// PathKey compares paths as the file system does: exactly, except on Windows.
func PathKey(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

// DecodeFileURI decodes a file: URI. isFileURI reports whether raw was a file URI; bad reports
// a malformed or non-local URI that must fail closed.
func DecodeFileURI(raw string) (decoded string, isFileURI, bad bool) {
	if !strings.HasPrefix(strings.ToLower(raw), "file:") {
		return raw, false, false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", true, true
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", true, true
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if strings.TrimSpace(p) == "" {
		return "", true, true
	}
	return filepath.FromSlash(p), true, false
}

// JoinUncleaned concatenates baseCwd and rel WITHOUT calling filepath.Clean so symlink + ".."
// traversals (e.g. /tmp/link/../secret.key where /tmp/link -> ~/.persona/assistant) are
// evaluated against the filesystem before lexical ".." collapse.
func JoinUncleaned(baseCwd, rel string) string {
	if baseCwd == "" {
		return absPath(rel)
	}
	return strings.TrimRight(baseCwd, `/\`) + string(os.PathSeparator) + rel
}

// ExpandHomeUncleaned expands "~" and "~/..." (and `~\...` on Windows) against home without
// calling filepath.Join/filepath.Clean, preserving any symlink + ".." components so resolution
// follows symlinks before ".." climbs.
func ExpandHomeUncleaned(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || (filepath.Separator == '\\' && strings.HasPrefix(p, `~\`)) {
		return JoinUncleaned(home, p[2:])
	}
	return p
}

// LiteralTildePresent reports whether baseCwd contains a literal "~" entry (or cannot be
// safely checked), which could make a quoted "~/..." diverge between $HOME/... and <baseCwd>/~/....
func LiteralTildePresent(baseCwd string) bool {
	if strings.TrimSpace(baseCwd) == "" || !filepath.IsAbs(baseCwd) {
		return true
	}
	_, err := os.Lstat(JoinUncleaned(baseCwd, "~"))
	return !errors.Is(err, fs.ErrNotExist)
}

// UncleanedCandidates expands rawPath against home and baseCwd without trimming literal
// filename whitespace or collapsing symlink + ".." segments. Leading/trailing whitespace yields
// both the verbatim and trimmed variants; a literal "~" under baseCwd yields both $HOME and
// <baseCwd>/~ forms. A non-empty relative baseCwd fails closed (bad == true).
func UncleanedCandidates(rawPath, baseCwd, home string) ([]string, bool) {
	if rawPath == "" {
		return nil, false
	}
	variants := []string{rawPath}
	if trimmed := strings.TrimSpace(rawPath); trimmed != rawPath && trimmed != "" {
		variants = append(variants, trimmed)
	}
	var out []string
	add := func(cand string) {
		if cand != "" && !slices.Contains(out, cand) {
			out = append(out, cand)
		}
	}
	anyBad := false
	for _, v := range variants {
		if TruncatedNoteRe.MatchString(v) {
			anyBad = true
			continue
		}
		if decoded, isURI, bad := DecodeFileURI(v); isURI {
			if bad {
				anyBad = true
				continue
			}
			v = decoded
		}
		exp := ExpandHomeUncleaned(v, home)
		resolveBase := baseCwd
		if filepath.IsAbs(exp) {
			add(exp)
			if strings.HasPrefix(v, "~") {
				if resolveBase == "" {
					if wd, err := os.Getwd(); err == nil && filepath.IsAbs(wd) {
						resolveBase = wd
					} else {
						anyBad = true
						continue
					}
				} else if !filepath.IsAbs(resolveBase) {
					anyBad = true
					continue
				}
				if LiteralTildePresent(resolveBase) {
					add(JoinUncleaned(resolveBase, v))
				}
			}
			continue
		}
		if resolveBase == "" && !shellcmd.HostMisreads(exp) {
			if wd, err := os.Getwd(); err == nil && filepath.IsAbs(wd) {
				resolveBase = wd
			} else {
				anyBad = true
				continue
			}
		} else if !filepath.IsAbs(resolveBase) || shellcmd.HostMisreads(exp) { // Windows: /proc, /c/Users are not under it
			anyBad = true
			continue
		}
		add(JoinUncleaned(resolveBase, exp))
	}
	return out, anyBad
}

// SensitiveVirtualRoot flags the kernel virtual filesystems whose contents hand out secrets.
func SensitiveVirtualRoot(candidate string) bool {
	cand := foldPath(filepath.Clean(candidate))
	return cand == "/" || cand == "/proc" || strings.HasPrefix(cand, "/proc/") || cand == "/sys" || strings.HasPrefix(cand, "/sys/")
}

// PathIsAncestorOfPattern reports whether candidate is the deny pattern's directory or an
// ancestor of it (used for recursive search fail-closed).
func PathIsAncestorOfPattern(candidate, pattern string) bool {
	cand := foldPath(filepath.Clean(candidate))
	pat := strings.ToLower(strings.TrimSpace(filepath.ToSlash(pattern)))
	if cand == "" || pat == "" {
		return false
	}
	target := strings.TrimSuffix(pat, "/**")
	if target == "" {
		return false
	}
	if cand == "/" {
		return strings.HasPrefix(target, "/")
	}
	return target == cand || strings.HasPrefix(target, cand+"/")
}

// DenyPatternMatches reports whether candidate (cleaned, folded) matches a slash-normalized
// deny pattern: a "/**" directory tree, a same-directory glob, or an exact path.
func DenyPatternMatches(candidate, pattern string) bool {
	cand := foldPath(filepath.Clean(candidate))
	pat := strings.ToLower(strings.TrimSpace(filepath.ToSlash(pattern)))
	if cand == "" || pat == "" {
		return false
	}
	if strings.HasSuffix(pat, "/**") {
		dir := strings.TrimSuffix(pat, "/**")
		return cand == dir || strings.HasPrefix(cand, dir+"/")
	}
	if strings.Contains(pat, "*") {
		if path.Dir(cand) != path.Dir(pat) {
			return false
		}
		matched, err := path.Match(path.Base(pat), path.Base(cand))
		return err == nil && matched
	}
	return cand == pat
}

// PatternCheck validates a glob/pattern coming from a tool payload and returns its safe static
// prefix. A denied result means the pattern contains a traversal/class/brace trick that must
// fail closed rather than be honored.
func PatternCheck(pat string) (prefix string, denied bool) {
	if pat == "" {
		return "", false
	}
	trimmed := strings.TrimSpace(pat)
	if TruncatedNoteRe.MatchString(pat) || (trimmed != pat && TruncatedNoteRe.MatchString(trimmed)) {
		return "", true
	}
	norm := strings.ReplaceAll(pat, `\`, "/")
	// Reject any ".." path segment anywhere in a glob pattern (e.g. "../secret.key", "*/../../secret.key", "{../a,b}").
	for _, piece := range strings.FieldsFunc(norm, func(r rune) bool { return r == '/' || r == '{' || r == '}' || r == ',' }) {
		if piece == ".." || strings.TrimSpace(piece) == ".." {
			return "", true
		}
	}
	// Reject character classes [...] containing "/" or before a "/" that could match "." (e.g. "[.][.]/secret.key").
	for i := 0; i < len(norm); i++ {
		if norm[i] != '[' {
			continue
		}
		end := strings.IndexByte(norm[i+1:], ']')
		if end < 0 {
			if strings.ContainsAny(norm[i:], "./") {
				return "", true
			}
			break
		}
		body := norm[i+1 : i+1+end]
		after := norm[i+2+end:]
		if strings.Contains(body, "/") {
			return "", true
		}
		if strings.Contains(after, "/") && (strings.Contains(body, ".") || strings.HasPrefix(body, "^") || strings.HasPrefix(body, "!")) {
			return "", true
		}
		i = i + 1 + end
	}
	// Reject brace expansions {...} containing path separators, "~", or ".." (e.g. "{/Users/.../secret.key,*.md}"),
	// while preserving safe extension braces such as "**/*.{ts,tsx}".
	braceDepth := 0
	for i := 0; i < len(norm); i++ {
		switch norm[i] {
		case '{':
			braceDepth++
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
		default:
			if braceDepth > 0 {
				if norm[i] == '/' || norm[i] == '~' || (norm[i] == '.' && i+1 < len(norm) && norm[i+1] == '.') {
					return "", true
				}
			}
		}
	}
	if braceDepth > 0 && (strings.ContainsAny(norm, "/~") || strings.Contains(norm, "..")) {
		return "", true
	}
	trimmedNorm := strings.TrimSpace(norm)
	if !strings.ContainsAny(norm, "/") && !strings.HasPrefix(norm, "~") && !strings.HasPrefix(trimmedNorm, "~") &&
		!strings.HasPrefix(strings.ToLower(pat), "file:") && !strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		return "", false
	}
	if idx := strings.IndexAny(pat, "*?[{"); idx >= 0 {
		head := pat[:idx]
		if slash := strings.LastIndexAny(head, `/\`); slash >= 0 {
			head = head[:slash+1]
		} else if strings.TrimSpace(head) == "~" {
			return head, false
		} else {
			return "", false
		}
		return head, false
	}
	return pat, false
}

// OriginalAndResolved includes a missing path's physical form too: EvalSymlinks resolves its
// deepest existing parent and the missing suffix is then restored. This does not read the
// path's contents.
func OriginalAndResolved(path string) []string {
	path = filepath.Clean(path)
	paths := []string{path}
	current, suffix := path, []string{}
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			if resolved != path {
				paths = append(paths, resolved)
			}
			return paths
		}
		parent := filepath.Dir(current)
		if parent == current {
			return paths
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

// ReadDenyRule renders a Claude Code Read deny rule for a path, adding "/**" for directories.
func ReadDenyRule(path string, directory bool) string {
	if path == "" {
		return ""
	}
	path = filepath.ToSlash(filepath.Clean(path))
	if path[0] != '/' {
		path = "/" + path // a Windows drive path
	}
	if directory {
		path += "/**"
	}
	return "Read(/" + path + ")"
}
