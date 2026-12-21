package readonlycmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"mvdan.cc/sh/v3/syntax"
)

func envGate() proto.CommandGate {
	return proto.CommandGate{
		Command:    "ex",
		BaseEnv:    "EXAMPLE_BASE",
		Secret:     []string{"EXAMPLE_TOKEN", "EXAMPLE_SHARED"},
		AllowedEnv: []string{"EXAMPLE_ACCOUNT", "EX_TIMEOUT", "EXAMPLE_SHARED"},
	}
}

// dangerous mirrors the node root's executable-loading / shell-managed classifier
// for the pure policy test; the production caller injects its authoritative one.
func dangerous(name string) bool {
	switch name {
	case "PATH", "IFS", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES",
		"NODE_OPTIONS", "PYTHONPATH", "BASH_ENV", "ENV":
		return true
	}
	return strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_")
}

func secretDenied(home string) func(string, string) bool {
	return func(raw, _ string) bool {
		return raw == filepath.ToSlash(filepath.Join(home, ".ssh", "id_rsa")) ||
			strings.Contains(raw, ".ssh/id_rsa")
	}
}

func prefixAssigns(t *testing.T, command string) []*syntax.Assign {
	t.Helper()
	tree, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		t.Fatalf("parse %q: %v", command, err)
	}
	var assigns []*syntax.Assign
	syntax.Walk(tree, func(n syntax.Node) bool {
		if c, ok := n.(*syntax.CallExpr); ok && len(c.Args) > 0 {
			assigns = append(assigns, c.Assigns...)
			return false
		}
		return true
	})
	return assigns
}

func TestGateAssignsAllowed(t *testing.T) {
	home := t.TempDir()
	guard := NewEnvGuard(dangerous, secretDenied(home))

	allowed := []string{
		"EXAMPLE_ACCOUNT=2 ex GET /messages/123",
		"EX_TIMEOUT=15 ex GET '/documents/read?url=https://example.invalid/doc'",
		"EX_TIMEOUT=10 EXAMPLE_ACCOUNT=3 ex GET /messages/123",
		"EXAMPLE_ACCOUNT='2' ex GET /messages/123",
	}
	for _, cmd := range allowed {
		if !GateAssignsAllowed(prefixAssigns(t, cmd), envGate(), "", guard) {
			t.Fatalf("expected allowed: %q", cmd)
		}
	}

	denied := []struct {
		name string
		cmd  string
	}{
		{"undeclared variable", "FOO=bar ex GET /messages/123"},
		// AllowedEnv matches exact case, mirroring larkgate_parse.go: a lowercase
		// spelling is a different variable and must not inherit the declaration.
		{"lowercase declared name is not exact match", "example_account=2 ex GET /messages/123"},
		{"path override", "PATH=/tmp ex GET /messages/123"},
		{"lowercase path still dangerous via upper normalization", "path=/tmp ex GET /messages/123"},
		{"ld preload", "LD_PRELOAD=/tmp/x.so ex GET /messages/123"},
		{"dyld insert", "DYLD_INSERT_LIBRARIES=/tmp/x.dylib ex GET /messages/123"},
		{"shell managed ifs", "IFS=x ex GET /messages/123"},
		{"secret token only declared secret", "EXAMPLE_TOKEN=secret ex GET /messages/123"},
		{"secret also in allowed list wins", "EXAMPLE_SHARED=leak ex GET /messages/123"},
		{"dynamic variable value", "EXAMPLE_ACCOUNT=$X ex GET /messages/123"},
		{"command substitution", "EXAMPLE_ACCOUNT=$(id) ex GET /messages/123"},
		{"backtick substitution", "EXAMPLE_ACCOUNT=`id` ex GET /messages/123"},
		{"append assignment", "EXAMPLE_ACCOUNT+=2 ex GET /messages/123"},
		{"empty value", "EXAMPLE_ACCOUNT= ex GET /messages/123"},
		{"newline in value", "EXAMPLE_ACCOUNT=2\nex GET /messages/123"},
		{"secret path value", "EXAMPLE_ACCOUNT=" + filepath.Join(home, ".ssh", "id_rsa") + " ex GET /messages/123"},
		{"one bad among several", "EXAMPLE_ACCOUNT=2 FOO=bar ex GET /messages/123"},
	}
	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			if GateAssignsAllowed(prefixAssigns(t, tc.cmd), envGate(), "", guard) {
				t.Fatalf("expected denied: %q", tc.cmd)
			}
		})
	}
}

