package nodeupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOfficialSignaturePreservedWithoutResigning(t *testing.T) {
	oldReq, oldVerify := officialRequirement, officialVerify
	t.Cleanup(func() { officialRequirement, officialVerify = oldReq, oldVerify })
	officialRequirement = func(context.Context, string) ([]byte, error) {
		return []byte(`designated => identifier "com.nwverse.personad" and anchor apple generic and certificate leaf[subject.OU] = "TEAM"`), nil
	}
	officialVerify = func(context.Context, string) error { return nil }
	m, data, logs := signingManager(t, &fakeSigner{})
	id := receive(t, m, data, spec(data, "next"))
	if _, err := m.Commit(context.Background(), id, nil); err != nil {
		t.Fatal(err)
	}
	// Only macOS has codesign: elsewhere OfficialSigned is false, so the update is signed as any other (#9796).
	if runtime.GOOS != "darwin" {
		if logs.has("keeps its official release signature") || !logs.has("installs signed with the certificate") {
			t.Fatalf("off macOS the update must be signed as usual: %q", logs.lines)
		}
		return
	}
	if !logs.has("keeps its official release signature") {
		t.Fatalf("preservation not logged: %q", logs.lines)
	}
}

func TestOfficialSignatureMustVerifyBeforePreservation(t *testing.T) {
	oldReq, oldVerify := officialRequirement, officialVerify
	t.Cleanup(func() { officialRequirement, officialVerify = oldReq, oldVerify })
	officialRequirement = func(context.Context, string) ([]byte, error) {
		return []byte(`designated => identifier "com.nwverse.personad" and anchor apple generic and certificate leaf[subject.OU] = "TEAM"`), nil
	}
	officialVerify = func(context.Context, string) error { return errors.New("broken signature") }
	if OfficialSigned(context.Background(), "/tmp/example") || preserveOfficial(context.Background(), "/tmp/example") {
		t.Fatal("accepted an invalid official signature")
	}
}

func TestAdHocIsNotAnOfficialSignature(t *testing.T) {
	oldReq := officialRequirement
	t.Cleanup(func() { officialRequirement = oldReq })
	officialRequirement = func(context.Context, string) ([]byte, error) {
		return []byte(`designated => cdhash H"1234"`), nil
	}
	if OfficialSigned(context.Background(), "/tmp/example") {
		t.Fatal("accepted ad-hoc cdhash as an official signature")
	}
}

