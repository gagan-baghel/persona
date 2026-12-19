package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const claudePowerShellToolEnv = "CLAUDE_CODE_USE_POWERSHELL_TOOL"

// claudePowerShellPolicy changes only the session overlay; the user's profile files stay untouched.
func claudePowerShellPolicy(settings map[string]any, pwsh string) error {
	env, ok := settings["env"].(map[string]any)
	if settings["env"] != nil && !ok {
		return errors.New("Claude settings.env must be an object")
	}
	if env == nil {
		env = map[string]any{}
	}
	path := os.Getenv("PATH")
	for key, value := range env {
		if strings.EqualFold(key, "PATH") {
			var valid bool
			path, valid = value.(string)
			if !valid {
				return errors.New("Claude settings PATH must be a string")
			}
			delete(env, key)
		}
	}
	env[claudePowerShellToolEnv] = "1"
	prefix := filepath.Dir(pwsh)
	if !strings.EqualFold(strings.Split(path, string(os.PathListSeparator))[0], prefix) {
		path = prefix + string(os.PathListSeparator) + path
	}
	env["PATH"] = path
	settings["env"], settings["defaultShell"] = env, "powershell"

	return nil
}

func claudePowerShellSettings(ctx context.Context, dir, settings, cwd, home string) (string, error) {
	if runtime.GOOS != "windows" {
		return settings, nil
	}
	if dir == "" {
		return "", errors.New("Claude PowerShell policy requires the node data directory")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	pwsh, err := windowsLoginShell()
	if err != nil {
		return "", err
	}
	merged := map[string]any{}
	if settings != "" {
		merged, err = readLauncherSettings(settings, cwd, home)
		if err != nil {
			return "", errors.New("cannot read Claude session settings for the PowerShell policy")
		}
		if merged == nil {
			merged = map[string]any{}
		}
	}
	if err := claudePowerShellPolicy(merged, pwsh); err != nil {
		return "", err
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return "", err
	}
	return writeModelSettings(dir, "powershell-tools", raw)
}

func (n *Node) claudePowerShellStartSettings(ctx context.Context, launcher, cwd, settings string) (string, error) {
	if runtime.GOOS != "windows" {
		return settings, nil
	}
	if _, managed := n.managedLauncher(launcher); !managed && launcher != "" && launcher != "claude" {
		// An opaque launcher owns its settings/authentication. Prefer PowerShell
		// through process environment without replacing its configuration.
		return settings, nil
	}

	return claudePowerShellSettings(ctx, n.dir, settings, cwd, n.home)
}

func claudePowerShellArgs(ctx context.Context, dir string, argv []string) ([]string, error) {
	if runtime.GOOS != "windows" {
		return argv, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	path, err := claudePowerShellSettings(ctx, dir, settingsArg(argv), cwd, home)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(argv)+2)
	boundary := len(argv)
	for i, arg := range argv {
		if arg == "--" {
			boundary = i
			break
		}
	}
	for i := 0; i < boundary; i++ {
		if argv[i] == "--settings" {
			if i+1 >= boundary {
				return nil, errors.New("Claude --settings requires a value before the prompt separator")
			}
			i++
			continue
		}
		if !strings.HasPrefix(argv[i], "--settings=") {
			out = append(out, argv[i])
		}
	}
	out = append(out, "--settings", path)
	return append(out, argv[boundary:]...), nil
}
