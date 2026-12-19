package models

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// Every variable of an alias either fills a field, goes into the provider's env, or is named as left out with why.
func TestImportEnvRules(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		lines   string
		names   []string
		skipped []SkippedEnv
	}{
		{
			name: "kept, sorted, quoted where needed",
			env: map[string]string{"DISABLE_TELEMETRY": "1", "CLAUDE_CODE_MAX_OUTPUT_TOKENS": "64000",
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "TEAM": "a b", "MONKEY": "x", "KEYBOARD_LAYOUT": "us", "TOKENIZER": "fast"},
			lines: "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1\nCLAUDE_CODE_MAX_OUTPUT_TOKENS=64000\nDISABLE_TELEMETRY=1\n" +
				"KEYBOARD_LAYOUT=us\nMONKEY=x\nTEAM=\"a b\"\nTOKENIZER=fast",
			names: []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_MAX_OUTPUT_TOKENS", "DISABLE_TELEMETRY",
				"KEYBOARD_LAYOUT", "MONKEY", "TEAM", "TOKENIZER"},
		},
		{
			name: "the variables with a field never go into env",
			env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com", "ANTHROPIC_API_KEY": "sk-test", "ANTHROPIC_AUTH_TOKEN": "sk-test",
				"ANTHROPIC_CUSTOM_HEADERS": "X-A: b", "ANTHROPIC_MODEL": "m", "ANTHROPIC_DEFAULT_OPUS_MODEL": "m",
				"ANTHROPIC_DEFAULT_SONNET_MODEL": "m", "ANTHROPIC_DEFAULT_HAIKU_MODEL": "m", "ANTHROPIC_DEFAULT_FABLE_MODEL": "m",
				"ANTHROPIC_SMALL_FAST_MODEL": "m", "CLAUDE_CODE_SUBAGENT_MODEL": "m", "CLAUDE_CODE_SUBAGENT_MODEL_FORCE": "1",
				"CLAUDE_CODE_EFFORT_LEVEL": "high", "CLAUDE_CODE_AUTO_COMPACT_WINDOW": "1", "CLAUDE_CODE_MAX_CONTEXT_TOKENS": "1",
				"API_TIMEOUT_MS": "1", "ANTHROPIC_CUSTOM_MODEL_OPTION": "m", "ANTHROPIC_CUSTOM_MODEL_OPTION_NAME": "M",
				"ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION": "d", "HTTP_PROXY": "http://p.example.com:1", "https_proxy": "http://p.example.com:1",
				"NO_PROXY": "localhost", "no_proxy": "localhost"},
		},
		{
			name: "credentials by name, any case, whole words only",
			env: map[string]string{"AWS_SECRET_ACCESS_KEY": "x", "CLAUDE_CODE_OAUTH_TOKEN": "x", "OPENAI_API_KEY": "x", "MY_APIKEY": "x",
				"SESSION_COOKIES": "x", "DB_PASSWORD": "x", "X_PASSWD": "x", "GOOGLE_APPLICATION_CREDENTIALS": "x", "gh_token": "x",
				"VAULT_SECRETS": "x", "SSH_KEYS": "x", "A_CREDENTIAL": "x", "COOKIE": "x"},
			skipped: []SkippedEnv{{Name: "AWS_SECRET_ACCESS_KEY", Reason: "credential"}, {Name: "A_CREDENTIAL", Reason: "credential"}, {Name: "CLAUDE_CODE_OAUTH_TOKEN", Reason: "credential"},
				{Name: "COOKIE", Reason: "credential"}, {Name: "DB_PASSWORD", Reason: "credential"}, {Name: "GOOGLE_APPLICATION_CREDENTIALS", Reason: "credential"},
				{Name: "MY_APIKEY", Reason: "credential"}, {Name: "OPENAI_API_KEY", Reason: "credential"}, {Name: "SESSION_COOKIES", Reason: "credential"}, {Name: "SSH_KEYS", Reason: "credential"},
				{Name: "VAULT_SECRETS", Reason: "credential"}, {Name: "X_PASSWD", Reason: "credential"}, {Name: "gh_token", Reason: "credential"}},
		},
		{
			name: "a value with a user is a credential, a proxy one too, whether Go parses it or not",
			env: map[string]string{"MIRROR": "https://me:pw@mirror.example.com", "http_proxy": "http://me:pw@proxy.example.com:1",
				"ALL_PROXY": "socks5://me@proxy.example.com:1", "PLAIN": "https://mirror.example.com", "MAIL": "me@example.com",
				"ODD": "https://me:p^w{x@mirror.example.com", "BARE": "me:pw@mirror.example.com:8080", "RELATIVE": "//me:pw@mirror.example.com",
				"AT_IN_PATH": "https://mirror.example.com/@team?x=a@b"},
			lines: "AT_IN_PATH=https://mirror.example.com/@team?x=a@b\nPLAIN=https://mirror.example.com",
			names: []string{"AT_IN_PATH", "PLAIN"},
			skipped: []SkippedEnv{{Name: "ALL_PROXY", Reason: "credential"}, {Name: "BARE", Reason: "credential"}, {Name: "MAIL", Reason: "credential"}, {Name: "MIRROR", Reason: "credential"},
				{Name: "ODD", Reason: "credential"}, {Name: "RELATIVE", Reason: "credential"}, {Name: "http_proxy", Reason: "credential"}},
		},
		{
			name: "what the shell would expand, or no line holds",
			env: map[string]string{"FROM_HOME": "$HOME/x", "TILDE": "~/x", "CMD": "`date`", "BRACED": "${X}", "LINES": "a\nb",
				"NUL": "a\x00b", "BOTH": `say "it's"`, "CR": "a\rb", "MIDDLE_TILDE": "a~b"},
			lines: "MIDDLE_TILDE=a~b",
			names: []string{"MIDDLE_TILDE"},
			skipped: []SkippedEnv{{Name: "BOTH", Reason: "shell"}, {Name: "BRACED", Reason: "shell"}, {Name: "CMD", Reason: "shell"}, {Name: "CR", Reason: "shell"}, {Name: "FROM_HOME", Reason: "shell"},
				{Name: "LINES", Reason: "shell"}, {Name: "NUL", Reason: "shell"}, {Name: "TILDE", Reason: "shell"}},
		},
		{
			name: "names of one computer",
			env: map[string]string{"PATH": "/usr/bin", "HOME": "/home/me", "PWD": "/", "OLDPWD": "/", "SHELL": "/bin/zsh", "USER": "me",
				"LOGNAME": "me", "TMPDIR": "/tmp", "CLAUDE_CONFIG_DIR": "/home/me/.claude-work"},
			skipped: []SkippedEnv{{Name: "CLAUDE_CONFIG_DIR", Reason: "computer"}, {Name: "HOME", Reason: "computer"}, {Name: "LOGNAME", Reason: "computer"}, {Name: "OLDPWD", Reason: "computer"},
				{Name: "PATH", Reason: "computer"}, {Name: "PWD", Reason: "computer"}, {Name: "SHELL", Reason: "computer"}, {Name: "TMPDIR", Reason: "computer"}, {Name: "USER", Reason: "computer"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, names, skipped := importEnv(c.env)
			if lines != c.lines || !slices.Equal(names, c.names) || !reflect.DeepEqual(skipped, c.skipped) {
				t.Fatalf("got %q %v %v\nwant %q %v %v", lines, names, skipped, c.lines, c.names, c.skipped)
			}
			if err := CheckEnv(lines); err != nil {
				t.Fatalf("checkEnv: %v", err)
			}
		})
	}
}

