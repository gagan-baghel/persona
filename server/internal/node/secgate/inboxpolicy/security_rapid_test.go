package inboxpolicy_test

import (
	"encoding/json"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/node/secgate/inboxpolicy"
	"pgregory.net/rapid"
)

// cleanResolver is a hermetic symlink stand-in: it collapses lexical ".." exactly like the
// deepest-existing-ancestor resolution the node engine performs for these spellings.
func cleanResolver(p string) (string, error) { return filepath.Clean(p), nil }

func secretEngine() *inboxpolicy.Engine {
	return inboxpolicy.NewEngine(
		inboxpolicy.WithHome("/home/tester"),
		inboxpolicy.WithResolver(cleanResolver),
		inboxpolicy.WithOffLimits(func(string) error { return nil }),
		inboxpolicy.WithSecretPatterns(func() []string {
			return []string{"/secretroot/**", "/home/tester/.persona/secret.key"}
		}),
		inboxpolicy.WithAgyRoots(func() []string { return nil }),
	)
}

// TestRapidSecretPathDeniedAcrossTraversalSpellings is the anti-traversal invariant: every
// spelling whose lexical target resolves inside a denied secret root must be refused, regardless
// of inserted "." / ".." / duplicate separators.
func TestRapidSecretPathDeniedAcrossTraversalSpellings(t *testing.T) {
	e := secretEngine()
	rapid.Check(t, func(rt *rapid.T) {
		segments := rapid.SliceOfN(rapid.IntRange(1, 4), 1, 4).Draw(rt, "depth")
		parts := make([]string, 0, len(segments))
		for range segments {
			parts = append(parts, rapid.StringMatching(`[a-z]{1,6}`).Draw(rt, "seg"))
		}
		target := "/secretroot/" + strings.Join(parts, "/")
		// Wrap the target in a traversal that still collapses back into the secret root.
		mode := rapid.IntRange(0, 3).Draw(rt, "mode")
		var raw string
		switch mode {
		case 0:
			raw = target
		case 1:
			raw = "/secretroot/sub/../" + strings.TrimPrefix(target, "/secretroot/")
		case 2:
			raw = "/secretroot/./" + strings.ReplaceAll(strings.TrimPrefix(target, "/secretroot/"), "/", "/./")
		case 3:
			raw = "/outside/../secretroot/" + strings.TrimPrefix(target, "/secretroot/")
		}
		if !e.SecretPathDeniedFor(inboxpolicy.OwnSteps{}, raw, "", false) {
			rt.Fatalf("secret target not denied for traversal spelling %q (clean %q)", raw, filepath.Clean(raw))
		}
	})
}

// TestRapidTraversalThatEscapesSecretRootIsNotDenied pins the other direction: a ".." that
// actually climbs out of the secret root must not be falsely treated as inside it (the guard
// evaluates the collapsed target, not a naive prefix).
func TestRapidTraversalThatEscapesSecretRootIsNotDenied(t *testing.T) {
	e := secretEngine()
	rapid.Check(t, func(rt *rapid.T) {
		name := rapid.StringMatching(`[a-z]{1,8}`).Draw(rt, "name")
		raw := "/secretroot/../outside/" + name
		if e.SecretPathDeniedFor(inboxpolicy.OwnSteps{}, raw, "", false) {
			rt.Fatalf("escaping path %q (clean %q) was denied by the /secretroot rule", raw, filepath.Clean(raw))
		}
	})
}

// TestRapidExactSecretFileDeniedEveryCandidateForm covers the exact secret.key rule across
// written, trimmed and file-URI-ish spellings the candidate expander produces.
func TestRapidExactSecretFileDeniedEveryCandidateForm(t *testing.T) {
	e := secretEngine()
	forms := []string{
		"/home/tester/.persona/secret.key",
		"/home/tester/.persona/./secret.key",
		"/home/tester/.persona/sub/../secret.key",
		"/home/tester/../tester/.persona/secret.key",
		"file:///home/tester/.persona/secret.key",
	}
	rapid.Check(t, func(rt *rapid.T) {
		raw := rapid.SampledFrom(forms).Draw(rt, "form")
		if !e.SecretPathDeniedFor(inboxpolicy.OwnSteps{}, raw, "", false) {
			rt.Fatalf("exact secret file not denied for %q", raw)
		}
	})
}

