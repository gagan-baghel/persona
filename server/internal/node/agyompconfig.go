package node

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	usagemeterlocal "github.com/nwverse/persona/server/internal/usagemeter/local"
)

// Antigravity CLI (agy) settings in ~/.gemini/antigravity-cli/settings.json, and Oh My Pi (omp) settings in
// ~/.omp/agent/config.yml. Both follow ClaudeSetting's shape so AgentSettings in the web / app renders them.
// agy's modelProvider is not among them: the provider belongs to a launcher's channel (a managed launcher with a Gemini
// key runs on gemini) and is passed to each process it starts (agyLauncherProvider), never set machine-wide.

var agySettings = []ClaudeSetting{
	{Key: "model", Title: "默认模型", Detail: "没有指定模型时使用 Antigravity 自己的默认模型", Type: "string", Default: ""},
	{Key: "orchestrator.planner", Title: "Orchestrator Planner", Detail: "Model used for planning when an Orchestrator model is selected", Type: "string", Default: ""},
	{Key: "orchestrator.executor", Title: "Orchestrator Executor", Detail: "Model used for execution when an Orchestrator model is selected", Type: "string", Default: ""},
	{Key: "agentMode", Title: "执行模式", Detail: "改文件、跑命令时的默认模式；auto 自动放行安全操作，需要时仍会询问", Type: "enum", Options: []string{"default", "accept-edits", "auto", "plan"}, Default: "default"},
	{Key: "toolPermission", Title: "工具权限", Detail: "调用工具或跑命令前要不要问你；选 always-proceed 会自动放行所有权限检查（全部放行）", Type: "enum", Options: []string{"ask", "always-proceed"}, Default: "ask"},
	{Key: "showFeedbackSurvey", Title: "显示反馈问卷", Detail: "在终端里偶尔弹出反馈调查", Type: "bool", Default: true},
}

func (n *Node) agyDataRoot() string { return agyDataRootIn(n.home) }

// agyDataRootIn is the agy CLI data directory (its sign-in and conversations) for home: $ANTIGRAVITY_CLI_CONFIG_DIR,
// else ~/.gemini/antigravity-cli, as the companion resolves its own.
func agyDataRootIn(home string) string { return usagemeterlocal.AgyDataRoot(home) }

