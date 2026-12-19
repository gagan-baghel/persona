package updateprogram

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/update"
)

type fakeReleaseSigner struct {
	cfg     update.MacSignConfig
	program string
	onSign  func(cfg update.MacSignConfig, program, path string) error
}

func (f fakeReleaseSigner) Sign(_ context.Context, path string) error {
	return f.onSign(f.cfg, f.program, path)
}

func stubMacReleaseHooks(t *testing.T) {
	t.Helper()
	oldHost, oldArch := macReleaseSignHost, macReleaseGoArch
	oldOfficial, oldCheck := releaseOfficialSigned, releaseCheckBinary
	oldNewSigner, oldRun := newReleaseSigner, releaseCodesignRun
	t.Cleanup(func() {
		macReleaseSignHost, macReleaseGoArch = oldHost, oldArch
		releaseOfficialSigned, releaseCheckBinary = oldOfficial, oldCheck
		newReleaseSigner, releaseCodesignRun = oldNewSigner, oldRun
	})
	macReleaseSignHost = func() bool { return true }
	macReleaseGoArch = func() string { return "arm64" }
	releaseCheckBinary = func(context.Context, string, *update.Manifest) error { return nil }
}

func TestSignReleaseDarwinSignsAdHocProgramsAndMirrorsNodes(t *testing.T) {
	stubMacReleaseHooks(t)
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")
	binDir := filepath.Join(runtimeDir, "bin")
	stagedDir := filepath.Join(tmp, "staged")
	nodesDir := filepath.Join(stagedDir, "nodes")
	for _, d := range []string{binDir, nodesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, update.MacSignFile),
		[]byte(`{"identity":"Persona Local Codesign","identifier":"com.example.personad"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(binDir, "personad")
	if err := os.WriteFile(target, []byte("old-adhoc"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(stagedDir, "personad")
	hubProg := filepath.Join(stagedDir, "persona-hub")
	mgrProg := filepath.Join(stagedDir, "persona-manager")
	for p, body := range map[string]string{
		bin:     "new-personad",
		hubProg: "new-hub",
		mgrProg: "new-manager",
		filepath.Join(nodesDir, "personad-darwin-arm64"):        "new-personad",
		filepath.Join(nodesDir, "personad-darwin-amd64"):        "new-personad-amd64",
		filepath.Join(nodesDir, "persona-manager-darwin-arm64"): "new-manager",
		filepath.Join(nodesDir, "persona-node-darwin-arm64"):    "new-node-arm64",
		filepath.Join(nodesDir, "persona-link-darwin-arm64"):    "new-link-arm64",
		filepath.Join(nodesDir, "personad-linux-amd64"):         "new-linux",
	} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	releaseOfficialSigned = func(context.Context, string) bool { return false }
	releaseCodesignRun = func(_ context.Context, args ...string) ([]byte, error) {
		return []byte("Signature=adhoc\n# designated => cdhash H\"deadbeef\"\n"), nil
	}
	var signed []string
	ids := map[string]string{}
	newReleaseSigner = func(cfg update.MacSignConfig, program string) releaseDarwinSigner {
		return fakeReleaseSigner{
			cfg: cfg, program: program,
			onSign: func(c update.MacSignConfig, prog, path string) error {
				signed = append(signed, prog+":"+filepath.Base(path))
				ids[prog] = c.Identifier
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				return os.WriteFile(path, append(data, []byte("|signed")...), 0o755)
			},
		}
	}
	var checked []string
	releaseCheckBinary = func(_ context.Context, path string, _ *update.Manifest) error {
		checked = append(checked, filepath.Base(path))
		return nil
	}

	err := SignReleaseDarwin(t.Context(), filepath.Join(runtimeDir, update.MacSignFile), target, bin, map[string]string{
		"persona-hub":     hubProg,
		"persona-manager": mgrProg,
	}, nodesDir, &update.Manifest{Version: "0.13.0", Build: 202612090001})
	if err != nil {
		t.Fatalf("signReleaseDarwin() = %v", err)
	}

	// Custom node identifier applies only to personad / persona-node, never companion programs.
	if ids["personad"] != "com.example.personad" || ids["persona-node"] != "com.example.personad" {
		t.Fatalf("unexpected node identifiers: %+v", ids)
	}
	for _, companion := range []string{"persona-hub", "persona-manager", "persona-link"} {
		if ids[companion] != "" {
			t.Fatalf("%s unexpectedly inherited custom node identifier %q", companion, ids[companion])
		}
	}
	// Mirrored native binaries match byte-for-byte without signing twice.
	for _, pair := range [][2]string{
		{bin, filepath.Join(nodesDir, "personad-darwin-arm64")},
		{mgrProg, filepath.Join(nodesDir, "persona-manager-darwin-arm64")},
	} {
		a, _ := os.ReadFile(pair[0])
		b, _ := os.ReadFile(pair[1])
		if string(a) != string(b) || !strings.HasSuffix(string(a), "|signed") || strings.Count(string(a), "|signed") != 1 {
			t.Fatalf("mirrored bytes mismatch: %q vs %q", a, b)
		}
	}
	// Cross-arch Darwin and companion packages are signed; Linux stays untouched.
	for _, name := range []string{"personad-darwin-amd64", "persona-node-darwin-arm64", "persona-link-darwin-arm64"} {
		got, _ := os.ReadFile(filepath.Join(nodesDir, name))
		if !strings.HasSuffix(string(got), "|signed") {
			t.Fatalf("%s was not signed: %q", name, got)
		}
	}
	linuxGot, _ := os.ReadFile(filepath.Join(nodesDir, "personad-linux-amd64"))
	if string(linuxGot) != "new-linux" {
		t.Fatalf("linux package altered: %q", linuxGot)
	}
	wantChecked := map[string]bool{"personad": true, "persona-hub": true, "persona-manager": true, "persona-node-darwin-arm64": true}
	if len(checked) != len(wantChecked) {
		t.Fatalf("checked = %v, want %v (signed=%v)", checked, wantChecked, signed)
	}
	for _, c := range checked {
		if !wantChecked[c] {
			t.Fatalf("unexpected binary rechecked: %q", c)
		}
	}
}

func TestSignReleaseDarwinPreservesOfficialSignature(t *testing.T) {
	stubMacReleaseHooks(t)
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, update.MacSignFile), []byte(`{"identity":"Local Cert"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tmp, "installed-personad")
	bin := filepath.Join(tmp, "official-personad")
	_ = os.WriteFile(target, []byte("old"), 0o755)
	_ = os.WriteFile(bin, []byte("official"), 0o755)

	releaseOfficialSigned = func(context.Context, string) bool { return true }
	releaseCodesignRun = func(context.Context, ...string) ([]byte, error) {
		return []byte("not signed at all"), errors.New("exit 1")
	}
	called := false
	newReleaseSigner = func(cfg update.MacSignConfig, program string) releaseDarwinSigner {
		return fakeReleaseSigner{cfg: cfg, program: program, onSign: func(update.MacSignConfig, string, string) error {
			called = true
			return nil
		}}
	}
	if err := SignReleaseDarwin(t.Context(), filepath.Join(runtimeDir, update.MacSignFile), target, bin, nil, "", &update.Manifest{}); err != nil {
		t.Fatalf("signReleaseDarwin() = %v", err)
	}
	if called {
		t.Fatal("official signed release was re-signed")
	}
}

// A valid release signature alone does not establish continuity with an existing grant.
func TestSignReleaseDarwinChecksSignedReplacements(t *testing.T) {
	for _, tc := range []struct {
		name, program    string
		node, compatible bool
	}{
		{"compatible", "personad", false, true},
		{"hub", "personad", false, false},
		{"split hub", "persona-hub", false, false},
		{"manager", "persona-manager", false, false},
		{"node", "persona-node", true, false},
		{"packaged link", "persona-link", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubMacReleaseHooks(t)
			dir := t.TempDir()
			target := filepath.Join(dir, "personad")
			installed := filepath.Join(dir, tc.program)
			staged := filepath.Join(t.TempDir(), tc.program)
			var bin, nodes string
			programs := map[string]string{}
			switch {
			case tc.node:
				nodes = t.TempDir()
				name := update.PackageName(tc.program, "darwin-arm64")
				staged = filepath.Join(nodes, name)
				if tc.program == "persona-link" {
					t.Setenv("PERSONA_NODE_BINARIES", dir)
					installed = filepath.Join(dir, name)
				}
			case tc.program == "personad":
				bin = staged
			default:
				programs[tc.program] = staged
			}
			for path, data := range map[string]string{installed: "installed", staged: "release"} {
				if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			const requirement = `identifier "example.installed" and certificate leaf = H"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
			releaseOfficialSigned = func(context.Context, string) bool { return true }
			newReleaseSigner = func(update.MacSignConfig, string) releaseDarwinSigner {
				t.Fatal("must not replace an existing release signature")
				return nil
			}
			checked := false
			releaseCodesignRun = func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "-d" && args[len(args)-1] == installed {
					return []byte("designated => " + requirement + "\n"), nil
				}
				want := []string{"--verify", "--strict", "-R", "=" + requirement, staged}
				if !slices.Equal(args, want) {
					t.Fatalf("unexpected codesign arguments %q, want %q", args, want)
				}
				checked = true
				if !tc.compatible {
					return nil, errors.New("requirement mismatch")
				}
				return nil, nil
			}
			err := SignReleaseDarwin(t.Context(), filepath.Join(dir, update.MacSignFile), target, bin, programs, nodes, &update.Manifest{})
			if !checked {
				t.Fatal("skipped the installed requirement for a signed replacement")
			}
			if tc.compatible && err != nil {
				t.Fatal(err)
			}
			if !tc.compatible && (err == nil || !strings.Contains(err.Error(), "does not satisfy installed requirement")) {
				t.Fatalf("want requirement mismatch, got %v", err)
			}
			for path, want := range map[string]string{installed: "installed", staged: "release"} {
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Fatalf("changed %s: %q, %v", path, data, err)
				}
			}
		})
	}
}

func TestSignReleaseDarwinRefusesSilentDowngradeToAdHoc(t *testing.T) {
	stubMacReleaseHooks(t)
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(runtimeDir, 0o755)
	target := filepath.Join(tmp, "installed-personad")
	bin := filepath.Join(tmp, "adhoc-personad")
	_ = os.WriteFile(target, []byte("signed-old"), 0o755)
	_ = os.WriteFile(bin, []byte("adhoc-new"), 0o755)

	releaseOfficialSigned = func(context.Context, string) bool { return false }
	releaseCodesignRun = func(context.Context, ...string) ([]byte, error) {
		return []byte("Identifier=com.nwverse.personad\ndesignated => identifier \"com.nwverse.personad\" and certificate leaf = H\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"\n"), nil
	}
	err := SignReleaseDarwin(t.Context(), filepath.Join(runtimeDir, update.MacSignFile), target, bin, nil, "", &update.Manifest{})
	if err == nil || !strings.Contains(err.Error(), "ad-hoc signed") {
		t.Fatalf("err = %v, want ad-hoc downgrade refusal", err)
	}
}

func TestSignReleaseDarwinRejectsMismatchedInstalledRequirement(t *testing.T) {
	stubMacReleaseHooks(t)
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(runtimeDir, 0o755)
	_ = os.WriteFile(filepath.Join(runtimeDir, update.MacSignFile), []byte(`{"identity":"Wrong Cert"}`), 0o600)
	target := filepath.Join(tmp, "installed-personad")
	bin := filepath.Join(tmp, "adhoc-personad")
	_ = os.WriteFile(target, []byte("signed-old"), 0o755)
	_ = os.WriteFile(bin, []byte("adhoc-new"), 0o755)

	releaseOfficialSigned = func(context.Context, string) bool { return false }
	var capturedID string
	newReleaseSigner = func(cfg update.MacSignConfig, program string) releaseDarwinSigner {
		capturedID = cfg.Identifier
		return fakeReleaseSigner{cfg: cfg, program: program, onSign: func(update.MacSignConfig, string, string) error { return nil }}
	}
	releaseCodesignRun = func(_ context.Context, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "-d" {
			return []byte("Identifier=custom.hub\ndesignated => identifier \"custom.hub\" and certificate leaf = H\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"\n"), nil
		}
		return []byte("test-requirement: code failed to satisfy specified code requirement(s)"), errors.New("exit 3")
	}
	err := SignReleaseDarwin(t.Context(), filepath.Join(runtimeDir, update.MacSignFile), target, bin, nil, "", &update.Manifest{})
	if err == nil || !strings.Contains(err.Error(), "does not satisfy installed requirement") {
		t.Fatalf("err = %v, want requirement mismatch error", err)
	}
	if capturedID != "custom.hub" {
		t.Fatalf("identifier = %q, want installed identifier custom.hub", capturedID)
	}
}

func TestSignReleaseDarwinRejectsInvalidConfig(t *testing.T) {
	stubMacReleaseHooks(t)
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(runtimeDir, 0o755)
	_ = os.WriteFile(filepath.Join(runtimeDir, update.MacSignFile), []byte(`{"identity":"-"}`), 0o600)
	if err := SignReleaseDarwin(t.Context(), filepath.Join(runtimeDir, update.MacSignFile), filepath.Join(tmp, "p"), filepath.Join(tmp, "n"), nil, "", &update.Manifest{}); err == nil {
		t.Fatal("expected error for invalid node-signing.json")
	}
}
