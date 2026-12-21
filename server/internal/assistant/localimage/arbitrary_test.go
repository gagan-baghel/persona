package localimage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func writeArbitraryPNG(t *testing.T, dir, name string) string {
	t.Helper()
	// Minimal valid PNG signature plus IHDR-ish bytes: DetectImageMIME only sniffs the signature.
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 64)...)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, png, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadArbitraryAcceptsWorkspacePNG(t *testing.T) {
	dir := t.TempDir()
	p := writeArbitraryPNG(t, dir, "shot.png")
	name, data, code, err := ReadArbitrary(p, t.TempDir(), nil)
	if err != nil || code != "" {
		t.Fatalf("ReadArbitrary = %q, %d bytes, %q, %v", name, len(data), code, err)
	}
	if name != "shot.png" || len(data) < 8 {
		t.Fatalf("unexpected name/data: %q %d", name, len(data))
	}
}

func TestReadArbitraryRejectsRelativeAndTraversal(t *testing.T) {
	if _, _, code, err := ReadArbitrary("relative.png", "", nil); err == nil || code != CodeInvalidPath {
		t.Fatalf("relative path code=%q err=%v", code, err)
	}
	if _, _, code, err := ReadArbitrary("/tmp/../etc/passwd", "", nil); err == nil || code != CodeInvalidPath {
		t.Fatalf("traversal code=%q err=%v", code, err)
	}
}

func TestReadArbitraryRejectsMissingDirectoryAndEmpty(t *testing.T) {
	if _, _, code, err := ReadArbitrary(filepath.Join(t.TempDir(), "nope.png"), "", nil); err == nil || code != CodeNotFound {
		t.Fatalf("missing code=%q err=%v", code, err)
	}
	dir := t.TempDir()
	d := filepath.Join(dir, "adir")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, code, err := ReadArbitrary(d, "", nil); err == nil || code != CodeInvalidPath {
		t.Fatalf("directory code=%q err=%v", code, err)
	}
	empty := filepath.Join(dir, "empty.png")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, code, err := ReadArbitrary(empty, "", nil); err == nil || code != CodeInvalidFormat {
		t.Fatalf("empty code=%q err=%v", code, err)
	}
}

func TestReadArbitraryRejectsNonImageBytes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fake.png")
	if err := os.WriteFile(p, []byte("this is definitely not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, code, err := ReadArbitrary(p, "", nil); err == nil || code != CodeInvalidFormat {
		t.Fatalf("non-image code=%q err=%v", code, err)
	}
}

func TestReadArbitraryRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := writeArbitraryPNG(t, dir, "real.png")
	link := filepath.Join(dir, "link.png")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, _, code, err := ReadArbitrary(link, "", nil); err == nil || code != CodeInvalidPath {
		t.Fatalf("symlink code=%q err=%v", code, err)
	}
}

func TestReadArbitraryRejectsCredentialLocations(t *testing.T) {
	home := t.TempDir()
	cases := []struct {
		name string
		path string
	}{
		{"ssh key", filepath.Join(home, ".ssh", "id_rsa")},
		{"env file", filepath.Join(home, "project", ".env")},
		{"pem cert", filepath.Join(home, "certs", "server.pem")},
		{"persona hub json", filepath.Join(home, ".persona", "hub.json")},
		{"persona nested key", filepath.Join(home, ".persona", "tls", "key.pem")},
		{"git credentials", filepath.Join(home, ".git-credentials")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Dir(tc.path)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(tc.path, bytes.Repeat([]byte("x"), 32), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, code, err := ReadArbitrary(tc.path, home, nil); err == nil || code != CodeSensitivePath {
				t.Fatalf("code=%q err=%v, want sensitive_path", code, err)
			}
		})
	}
}

func TestReadArbitraryAllowsScratchPrefixUnderPersona(t *testing.T) {
	home := t.TempDir()
	scratch := filepath.Join(home, ".persona", "assistant", ".scratch")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	p := writeArbitraryPNG(t, scratch, "ok.png")
	if _, _, code, err := ReadArbitrary(p, home, []string{scratch}); err != nil || code != "" {
		t.Fatalf("scratch exemption code=%q err=%v", code, err)
	}
}

func TestSensitivePathDoesNotDenyOrdinaryWorkspace(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, "workspace", ".scratch", "shot.png")
	if SensitivePath(p, home) {
		t.Fatal("ordinary workspace scratch image must not be sensitive")
	}
}

func TestReadArbitraryAcceptsBMP(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "shot.bmp")
	if err := os.WriteFile(p, []byte("BM\x36\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, _, code, err := ReadArbitrary(p, "", nil)
	if err != nil || code != "" || name != "shot.bmp" {
		t.Fatalf("bmp code=%q err=%v name=%q", code, err, name)
	}
}
