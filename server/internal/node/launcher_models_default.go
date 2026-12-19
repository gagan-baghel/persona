package node

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Claude's initialize catalog marks its account recommendation as "default",
// even when the launcher's own --settings selects another model. Keep that
// native alias and its resolution, but identify the model a launch with no
// override uses. An uncertain match leaves the catalog alone and supplies no profile metadata.
func (n *Node) launcherSettingsModelDefault(ctx context.Context, launcher, cwd string, models []proto.AgentModel) ([]proto.AgentModel, *proto.LocalCLIDefault) {
	own := n.launcherOwnSettings(ctx, launcher)
	if own == "" {
		return models, nil
	}
	settings, err := readLauncherSettings(own, cwd, n.home)
	if err != nil || claudeSettingsModel(settings) == "" {
		return models, nil
	}
	// A wrapper we cannot inspect may add a model/effort flag or inherit a different environment. Its native
	// catalog stays authoritative; a settings file alone cannot establish what a new conversation will run.
	p, err := n.launcherProbe(ctx, launcher)
	if err != nil || p.Agent != "claude" || p.envUnknown {
		return models, nil
	}
	if p.File != "" && p.Shell == nil {
		// The static wrapper probe sees its flags and exports. Read the inherited shell separately.
		shell, err := shellEnvProbe(ctx)
		if err != nil {
			return models, nil
		}
		p.Shell = shell.Shell
	}
	env, known := n.launcherModelEnvironment(p, cwd)
	if !known {
		return models, nil
	}
	models, selected := configuredClaudeModelDefault(settings, env, p.Args, models)
	if selected < 0 {
		return models, nil
	}
	model := models[selected]
	local := &proto.LocalCLIDefault{Model: model.Resolved, Effort: model.DefaultEffort}
	if model.ID != "default" {
		local.Model = cmp.Or(local.Model, model.ID)
		if model.Name != local.Model {
			local.ModelName = model.Name
		}
	}
	if path := scriptShown(shellPath(strings.TrimSpace(own), n.home), n.home); strings.HasPrefix(path, "~/") {
		local.OriginFile = path
	}
	return models, local
}

// launcherModelEnvironment includes the shell's inherited variables, the launcher's changes and its profile's
// settings env. The explicit --settings env is applied last by configuredClaudeModelDefault.
func (n *Node) launcherModelEnvironment(p Probe, cwd string) (map[string]string, bool) {
	if p.Shell == nil {
		return nil, false
	}
	env := maps.Clone(p.Shell)
	for _, key := range p.Unset {
		delete(env, key)
	}
	maps.Copy(env, p.Env)
	dir := filepath.Join(n.home, ".claude")
	if value := env["CLAUDE_CONFIG_DIR"]; value != "" {
		var known bool
		dir, known = absConfigDir(value, n.home)
		if !known {
			return nil, false
		}
	}
	user, err := readLauncherSettings(filepath.Join(dir, "settings.json"), cwd, n.home)
	if err != nil && !os.IsNotExist(err) {
		return nil, false
	}
	maps.Copy(env, settingsEnv(user))
	return env, true
}

func configuredClaudeModelDefault(settings map[string]any, inherited map[string]string, args []string, models []proto.AgentModel) ([]proto.AgentModel, int) {
	model := claudeSettingsModel(settings)
	if model == "" {
		return models, -1
	}
	env := make(map[string]string, len(inherited))
	maps.Copy(env, inherited)
	maps.Copy(env, settingsEnv(settings))
	override := modelArg(args)
	if override == "" {
		override = env["ANTHROPIC_MODEL"]
	}
	if override != "" && override != model {
		return models, -1 // the effective command or environment declares another default
	}
	out, selected := configuredModelDefault(model, models)
	if selected < 0 {
		return models, selected
	}
	// Environment beats --effort, which beats the persisted default. An unknown or unsupported override is not
	// permission to display the lower-priority setting; keep the native catalog's effort in that case.
	effort := env["CLAUDE_CODE_EFFORT_LEVEL"]
	if effort == "" {
		effort = claudeCatalogEffortArg(args)
	}
	if effort == "" {
		// A saved per-model level beats effortLevel in the same file. Native matching also covers aliases, dated
		// snapshots and provider-specific IDs; keep its answer whenever that matching may apply.
		if value, present := settings["modelSettings"]; present {
			perModel, readable := value.(map[string]any)
			if !readable || len(perModel) > 0 {
				return out, selected
			}
		}
		if configured, _ := settings["effortLevel"].(string); configured != effortAuto {
			for _, setting := range claudeSettings {
				if setting.Key == "effortLevel" && slices.Contains(setting.Options, configured) {
					effort = configured
				}
			}
		}
	}
	if slices.Contains(out[selected].Efforts, effort) {
		out[selected].DefaultEffort = effort
	}
	return out, selected
}

