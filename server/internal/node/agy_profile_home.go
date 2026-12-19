package node

import (
	"os"

	"github.com/nwverse/persona/server/internal/agentexec/agy/profile"
	"github.com/nwverse/persona/server/internal/node/agygeminidir"
)

// Profile home/data layout and environment construction. The pure path,
// symlink and environment rules live in agentexec/agy/profile; the node root
// keeps the isolation-mode variant that depends on the node's agygeminidir.

var (
	agyProfileSharedHome  = profile.SharedHome
	agyProfileSharedData  = profile.SharedData
	agyProfilePrivateData = profile.PrivateData
)

func agyProfileHome(home, id string) string { return profile.HomeDir(home, id) }

func agyProfileData(home string) string { return profile.DataDir(home) }

func openAgyPrivateDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	return profile.OpenPrivateDir(parent, name, create)
}

func openAgyProfileDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	return profile.OpenDir(parent, name, create)
}

func prepareAgyProfileHome(root *os.Root, home, id string, create bool) error {
	return profile.PrepareHome(root, home, id, create)
}

func openAgyVirtualHome(root *os.Root, id string, create bool) (*os.Root, error) {
	return profile.VirtualHome(root, id, create)
}

func openAgyProfileData(virtual *os.Root, create bool) (*os.Root, error) {
	return profile.DataRoot(virtual, create)
}

func checkAgyProfilePrivateData(data *os.Root) error { return profile.CheckPrivateData(data) }

func linkAgyProfileEntries(dest *os.Root, source string, names []string) error {
	return profile.LinkEntries(dest, source, names)
}

func enabledAgyProfileEnv(home, id string) (map[string]string, error) {
	return profile.EnabledEnv(home, id)
}

func agyProfileEnv(home, id string) map[string]string { return profile.Env(home, id) }

func agyProfileProcessEnv(base []string, env map[string]string) []string {
	return profile.ProcessEnv(base, env)
}

func agyProfileRunEnv(base []string, home, id string) []string {
	return profile.RunEnv(base, home, id)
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
