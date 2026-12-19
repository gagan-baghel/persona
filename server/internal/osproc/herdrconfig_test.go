package osproc

import "testing"

// The reader of herdr's config file moved here from internal/herdr with its cases (herdrconfig.go); herdr's own tests
// keep reading the file through WorktreesDir and TerminalDefaultShell.
func TestHerdrConfigStringWorktreesDirectory(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "",
		"[worktrees]\ndirectory = \"~/wt\"\n": "~/wt",
		"[ui]\ndirectory = \"x\"\n[worktrees] # c\ndirectory = '/srv/wt' # c\n": "/srv/wt",
		"directory = \"top\"\n[worktrees]\n":                                    "",
		"[worktrees]\n# directory = \"no\"\n":                                   "",
		"[worktrees]\ndirectory = \"a\\\\b\\\"c\"\n":                            `a\b"c`,
		"[worktrees]\ndirectory = unquoted\n":                                   "",
		"[worktrees]\ndirectory = \"open\n":                                     "",
		"[other]\n[worktrees]\nx = 1\n[last]\ndirectory = \"z\"":                "",
	} {
		if got := herdrConfigString(in, "worktrees", "directory"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestHerdrConfigStringTerminalDefaultShell(t *testing.T) {
	for _, tc := range []struct{ name, config, want string }{
		{"basic string", "[terminal]\ndefault_shell = \"C:\\\\Program Files\\\\Git\\\\bin\\\\BASH.EXE\"\n", `C:\Program Files\Git\bin\BASH.EXE`},
		{"literal string", "[terminal]\n" + `default_shell = 'C:\Program Files\Git\bin\bash.exe'` + "\n", `C:\Program Files\Git\bin\bash.exe`},
		{"forward slashes", "[terminal] # shell\ndefault_shell = \"C:/Program Files/Git/bin/BaSh.ExE\" # bash\n", "C:/Program Files/Git/bin/BaSh.ExE"},
		{"top level ignored", "default_shell = \"bash\"\n[terminal]\n", ""},
		{"another table ignored", "[worktrees]\ndefault_shell = \"bash\"\n[terminal]\n", ""},
		{"missing", "[terminal]\n", ""},
		{"unterminated", "[terminal]\ndefault_shell = \"bash\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := herdrConfigString(tc.config, "terminal", "default_shell"); got != tc.want {
				t.Fatalf("default_shell = %q, want %q", got, tc.want)
			}
		})
	}
}
