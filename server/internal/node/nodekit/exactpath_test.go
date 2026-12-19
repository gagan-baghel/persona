package nodekit

import (
	"path/filepath"
	"testing"
)

func TestExactPathPreservesTrailingWhitespaceAndRejectsBlank(t *testing.T) {
	for _, blank := range []string{"", " ", "   ", "\t\n", "\u00a0"} {
		if got, ok := ExactPath(blank); ok || got != "" {
			t.Errorf("ExactPath(%q) = (%q, %v), want (\"\", false)", blank, got, ok)
		}
		if got, ok := ExactPathTrimSlash(blank); ok || got != "" {
			t.Errorf("ExactPathTrimSlash(%q) = (%q, %v), want (\"\", false)", blank, got, ok)
		}
		if dir, name := SplitExactPath(blank); dir != "" || name != "" {
			t.Errorf("SplitExactPath(%q) = (%q, %q), want (\"\", \"\")", blank, dir, name)
		}
	}

	for _, raw := range []string{"~/proj/report ", "~/proj/note\u00a0", " report ", "/tmp/dir "} {
		if got, ok := ExactPath(raw); !ok || got != raw {
			t.Errorf("ExactPath(%q) = (%q, %v), want (%q, true)", raw, got, ok, raw)
		}
	}

	slashCases := []struct {
		in, want string
	}{
		{"~/dest /", "~/dest "},
		{"~/dest\u00a0///", "~/dest\u00a0"},
		{"/", "/"},
		{"///", "///"},
		{"~/proj/report ", "~/proj/report "},
	}
	for _, tc := range slashCases {
		if got := TrimTrailingSlashKeepSpace(tc.in); got != tc.want {
			t.Errorf("TrimTrailingSlashKeepSpace(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got, ok := ExactPathTrimSlash(tc.in); !ok || got != tc.want {
			t.Errorf("ExactPathTrimSlash(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	splitCases := []struct {
		in, wantDir, wantName string
	}{
		{"~/proj/fresh ", "~/proj/", "fresh "},
		{"~/dest /created.txt", "~/dest /", "created.txt"},
		{"~/dest /sub/", "~/dest /", "sub"},
		{"~/proj/note\u00a0", "~/proj/", "note\u00a0"},
	}
	for _, tc := range splitCases {
		dir, name := SplitExactPath(tc.in)
		if dir != tc.wantDir || name != tc.wantName {
			t.Errorf("SplitExactPath(%q) = (%q, %q), want (%q, %q)", tc.in, dir, name, tc.wantDir, tc.wantName)
		}
	}
}

func TestResolveAndExpandExactPath(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	cwd := filepath.Join(home, "proj")

	for _, blank := range []string{"", " ", "   ", "\t", "\u00a0"} {
		if got := ResolveExactPath(blank, home, cwd); got != "" {
			t.Errorf("ResolveExactPath(%q) = %q, want \"\"", blank, got)
		}
	}

	if got, want := ResolveExactPath("~/proj/report ", home, cwd), filepath.Join(home, "proj", "report "); got != want {
		t.Errorf("ResolveExactPath spaced = %q, want %q", got, want)
	}
	if got, want := ResolveExactPath("note\u00a0", home, cwd), filepath.Join(cwd, "note\u00a0"); got != want {
		t.Errorf("ResolveExactPath relative NBSP = %q, want %q", got, want)
	}
	if got := ResolveExactPath("relative ", home, ""); got != "" {
		t.Errorf("ResolveExactPath relative without cwd = %q, want \"\"", got)
	}

	// ExpandExactPath treats "" as cwd, but rejects non-empty whitespace-only strings.
	if got := ExpandExactPath("", home, cwd); got != cwd {
		t.Errorf("ExpandExactPath(\"\") = %q, want %q", got, cwd)
	}
	for _, ws := range []string{" ", "   ", "\t", "\u00a0"} {
		if got := ExpandExactPath(ws, home, cwd); got != "" {
			t.Errorf("ExpandExactPath(%q) = %q, want \"\"", ws, got)
		}
	}
	if got, want := ExpandExactPath("~/dest ", home, cwd), filepath.Join(home, "dest "); got != want {
		t.Errorf("ExpandExactPath spaced = %q, want %q", got, want)
	}
	if got, want := ExpandExactPath("report ", home, cwd), filepath.Join(cwd, "report "); got != want {
		t.Errorf("ExpandExactPath relative spaced = %q, want %q", got, want)
	}
}