func (n *Node) agyDesktopDataRoot() string {
	if dir := os.Getenv("ANTIGRAVITY_APP_DATA_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(n.home, ".gemini", "antigravity")
}

func (n *Node) agyConfigPath() string {
	p := filepath.Join(n.agyDataRoot(), "settings.json")
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

func (n *Node) getAgySettings() ([]ClaudeSetting, error) {
	raw, err := readSettingsFile(n.agyConfigPath())
	if err != nil {
		return nil, err
	}
	catalog, hasCatalog := n.agyRuntimeModels()
	out := make([]ClaudeSetting, len(agySettings))
	for i, s := range agySettings {
		if obj, leaf, nested := strings.Cut(s.Key, "."); nested {
			if m, ok := raw[obj].(map[string]any); ok {
				s.Value = m[leaf]
			}
		} else {
			s.Value = raw[s.Key]
		}
		isOrchRole := s.Key == "orchestrator.planner" || s.Key == "orchestrator.executor"
		if (s.Key == "model" || isOrchRole) && hasCatalog && len(catalog.Models) > 0 {
			s.Type = "enum"
			for _, model := range catalog.Models {
				if isOrchRole && agyCatalogIsOrchestrator(model.ID, catalog.Models) {
					continue
				}
				s.Options = append(s.Options, cmp.Or(model.Name, model.ID))
			}
			if value, ok := s.Value.(string); ok && strings.TrimSpace(value) != "" && !slices.Contains(s.Options, value) {
				s.Options = append(s.Options, value)
			}
		}
		out[i] = s
	}
	return out, nil
}

func (n *Node) setAgySetting(key string, value any) error {
	if key == "agentMode" && value == "bypassPermissions" {
		value = "auto" // older clients used Persona's permission name in the native settings field
	}
	var def *ClaudeSetting
	for i := range agySettings {
		if agySettings[i].Key == key {
			def = &agySettings[i]
		}
	}
	if def == nil {
		return fmt.Errorf("setting %q is not editable from the app", key)
	}
	isOrchRole := key == "orchestrator.planner" || key == "orchestrator.executor"
	clearing := value == nil
	if isOrchRole {
		if s, ok := value.(string); ok {
			s = strings.TrimSpace(s)
			if s == "" {
				value = ""
				clearing = true
			} else {
				catalog, _ := n.agyRuntimeModels()
				if agyCatalogIsOrchestrator(s, catalog.Models) {
					return fmt.Errorf("%s cannot be an Orchestrator model (%q)", key, s)
				}
				value = agyResolveRoleName(s, catalog.Models)
			}
		}
	}
	if err := checkSettingValue(*def, value); err != nil {
		return err
	}
	if err := writeSetting(n.agyConfigPath(), key, value); err != nil {
		return err
	}
	if isOrchRole && clearing {
		return cleanupEmptySettingObject(n.agyConfigPath(), "orchestrator")
	}
	return nil
}

func cleanupEmptySettingObject(path, obj string) error {
	agentConfigMu.Lock()
	defer agentConfigMu.Unlock()
	raw, err := readSettingsFile(path)
	if err != nil {
		return err
	}
	m, ok := raw[obj].(map[string]any)
	if !ok || len(m) != 0 {
		return nil
	}
	delete(raw, obj)
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	return writeConfigFile(path, append(b, '\n'), 0o644)
}

var ompSettings = []ClaudeSetting{
	{Key: "modelRoles.default", Title: "默认模型", Detail: "omp 默认使用的模型，如 google-antigravity/gemini-4-argon:high", Type: "string", Default: ""},
	{Key: "defaultThinkingLevel", Title: "思考强度", Detail: "默认思考等级；auto 由模型自己决定", Type: "enum", Options: []string{"auto", "off", "minimal", "low", "medium", "high", "xhigh", "max"}, Default: "auto"},
	{Key: "steeringMode", Title: "插话模式", Detail: "模型正在工作时发消息怎么排队", Type: "enum", Options: []string{"one-at-a-time", "immediate", "after-turn"}, Default: "one-at-a-time"},
	{Key: "hideThinkingBlock", Title: "隐藏思考过程", Detail: "在终端里折叠思考块（不影响模型思考）", Type: "bool", Default: false},
	{Key: "computer.enabled", Title: "操控电脑 (Computer Use)", Detail: "允许 omp 在 eval 中使用桌面自动化工具", Type: "bool", Default: true},
	{Key: "github.enabled", Title: "GitHub 工具", Detail: "启用内置 GitHub issue / PR / 代码工具", Type: "bool", Default: true},
	{Key: "astGrep.enabled", Title: "AST Grep 工具", Detail: "启用语法树结构搜索与重构工具", Type: "bool", Default: true},
	{Key: "autolearn.enabled", Title: "自动学习 (Autolearn)", Detail: "会话结束后自动提炼记忆", Type: "bool", Default: false},
}

func (n *Node) ompConfigPath() string {
	p := filepath.Join(n.home, ".omp", "agent", "config.yml")
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

func (n *Node) getOmpSettings() ([]ClaudeSetting, error) {
	b, err := os.ReadFile(n.ompConfigPath())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	vals := yamlSimpleParse(string(b))
	out := make([]ClaudeSetting, len(ompSettings))
	for i, s := range ompSettings {
		if v, ok := vals[s.Key]; ok {
			s.Value = v
		}
		out[i] = s
	}
	return out, nil
}

func (n *Node) setOmpSetting(key string, value any) error {
	var def *ClaudeSetting
	for i := range ompSettings {
		if ompSettings[i].Key == key {
			def = &ompSettings[i]
		}
	}
	if def == nil {
		return fmt.Errorf("setting %q is not editable from the app", key)
	}
	if err := checkSettingValue(*def, value); err != nil {
		return err
	}
	path := n.ompConfigPath()
	agentConfigMu.Lock()
	defer agentConfigMu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	text := yamlSimpleSet(string(b), key, value)
	return writeConfigFile(path, []byte(text), 0o600)
}

// yamlStripComment removes a trailing `# ...` comment from a YAML value while preserving `#` inside single- or
// double-quoted scalars.
func yamlStripComment(s string) string {
	s = strings.Trim(s, " \t\r")
	if s == "" || s[0] == '#' {
		return ""
	}
	switch s[0] {
	case '"':
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if s[i] == '"' {
				rest := strings.TrimLeft(s[i+1:], " \t")
				if rest == "" || rest[0] == '#' {
					return s[:i+1]
				}
				return s
			}
		}
		return s
	case '\'':
		for i := 1; i < len(s); i++ {
			if s[i] == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				rest := strings.TrimLeft(s[i+1:], " \t")
				if rest == "" || rest[0] == '#' {
					return s[:i+1]
				}
				return s
			}
		}
		return s
	default:
		for i := 1; i < len(s); i++ {
			if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
				return strings.TrimRight(s[:i], " \t")
			}
		}
		return s
	}
}

