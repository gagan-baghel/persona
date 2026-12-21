package agy

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestKeepsFileSignIn covers the filesystem decision behind the node's agy
// launch environment (#19904): a data directory holding a token file keeps agy
// on that file store, an explicit file-sign-in switch wins, and a symlinked
// token counts while a dangling link does not. It moved here from the node root
// package in W6-5 (#33387) because it exercises this leaf's pure filesystem
// rule rather than node wiring.
func TestKeepsFileSignIn(t *testing.T) {
	withToken := agyTestDataDir(t, true)
	without := agyTestDataDir(t, false)
	if !KeepsFileSignIn(nil, withToken) {
		t.Error("a data directory with a token file must keep agy on it")
	}
	if KeepsFileSignIn(nil, without) {
		t.Error("without a token file agy must pick its own store")
	}
	for _, value := range []string{"", "0", "1"} {
		if KeepsFileSignIn([]string{FileSignInEnv + "=" + value}, withToken) {
			t.Errorf("an explicit %q must win", value)
		}
	}

	if runtime.GOOS == "windows" {
		return // creating a symlink needs a privilege there
	}
	linked := agyTestDataDir(t, false)
	target := filepath.Join(withToken, LegacyTokenFile)
	if err := os.Symlink(target, filepath.Join(linked, LegacyTokenFile)); err != nil {
		t.Fatal(err)
	}
	if !KeepsFileSignIn(nil, linked) {
		t.Error("a linked token file counts")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if KeepsFileSignIn(nil, linked) {
		t.Error("a dangling link does not count")
	}
}

// agyTestDataDir builds a temporary agy data directory under a fresh HOME,
// writing the legacy token file when token is true.
func agyTestDataDir(t *testing.T, token bool) string {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if token {
		if err := os.WriteFile(filepath.Join(dataDir, LegacyTokenFile), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dataDir
}
