package herdr

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/osproc"
)

// WorktreesDir is the directory herdr puts Git worktree checkouts under (`<dir>/<repo>/<branch-slug>`): the
// `[worktrees] directory` of the config file herdr reads (osproc.HerdrConfigValue), else ~/.herdr/worktrees. A relative value is
// taken from home. home is the user's home directory.
func WorktreesDir(home string) string {
	dir := osproc.HerdrConfigValue(home, "worktrees", "directory")
	if dir == "" {
		dir = "~/.herdr/worktrees"
	}
	return expandHome(home, dir)
}

// TerminalDefaultShell is `[terminal] default_shell` in the config file herdr reads (osproc.HerdrConfigValue). An
// unreadable file, a missing key or a value its small TOML reader cannot parse is no answer: the caller uses herdr's
// default shell.
func TerminalDefaultShell(home string) string {
	return osproc.HerdrConfigValue(home, "terminal", "default_shell")
}

func expandHome(home, p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return filepath.Join(home, p)
	}
	return filepath.Clean(p)
}

// WorktreeSlug is how herdr turns a branch name into the directory name of its checkout: lower case, every run of
// characters other than ASCII letters and digits one "-", none at either end ("Feat/A_b.c" is "feat-a-b-c").
func WorktreeSlug(branch string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(branch) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	return b.String()
}

// WorktreeDirName is the folder of a branch's checkout in a worktrees directory: its slug, as the dialog names it, plus
// a short hash of the whole name (four bytes, eight hex digits) when the slug drops non-ASCII letters or digits or is
// empty. Otherwise "修复登录" would be "" (the checkouts directory itself) and "fix/登录", "fix/注册" both "fix"
// (#5775). Branches that differ only in case share a folder; that is a pre-existing constraint of WorktreeSlug.
func WorktreeDirName(branch string) string {
	slug := WorktreeSlug(branch)
	if slug != "" && !hasNonASCIIWord(branch) {
		return slug
	}
	sum := sha256.Sum256([]byte(branch))
	if slug == "" {
		slug = "worktree"
	}
	return slug + "-" + hex.EncodeToString(sum[:4])
}

// hasNonASCIIWord: s has a letter or digit the slug drops.
func hasNonASCIIWord(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return true
		}
	}
	return false
}
