package node

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

func withWindowsRestore(t *testing.T, config string) {
	t.Helper()
	withPaneShell(t, "")
	old := herdrRestoreShells
	herdrRestoreShells = windowsRestoreShells
	t.Cleanup(func() { herdrRestoreShells = old })
	withPowerShellTestBash(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("HERDR_CONFIG_PATH", path)
	if config == noConfig {
		return
	}
	body := "[terminal]\n"
	if config != "" {
		body += "default_shell = " + strconv.Quote(config) + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const noConfig = "\x00no config file"

func herdrTypes(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:@%+=", r))
		}) < 0 {
			words[i] = a
		} else {
			words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(words, " ")
}

func herdrTakes(argv []string) bool {
	size := 0
	for _, a := range argv {
		if strings.Contains(a, "'") || strings.IndexFunc(a, unicode.IsControl) >= 0 {
			return false
		}
		size += len(a)
	}
	return len(argv) > 0 && len(argv) <= 64 && size <= maxResumeArgv && argv[0] != "" && argv[0][0] != '-' &&
		strings.IndexFunc(argv[0], func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.')
		}) < 0
}

func TestHerdrRestoreOutsideWindowsIgnoresDefaultShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the restore shell on Windows is herdr's default_shell")
	}
	withPaneShell(t, "/bin/zsh")
	withPowerShellTestBash(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[terminal]\ndefault_shell = \"pwsh\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_CONFIG_PATH", path)
	n, home := testNode(t)
	n.dir = filepath.Join(home, ".persona")
	argv, ok := n.claudeResumeArgv(claudeLaunch{Launcher: "claude"}, startID)
	want := inAgentEnv(n.dir, "HERDR_AGENT=claude claude --resume "+startID+" --mcp-config "+filepath.Join(n.dir, "mcp.json")+
		" --allowedTools "+ownToolsRule, dquote)
	if !ok || !reflect.DeepEqual(argv, []string{"eval", want}) {
		t.Fatalf("resume_argv = %q, %v, want eval %q", argv, ok, want)
	}
}

func TestWindowsHerdrRestorePowerShellCursor(t *testing.T) {
	withWindowsRestore(t, "pwsh.exe")
	n := &Node{dir: t.TempDir(), home: t.TempDir()}
	argv, ok := n.agentResumeArgv(agentLaunch{Agent: cursorAgent, Model: "gpt 5"}, startID)
	if !ok || len(argv) != 2 || argv[0] != "." {
		t.Fatalf("resume_argv = %q, %v", argv, ok)
	}
	script, err := os.ReadFile(argv[1])
	if err != nil {
		t.Fatalf("read resume script: %v", err)
	}
	if !strings.Contains(string(script), "cursor-agent --model 'gpt 5' --trust") {
		t.Fatalf("resume script = %q, want cursor-agent --model 'gpt 5' --trust", string(script))
	}
}