func TestInAppBundleDetection(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"", false},
		{"/Users/example/.persona/bin/persona-node", false},
		{"/usr/local/bin/personad", false},
		{"/tmp/foo.app", false},
		{"/tmp/.app/persona-node", false},
		{"/Applications/Persona Link.app/Contents/Helpers/persona-node", true},
		{"/Users/example/Applications/Persona Link.app/Contents/MacOS/persona-node", true},
		{"/Applications/Persona.App/Contents/Helpers/persona-node", true},
		{"/Applications/Outer.app/Contents/Applications/Inner.app/Contents/MacOS/persona-node", true},
	}
	for _, tc := range cases {
		if got := InAppBundle(tc.path); got != tc.want {
			t.Errorf("InAppBundle(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestMacLaunchdNewAndCommitBehavior(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd bundle guards run on macOS")
	}
	old, next := fixtures(t)
	oldExeHook := currentExecutable
	oldReq, oldVerify := officialRequirement, officialVerify
	t.Cleanup(func() {
		currentExecutable = oldExeHook
		officialRequirement, officialVerify = oldReq, oldVerify
	})
	setOfficial := func(official bool) {
		if official {
			officialRequirement = func(context.Context, string) ([]byte, error) {
				return []byte(`designated => identifier "com.nwverse.personad" and anchor apple generic and certificate leaf[subject.OU] = "TEAM"`), nil
			}
			officialVerify = func(context.Context, string) error { return nil }
		} else {
			officialRequirement = func(context.Context, string) ([]byte, error) {
				return []byte(`designated => cdhash H"1234"`), nil
			}
			officialVerify = func(context.Context, string) error { return nil }
		}
	}

	t.Run("bundle-refusal-skips-write-probe", func(t *testing.T) {
		tmp := t.TempDir()
		bundleHelpers := filepath.Join(tmp, "Persona Link.app", "Contents", "Helpers")
		if err := os.MkdirAll(bundleHelpers, 0o755); err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(bundleHelpers, "persona-node")
		if err := copyFile(old, exe); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(bundleHelpers, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(bundleHelpers, 0o755) })
		currentExecutable = func() (string, error) { return exe, nil }
		t.Setenv("XPC_SERVICE_NAME", "com.persona.node")
		setOfficial(true)

		m := New("old", func(string) {}, Options{Signer: &fakeSigner{}})
		t.Cleanup(m.Close)
		if ok, reason := m.Capability(); ok || reason != macAppBundleUpdate {
			t.Fatalf("Capability() = (%v, %q), want (false, %q)", ok, reason, macAppBundleUpdate)
		}
		if m.SignInstalled(t.Context()) {
			t.Fatal("SignInstalled modified a bundle binary")
		}
	})

	t.Run("adhoc-launchd-updates-remain-allowed", func(t *testing.T) {
		tmp := t.TempDir()
		exe := filepath.Join(tmp, "persona-node")
		if err := copyFile(old, exe); err != nil {
			t.Fatal(err)
		}
		currentExecutable = func() (string, error) { return exe, nil }
		t.Setenv("XPC_SERVICE_NAME", "com.persona.node")

		setOfficial(false)
		adhoc := New("old", func(string) {}, Options{})
		t.Cleanup(adhoc.Close)
		if ok, reason := adhoc.Capability(); !ok {
			t.Fatalf("ad-hoc launchd Capability() = (false, %q), want true", reason)
		}

		data, err := os.ReadFile(next)
		if err != nil {
			t.Fatal(err)
		}
		id := receive(t, adhoc, data, spec(data, "next"))
		res, err := adhoc.Commit(t.Context(), id, nil)
		if err != nil || !res.Accepted {
			t.Fatalf("ad-hoc launchd Commit() = %+v, %v", res, err)
		}
		if err := adhoc.RollbackKeepCurrent(id); err != nil {
			t.Fatalf("cleanup adhoc commit: %v", err)
		}

		// With explicit official signature on disk, ad-hoc and signed uploads can both stage cleanly.
		setOfficial(true)
		official := New("old", func(string) {}, Options{})
		t.Cleanup(official.Close)
		if ok, reason := official.Capability(); !ok {
			t.Fatalf("official launchd Capability() = (false, %q), want true", reason)
		}
		id2 := receive(t, official, data, spec(data, "next"))
		setOfficial(false)
		res2, err := official.Commit(t.Context(), id2, nil)
		if err != nil || !res2.Accepted {
			t.Fatalf("official->adhoc stage Commit() = %+v, %v", res2, err)
		}
		if err := official.RollbackKeepCurrent(id2); err != nil {
			t.Fatalf("cleanup official commit: %v", err)
		}
	})

	t.Run("signer-fallback-installs-adhoc", func(t *testing.T) {
		tmp := t.TempDir()
		exe := filepath.Join(tmp, "persona-node")
		if err := copyFile(old, exe); err != nil {
			t.Fatal(err)
		}
		currentExecutable = func() (string, error) { return exe, nil }
		t.Setenv("XPC_SERVICE_NAME", "com.persona.node")
		setOfficial(false)

		m := New("old", func(string) {}, Options{
			Signer: &fakeSigner{certErr: errors.New("certificate unavailable")},
		})
		t.Cleanup(m.Close)
		if ok, reason := m.Capability(); !ok {
			t.Fatalf("Capability() = (false, %q), want true", reason)
		}
		data, err := os.ReadFile(next)
		if err != nil {
			t.Fatal(err)
		}
		id := receive(t, m, data, spec(data, "next"))
		res, err := m.Commit(t.Context(), id, nil)
		if err != nil || !res.Accepted {
			t.Fatalf("fallback Commit() = %+v, %v", res, err)
		}
		if !signedAs(exe, "adhoc") {
			t.Fatal("fallback did not install ad-hoc copy")
		}
		if err := m.RollbackKeepCurrent(id); err != nil {
			t.Fatalf("cleanup fallback: %v", err)
		}
	})
}

func TestSignInstalledPreservesOfficialSignature(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("official signature preservation runs on macOS")
	}
	oldReq, oldVerify := officialRequirement, officialVerify
	t.Cleanup(func() { officialRequirement, officialVerify = oldReq, oldVerify })
	officialRequirement = func(context.Context, string) ([]byte, error) {
		return []byte(`designated => identifier "com.nwverse.personad" and certificate leaf = H"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`), nil
	}
	officialVerify = func(context.Context, string) error { return nil }
	m, _, _ := signingManager(t, &fakeSigner{})
	before := hash(t, m.exe)
	if m.SignInstalled(t.Context()) {
		t.Fatal("SignInstalled overwrote a verified certificate-backed signature")
	}
	if hash(t, m.exe) != before {
		t.Fatal("executable bytes changed despite verified certificate-backed signature")
	}
}
