package dispatchmatch

import (
	"path"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// IssueRefs are the issue / PR numbers s names: #123, issues/123, pull/123 (three digits or more: not a list's #1).
func IssueRefs(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		var rest string
		switch {
		case s[i] == '#':
			rest = s[i+1:]
		case strings.HasPrefix(s[i:], "issues/"):
			rest = s[i+len("issues/"):]
		case strings.HasPrefix(s[i:], "pull/"):
			rest = s[i+len("pull/"):]
		default:
			continue
		}
		n := 0
		for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
			n++
		}
		if n >= 3 && n <= 7 {
			ref := "#" + rest[:n]
			if !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}

func SharedRef(a, b []string) string {
	for _, x := range a {
		if slices.Contains(b, x) {
			return x
		}
	}
	return ""
}

// DirsOverlap: one directory is the other or inside it.
func DirsOverlap(a, b string) bool {
	a, b = strings.TrimRight(a, "/"), strings.TrimRight(b, "/")
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// TitleSimilarity is how alike two short titles are: the Dice coefficient of their character textfmt.Bigrams (spaces and
// punctuation dropped, letters folded), 0 to 1.
func TitleSimilarity(a, b string) float64 {
	ga, gb := textfmt.Bigrams(a), textfmt.Bigrams(b)
	if len(ga) == 0 || len(gb) == 0 {
		return 0
	}
	common := 0
	left := map[string]int{}
	for _, g := range gb {
		left[g]++
	}
	for _, g := range ga {
		if left[g] > 0 {
			left[g]--
			common++
		}
	}
	return 2 * float64(common) / float64(len(ga)+len(gb))
}

// A host directory holds a whole machine's worth of unrelated work rather than one project: the home, "/", the
// temporary directories. A task started there shares a launch point with every other job on that machine, not a
// checkout, so two maintenance jobs in ~ are no more alike than any two jobs on the machine, and ~ is not the project
// of every repository below it. The duplicate, reuse and overlap checks therefore never count a host directory as a
// shared working directory; a repository or any other folder keeps that signal as before.

// HostDir is whether dir, on a machine whose home is home (real: the same with its links followed; either may be
// unknown), is a host directory: the home itself (also written "~"), "/", /home, /Users, /root, /tmp, /var/tmp, a
// directory right under /home or /Users (a home when the machine's is unknown), a Windows drive's or share's root,
// C:\Users and a directory right under it.
func HostDir(dir, home, real string) bool {
	dir = strings.TrimSpace(dir)
	switch dir {
	case "":
		return false
	case "~", "~/", `~\`:
		return true
	}
	if !proto.NodeAbs(dir) {
		return false
	}
	key := proto.NodeKey(dir)
	for _, h := range []string{home, real} {
		if h = strings.TrimSpace(h); proto.NodeAbs(h) && key == proto.NodeKey(h) {
			return true
		}
	}
	if proto.WindowsPath(key) {
		// The key is upper-case: C:\, C:\USERS, C:\USERS\ME; \\SERVER\SHARE.
		if share, ok := strings.CutPrefix(key, `\\`); ok {
			return strings.Count(share, `\`) == 1
		}
		parts := strings.FieldsFunc(key[len(`C:\`):], func(r rune) bool { return r == '\\' })
		return len(parts) == 0 || parts[0] == "USERS" && len(parts) <= 2
	}
	switch key {
	case "/", "/home", "/Users", "/root", "/tmp", "/var/tmp":
		return true
	}
	parent := path.Dir(key)
	return parent == "/home" || parent == "/Users"
}
