package osproc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// PersonaPowerShell is the PowerShell 7 that Persona runs Windows commands with: PERSONA_PWSH when set, else the
// shell herdr's config names as [terminal] default_shell, else pwsh.exe on PATH or in a standard installation
// (PowerShell). The node's terminals and its background shell commands use it, and so do modules (a key command, a
// CLI lookup), which reach it here: osproc is a leaf library a module may import, internal/herdr is not (#23497).
// Off Windows it is an error, as PowerShell is.
func PersonaPowerShell() (string, error) {
	home, _ := os.UserHomeDir()
	return PowerShell(HerdrConfigValue(home, "terminal", "default_shell"))
}

// HerdrConfigValue is one basic or literal string from one table of the config file herdr reads (herdrConfigPath);
// home is the user's home directory. An unreadable file, a missing key or a value its small TOML reader cannot parse
// is "" (no answer: the caller uses herdr's default). internal/herdr's WorktreesDir and TerminalDefaultShell read it
// here too, so herdr's config has one reader.
func HerdrConfigValue(home, table, key string) string {
	b, err := os.ReadFile(herdrConfigPath(home))
	if err != nil {
		return ""
	}
	return herdrConfigString(string(b), table, key)
}

// herdrConfigPath is the config file herdr reads (its config_path): $HERDR_CONFIG_PATH, else config.toml in its
// config directory, $XDG_CONFIG_HOME/herdr as for herdr's socket path, else %APPDATA%\herdr on Windows and home's
// .config/herdr otherwise.
func herdrConfigPath(home string) string {
	if p := os.Getenv("HERDR_CONFIG_PATH"); p != "" {
		return p
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "herdr", "config.toml")
	}
	if runtime.GOOS == "windows" {
		if app := os.Getenv("APPDATA"); app != "" {
			return filepath.Join(app, "herdr", "config.toml")
		}
	}
	return filepath.Join(home, ".config", "herdr", "config.toml")
}

// herdrConfigString reads key out of table ("" when it is not set). Only what these settings need of TOML: a basic
// or literal string on a line of its own in that table. Table headers, keys and values outside that table are ignored.
func herdrConfigString(config, table, key string) string {
	inTable := false
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "["):
			head, _, _ := strings.Cut(line, "#")
			inTable = strings.TrimSpace(head) == "["+table+"]"
			continue
		}
		if !inTable {
			continue
		}
		name, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) < 2 {
			return ""
		}
		q := val[0]
		if q != '"' && q != '\'' {
			return ""
		}
		var out strings.Builder
		closed := false
		for i := 1; i < len(val) && !closed; i++ {
			switch c := val[i]; {
			case c == q:
				closed = true
			case c == '\\' && q == '"' && i+1 < len(val) && (val[i+1] == '\\' || val[i+1] == '"'):
				i++
				out.WriteByte(val[i])
			default:
				out.WriteByte(c)
			}
		}
		if !closed {
			return ""
		}
		return out.String()
	}
	return ""
}
