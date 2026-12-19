// Package compat contains legacy runtime identities and saved text for rolling
// upgrades. Do not use these values for product copy or rewrite user data.
//
//persona:layer library
package compat

import (
	_ "embed"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

//go:embed routine_morning_former4.md
var morningRoutineFormer4 string

// FormerMorningRoutine4 returns the saved default before meeting prep became opt-in.
func FormerMorningRoutine4() string {
	return strings.TrimSuffix(morningRoutineFormer4, "\n") // The renderer omitted the file's final newline.
}

const (
	Feature             = nodeproto.PersonaContracts
	StateDir            = ".jarvis"
	MCPServer           = "jarvis"
	SettingsTool        = "jarvis_settings"
	VoiceTool           = "ask_jarvis"
	RuntimeProtocol     = "jarvis-runtime.v1"
	NodeUpgrade         = "jarvis-node"
	PushInfo            = "jarvis push v1"
	GrantAAD            = "jarvis relay grant v1"
	ActivityAttributes  = "JarvisActivityAttributes"
	WakeField           = "jarvis_wake"
	StartedField        = "started_by_jarvis"
	DiscoveryService    = "_jarvis-hub._tcp"
	HubService          = "jarvisd"
	HubSocket           = "jarvisd.socket"
	HubLabel            = "com.jarvis.hub"
	NodeLabel           = "com.jarvis.node"
	PortProbeAgent      = "jarvis-ports"
	ResidentNodePattern = "([j]arvisd|[p]ersonad|[p]ersona-node) node --attach"
	DBContainer         = "jarvis-postgres"
	DBVolume            = "jarvis-pgdata"
	DBName              = "jarvis"
	DaemonBinary        = "jarvisd"
	ConnectorBinary     = "jarvis-link"
	// ProductName is the product's name before the cutover, as the prompts of the time wrote it into the
	// conversations' own text. Only for reading such text back (prompts.ParseRelaySource); never product copy.
	ProductName = "Jarvis"
)

// EnvNames preserves canonical precedence, including explicitly empty values.
func EnvNames(name string) (current, legacy string) {
	if strings.HasPrefix(name, "PERSONA_") {
		return name, "JARVIS_" + strings.TrimPrefix(name, "PERSONA_")
	}
	if strings.HasPrefix(name, "JARVIS_") {
		return "PERSONA_" + strings.TrimPrefix(name, "JARVIS_"), name
	}
	return name, name
}
func ReservedEnv(name string) bool {
	return strings.HasPrefix(name, "PERSONA_") || strings.HasPrefix(name, "JARVIS_")
}

// SecretEnvNameProblem is proto.SecretEnvNameProblem with the old names' prefix reserved too.
func SecretEnvNameProblem(name string) string {
	if why := proto.SecretEnvNameProblem(name); why != "" {
		return why
	}
	if ReservedEnv(name) {
		return "names with the old prefix are Persona's"
	}
	return ""
}
func StateSubpath(rel string) (string, bool) {
	for _, root := range []string{".persona", StateDir} {
		if sub, ok := strings.CutPrefix(rel, root+"/"); ok {
			return sub, true
		}
	}
	return "", false
}
func IsStateDir(name string) bool  { return name == ".persona" || name == StateDir }
func IsMCPServer(name string) bool { return name == "persona" || name == MCPServer }
func Tool(name string) string {
	if name == SettingsTool {
		return "persona_settings"
	}
	if name == VoiceTool {
		return "ask_persona"
	}
	return name
}
func LegacyTool(name string) string {
	if name == "persona_settings" {
		return SettingsTool
	}
	if name == "ask_persona" {
		return VoiceTool
	}
	return name
}
func Source(name string) string { return proto.CanonicalLauncherSource(name) }

var runtimePackages = [][2]string{{"jarvis-dsh-runtime", "persona-dsh-runtime"}, {"jarvis-pi-runtime", "persona-pi-runtime"}, {"jarvis-paseo-runtime", "persona-paseo-runtime"}}

func RuntimePackage(name string) string {
	for _, pair := range runtimePackages {
		if name == pair[0] {
			return pair[1]
		}
	}
	return name
}
func LegacyRuntimePackage(name string) string {
	for _, pair := range runtimePackages {
		if name == pair[1] {
			return pair[0]
		}
	}
	return name
}

const NodeUpdateLock = ".jarvis-update.lock"

// LauncherCheckDir is the temp directory prefix older nodes ran launcher health checks in; their transcripts stay
// under Claude Code's projects for days after an upgrade.
const LauncherCheckDir = "jarvis-check-"

func LegacyURL(value string) string {
	if strings.HasPrefix(value, "persona:") {
		return "jarvis:" + strings.TrimPrefix(value, "persona:")
	}
	return value
}
func LegacySource(name string) string { return proto.LegacyLauncherSource(name) }
func headerPair(name string) (canonical, legacy string) {
	canon := http.CanonicalHeaderKey(name)
	if rest, ok := strings.CutPrefix(canon, "X-Persona-"); ok {
		return canon, "X-Jarvis-" + rest
	}
	if rest, ok := strings.CutPrefix(canon, "X-Jarvis-"); ok {
		return "X-Persona-" + rest, canon
	}
	return canon, canon
}

func HeaderName(name string) string {
	canon := http.CanonicalHeaderKey(name)
	if rest, ok := strings.CutPrefix(canon, "X-Persona-"); ok {
		return "X-Jarvis-" + rest
	}
	return strings.Replace(name, "X-Persona-", "X-Jarvis-", 1)
}

// Header reads the canonical value first. Callers must reject ambiguous aliases
// for security-sensitive headers before authorization or side-effect admission.
func Header(h http.Header, name string) string {
	if h == nil {
		return ""
	}
	canonical, legacy := headerPair(name)
	if v := h.Get(canonical); v != "" {
		return v
	}
	return h.Get(legacy)
}

// AdminCookieNames returns admin session cookie names in precedence order.
// Over TLS the canonical name uses the __Host- prefix (Secure, Path=/, host-only)
// so a sibling subdomain under the same registrable domain cannot toss a matching
// parent-domain cookie; legacy names are read only when the canonical name is absent
// and are cleared on sign-out.
func AdminCookieNames(secure bool) []string {
	if secure {
		return []string{"__Host-persona_admin", "persona_admin_tls", "jarvis_admin_tls"}
	}
	return []string{"persona_admin", "jarvis_admin"}
}
func DelHeader(h http.Header, name string) {
	if h == nil {
		return
	}
	canonical, legacy := headerPair(name)
	h.Del(canonical)
	h.Del(legacy)
}
func SetHeader(h http.Header, name, value string) {
	if h == nil {
		return
	}
	canonical, legacy := headerPair(name)
	h.Set(canonical, value)
	h.Set(legacy, value)
}
func HeaderConflict(h http.Header, name string) bool {
	if h == nil {
		return false
	}
	canonical, legacy := headerPair(name)
	if canonical == legacy {
		return false
	}
	a, b := h.Get(canonical), h.Get(legacy)
	return a != "" && b != "" && a != b
}
func ContextPattern() string { return `(?:jarvis|persona)-context` }
func FilePattern() string    { return `(?:jarvis|persona)-file` }
func ContextNames() []string { return []string{"jarvis-context", "persona-context"} }
func IsAppScheme(scheme string) bool {
	return scheme == "persona" || scheme == "jarvis"
}

// compat is also built on its own, copied without the rest of the server (scripts/test/test_persona_migration_edges.py),
// so it uses the standard library only: its patterns compile on first use with sync.OnceValue, not internal/lazyre.

// lazy is regexp.MustCompile(src) on first use.
func lazy(src string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(src) })
}

