package profile

import (
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// OpenRegistry opens (and optionally creates) the private profile registry root.
func OpenRegistry(home string, create bool) (*os.Root, error) {
	return openAgyProfileRegistry(home, create)
}

// OpenDir opens a named directory under a parent root with the create/mode checks.
func OpenDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	return openAgyProfileDir(parent, name, create)
}

// OpenPrivateDir opens a 0700-private directory under a parent root.
func OpenPrivateDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	return openAgyPrivateDir(parent, name, create)
}

// ReadRegistry reads and validates the profile registry.
func ReadRegistry(root *os.Root) ([]Profile, error) {
	ps, err := readAgyProfiles(root)
	if err != nil {
		return nil, err
	}
	out := make([]Profile, len(ps))
	for i, p := range ps {
		out[i] = p
	}
	return out, nil
}

// WriteRegistry atomically writes the profile registry.
func WriteRegistry(root *os.Root, profiles []Profile) error {
	ps := make([]profile, len(profiles))
	for i, p := range profiles {
		ps[i] = p
	}
	return writeAgyProfiles(root, ps)
}

// WriteFile atomically writes a JSON file in root.
func WriteFile(root *os.Root, name string, value any) error {
	return writeAgyProfileFile(root, name, value)
}

// LockRegistry acquires the registry or per-profile lock file.
func LockRegistry(root *os.Root, name string) (*os.File, error) {
	return lockAgyProfiles(root, name)
}

// PrepareHome prepares a profile's virtual HOME and shared links.
func PrepareHome(root *os.Root, home, id string, create bool) error {
	return prepareAgyProfileHome(root, home, id, create)
}

// VirtualHome opens the virtual HOME root for id.
func VirtualHome(root *os.Root, id string, create bool) (*os.Root, error) {
	return openAgyVirtualHome(root, id, create)
}

// DataRoot opens the profile's Antigravity data directory.
func DataRoot(virtual *os.Root, create bool) (*os.Root, error) {
	return openAgyProfileData(virtual, create)
}

// WriteStatusFor writes the status report for an explicit profile set.
func WriteStatusFor(home, id string, asJSON bool, out io.Writer, profiles []Profile) error {
	ps := make([]profile, len(profiles))
	for i, p := range profiles {
		ps[i] = p
	}
	return writeAgyProfileStatus(home, id, asJSON, out, ps)
}

// ClearSignIn removes a profile's sign-in and conversation index files.
// A profile whose on-disk virtual HOME or data directory was already deleted is
// treated as already clear so deletion can still unregister the registry entry.
func ClearSignIn(root *os.Root, id string) error {
	home, err := openAgyVirtualHome(root, id, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer home.Close()
	data, err := openAgyProfileData(home, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer data.Close()
	for _, name := range []string{TokenFile, "antigravity-oauth-token-unified", "antigravity-oauth-token-unified-session", "conversations", "conversation_summaries.db", "conversation_summaries.db-shm", "conversation_summaries.db-wal", "conversation_summaries.db-journal"} {
		if err := data.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

// PoolModeFile is the cross-account scheduling mode file name.
const PoolModeFile = "pool-mode.json"

// ReadPoolMode reads the persisted scheduling mode, defaulting to explicit.
func ReadPoolMode(home string) assistantwire.AgyPoolMode {
	if root, err := OpenRegistry(home, false); err == nil {
		defer root.Close()
		if info, err := root.Lstat(PoolModeFile); err == nil && info.Mode().IsRegular() && info.Size() <= 64 {
			var mode assistantwire.AgyPoolMode
			if data, err := root.ReadFile(PoolModeFile); err == nil && json.Unmarshal(data, &mode) == nil && mode.CrossAccount() {
				return mode
			}
		}
	}
	return assistantwire.AgyPoolExplicit
}
