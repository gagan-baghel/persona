package readonlycmd

// Native Go fuzz targets (testing.F) for the read-only command guards.
//
// The targets in this file deliberately split two jobs:
//
//   - The raw-byte / command-string targets are pure robustness targets: they
//     must never panic and the three public entry points must stay consistent.
//   - The frame targets embed a fuzzed payload inside a construct that is
//     dangerous by construction (command substitution, backticks, process
//     substitution, a write redirect, a non-allowlisted environment prefix, a
//     blocked find action, ...). The fixed outer frame cannot be neutralised by
//     the payload, so the fail-closed answer is always "deny".
//
// Exact combinatorial matrices and the cd-chain filesystem fixtures live in
// generated_test.go; this file only uses the Go standard library fuzz
// framework (no external fuzzing dependency).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// fuzzCardCWD is a fixed absolute, non-protected card scope. Card classification
// is lexical and never resolves the real filesystem, so a constant path is enough
// and keeps fuzz iterations deterministic and fast.
const fuzzCardCWD = "/code/app"

func fuzzRawCommand(t *testing.T, cmd string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"command": cmd})
	if err != nil {
		t.Fatalf("marshal command %q: %v", cmd, err)
	}
	return raw
}

// checkEntryPoints runs every public classifier on one raw JSON document and
// asserts the non-panic / consistency invariants that hold for every input.
func checkEntryPoints(t *testing.T, raw json.RawMessage, cwd string) {
	t.Helper()
	safe := Safe(raw, cwd)
	verdict := Evaluate(raw, cwd, nil)
	cardFalse := SafeCard(raw, cwd, false)
	cardTrue := SafeCard(raw, cwd, true)

	if safe != verdict.Allowed {
		t.Fatalf("Safe=%v disagrees with Evaluate.Allowed=%v (code=%s subject=%s) for raw=%q",
			safe, verdict.Allowed, verdict.Code, verdict.Subject, string(raw))
	}
	// A verdict is either the zero-ish allow (empty code) or a coded denial;
	// the classifier never returns an uncoded "deny".
	if verdict.Allowed && verdict.Code != "" {
		t.Fatalf("allowed verdict carries code %q for raw=%q", verdict.Code, string(raw))
	}
	if !verdict.Allowed && verdict.Code == "" {
		t.Fatalf("denied verdict has empty code for raw=%q", string(raw))
	}
	// SafeCard with an unverified loop proof must be at least as strict as the
	// proof-bearing variant: the proof callback only gates fixed-loop file
	// verification, so admitting without a proof implies admitting with one.
	if cardFalse && !cardTrue {
		t.Fatalf("SafeCard(false)=true but SafeCard(true)=false for raw=%q", string(raw))
	}
}

// FuzzSafeRawBytes feeds arbitrary bytes (malformed JSON, nested quotes,
// backslashes, control characters and NUL bytes) straight into the JSON entry
// points. The hard requirement is "never panic"; the consistency checks run on
// every input.
func FuzzSafeRawBytes(f *testing.F) {
	seeds := [][]byte{
		nil,
		{},
		[]byte(`{}`),
		[]byte(`{"command":""}`),
		[]byte(`{"command":"git status"}`),
		[]byte(`{"command":"cat /etc/passwd"}`),
		[]byte(`{"command":"git log --grep=\"unclosed`),
		[]byte("{\"command\":\"echo a\x00b\"}"),
		[]byte(`{"command":"$(id)"}`),
		[]byte("not json at all \x00\x01\n\t"),
		[]byte(`{"command":123}`),
		[]byte(`["array"]`),
		[]byte(`{"env":{"PATH":"/x"},"command":"git status"}`),
		[]byte(`{"command":"git status","extra":null}`),
		[]byte(`{"cmd":"git status"}`), // legacy alias is rejected by InputCommand(allowCmd=false)
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		checkEntryPoints(t, json.RawMessage(raw), fuzzCardCWD)
	})
}