// LegacyContextTags rewrites only outer matched protocol context block tags and standalone file tags to their
// pre-cutover names, leaving literal context tags inside encapsulated bodies and ordinary user prose intact.
func LegacyContextTags(s string) string {
	if !strings.Contains(s, "persona-") {
		return s
	}
	blocks := FindContextBlocks(s)
	if len(blocks) == 0 {
		return legacyFileTagRe().ReplaceAllString(s, `${1}jarvis-${2}${3}`)
	}
	var out strings.Builder
	out.Grow(len(s))
	prev := 0
	for _, b := range blocks {
		if b.Start() > prev {
			out.WriteString(legacyFileTagRe().ReplaceAllString(s[prev:b.Start()], `${1}jarvis-${2}${3}`))
		}
		openTag := legacyOpenTagRe().ReplaceAllString(s[b.Start():b.OpenEnd()], `<jarvis-context${1}`)
		closeTag := legacyCloseTagRe().ReplaceAllString(s[b.CloseAt():b.End()], `</jarvis-context${1}`)
		out.WriteString(openTag)
		out.WriteString(s[b.OpenEnd():b.CloseAt()])
		out.WriteString(closeTag)
		prev = b.End()
	}
	if prev < len(s) {
		out.WriteString(legacyFileTagRe().ReplaceAllString(s[prev:], `${1}jarvis-${2}${3}`))
	}
	return out.String()
}
func AssistantSuffixes() []string {
	return []string{"--persona-assistant", "--jarvis-assistant", "--persona-health", "--jarvis-health"}
}
func IsAssistantTranscript(path string) bool {
	return strings.Contains(path, "-jarvis-assistant") || strings.Contains(path, "-persona-assistant")
}
func ReplyHashPrefix() string { return "jarvis:reply:" }
func CodexHashPrefix() string { return "jarvis/codex/thread/v1\x00" }
func LegacyBotCommand(cmd string) string {
	if cmd == "/jarvis" {
		return "/persona"
	}
	return cmd
}
func LegacyManagerUnit(id string) string  { return "jarvis-manager-" + id + ".service" }
func LegacyManagerLabel(id string) string { return "com.jarvis.manager." + id }
func LegacyHubDNS(id string) string       { return id + ".jarvis.invalid" }
func Looks(name string) string {
	switch name {
	case "jarvis":
		return "persona-visor"
	case "jarvis-circuit":
		return "persona-circuit"
	case "jarvis-pixel":
		return "persona-pixel"
	case "jarvis-facet":
		return "persona-facet"
	case "jarvis-blob":
		return "persona-blob"
	}
	return name
}
