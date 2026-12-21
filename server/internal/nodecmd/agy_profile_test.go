package nodecmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAgyProfileLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	args := []string{"node", "agy-profile", "add", "--priority", "12", "work", "--name", "Work Account"}
	if handled, err := Run(t.Context(), nil, args, Build{}); !handled || err != nil {
		t.Fatalf("add handled=%t, err=%v", handled, err)
	}

	var out bytes.Buffer
	for _, args := range [][]string{{"status", "work", "--json"}, {"status", "--json"}} {
		out.Reset()
		if err := runAgyProfile(t.Context(), args, nil, &out); err != nil {
			t.Fatal(err)
		}
		var profiles []struct {
			Name     string `json:"display_name"`
			Priority int    `json:"priority"`
		}
		if err := json.Unmarshal(out.Bytes(), &profiles); err != nil {
			t.Fatalf("%q produced invalid JSON status %q: %v", args, out.String(), err)
		}
		if len(profiles) != 1 || profiles[0].Name != "Work Account" || profiles[0].Priority != 12 {
			t.Fatalf("%q produced %+v, want Work Account with priority 12", args, profiles)
		}
	}

	profileHome := filepath.Join(home, ".persona", "agy-profiles", "work", "home")
	if err := runAgyProfile(t.Context(), []string{"remove", "work"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(profileHome); err != nil {
		t.Fatalf("remove without --purge should retain profile home: %v", err)
	}
	if err := runAgyProfile(t.Context(), []string{"remove", "work", "--purge"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(profileHome); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove with --purge should delete profile home: %v", err)
	}
}

func TestAgyProfileUsage(t *testing.T) {
	for _, args := range [][]string{
		nil, {"edit", "work"}, {"add"}, {"login"}, {"remove"}, {"status", ""},
		{"status", "work", "personal"}, {"add", "work", "--priority", "high"},
		{"add", "work", "--name"}, {"add", "work", "--purge"},
		{"login", "work", "--json"}, {"remove", "work", "--", "--purge"},
		{"import", "work"}, {"import", "--token-file", "/tmp/token"}, {"import", "work", "--token-file"},
	} {
		var usage UsageError
		err := runAgyProfile(t.Context(), args, nil, io.Discard)
		if !errors.As(err, &usage) {
			t.Errorf("%q returned %v, want UsageError", args, err)
		}
	}
	var out bytes.Buffer
	if err := runAgyProfile(t.Context(), []string{"login", "work", "--help"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "agy-profile login <id> [--no-browser]") {
		t.Fatalf("help output = %q", out.String())
	}
}

func TestAgyProfileLoginFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agy is a shell script")
	}
	home, bin := t.TempDir(), t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	t.Setenv("AGY_TEST_ARGS_FILE", argsFile)

	script := `#!/bin/sh
printf '%s\n' "$@" > "$AGY_TEST_ARGS_FILE"
printf '%s\n' raw-agy-stdout
printf '%s\n' raw-agy-stderr >&2
exit 17
`
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runAgyProfile(t.Context(), []string{"add", "work"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runAgyProfile(t.Context(), []string{"login", "work", "--no-browser"}, strings.NewReader(""), &out)
	if err == nil || strings.Contains(err.Error(), "raw-agy-") {
		t.Fatalf("expected sanitized login failure, got %v", err)
	}
	if strings.Contains(out.String(), "raw-agy-") {
		t.Fatalf("login printed raw subprocess output %q", out.String())
	}
	got, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "login\n--no-browser\n" {
		t.Fatalf("agy received %q", got)
	}
}

func TestAgyProfileImportCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := runAgyProfile(t.Context(), []string{"add", "work"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "work.json")
	token := `{"token":{"access_token":"fixture-access","refresh_token":"fixture-refresh"},"id_token_email":"fixture@example.com"}`
	if err := os.WriteFile(source, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runAgyProfile(t.Context(), []string{"import", "work", "--token-file", source}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "agy@work\tsigned_in=true\taccount:") || strings.Contains(out.String(), "fixture") {
		t.Fatalf("import output %q", out.String())
	}
	if err := runAgyProfile(t.Context(), []string{"import", "work", "--token-file", source}, nil, io.Discard); err == nil {
		t.Fatal("a second import overwrote the sign-in without --replace")
	}
	if err := runAgyProfile(t.Context(), []string{"import", "work", "--token-file", source, "--replace"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
}
