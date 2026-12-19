package node

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/pelletier/go-toml/v2"
)

func (n *Node) codexRunHome(dir string) (string, error) {
	if n.dir != "" {
		if home, err := os.MkdirTemp(n.dir, launcherCheckDir); err == nil {
			return home, nil
		}
	}
	return os.MkdirTemp(dir, launcherCheckDir)
}

func codexCatalogEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy", "NODE_EXTRA_CA_CERTS",
			"SSL_CERT_FILE", "SSL_CERT_DIR", "SYSTEMROOT", "SystemRoot", "TMP", "TEMP", "TMPDIR", "LANG":
			return false
		default:
			return true
		}
	})
}

func writeCodexRunCatalog(ctx context.Context, run *exec.Cmd, home string) (string, error) {
	// Codex's bundled model metadata can register tools independently of
	// feature flags, including apply_patch and the clock. Read the installed
	// CLI's bundled catalog without credentials or a provider request. Keep its
	// model IDs, defaults and limits while removing those tool declarations.
	bin, env := run.Path, codexCatalogEnv()
	if runtime.GOOS == "windows" && strings.EqualFold(filepath.Base(bin), "pwsh.exe") {
		var err error
		bin, env, err = codexStartProgram(agentExecutableOnDisk("codex"), true, env)
		if err != nil {
			return "", err
		}
	}
	cmd := exec.CommandContext(ctx, bin, "debug", "models", "--bundled")
	cmd.Dir = home
	cmd.Env = append(env, "HOME="+home, "USERPROFILE="+home, "CODEX_HOME="+home,
		"PATH="+envValue(run.Env, "PATH"))
	catalog := &cappedBuffer{max: 4 << 20}
	cmd.Stdout = catalog
	killGroupOnCancel(cmd)
	if err := cmd.Run(); err != nil || catalog.dropped > 0 {
		return "", errors.New("codex: cannot read bundled model catalog")
	}
	data := codexToolFreeCatalog(catalog.buf)
	if len(data) == 0 {
		return "", errors.New("codex: invalid bundled model catalog")
	}
	return writeTempFile(home, "models.json", string(data))
}

func codexRunLogin(run *exec.Cmd, home string) (string, error) {
	profile := envValue(run.Env, "CODEX_HOME")
	if profile == "" {
		userHome := envValue(run.Env, "HOME")
		if runtime.GOOS == "windows" {
			userHome = cmp.Or(envValue(run.Env, "USERPROFILE"), userHome)
		}
		profile = filepath.Join(userHome, ".codex")
	}
	if !filepath.IsAbs(profile) {
		profile = filepath.Join(run.Dir, profile)
	}
	auth, err := os.ReadFile(filepath.Join(profile, "auth.json"))
	if os.IsNotExist(err) {
		if key := envValue(run.Env, "OPENAI_API_KEY"); key != "" && envValue(run.Env, "CODEX_API_KEY") == "" && envValue(run.Env, "OPENAI_BASE_URL") == "" {
			run.Env = append(withoutEnv(run.Env, []string{"CODEX_API_KEY"}), "CODEX_API_KEY="+key)
		}
		return profile, nil
	}
	if err != nil || os.WriteFile(filepath.Join(home, "auth.json"), auth, 0o600) != nil {
		return "", errors.New("codex: cannot copy login into isolated home")
	}
	return profile, nil
}

func prepareCodexExec(ctx context.Context, run *exec.Cmd, home string, p proto.ModelRunParams) error {
	catalogPath, err := writeCodexRunCatalog(ctx, run, home)
	if err != nil {
		return err
	}
	profile, err := codexRunLogin(run, home)
	if err != nil {
		return err
	}
	config, err := codexRunProvider(run, profile)
	if err != nil {
		return err
	}
	config["approval_policy"] = "never"
	config["mcp_servers"] = map[string]any{}
	config["web_search"] = "disabled"
	config["agents"] = map[string]int{"max_depth": 0}
	config["model_catalog_json"] = catalogPath
	config["tools"] = map[string]any{
		"experimental_request_user_input": map[string]bool{"enabled": false},
		"update_plan":                     map[string]bool{"enabled": false},
	}
	if p.Effort != "" && p.Effort != effortAuto {
		config["model_reasoning_effort"] = p.Effort
	}
	if p.System != "" {
		path, err := writeTempFile(run.Dir, "system.md", p.System)
		if err != nil {
			return err
		}
		config["model_instructions_file"] = path
	}
	raw, err := toml.Marshal(config)
	if err != nil {
		return errors.New("codex: cannot encode isolated configuration")
	}
	run.Env = append(withoutEnv(run.Env, []string{"CODEX_HOME"}), "CODEX_HOME="+home)
	return os.WriteFile(filepath.Join(home, "config.toml"), raw, 0o600)
}

func codexRunProvider(run *exec.Cmd, profile string) (map[string]any, error) {
	settings := map[string]any{}
	if envValue(run.Env, "CODEX_HOME") != "" || codexChoosesProvider(run.Args) {
		raw, err := os.ReadFile(filepath.Join(profile, "config.toml"))
		if !os.IsNotExist(err) && (err != nil || toml.Unmarshal(raw, &settings) != nil) {
			return nil, errors.New("codex: cannot read launcher provider configuration")
		}
	}
	config := map[string]any{}
	args := slices.Clone(run.Args[:1])
	for rest := run.Args[1:]; len(rest) > 0; {
		arg := rest[0]
		rest = rest[1:]
		var override string
		switch {
		case arg == "-c" || arg == "--config":
			if len(rest) == 0 {
				return nil, errors.New("codex: missing launcher configuration value")
			}
			override, rest = rest[0], rest[1:]
		case strings.HasPrefix(arg, "--config="):
			override = strings.TrimPrefix(arg, "--config=")
		case strings.HasPrefix(arg, "-c"):
			override = strings.TrimPrefix(arg[2:], "=")
		case arg == "--ignore-user-config":
			continue
		default:
			args = append(args, arg)
			continue
		}
		if err := setSourceOverride(settings, override); err != nil {
			return nil, err
		}
		key, _, _ := strings.Cut(override, "=")
		if key == "model" || key == "model_reasoning_effort" {
			config[key] = settings[key]
		}
	}
	run.Args = args
	if id, _ := settings["model_provider"].(string); id != "" {
		config["model_provider"] = id
		providers, _ := settings["model_providers"].(map[string]any)
		if provider, ok := providers[id].(map[string]any); ok {
			delete(provider, "model_catalog_url")
			config["model_providers"] = map[string]any{id: provider}
		}
	}
	return config, nil
}

func codexToolFreeCatalog(raw []byte) []byte {
	// Pass through metadata from this binary so its own model catalog
	// schema, pricing, context windows and reasoning defaults stay intact.
	var catalog struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if json.Unmarshal(raw, &catalog) != nil || len(catalog.Models) == 0 {
		return nil
	}
	for _, model := range catalog.Models {
		if len(model["slug"]) == 0 {
			return nil
		}
		model["shell_type"] = json.RawMessage(`"disabled"`)
		model["tool_mode"] = json.RawMessage(`"direct"`)
		model["multi_agent_version"] = json.RawMessage(`"disabled"`)
		model["apply_patch_tool_type"] = json.RawMessage(`null`)
		model["experimental_supported_tools"] = json.RawMessage(`[]`)
		model["supports_search_tool"] = json.RawMessage(`false`)
		model["supports_experimental_context"] = json.RawMessage(`false`)
	}
	data, _ := json.Marshal(catalog)
	return data
}