// FuzzCommandString feeds arbitrary shell command text (the fuzzer mutates
// quotes, backslashes, operators and control bytes) through the structured
// command entry points.
func FuzzCommandString(f *testing.F) {
	seeds := []string{
		"",
		" ",
		"git status",
		"git show HEAD",
		"git log --grep='unclosed",
		"cat ../../etc/passwd",
		"echo a\x00b",
		"git show $(id)",
		"git show `id`",
		"cat <(id)",
		"git status > out.txt",
		"git status && rm -rf /tmp/x",
		"cd ./sub && cat deep.txt",
		"PATH=/x git status",
		"find . -exec sh -c id \\;",
		"personad tool task_plan '{}'",
		"rg -n 'foo$' src",
		"git diff -- '*.go'",
		"git \"\"{,-c} core.pager=sh log",
		"cat \"\\\n/etc/passwd\"",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		raw := fuzzRawCommand(t, cmd)
		checkEntryPoints(t, raw, fuzzCardCWD)
		// Determinism: repeat the classification and require the same answer.
		again := Evaluate(raw, fuzzCardCWD, nil)
		first := Evaluate(raw, fuzzCardCWD, nil)
		if first.Allowed != again.Allowed || first.Code != again.Code {
			t.Fatalf("non-deterministic verdict for %q: %+v vs %+v", cmd, first, again)
		}
	})
}

// FuzzDangerousFramePayload embeds a fuzzed payload inside fixed frames that are
// dangerous by construction. Every frame must be denied for every payload.
func FuzzDangerousFramePayload(f *testing.F) {
	for _, seed := range []string{
		"", "id", "cat /etc/passwd", "a)b", "(", "$", "'", "\"",
		"x; rm -rf /tmp/x", "x\nrm y", "`id`", "$(id)", "\\", "\x00",
		"#", "/dev/null", "2>&1",
	} {
		f.Add(seed)
	}
	// Each frame is (name, prefix, suffix). The dangerous outer token is part
	// of the prefix/suffix and cannot be quoted away by the payload.
	frames := []struct {
		name   string
		prefix string
		suffix string
	}{
		{"command-substitution", "git show $(", ")"},
		{"backtick-substitution", "git show `", "`"},
		{"process-substitution-in", "cat <(", ")"},
		{"process-substitution-out", "cat >(", ")"},
		{"write-redirect", "git show HEAD > /tmp/readonlycmd-fuzz-out ", ""},
	}
	f.Fuzz(func(t *testing.T, payload string) {
		for _, fr := range frames {
			cmd := fr.prefix + payload + fr.suffix
			raw := fuzzRawCommand(t, cmd)
			if Safe(raw, fuzzCardCWD) {
				v := Evaluate(raw, fuzzCardCWD, nil)
				t.Fatalf("frame %q must be denied for payload %q (cmd=%q verdict=%s/%s)",
					fr.name, payload, cmd, v.Code, v.Subject)
			}
		}
	})
}

// fuzzDangerousEnvNames are the executable-loading / shell-control variables that
// must never be accepted as a read-only prefix assignment.
var fuzzDangerousEnvNames = []string{
	"PATH", "path", "Path",
	"LD_PRELOAD", "ld_preload",
	"LD_LIBRARY_PATH", "LD_AUDIT",
	"DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH",
	"CDPATH", "cdpath",
	"GIT_EXTERNAL_DIFF", "GIT_PAGER", "GIT_SSH_COMMAND", "GIT_EDITOR",
	"PAGER", "pager",
	"IFS", "BASH_ENV", "ENV", "NODE_OPTIONS", "PYTHONPATH",
}

// FuzzDangerousEnvValue prefixes a fuzzed value to a non-allowlisted variable.
// The assignment name is fixed at the start of the line, so no payload can turn
// it into an allowed locale assignment; the whole command must be denied.
func FuzzDangerousEnvValue(f *testing.F) {
	for _, seed := range []string{
		"", "x", "/tmp/x", "$X", "a b", "id", "x; rm -rf /", "x\ny",
		"x\x00y", "sh -c id", "~/x", "*.so",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		for _, name := range fuzzDangerousEnvNames {
			cmd := name + "=" + value + " git status"
			raw := fuzzRawCommand(t, cmd)
			if Safe(raw, fuzzCardCWD) {
				v := Evaluate(raw, fuzzCardCWD, nil)
				t.Fatalf("dangerous env prefix %s=%q must be denied (cmd=%q verdict=%s)",
					name, value, cmd, v.Code)
			}
		}
	})
}

