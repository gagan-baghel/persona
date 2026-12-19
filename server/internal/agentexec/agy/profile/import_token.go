package profile

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	agy "github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/osproc"
)

// This file owns the file-storage sign-in import for a managed Antigravity
// profile. It mirrors the on-disk layout the node profile store manages under
// <home>/.persona/agy-profiles and the native CLI data directory; keeping the
// navigation here lets the node root package stay at its size baseline while
// the command wiring stays a thin call. The lock file and registry format are
// the same ones the node login/add/remove flows use, so an import serializes
// with a login and reads the same registered-profile list.

const (
	profileDir      = "agy-profiles"
	profileRegistry = "profiles.json"
)

var profileIDRe = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,31}$`)

var (
	profileSharedHome  = []string{".ssh", ".gitconfig", ".config", ".local", ".agents", ".claude"}
	profileSharedData  = []string{"mcp", "persona-supervision", "builtin", "bin", "plugin_data", "plugin_cli_shims", "settings.json", "brain"}
	profilePrivateData = []string{
		agy.LegacyTokenFile, agy.UnifiedTokenFile, agy.UnifiedSessionFile, "cache", "jetski_state.pbtxt", "installation_id", "conversations",
		"annotations", "daemon", "presence", "log", "crashes", "updater",
	}
)

func validProfileID(id string) bool {
	return profileIDRe.MatchString(id) && id != "default" && id != "native"
}

func validProfileName(name string) bool {
	return len(name) <= 128 && !strings.ContainsAny(name, "@\r\n\t\x00")
}

type registryProfile struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// ImportToken copies the agy file-storage token at source into profile id's
// private sign-in. replace allows overwriting a sign-in the profile already
// has; a profile on agy's newer unified sign-in is never overwritten. It
// returns the imported sign-in's identity digest, never its contents.
func ImportToken(home, id, source string, replace bool) (string, error) {
	if !validProfileID(id) {
		return "", errors.New("agy-profile: invalid profile ID")
	}
	contents, err := ReadPrivateFile(source)
	if err != nil {
		return "", err
	}
	identity, valid := agy.ParseToken(string(contents))
	if !valid || !strings.HasPrefix(strings.TrimSpace(string(contents)), "{") {
		return "", errors.New("agy-profile: the file is not an Antigravity sign-in token")
	}
	root, err := openRegistryRoot(home)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	lock, err := lockLogin(root, id)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	profiles, err := readRegistry(root)
	if err != nil {
		return "", err
	}
	registered := false
	for _, p := range profiles {
		registered = registered || p.ID == id
	}
	if !registered {
		return "", ErrNotFound
	}
	if err := prepareHome(root, home, id); err != nil {
		return "", err
	}
	virtual, err := openVirtualHome(root, id)
	if err != nil {
		return "", err
	}
	defer virtual.Close()
	data, err := openDataDir(virtual)
	if err != nil {
		return "", err
	}
	defer data.Close()
	for _, name := range []string{agy.UnifiedSessionFile, agy.UnifiedTokenFile} {
		if _, err := data.Lstat(name); err == nil {
			return "", errors.New("agy-profile: this profile uses Antigravity's newer sign-in; sign it in with agy-profile login")
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if info, err := data.Lstat(agy.LegacyTokenFile); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("agy-profile: the profile's sign-in is not a regular file")
		}
		if !replace {
			return "", errors.New("agy-profile: the profile is already signed in; pass --replace to overwrite it")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := ReplaceFile(data, agy.LegacyTokenFile, contents); err != nil {
		return "", err
	}
	return identity, nil
}

func openRegistryRoot(home string) (*os.Root, error) {
	if !filepath.IsAbs(home) {
		return nil, errors.New("agy-profile: an absolute home directory is required")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	persona, err := openProfileDir(root, ".persona")
	if err != nil {
		return nil, err
	}
	defer persona.Close()
	return openPrivateDir(persona, profileDir)
}

func openProfileDir(parent *os.Root, name string) (*os.Root, error) {
	disk, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !disk.IsDir() {
		return nil, errors.New("agy-profile: expected a directory without symlinks")
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(disk, opened) {
		dir.Close()
		return nil, errors.New("agy-profile: directory changed during access")
	}
	return dir, nil
}

func openPrivateDir(parent *os.Root, name string) (*os.Root, error) {
	dir, err := openProfileDir(parent, name)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat(".")
	if err != nil || (osproc.PosixFileMode && info.Mode().Perm() != 0o700) {
		dir.Close()
		return nil, errors.New("agy-profile: private directory must have mode 0700")
	}
	return dir, nil
}

func readRegistry(root *os.Root) ([]registryProfile, error) {
	info, err := root.Lstat(profileRegistry)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || osproc.PosixFileMode && info.Mode().Perm() != 0o600 {
		return nil, errors.New("agy-profile: registry must be a regular file with mode 0600")
	}
	data, err := root.ReadFile(profileRegistry)
	if err != nil {
		return nil, err
	}
	var profiles []registryProfile
	if err := json.Unmarshal(data, &profiles); err != nil {
		return nil, errors.New("agy-profile: invalid registry")
	}
	seen := make(map[string]bool, len(profiles))
	for _, p := range profiles {
		if !validProfileID(p.ID) || !validProfileName(p.DisplayName) || seen[p.ID] {
			return nil, errors.New("agy-profile: invalid registry entry")
		}
		seen[p.ID] = true
	}
	return profiles, nil
}

func lockLogin(root *os.Root, id string) (*os.File, error) {
	name := id + ".login.lock"
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("agy-profile: invalid registry lock")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return link.LockFileHandle(filepath.Join(root.Name(), name), false)
}

func profileHome(home, id string) string {
	return filepath.Join(home, ".persona", profileDir, id, "home")
}

func hostDataDir(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func openVirtualHome(root *os.Root, id string) (*os.Root, error) {
	profile, err := openPrivateDir(root, id)
	if err != nil {
		return nil, err
	}
	defer profile.Close()
	return openPrivateDir(profile, "home")
}

func openDataDir(virtual *os.Root) (*os.Root, error) {
	gemini, err := openPrivateDir(virtual, ".gemini")
	if err != nil {
		return nil, err
	}
	defer gemini.Close()
	return openPrivateDir(gemini, "antigravity-cli")
}

func prepareHome(root *os.Root, home, id string) error {
	virtual, err := openVirtualHome(root, id)
	if err != nil {
		return err
	}
	defer virtual.Close()
	data, err := openDataDir(virtual)
	if err != nil {
		return err
	}
	defer data.Close()
	if err := checkPrivateData(data); err != nil {
		return err
	}
	if err := linkEntries(virtual, home, profileSharedHome); err != nil {
		return err
	}
	return linkEntries(data, hostDataDir(home), profileSharedData)
}

func checkPrivateData(data *os.Root) error {
	entries, err := fs.ReadDir(data.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type()&os.ModeSymlink != 0 &&
			(slices.Contains(profilePrivateData, name) || strings.HasPrefix(name, "conversation_summaries.db")) {
			return errors.New("agy-profile: private data cannot be a symlink")
		}
	}
	return nil
}

func linkEntries(dest *os.Root, source string, names []string) error {
	for _, name := range names {
		target := filepath.Join(source, name)
		if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		err := dest.Symlink(target, name)
		if errors.Is(err, os.ErrExist) {
			if existing, err := dest.Readlink(name); err == nil && existing != target {
				return errors.New("agy-profile: unexpected shared symlink target")
			}
		} else if err != nil {
			return err
		}
	}
	return nil
}
