package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// The shims directories of mise and asdf count when they exist, where their variables or defaults put them.
func TestVersionManagerShims(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if got := VersionManagerShims(home, getenv); len(got) != 0 {
		t.Fatalf("no version manager: %q", got)
	}
	mise, asdf := mkdir(t, filepath.Join(home, ".local", "share", "mise", "shims")), mkdir(t, filepath.Join(home, ".asdf", "shims"))
	if got := VersionManagerShims(home, getenv); !slices.Equal(got, []string{mise, asdf}) {
		t.Fatalf("defaults: %q", got)
	}
	data := t.TempDir()
	env["MISE_DATA_DIR"], env["ASDF_DATA_DIR"] = filepath.Join(data, "mise"), filepath.Join(data, "asdf")
	if got := VersionManagerShims(home, getenv); len(got) != 0 {
		t.Fatalf("the variables' directories have no shims, the defaults do not count: %q", got)
	}
	mise, asdf = mkdir(t, filepath.Join(data, "mise", "shims")), mkdir(t, filepath.Join(data, "asdf", "shims"))
	if got := VersionManagerShims(home, getenv); !slices.Equal(got, []string{mise, asdf}) {
		t.Fatalf("data-directory variables: %q", got)
	}
	env = map[string]string{"XDG_DATA_HOME": data}
	if got := VersionManagerShims(home, getenv); !slices.Equal(got, []string{mise, filepath.Join(home, ".asdf", "shims")}) {
		t.Fatalf("XDG_DATA_HOME: %q", got)
	}
	if got := VersionManagerShims("", func(string) string { return "" }); len(got) != 0 {
		t.Fatalf("no home: %q", got)
	}
}

// Default tool directories go in front of PATH without duplicating entries already present or turning an empty PATH
// into a trailing empty segment.
func TestWithDirsBefore(t *testing.T) {
	sep := string(os.PathListSeparator)
	for _, c := range []struct {
		name string
		path string
		dirs []string
		want string
	}{
		{
			name: "prepends missing dirs",
			path: "/usr/bin" + sep + "/bin",
			dirs: []string{"/h/.local/bin", "/usr/local/bin"},
			want: "/h/.local/bin" + sep + "/usr/local/bin" + sep + "/usr/bin" + sep + "/bin",
		},
		{
			name: "deduplicates existing and trailing-slash entries",
			path: "/h/.local/bin" + sep + "/usr/local/bin/" + sep + "/usr/bin" + sep + "/usr/bin" + sep + "/bin",
			dirs: []string{"/h/.local/bin", "/usr/local/bin"},
			want: "/h/.local/bin" + sep + "/usr/local/bin" + sep + "/usr/bin" + sep + "/bin",
		},
		{
			name: "cleans repeated prefix from prior restarts",
			path: "/h/.local/bin" + sep + "/usr/local/bin" + sep + "/h/.local/bin" + sep + "/usr/local/bin" + sep + "/usr/bin",
			dirs: []string{"/h/.local/bin", "/usr/local/bin"},
			want: "/h/.local/bin" + sep + "/usr/local/bin" + sep + "/usr/bin",
		},
		{
			name: "empty path does not add trailing separator",
			path: "",
			dirs: []string{"/h/.local/bin", "/usr/local/bin"},
			want: "/h/.local/bin" + sep + "/usr/local/bin",
		},
		{
			name: "deduplicates dirs itself and ignores empty entries",
			path: sep + "/usr/bin" + sep,
			dirs: []string{"", "/h/.local/bin", "/h/.local/bin/"},
			want: "/h/.local/bin" + sep + "/usr/bin",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := WithDirsBefore(c.path, c.dirs); got != c.want {
				t.Errorf("WithDirsBefore(%q, %q) = %q, want %q", c.path, c.dirs, got, c.want)
			}
		})
	}
}

// Shims go after what PATH has, once: a tool found before stays the one that runs.
func TestWithDirsAfter(t *testing.T) {
	sep := string(os.PathListSeparator)
	for _, c := range []struct {
		path string
		dirs []string
		want string
	}{
		{"/usr/bin" + sep + "/bin", []string{"/h/.local/share/mise/shims"}, "/usr/bin" + sep + "/bin" + sep + "/h/.local/share/mise/shims"},
		{"/h/.asdf/shims" + sep + "/usr/bin", []string{"/h/.asdf/shims"}, "/h/.asdf/shims" + sep + "/usr/bin"},
		{"/h/.asdf/shims/" + sep + "/usr/bin", []string{"/h/.asdf/shims"}, "/h/.asdf/shims/" + sep + "/usr/bin"},
		{"/usr/bin", nil, "/usr/bin"},
		{"", []string{"/s"}, "/s"},
	} {
		if got := WithDirsAfter(c.path, c.dirs); got != c.want {
			t.Errorf("WithDirsAfter(%q, %q) = %q, want %q", c.path, c.dirs, got, c.want)
		}
	}
}

func TestNormalizeExtraDirs(t *testing.T) {
	home := filepath.Join(t.TempDir(), "u")
	optBin := filepath.Join(t.TempDir(), "opt", "tools", "bin")
	got := NormalizeExtraDirs(home, []string{"~/tools/bin", optBin + string(os.PathSeparator), "relative/bin", "$HOME/bin", optBin, " ", "~"})
	want := []string{filepath.Join(home, "tools", "bin"), optBin, home}
	if !slices.Equal(got, want) {
		t.Fatalf("NormalizeExtraDirs = %q, want %q", got, want)
	}
}