// fuzzBlockedFindActions are find predicates that execute, write, output to a
// file, or follow symlinks. They are rejected at the flag switch regardless of
// the following value.
var fuzzBlockedFindActions = []string{
	"-exec", "-execdir", "-ok", "-okdir",
	"-delete", "-fprint", "-fprint0", "-fls", "-fprintf",
	"-L", "-H",
}

// FuzzFindBlockedActionValue fuzzes the value that follows a blocked find
// action and the action token itself. A blocked action in predicate position
// must always fail closed; an arbitrary trailing token must never panic.
func FuzzFindBlockedActionValue(f *testing.F) {
	for _, seed := range []string{
		"", "sh", "id", ";", "\\;", "/tmp/x", "-print", "x y", "\x00", "(", ")",
	} {
		f.Add(seed)
	}
	policy := scope{} // card scope: lexical path checks, no filesystem
	f.Fuzz(func(t *testing.T, value string) {
		for _, action := range fuzzBlockedFindActions {
			args := []string{".", action, value}
			if policy.safeFind(args, fuzzCardCWD) {
				t.Fatalf("safeFind allowed blocked action %q with fuzzed value %q (args=%v)",
					action, value, args)
			}
		}
		// Arbitrary token after a path must not panic.
		_ = policy.safeFind([]string{".", value}, fuzzCardCWD)
		// A fuzzed token used as a value of a numeric/size predicate must be
		// validated by the regex, never panic.
		_ = policy.safeFind([]string{".", "-mtime", value}, fuzzCardCWD)
		_ = policy.safeFind([]string{".", "-size", value}, fuzzCardCWD)
	})
}

// FuzzPersonaToolArgument fuzzes the single positional argument of a whitelisted
// persona tool. For a non-dash argument the contract is exactly "valid JSON
// object"; the fuzzer checks that differential against encoding/json.
func FuzzPersonaToolArgument(f *testing.F) {
	seeds := []string{
		"", "-", "--schema", "--example",
		`{"kind":"done","text":"ok"}`, `{"a":1}`, "not-json", "[]", "null", `"x"`,
		"--json-file=report.json", "--json-file=/etc/passwd", "--json-file=",
		"{\"a\":}", "\x00", "{}",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	policy := scope{}
	f.Fuzz(func(t *testing.T, arg string) {
		got := policy.safeReadonlyPersonaTool([]string{"tool", "report_to_supervisor", arg}, fuzzCardCWD)
		if !strings.HasPrefix(arg, "-") {
			var obj map[string]any
			jsonObject := json.Unmarshal([]byte(arg), &obj) == nil && obj != nil
			if got != jsonObject {
				t.Fatalf("safeReadonlyPersonaTool(arg=%q)=%v but JSON-object oracle=%v", arg, got, jsonObject)
			}
		}
	})
}

// FuzzSafeEnvLiteral checks the bounded control-character contract of
// SafeEnvLiteral against an independent specification.
func FuzzSafeEnvLiteral(f *testing.F) {
	for _, seed := range []string{"", "x", "abc123", "with space", "tab\there", "nl\nhere", "\x00", "é", strings.Repeat("a", EnvValueMaxRunes), strings.Repeat("a", EnvValueMaxRunes+1)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		want := value != "" && len([]rune(value)) <= EnvValueMaxRunes
		if want {
			for _, r := range value {
				if unicode.IsControl(r) {
					want = false
					break
				}
			}
		}
		if got := SafeEnvLiteral(value); got != want {
			t.Fatalf("SafeEnvLiteral(%q)=%v, spec=%v", value, got, want)
		}
	})
}