// claudeSettingsModel finds a default declared by an explicit settings file, including env-only profiles.
func claudeSettingsModel(settings map[string]any) string {
	model, _ := settings["model"].(string)
	envModel, _ := settingValue(settings, "env.ANTHROPIC_MODEL").(string)
	model = cmp.Or(strings.TrimSpace(model), strings.TrimSpace(envModel))
	if !proto.ValidModelID(model) {
		return ""
	}
	return model
}

func (n *Node) launcherCodexModelConfig(ctx context.Context, launcher string) (home, model, effort, stamp string) {
	if managed, ok := n.managedLauncher(launcher); ok && managed.AgentType() == "codex" {
		env := managedEnv(managed)
		argv := launchArgv("codex", nil, managed.Args, "", managed.Model, env, "")
		return codexCatalogConfig(argv, append(withoutEnv(os.Environ(), envClearFor(managed)), env...), n.home)
	}
	p, err := n.keptProbe(ctx, launcher)
	if err != nil || p.Agent != "codex" || p.Shell == nil {
		return "", "", "", ""
	}
	env := maps.Clone(p.Shell)
	for _, key := range p.Unset {
		delete(env, key)
	}
	maps.Copy(env, p.Env)
	return codexCatalogConfig(append([]string{"codex"}, p.Args...), envList(env), n.home)
}

func codexCatalogConfig(argv, env []string, home string) (codexHome, model, effort, stamp string) {
	if codexOnRemote(argv) {
		return "", "", "", ""
	}
	config, err := codexSourceConfig(argv, env, os.TempDir(), home)
	if err != nil {
		return "", "", "", ""
	}
	home = cmp.Or(envValue(env, "HOME"), envValue(env, "USERPROFILE"), home)
	codexHome = cmp.Or(envValue(env, "CODEX_HOME"), filepath.Join(home, ".codex"))
	model, _ = config["model"].(string)
	effort, _ = config["model_reasoning_effort"].(string)
	if override := modelArg(argv); override != "" {
		model = override
	}
	raw, _ := json.Marshal(config)
	return codexHome, model, effort, fmt.Sprintf("%x", sha256.Sum256(raw))
}

func configuredCodexModelDefault(model, effort string, models []proto.AgentModel) []proto.AgentModel {
	if !proto.ValidModelID(model) {
		return models
	}
	out, selected := configuredModelDefault(model, models)
	if selected >= 0 && effort != "" && slices.Contains(out[selected].Efforts, effort) {
		out[selected].DefaultEffort = effort
	}
	return out
}

func configuredModelDefault(model string, models []proto.AgentModel) ([]proto.AgentModel, int) {
	// An exact ID is the explicit selection; only without one may a uniquely
	// resolved alias stand for it. Several aliases for one model are ambiguous.
	match := func(exact bool) int {
		found := -1
		for i, m := range models {
			if exact && m.ID == model || !exact && m.Resolved == model {
				if found >= 0 {
					return -2
				}
				found = i
			}
		}
		return found
	}
	selected := match(true)
	if selected == -1 {
		selected = match(false)
	}
	if selected < 0 {
		return models, selected
	}
	out := slices.Clone(models)
	for i := range out {
		out[i].Default = i == selected
	}
	return out, selected
}

// As modelArg does for --model, only flags before the prompt separator affect the invocation.
func claudeCatalogEffortArg(args []string) string {
	var effort string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return effort
		case a == "--effort" && i+1 < len(args):
			i++
			effort = args[i]
		case strings.HasPrefix(a, "--effort="):
			effort = strings.TrimPrefix(a, "--effort=")
		}
	}
	return effort
}