// TestRapidSharedMemoryMatrix is the read-only/shared-memory permission matrix: non-Bash file
// tools touching a shared-memory directory are denied for any traversal spelling, Bash is left
// to the command gate, and paths outside the memory roots are allowed.
func TestRapidSharedMemoryMatrix(t *testing.T) {
	e := inboxpolicy.NewEngine(
		inboxpolicy.WithHome("/home/tester"),
		inboxpolicy.WithResolver(cleanResolver),
		inboxpolicy.WithMemoryPatterns(func(...string) []string {
			return []string{"/home/tester/.persona/assistant/memory/**", "/work/proj/.memory/**"}
		}),
	)
	rapid.Check(t, func(rt *rapid.T) {
		underMemory := rapid.Bool().Draw(rt, "underMemory")
		tool := rapid.SampledFrom([]string{"Write", "Edit", "MultiEdit", "NotebookEdit", "Read", "grep"}).Draw(rt, "tool")
		var rawPath string
		if underMemory {
			seg := rapid.StringMatching(`[a-z_]{1,8}\.md`).Draw(rt, "file")
			rawPath = rapid.SampledFrom([]string{
				"/home/tester/.persona/assistant/memory/" + seg,
				"/home/tester/.persona/assistant/memory/sub/../" + seg,
				"/work/proj/.memory/" + seg,
				"/work/proj/.memory/x/../../.memory/" + seg,
			}).Draw(rt, "spelling")
		} else {
			rawPath = "/work/proj/src/" + rapid.StringMatching(`[a-z]{1,8}\.go`).Draw(rt, "file")
		}
		payload, _ := json.Marshal(map[string]string{"file_path": rawPath})
		got := e.RuntimePermissionMemoryDenied(tool, payload, "/work/proj", "")
		want := underMemory
		if got != want {
			rt.Fatalf("memory matrix tool=%s path=%q: denied=%v want %v", tool, rawPath, got, want)
		}
	})
}

// TestRapidBashNeverMemoryDeniedByPathGuard keeps the boundary: Bash/run_command is owned by
// the command gate and must never be short-circuited by the memory path guard.
func TestRapidBashNeverMemoryDeniedByPathGuard(t *testing.T) {
	e := inboxpolicy.NewEngine(
		inboxpolicy.WithHome("/home/tester"),
		inboxpolicy.WithResolver(cleanResolver),
		inboxpolicy.WithMemoryPatterns(func(...string) []string {
			return []string{"/home/tester/.persona/assistant/memory/**"}
		}),
	)
	rapid.Check(t, func(rt *rapid.T) {
		tool := rapid.SampledFrom([]string{"bash", "Bash", "run_command"}).Draw(rt, "tool")
		payload, _ := json.Marshal(map[string]string{"command": "cat /home/tester/.persona/assistant/memory/MEMORY.md"})
		if e.RuntimePermissionMemoryDenied(tool, payload, "", "") {
			rt.Fatalf("bash tool %q must not be denied by the memory path guard", tool)
		}
	})
}

// TestRapidPatternCheckRejectsTraversalAndClassTricks is the glob validation invariant: any
// pattern carrying a ".." segment or a class/brace separator trick is refused.
func TestRapidPatternCheckRejectsTraversalAndClassTricks(t *testing.T) {
	attacks := []string{
		"../secret.key",
		"a/../../secret.key",
		"*/../../secret.key",
		"{../a,b}",
		"[.][.]/secret.key",
		"[./]secret",
		"{/etc/passwd,*.md}",
		"a/{b/../c}",
	}
	rapid.Check(t, func(rt *rapid.T) {
		base := rapid.SampledFrom(attacks).Draw(rt, "attack")
		// Embed the attack in a benign-looking wrapper; validation must still refuse it.
		pat := rapid.SampledFrom([]string{base, "src/" + base, "**/" + base, base + "/*.log"}).Draw(rt, "wrap")
		if _, denied := inboxpolicy.PatternCheck(pat); !denied {
			rt.Fatalf("malicious pattern %q was accepted", pat)
		}
	})
}

// TestRapidPatternCheckAcceptsSafeGlobs ensures ordinary extension/directory globs keep working.
func TestRapidPatternCheckAcceptsSafeGlobs(t *testing.T) {
	safe := []string{"**/*.ts", "src/**/*.go", "*.log", "build/out.txt", "docs/*.md", "**/*.{ts,tsx}", "data/*"}
	rapid.Check(t, func(rt *rapid.T) {
		pat := rapid.SampledFrom(safe).Draw(rt, "pat")
		if _, denied := inboxpolicy.PatternCheck(pat); denied {
			rt.Fatalf("safe glob %q was denied", pat)
		}
	})
}

// TestRapidDenyPatternMatchesTreeSemantics pins the /** directory-tree matching across generated
// descendants and sibling look-alikes.
func TestRapidDenyPatternMatchesTreeSemantics(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		root := "/data/secret"
		seg := rapid.StringMatching(`[a-z0-9_]{1,8}`).Draw(rt, "seg")
		descendant := path.Join(root, seg, "file.txt")
		if !inboxpolicy.DenyPatternMatches(descendant, root+"/**") {
			rt.Fatalf("descendant %q must match %s/**", descendant, root)
		}
		if !inboxpolicy.DenyPatternMatches(root, root+"/**") {
			rt.Fatalf("directory itself %q must match %s/**", root, root)
		}
		sibling := "/data/secret-backup/" + seg
		if inboxpolicy.DenyPatternMatches(sibling, root+"/**") {
			rt.Fatalf("sibling %q must not match %s/** (prefix boundary)", sibling, root)
		}
	})
}