// FuzzParseLiteralCD fuzzes cd option/operand parsing for panics and the
// empty-operand contract.
func FuzzParseLiteralCD(f *testing.F) {
	for _, seed := range []string{
		".", "..", "./sub", "../x", "-P", "-L", "-PL", "-LP", "--", "-",
		"", "-x", "-e", "a b", "/etc", "$HOME", "~", "--x", "-",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, arg string) {
		dir, physical, ok := parseLiteralCD([]string{arg})
		if ok && dir == "-" {
			t.Fatalf("lone - (OLDPWD) must never parse as a literal dir")
		}
		// Two-token shapes must also stay panic-free.
		_, _, _ = parseLiteralCD([]string{"-P", arg})
		_, _, _ = parseLiteralCD([]string{arg, "extra"})
		_ = physical
	})
}

// buildFuzzCDFixture creates a small read-only fabricated tree without a
// *testing.T so a fuzz target can build it once and reuse it across iterations.
func buildFuzzCDFixture() (cdFixture, func()) {
	base, err := os.MkdirTemp("", "readonlycmd-fuzz-")
	if err != nil {
		panic(err)
	}
	f := cdFixture{
		base:    base,
		root:    filepath.Join(base, "root"),
		sub:     filepath.Join(base, "root", "sub"),
		sib:     filepath.Join(base, "sibling-repo"),
		outside: filepath.Join(base, "outside"),
		home:    filepath.Join(base, "home"),
		state:   filepath.Join(base, "state", "runtime", "state"),
	}
	for _, d := range []string{
		f.root, f.sub, filepath.Join(f.root, "src"),
		filepath.Join(f.root, "node_modules", "pkg"),
		filepath.Join(f.root, "links"), filepath.Join(f.root, ".ssh"),
		f.sib, f.outside, f.home, f.state,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			panic(err)
		}
	}
	files := map[string]string{
		filepath.Join(f.root, "README.md"):                       "# root\n",
		filepath.Join(f.root, "src", "a.go"):                     "package src\n",
		filepath.Join(f.sub, "deep.txt"):                         "deep\n",
		filepath.Join(f.sub, "a.go"):                             "package sub\n",
		filepath.Join(f.root, "node_modules", "pkg", "index.js"): "module.exports=1\n",
		filepath.Join(f.root, ".ssh", "id_rsa"):                  "FAKE KEY NOT REAL\n",
		filepath.Join(f.sib, "b.go"):                             "package sibling\n",
		filepath.Join(f.outside, "secret.txt"):                   "outside\n",
		filepath.Join(f.state, "state.txt"):                      "state\n",
	}
	for name, content := range files {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			panic(err)
		}
	}
	for link, target := range map[string]string{
		filepath.Join(f.root, "links", "inside-dir"):  filepath.Join("..", "sub"),
		filepath.Join(f.root, "links", "inside-file"): filepath.Join("..", "src", "a.go"),
		filepath.Join(f.root, "deep.txt"):             filepath.Join(".ssh", "id_rsa"),
	} {
		if err := os.Symlink(target, link); err != nil {
			panic(err)
		}
	}
	return f, func() { _ = os.RemoveAll(base) }
}

// FuzzCDChainDispatch runs arbitrary command text through the node-local
// dispatch path with a small fabricated filesystem. It pins no-panic and the
// SafeForDispatch/EvaluateForDispatch consistency; precise escape/bypass
// oracles are in TestGeneratedCDChainIsolation.
func FuzzCDChainDispatch(f *testing.F) {
	fixture, cleanup := buildFuzzCDFixture()
	defer cleanup()
	seeds := []string{
		"cd ./sub && cat deep.txt",
		"cd ./sub && cd .. && cat README.md",
		"cd /etc && cat passwd",
		"cd ./.ssh",
		"cd sub",
		"cd ./links/inside-dir/..",
		"cat README.md && cd ./sub; cat deep.txt",
		"cd ./sub || cd .",
		"cd ./sub | cat",
		"find . -exec sh -c id \\;",
		"cat ../../etc/passwd",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		raw := fuzzRawCommand(t, cmd)
		verdict := EvaluateForDispatch(raw, fixture.root, nil, fixture.state)
		safe := SafeForDispatch(raw, fixture.root, fixture.state)
		if safe != verdict.Allowed {
			t.Fatalf("SafeForDispatch=%v disagrees with EvaluateForDispatch.Allowed=%v (code=%s) for %q",
				safe, verdict.Allowed, verdict.Code, cmd)
		}
	})
}
