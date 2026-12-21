package localreport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadContainedTextReport(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "report.md")
	content := "# Hello\n\nFull **markdown** body.\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, data, code, err := Read(root, path)
	if err != nil || code != "" {
		t.Fatalf("Read: code=%q err=%v", code, err)
	}
	if rel != "report.md" || string(data) != content {
		t.Fatalf("unexpected read: rel=%q data=%q", rel, data)
	}
}

func TestReadRejectsEscapeAndBinary(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A symlink inside the root pointing outside must be refused by os.Root.
	link := filepath.Join(root, "link.md")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, _, code, err := Read(root, link); err == nil {
		t.Fatal("symlink escape was accepted")
	} else if code != "invalid_path" {
		t.Fatalf("code=%q err=%v, want invalid_path", code, err)
	}

	bin := filepath.Join(root, "bin.txt")
	if err := os.WriteFile(bin, []byte{0x00, 0x01, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, code, err := Read(root, bin); err == nil || code != "invalid_format" {
		t.Fatalf("binary code=%q err=%v, want invalid_format", code, err)
	}

	missing := filepath.Join(root, "missing.md")
	if _, _, code, err := Read(root, missing); err == nil || code != "not_found" {
		t.Fatalf("missing code=%q err=%v, want not_found", code, err)
	}

	if !WithinRoot(root, filepath.Join(root, "a", "b.md")) {
		t.Fatal("nested path should be within root lexically")
	}
	if WithinRoot(root, outside) {
		t.Fatal("outside path must not be within root")
	}
}

func TestReadEnforcesSizeAndExtension(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "big.md")
	if err := os.WriteFile(big, []byte(strings.Repeat("a", MaxBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, code, _ := Read(root, big); code != "too_large" {
		t.Fatalf("big code=%q, want too_large", code)
	}
	png := filepath.Join(root, "x.png")
	if err := os.WriteFile(png, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, code, _ := Read(root, png); code != "invalid_format" {
		t.Fatalf("png code=%q, want invalid_format", code)
	}
}