// localCLIDefault returns read-only local CLI config metadata (and any warning) for unmanaged launchers.
func (n *Node) localCLIDefault(agent, name string, models []proto.AgentModel) *proto.LocalCLIDefault {
	if n.home == "" {
		return nil
	}
	if _, managed := n.managedLauncher(name); managed {
		return nil
	}
	defaultModelRow := func(targetID string) *proto.AgentModel {
		if targetID != "" {
			for i := range models {
				if models[i].ID == targetID {
					return &models[i]
				}
			}
			for i := range models {
				if models[i].Resolved == targetID {
					return &models[i]
				}
			}
		}
		for i := range models {
			if models[i].Default {
				return &models[i]
			}
		}
		return nil
	}
	switch agent {
	case "codex":
		return codexLocalDefault(n.codexHome(), models)
	case "claude":
		raw, err := n.readClaudeSettings()
		if err != nil {
			raw = map[string]any{}
		}
		cfgModel, _ := settingValue(raw, "model").(string)
		cfgModel = strings.TrimSpace(cfgModel)
		defRow := defaultModelRow(cfgModel)
		modelID := cfgModel
		modelName := ""
		if defRow != nil {
			if modelID == "" {
				if defRow.ID == "default" && defRow.Resolved != "" {
					modelID = defRow.Resolved
				} else if defRow.ID != "default" {
					modelID = cmp.Or(defRow.Resolved, defRow.ID)
				}
			}
			if defRow.ID != "default" && defRow.Name != "" && defRow.Name != modelID {
				modelName = defRow.Name
			}
		}
		out := &proto.LocalCLIDefault{
			Model:          modelID,
			ModelName:      modelName,
			OriginFile:     "~/.claude/settings.json",
			SettingsTarget: "claude",
		}
		rawEffort, _ := settingValue(raw, "effortLevel").(string)
		rawEffort = strings.TrimSpace(rawEffort)
		switch {
		case rawEffort == "max":
			out.Warning = i18n.T(i18n.Lang("en"), "claude-settings.effort_max_ignored")
			if defRow != nil {
				out.Effort = defRow.DefaultEffort
			}
		case rawEffort != "" && rawEffort != effortAuto:
			out.Effort = rawEffort
		case defRow != nil:
			out.Effort = defRow.DefaultEffort
		}
		return out
	case agyAgent:
		raw, err := readSettingsFile(n.agyConfigPath())
		if err != nil {
			raw = map[string]any{}
		}
		cfgModel, _ := settingValue(raw, "model").(string)
		cfgModel = strings.TrimSpace(cfgModel)
		var defRow *proto.AgentModel
		if cfgModel != "" {
			for i := range models {
				if models[i].ID == cfgModel || models[i].Name == cfgModel {
					defRow = &models[i]
					break
				}
			}
		}
		if defRow == nil {
			defRow = defaultModelRow("")
		}
		modelID := cfgModel
		modelName := ""
		effort := ""
		if defRow != nil {
			modelID = cmp.Or(defRow.ID, cfgModel)
			if defRow.Name != "" && defRow.Name != modelID {
				modelName = defRow.Name
			}
			effort = defRow.DefaultEffort
		}
		var orch *proto.OrchestratorConfig
		if proto.IsOrchestratorModelID(modelID) {
			effort = ""
			orch = parseAgyOrchestratorSettings(raw, models)
		}
		return &proto.LocalCLIDefault{
			Model:          modelID,
			ModelName:      modelName,
			Effort:         effort,
			Orchestrator:   orch,
			OriginFile:     "~/.gemini/antigravity-cli/settings.json",
			SettingsTarget: agyAgent,
		}
	case ompAgent:
		b, err := os.ReadFile(n.ompConfigPath())
		var vals map[string]any
		if err == nil {
			vals = yamlSimpleParse(string(b))
		}
		modelID, _ := vals["modelRoles.default"].(string)
		modelID = strings.TrimSpace(modelID)
		effort, _ := vals["defaultThinkingLevel"].(string)
		effort = strings.TrimSpace(effort)
		defRow := defaultModelRow(modelID)
		if modelID == "" && defRow != nil {
			modelID = defRow.ID
		}
		modelName := ""
		if defRow != nil && defRow.Name != "" && defRow.Name != modelID {
			modelName = defRow.Name
		}
		if (effort == "" || effort == effortAuto) && defRow != nil {
			effort = defRow.DefaultEffort
		}
		return &proto.LocalCLIDefault{
			Model:          modelID,
			ModelName:      modelName,
			Effort:         effort,
			OriginFile:     "~/.omp/agent/config.yml",
			SettingsTarget: ompAgent,
		}
	default:
		return nil
	}
}

func parseAgyOrchestratorSettings(raw map[string]any, models []proto.AgentModel) *proto.OrchestratorConfig {
	m, ok := raw["orchestrator"].(map[string]any)
	if !ok {
		return nil
	}
	resolve := func(rawVal any) string {
		s, _ := rawVal.(string)
		s = strings.TrimSpace(s)
		if s == "" || agyCatalogIsOrchestrator(s, models) {
			return ""
		}
		id := agyResolveRoleID(s, models)
		if agyCatalogIsOrchestrator(id, models) {
			return ""
		}
		return id
	}
	return (&proto.OrchestratorConfig{
		Planner:  resolve(m["planner"]),
		Executor: resolve(m["executor"]),
	}).Normalized()
}
