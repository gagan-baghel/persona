package toolfold

// Settings values for assistant.tool_folding_sensitive (tracked in #23568). They are plain string
// constants so the settings wire stays a closed enum validated by the assistant setter.
const (
	// SensitiveModeExclude (default): high-sensitivity tools are excluded by default in unrelated scenes.
	SensitiveModeExclude = "exclude"
	// SensitiveModeFold: high-sensitivity tools are only folded behind the meta-tools, not excluded.
	SensitiveModeFold = "fold"
)

// NormalizeSensitiveMode validates the assistant.tool_folding_sensitive value. An empty value means the default
// (exclude); only "exclude" and "fold" are accepted. It is pure so the assistant setter stays a thin adapter.
func NormalizeSensitiveMode(raw string) (string, bool) {
	switch raw {
	case "", SensitiveModeExclude:
		return SensitiveModeExclude, true
	case SensitiveModeFold:
		return SensitiveModeFold, true
	default:
		return "", false
	}
}

// SensitiveModeOrDefault returns the effective mode for a stored setting value: empty or anything other than
// "fold" resolves to the default "exclude".
func SensitiveModeOrDefault(raw string) string {
	if raw == SensitiveModeFold {
		return SensitiveModeFold
	}
	return SensitiveModeExclude
}

// Sensitivity is the exposure class of a tool definition (the #23568 design). It is a closed set of values,
// not a numeric alias, so the domain ratchets count no named primitive in this new library.
type Sensitivity struct{ level uint8 }

// Level orders the classes: normal < outward < high.
func (s Sensitivity) Level() uint8 { return s.level }

// String returns the stable class name used by settings and logs.
func (s Sensitivity) String() string {
	switch s {
	case SensitivityOutward:
		return "outward"
	case SensitivityHigh:
		return "high"
	default:
		return "normal"
	}
}

// Valid reports whether s is one of the declared classes.
func (s Sensitivity) Valid() bool {
	return s == SensitivityNormal || s == SensitivityOutward || s == SensitivityHigh
}

const (
	sensitivityNormal  uint8 = 0
	sensitivityOutward uint8 = 1
	sensitivityHigh    uint8 = 2
)

// The declared sensitivity classes.
var (
	// SensitivityNormal is an ordinary tool with no special exposure class (the default).
	SensitivityNormal = Sensitivity{level: sensitivityNormal}
	// SensitivityOutward is an outward-sending or writing tool (mail_send, message_send…): it may stay in a core set.
	SensitivityOutward = Sensitivity{level: sensitivityOutward}
	// SensitivityHigh is a high-sensitivity tool: privileged execution, credential stores,
	// network operations, desktop/device control or endpoint probing. High-sensitivity tools
	// never enter a fixed core set and are excluded by default in unrelated scenes.
	SensitivityHigh = Sensitivity{level: sensitivityHigh}
)

// HighSensitivityTools is the built-in high-sensitivity table (#23568). It is an exact-name table:
// there is deliberately no name-prefix or substring heuristic, because a heuristic would either miss a real
// high-sensitivity tool or misclassify an unrelated one. Extension and connector tools declare their class through
// the manifest field contributes.mcp_tools[].sensitivity (parsed from the manifest); the declared callback supplies those.
var HighSensitivityTools = map[string]struct{}{
	"secret_run":        {}, // privileged secret/credential execution
	"computer_run":      {}, // desktop/computer control
	"browser_run":       {}, // browser/endpoint driving
	"iphone_do":         {}, // iPhone/device control
	"cloud_host_action": {}, // cloud/host operations
	"model_probe":       {}, // endpoint/model probing
	"machine_redeploy":  {}, // machine redeployment / operations
	"launcher_import":   {}, // launcher/configuration import
	"skill_import":      {}, // skill import (executable content)
}

// BuiltinSensitivity returns the exact-table class of a built-in tool name. Unknown names are Normal; the table is
// the only built-in source of High.
func BuiltinSensitivity(name string) Sensitivity {
	if _, high := HighSensitivityTools[name]; high {
		return SensitivityHigh
	}
	return SensitivityNormal
}

// SensitivityOf resolves a tool's class from the built-in exact table and an optional manifest declaration callback.
// The declaration uses the same closed values (the manifest parser maps "normal"|"outward"|"high"); the stronger
// class wins so a built-in high-sensitivity name can never be downgraded by a declaration. A nil declared callback
// means no extension declaration.
func SensitivityOf(name string, declared func(string) Sensitivity) Sensitivity {
	got := BuiltinSensitivity(name)
	if declared != nil {
		if d := declared(name); d.Valid() && d.level > got.level {
			got = d
		}
	}
	return got
}

// DefaultExcluded reports whether a high-sensitivity tool is excluded by default for a scene under the
// assistant.tool_folding_sensitive=exclude policy. The scene matrix: Ordinary, Space, Agent, AgentLeader and Aside
// never expose high-sensitivity tools by default; Main and Leader fold them but keep them discoverable; Background
// and Guest keep their existing narrow/guest semantics and are not changed by this rule. Non-high classes are never
// excluded here. Explicit allowlists may override the exclusion at the hub visibility layer; an overridden
// high-sensitivity tool still never enters Core(scene).
func DefaultExcluded(scene Scene, s Sensitivity) bool {
	if s != SensitivityHigh {
		return false
	}
	switch scene {
	case SceneOrdinary, SceneSpace, SceneAgent, SceneAgentLeader, SceneAside:
		return true
	default:
		return false
	}
}