// Beyond 50 kept lines (checkEnv's limit) the rest, by name, are left out as limit.
func TestImportEnvLimit(t *testing.T) {
	env := map[string]string{}
	for i := range 55 {
		env[fmt.Sprintf("VAR_%02d", i)] = "1"
	}
	lines, names, skipped := importEnv(env)
	if len(names) != 50 || names[49] != "VAR_49" || len(skipped) != 5 || skipped[0] != (SkippedEnv{Name: "VAR_50", Reason: "limit"}) ||
		skipped[4] != (SkippedEnv{Name: "VAR_54", Reason: "limit"}) {
		t.Fatalf("%v %v", names, skipped)
	}
	if err := CheckEnv(lines); err != nil {
		t.Fatal(err)
	}
}

// The lines the node reads back as the value (node TestImportedEnvLinesReadBack holds the same expectations: the
// packages differ), and the values no line holds.
func TestImportEnvLine(t *testing.T) {
	for _, c := range []struct{ name, value, line string }{
		{"DISABLE_TELEMETRY", "1", "DISABLE_TELEMETRY=1"},
		{"EMPTY", "", "EMPTY="},
		{"SPACED", "a b", `SPACED="a b"`},
		{"EDGES", " padded ", `EDGES=" padded "`},
		{"HASH", "a#b", `HASH="a#b"`},
		{"AFTER", "x #y", `AFTER="x #y"`},
		{"SINGLE", "it's", `SINGLE="it's"`},
		{"DOUBLE", `say "hi"`, `DOUBLE='say "hi"'`},
		{"TABBED", "a\tb", "TABBED=\"a\tb\""},
		{"BACKSLASH", `C:\x\y`, `BACKSLASH=C:\x\y`},
		{"EQUALS", "a=b", "EQUALS=a=b"},
		{"URL", "https://example.com/x?y=1", "URL=https://example.com/x?y=1"},
	} {
		line, ok := importEnvLine(c.name, c.value)
		if !ok || line != c.line {
			t.Errorf("%s=%q: %q %v, want %q", c.name, c.value, line, ok, c.line)
		}
		if err := CheckEnv(line); err != nil {
			t.Errorf("%s: checkEnv: %v", line, err)
		}
	}
	for _, c := range [][2]string{{"LINES", "a\nb"}, {"RETURN", "a\rb"}, {"NUL", "a\x00b"}, {"BOTH", `"it's"`}, {"BAD-NAME", "x"}, {"1X", "x"}} {
		if line, ok := importEnvLine(c[0], c[1]); ok {
			t.Errorf("%s=%q written as %q", c[0], c[1], line)
		}
	}
}