func TestGateAssignsAllowedTildeExpansion(t *testing.T) {
	guard := NewEnvGuard(dangerous, nil)
	// Quoted or escaped tildes stay literal and remain allowed.
	allowed := []string{
		`EXAMPLE_ACCOUNT='~' ex GET /x`,
		`EXAMPLE_ACCOUNT="~/repo" ex GET /x`,
		`EXAMPLE_ACCOUNT='a:~/repo' ex GET /x`,
		`EXAMPLE_ACCOUNT=a~b ex GET /x`,
		`EXAMPLE_ACCOUNT=a\~b ex GET /x`,
		`EXAMPLE_ACCOUNT=a\:~/repo ex GET /x`,
		// A quote anywhere inside the tilde-prefix suppresses expansion (bash/dash/posix): mixed literal forms.
		`EXAMPLE_ACCOUNT=~"root" ex GET /x`,
		`EXAMPLE_ACCOUNT=a:~''/x ex GET /x`,
		`EXAMPLE_ACCOUNT=a:~""/x ex GET /x`,
		`EXAMPLE_ACCOUNT=a:''~root/x ex GET /x`,
		`EXAMPLE_ACCOUNT=a:""~root/x ex GET /x`,
	}
	for _, cmd := range allowed {
		if !GateAssignsAllowed(prefixAssigns(t, cmd), envGate(), "", guard) {
			t.Fatalf("expected quoted/escaped tilde allowed: %q", cmd)
		}
	}
	denied := []string{
		`EXAMPLE_ACCOUNT=~ ex GET /x`,
		`EXAMPLE_ACCOUNT=~/repo ex GET /x`,
		`EXAMPLE_ACCOUNT=~root ex GET /x`,
		`EXAMPLE_ACCOUNT=a:~/repo ex GET /x`,
		`EXAMPLE_ACCOUNT=:~ ex GET /x`,
		`EXAMPLE_ACCOUNT=a:~b:c ex GET /x`,
	}
	for _, cmd := range denied {
		if GateAssignsAllowed(prefixAssigns(t, cmd), envGate(), "", guard) {
			t.Fatalf("expected unquoted tilde expansion denied: %q", cmd)
		}
	}
}

func TestUnquotedTildeExpansionShellMatrix(t *testing.T) {
	// Expectations match bash, bash --posix and dash for assignment values: a tilde starts a prefix only at the word
	// start or directly after an unquoted colon, and any quote/escape inside the prefix makes it literal.
	cases := []struct {
		value string
		want  bool
	}{
		{`~`, true},
		{`~root`, true},
		{`~/repo`, true},
		{`a:~`, true},
		{`a:~/repo`, true},
		{`a:~root/repo`, true},
		{`:~`, true},
		{`~root:~`, true},
		{`a:'':~root/x`, true},
		{`a:'x':~root/x`, true},
		{`x~root`, false},
		{`~"root"`, false},
		{`~'root'`, false},
		{`~ro""ot`, false},
		{`~ro''ot`, false},
		{`~root"x"`, false},
		{`~root\x`, false},
		{`a:~""/x`, false},
		{`a:~''/x`, false},
		{`a:~root""/x`, false},
		{`a:''~root/x`, false},
		{`a:""~root/x`, false},
		{`~root\/x`, false},
		{`~root\:x`, false},
		{`a\:~root/x`, false},
	}
	for _, tc := range cases {
		assigns := prefixAssigns(t, "EXAMPLE_ACCOUNT="+tc.value+" ex GET /x")
		if len(assigns) != 1 || assigns[0].Value == nil {
			t.Fatalf("%q: no prefix assignment", tc.value)
		}
		if got := UnquotedTildeExpansion(assigns[0].Value); got != tc.want {
			t.Errorf("%q: expansion=%v want %v", tc.value, got, tc.want)
		}
	}
}

