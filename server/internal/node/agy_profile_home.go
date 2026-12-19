package node

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/node/agygeminidir"
	"github.com/nwverse/persona/server/internal/osproc"
)

var agyProfileSharedHome = []string{".ssh", ".gitconfig", ".config", ".local", ".agents", ".claude"}
var agyProfileSharedData = []string{"mcp", "persona-supervision", "builtin", "bin", "plugin_data", "plugin_cli_shims", "settings.json", "brain"}
var agyProfilePrivateData = []string{
	agy.LegacyTokenFile, agy.UnifiedTokenFile, agy.UnifiedSessionFile, "cache", "jetski_state.pbtxt", "installation_id", "conversations",
	"annotations", "daemon", "presence", "log", "crashes", "updater",
}

func agyProfileHome(home, id string) string {
	return filepath.Join(home, ".persona", agyProfileDir, id, "home")
}

func agyProfileData(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func openAgyPrivateDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	dir, err := openAgyProfileDir(parent, name, create)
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

func prepareAgyProfileHome(root *os.Root, home, id string, create bool) error {
	virtual, err := openAgyVirtualHome(root, id, create)
	if err != nil {
		return err
	}
	defer virtual.Close()
	data, err := openAgyProfileData(virtual, create)
	if err != nil {
		return err
	}
	defer data.Close()
	if err := checkAgyProfilePrivateData(data); err != nil {
		return err
	}
	if err := linkAgyProfileEntries(virtual, home, agyProfileSharedHome); err != nil {
		return err
	}
	return linkAgyProfileEntries(data, agyProfileData(home), agyProfileSharedData)
}

func openAgyVirtualHome(root *os.Root, id string, create bool) (*os.Root, error) {
	profile, err := openAgyPrivateDir(root, id, create)
	if err != nil {
		return nil, err
	}
	defer profile.Close()
	return openAgyPrivateDir(profile, "home", create)
}

func openAgyProfileData(virtual *os.Root, create bool) (*os.Root, error) {
	gemini, err := openAgyPrivateDir(virtual, ".gemini", create)
	if err != nil {
		return nil, err
	}
	defer gemini.Close()
	return openAgyPrivateDir(gemini, "antigravity-cli", create)
}

func checkAgyProfilePrivateData(data *os.Root) error {
	entries, err := fs.ReadDir(data.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type()&os.ModeSymlink != 0 &&
			(slices.Contains(agyProfilePrivateData, name) || strings.HasPrefix(name, "conversation_summaries.db")) {
			return errors.New("agy-profile: private data cannot be a symlink")
		}
	}
	return nil
}

func linkAgyProfileEntries(dest *os.Root, source string, names []string) error {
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

func enabledAgyProfileEnv(home, id string) (map[string]string, error) {
	if !validAgyProfileID(id) {
		return nil, errors.New("agy-profile: invalid profile ID")
	}
	root, err := openAgyProfileRegistry(home, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	profiles, err := readAgyProfiles(root)
	if err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		if profile.ID == id && profile.Enabled {
			if err := prepareAgyProfileHome(root, home, id, false); err != nil {
				return nil, err
			}
			return agyProfileEnv(agyProfileHome(home, id), id), nil
		}
	}
	return nil, errors.New("agy-profile: profile is missing or disabled")
}

func agyProfileEnv(home, id string) map[string]string {
	env := map[string]string{
		"HOME": home, "ANTIGRAVITY_CLI_CONFIG_DIR": agyProfileData(home),
		agy.FileSignInEnv: "1", "PERSONA_AGY_PROFILE": id,
		"GEMINI_API_KEY": "", "GOOGLE_API_KEY": "", "GOOGLE_APPLICATION_CREDENTIALS": "",
		"GOOGLE_GEMINI_BASE_URL": "", "PERSONA_AGY_MODEL_PROVIDER": "",
	}
	if runtime.GOOS == "windows" {
		env["USERPROFILE"] = home
	}
	return env
}

func agyProfileProcessEnv(base []string, env map[string]string) []string {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	out := withoutEnv(base, names)
	for name, value := range env {
		out = append(out, name+"="+value)
	}
	return out
}

// agyProfileIsolatedEnv is an account's environment for a model.run in iso: its file sign-in in iso's data directory,
// HOME replaced only when agy does not take the folder flag.
func agyProfileIsolatedEnv(base []string, iso agygeminidir.Isolation, id string) []string {
	if !iso.ByFlag() {
		return agyProfileRunEnv(base, iso.Home(), id)
	}
	env := agyProfileEnv("", id)
	delete(env, "HOME")
	delete(env, "USERPROFILE")
	env["ANTIGRAVITY_CLI_CONFIG_DIR"], env["AGY_CLI_DISABLE_AUTO_UPDATE"] = iso.DataDir(), "true"
	return agyProfileProcessEnv(base, env)
}

func agyProfileRunEnv(base []string, home, id string) []string {
	env := agyProfileEnv(home, id)
	env["AGY_CLI_DISABLE_AUTO_UPDATE"] = "true"
	return agyProfileProcessEnv(base, env)
}