// yamlLine splits a `key: value` line into its indent, key and value, with a trailing comment removed from the value
// (`computer: # desktop` is a section header). ok is false for blank lines, comments, tab-indented lines, and lines
// without a mapping key.
func yamlLine(line string) (indent int, k, v string, ok bool) {
	line = strings.TrimSuffix(line, "\r")
	indent = len(line) - len(strings.TrimLeft(line, " "))
	rest := line[indent:]
	if strings.HasPrefix(rest, "\t") {
		return 0, "", "", false
	}
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return 0, "", "", false
	}
	k, v, ok = strings.Cut(trimmed, ":")
	if !ok {
		return 0, "", "", false
	}
	if v != "" && v[0] != ' ' && v[0] != '\t' {
		return 0, "", "", false
	}
	k = strings.TrimSpace(k)
	if k == "" {
		return 0, "", "", false
	}
	return indent, k, yamlStripComment(v), true
}

func yamlSimpleParse(text string) map[string]any {
	out := map[string]any{}
	var section string
	childIndent := 0 // the indent of the current section's keys: its first key's (2, 4, …)
	for _, line := range strings.Split(text, "\n") {
		indent, k, v, ok := yamlLine(line)
		if !ok {
			continue
		}
		if indent == 0 {
			section, childIndent = "", 0
			if v == "" {
				section = k
				continue
			}
			if v == "{}" {
				continue
			}
			if parsed, ok := yamlScalar(v); ok {
				out[k] = parsed
			}
			continue
		}
		if section == "" {
			continue
		}
		if childIndent == 0 {
			childIndent = indent
		}
		if indent == childIndent && v != "" {
			if parsed, ok := yamlScalar(v); ok {
				out[section+"."+k] = parsed
			}
		}
	}
	return out
}

func yamlUnquoteDouble(raw string) (string, bool) {
	inner := raw[1 : len(raw)-1]
	var b strings.Builder
	b.Grow(len(inner))
	for i := 0; i < len(inner); i++ {
		if inner[i] != '\\' || i+1 >= len(inner) {
			b.WriteByte(inner[i])
			continue
		}
		i++
		switch inner[i] {
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case '/':
			b.WriteByte('/')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'a':
			b.WriteByte('\a')
		case 'v':
			b.WriteByte('\v')
		case '0':
			b.WriteByte(0)
		case 'e':
			b.WriteByte(0x1b)
		case ' ':
			b.WriteByte(' ')
		case 'x', 'u', 'U':
			n := 2
			if inner[i] == 'u' {
				n = 4
			} else if inner[i] == 'U' {
				n = 8
			}
			if i+n < len(inner) {
				if cp, err := strconv.ParseUint(inner[i+1:i+1+n], 16, 32); err == nil {
					if inner[i] == 'x' {
						b.WriteByte(byte(cp))
					} else {
						b.WriteRune(rune(cp))
					}
					i += n
					continue
				}
			}
			b.WriteByte('\\')
			b.WriteByte(inner[i])
		default:
			b.WriteByte('\\')
			b.WriteByte(inner[i])
		}
	}
	return b.String(), true
}