func TestGateAssignsAllowedDuplicatesAndEmptyGate(t *testing.T) {
	guard := NewEnvGuard(dangerous, nil)
	// Repeating a declared name with a safe literal is still a bounded scalar policy.
	if !GateAssignsAllowed(prefixAssigns(t, "EXAMPLE_ACCOUNT=1 EXAMPLE_ACCOUNT=2 ex GET /x"), envGate(), "", guard) {
		t.Fatal("duplicate declared assignment should be allowed when both are safe literals")
	}
	// An empty AllowedEnv admits nothing.
	empty := proto.CommandGate{Command: "ex"}
	if GateAssignsAllowed(prefixAssigns(t, "EXAMPLE_ACCOUNT=2 ex GET /x"), empty, "", guard) {
		t.Fatal("gate without AllowedEnv must admit no assignments")
	}
	// Too many assignments fail closed.
	var many []*syntax.Assign
	for i := 0; i < EnvMaxAssigns+1; i++ {
		many = append(many, &syntax.Assign{Name: &syntax.Lit{Value: "EXAMPLE_ACCOUNT"}, Value: &syntax.Word{}})
	}
	if GateAssignsAllowed(many, envGate(), "", guard) {
		t.Fatal("more than EnvMaxAssigns must be denied")
	}
}

func TestStaticAssignSafeStructural(t *testing.T) {
	lit := func(v string) *syntax.Word {
		return &syntax.Word{Parts: []syntax.WordPart{&syntax.Lit{Value: v}}}
	}
	good := &syntax.Assign{Name: &syntax.Lit{Value: "EXAMPLE_ACCOUNT"}, Value: lit("2")}
	if !StaticAssignSafe(good) {
		t.Fatal("plain literal assignment should be structurally safe")
	}
	bad := []*syntax.Assign{
		nil,
		{Value: lit("2")}, // no name
		{Name: &syntax.Lit{Value: "X"}, Append: true, Value: lit("2")},
		{Name: &syntax.Lit{Value: "X"}, Index: lit("0"), Value: lit("2")},
		{Name: &syntax.Lit{Value: "X"}, Array: &syntax.ArrayExpr{}, Value: lit("2")},
		{Name: &syntax.Lit{Value: "X"}}, // no value
	}
	for i, a := range bad {
		if StaticAssignSafe(a) {
			t.Fatalf("bad assign %d accepted: %#v", i, a)
		}
	}
	// An empty word is structurally parseable but the value policy rejects it.
	if v, ok := LiteralWord(&syntax.Word{}); !ok || v != "" {
		t.Fatalf("empty word extraction = (%q,%v), want empty/ok", v, ok)
	}
	if SafeEnvLiteral("") {
		t.Fatal("empty value must fail SafeEnvLiteral")
	}
}

func TestSafeEnvLiteralAndPathLike(t *testing.T) {
	for _, v := range []string{"2", "15", "dev", "us-west-2", "a b"} {
		if !SafeEnvLiteral(v) {
			t.Fatalf("literal %q rejected", v)
		}
	}
	for _, v := range []string{"", "a\nb", "a\tb", "a\x00b", strings.Repeat("x", EnvValueMaxRunes+1)} {
		if SafeEnvLiteral(v) {
			t.Fatalf("unsafe literal %q accepted", v)
		}
	}
	for _, v := range []string{"/tmp/x", "./x", "../x", "~/.ssh/id_rsa", `dir\file`} {
		if !EnvValuePathLike(v) {
			t.Fatalf("path-like value %q not detected", v)
		}
	}
	for _, v := range []string{"2", "15", "account-name"} {
		if EnvValuePathLike(v) {
			t.Fatalf("plain value %q flagged path-like", v)
		}
	}
}
