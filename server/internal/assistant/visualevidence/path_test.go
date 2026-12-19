package visualevidence

import (
	"testing"
)

func TestValidateImagePathSyntaxAcceptsCanonicalImages(t *testing.T) {
	for _, p := range []string{
		"/tmp/work/chart.png",
		"relative/chart.JPG",
		"a/b/c.jpeg",
		"/data/evid.webp",
		"/data/evid.gif",
	} {
		if _, err := ValidateImagePathSyntax(p); err != nil {
			t.Errorf("ValidateImagePathSyntax(%q) unexpected error: %v", p, err)
		}
	}
}

func TestValidateImagePathSyntaxRejectsUnsafePaths(t *testing.T) {
	cases := []struct {
		name string
		path string
	}{
		{"empty", ""},
		{"home tilde", "~/secret.png"},
		{"traversal segment", "/tmp/../etc/passwd.png"},
		{"relative traversal", "../secret.png"},
		{"backslash", "/tmp\\secret.png"},
		{"control char", "a\x00.png"},
		{"wrong extension", "/tmp/notes.txt"},
		{"url scheme", "https://example.com/a.png"},
		{"javascript scheme", "javascript:alert(1).png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateImagePathSyntax(tc.path); err == nil {
				t.Fatalf("ValidateImagePathSyntax(%q) accepted, want error", tc.path)
			}
		})
	}
}

func TestStrictlyUnderAny(t *testing.T) {
	roots := []string{"/tmp/work", "/data/scratch/"}
	if !StrictlyUnderAny("/tmp/work/a.png", roots) {
		t.Error("file directly under root must be contained")
	}
	if !StrictlyUnderAny("/data/scratch/sub/a.png", roots) {
		t.Error("nested file under trailing-slash root must be contained")
	}
	for _, p := range []string{
		"/tmp/work",           // root itself
		"/tmp/workevil/a.png", // sibling prefix
		"/etc/passwd.png",
		"relative/a.png",
		"/",
	} {
		if StrictlyUnderAny(p, roots) {
			t.Errorf("StrictlyUnderAny(%q) = true, want false", p)
		}
	}
}

func TestViewPlacement(t *testing.T) {
	if un, idx := ViewPlacement("", "", "/a.png", 0); un || idx != 1 {
		t.Fatalf("path shot placement = (%v,%d), want (false,1)", un, idx)
	}
	if un, idx := ViewPlacement("", "invalid_path", "/a.png", 1); !un || idx != 0 {
		t.Fatalf("rejected placement = (%v,%d), want (true,0)", un, idx)
	}
	if un, idx := ViewPlacement("img_v3_x", "", "", 0); un || idx != 0 {
		t.Fatalf("key-only placement = (%v,%d), want (false,0)", un, idx)
	}
	if un, _ := ViewPlacement("", "timeout", "/a.png", 0); un {
		t.Fatal("transient failure must not mark unavailable")
	}
}