func yamlScalar(raw string) (any, bool) {
	raw = yamlStripComment(raw)
	switch raw {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		return yamlUnquoteDouble(raw)
	}
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return strings.ReplaceAll(raw[1:len(raw)-1], "''", "'"), true
	}
	return raw, raw != ""
}

func yamlFormatScalar(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		lower := strings.ToLower(x)
		if x == "" || lower == "true" || lower == "false" || lower == "null" || x == "~" ||
			strings.ContainsAny(x, ":#{}[]&*!|>'\"%@`\\\n\r\t") || strings.TrimSpace(x) != x {
			return fmt.Sprintf("%q", x)
		}
		return x
	default:
		return fmt.Sprint(v)
	}
}

func yamlSimpleSet(text, key string, value any) string {
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	joinLines := func(ls []string) string {
		return strings.Join(ls, eol) + eol
	}
	remove := value == nil || value == ""
	parent, child, nested := strings.Cut(key, ".")
	if !nested {
		for i, line := range lines {
			if indent, k, _, ok := yamlLine(line); ok && indent == 0 && k == key {
				if remove {
					lines = append(lines[:i], lines[i+1:]...)
				} else {
					lines[i] = key + ": " + yamlFormatScalar(value)
				}
				return joinLines(lines)
			}
		}
		if !remove {
			lines = append(lines, key+": "+yamlFormatScalar(value))
		}
		return joinLines(lines)
	}

	secIdx := -1
	secFlowEmpty := false
	for i, line := range lines {
		if indent, k, v, ok := yamlLine(line); ok && indent == 0 && k == parent && (v == "" || v == "{}") {
			secIdx = i
			secFlowEmpty = v == "{}"
			break
		}
	}
	if secIdx >= 0 {
		if secFlowEmpty {
			if remove {
				return joinLines(lines)
			}
			lines[secIdx] = parent + ":"
			next := append([]string{}, lines[:secIdx+1]...)
			next = append(next, "  "+child+": "+yamlFormatScalar(value))
			next = append(next, lines[secIdx+1:]...)
			return joinLines(next)
		}
		endIdx := len(lines)
		childIndent := 0 // the section's own indent, so a 4-space block stays 4-space
		for j := secIdx + 1; j < len(lines); j++ {
			indent, k, _, ok := yamlLine(lines[j])
			if !ok {
				continue
			}
			if indent == 0 {
				endIdx = j
				break
			}
			if childIndent == 0 {
				childIndent = indent
			}
			if indent == childIndent && k == child {
				if remove {
					lines = append(lines[:j], lines[j+1:]...)
				} else {
					lines[j] = strings.Repeat(" ", indent) + child + ": " + yamlFormatScalar(value)
				}
				return joinLines(lines)
			}
		}
		if childIndent == 0 {
			childIndent = 2
		}
		if !remove {
			next := append([]string{}, lines[:endIdx]...)
			next = append(next, strings.Repeat(" ", childIndent)+child+": "+yamlFormatScalar(value))
			next = append(next, lines[endIdx:]...)
			lines = next
		}
		return joinLines(lines)
	}
	if !remove {
		lines = append(lines, parent+":", "  "+child+": "+yamlFormatScalar(value))
	}
	return joinLines(lines)
}
