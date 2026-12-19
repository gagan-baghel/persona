package node

import "testing"

// TestWinProgName pins progName on Windows (#23170): npm installs an Agent as a codex.cmd / codex.bat shim, and a
// launcher that names the shim leaves it as the started codex.exe's argv[0], so the shim's spelling must name the
// Agent as the .exe and the bare name do.
func TestWinProgName(t *testing.T) {
	for in, want := range map[string]string{
		`codex`:     "codex",
		`codex.exe`: "codex",
		`CODEX.EXE`: "codex",
		`codex.cmd`: "codex",
		`codex.CMD`: "codex",
		`Codex.Bat`: "codex",
		`C:\Users\A B\AppData\Roaming\npm\codex.cmd`:          "codex",
		`C:/Users/A B/AppData/Roaming/npm/codex.cmd`:          "codex",
		`C:\Users\A B\AppData\Roaming\npm\codexcli\codex.CMD`: "codex",
		`C:\tools\codex.bat`:                                  "codex",
		`C:codex.cmd`:                                         "codex",
		`\\server\share\bin\codex.exe`:                        "codex",
		`C:\Users\A B\.local\bin\claude.cmd`:                  "claude",
		`C:\Program Files\nodejs\node.exe`:                    "node",
		`codex.js`:                                            "codex.js",
		`codex.cmd.txt`:                                       "codex.cmd.txt",
		`C:\npm\codex-cli`:                                    "codex-cli",
	} {
		if got := winProgName(in); got != want {
			t.Errorf("winProgName(%q) = %q, want %q", in, got, want)
		}
	}
}
