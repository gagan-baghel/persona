package profile_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec/agy/profile"
)

// orphanedProfileDir removes the on-disk directory that ClearSignIn opens.
// The registry record stays behind, matching a profile whose data was already
// deleted outside Persona.
func orphanedProfileDir(t *testing.T, home, id string, which string) {
	t.Helper()
	var target string
	switch which {
	case "home":
		target = profile.HomeDir(home, id)
	case "data":
		target = filepath.Join(profile.HomeDir(home, id), ".gemini", "antigravity-cli")
	default:
		t.Fatalf("unknown missing directory %q", which)
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatalf("remove %s directory %s: %v", which, target, err)
	}
}

func TestClearSignInToleratesMissingDirectories(t *testing.T) {
	for _, which := range []string{"home", "data"} {
		t.Run(which, func(t *testing.T) {
			home := t.TempDir()
			const id = "work"
			if err := profile.AddAgyProfile(home, id, "Work", 0); err != nil {
				t.Fatalf("AddAgyProfile: %v", err)
			}
			orphanedProfileDir(t, home, id, which)

			root, err := profile.OpenRegistry(home, false)
			if err != nil {
				t.Fatalf("OpenRegistry: %v", err)
			}
			defer root.Close()
			if err := profile.ClearSignIn(root, id); err != nil {
				t.Fatalf("ClearSignIn with missing %s directory = %v, want nil", which, err)
			}
		})
	}
}

func TestRemoveWithClearSignInClearsOrphanedProfile(t *testing.T) {
	for _, which := range []string{"home", "data"} {
		t.Run(which, func(t *testing.T) {
			home := t.TempDir()
			const id = "work"
			if err := profile.AddAgyProfile(home, id, "Work", 0); err != nil {
				t.Fatalf("AddAgyProfile: %v", err)
			}
			orphanedProfileDir(t, home, id, which)

			// profile.ClearSignIn is the exact cleanup the node delete RPC wires
			// through clearAgyProfileSignInAndIndex.
			err := profile.RemoveWith(home, id, func(string) error { return nil }, profile.ClearSignIn, false)
			if err != nil {
				t.Fatalf("RemoveWith with missing %s directory = %v, want nil", which, err)
			}
			profiles, err := profile.Load(home)
			if err != nil {
				t.Fatalf("Load after remove: %v", err)
			}
			if len(profiles) != 0 {
				t.Fatalf("registry still holds %d profile(s) after orphan delete: %+v", len(profiles), profiles)
			}
		})
	}
}
