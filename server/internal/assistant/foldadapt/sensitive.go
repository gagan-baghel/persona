// High-sensitivity baseline filtering edge (#23568): the pure scene policy lives in server/internal/toolfold; this file is the
// proto-aware edge that applies it to an assembled assistant tool list. The assistant root wires the facts (scene,
// sensitive mode, extension declarations, effective allowlist) and calls FilterBaseline at the one list chokepoint;
// the call chokepoint uses toolfold.BaselineDenied directly through the root refusal.
package foldadapt

import (
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// SensitivityFromDeclarations builds the toolfold sensitivity callback from an extmgr-provided map of canonical
// tool name to manifest sensitivity wire value ("normal"|"outward"|"high", the contributes.mcp_tools[].sensitivity
// field). An empty map yields nil so callers take the built-in exact table only. Values the manifest parser should
// have rejected are treated as normal here (defensive; install validation is the authoritative gate).
func SensitivityFromDeclarations(declared map[string]string) func(string) toolfold.Sensitivity {
	if len(declared) == 0 {
		return nil
	}
	return func(name string) toolfold.Sensitivity {
		if class, ok := toolfold.ParseSensitivity(declared[name]); ok {
			return class
		}
		return toolfold.SensitivityNormal
	}
}

// SensitivityCallback adapts the root Service's extension manager interface (the production *extmgr.Manager exposes
// MCPToolSensitivity) to the toolfold callback. Test fakes or a nil manager that do not expose the method yield
// nil, so the policy uses the hub's exact reviewed built-in S2 table.
func SensitivityCallback(ext any) func(string) toolfold.Sensitivity {
	declarer, ok := ext.(interface{ MCPToolSensitivity() map[string]string })
	if !ok || declarer == nil {
		return nil
	}
	return SensitivityFromDeclarations(declarer.MCPToolSensitivity())
}

// S2RefusalKey is the call-path companion of FilterBaseline: it returns the localized i18n key for a high-sensitivity
// baseline denial, or "" when the call is allowed. foldingOn is the master assistant.tool_folding switch (an
// explicit false disables the baseline for the byte-identical rollback); the other arguments are the resolved
// scene, the normalized sensitive mode, the canonical tool name, the extension manager (adapted by assertion) and
// the effective owner visibility allowlist.
func S2RefusalKey(foldingOn bool, scene toolfold.Scene, mode, name string, ext any, allowlist []string) string {
	if !foldingOn {
		return ""
	}
	if toolfold.BaselineDenied(scene, mode, name, SensitivityCallback(ext), allowlist) {
		return toolfold.SensitiveRefusalKey
	}
	return ""
}

// FilterBaselineIfFolding applies FilterBaseline only when the master folding switch is on; with it off the list is
// returned unchanged (the byte-identical legacy rollback path). It keeps the root assistant package's list chokepoint
// to a single call while the policy and proto edge live in this subpackage.
func FilterBaselineIfFolding(foldingOn bool, tools []proto.Tool, scene toolfold.Scene, mode string, ext any, allowlist []string) []proto.Tool {
	if !foldingOn {
		return tools
	}
	return FilterBaseline(tools, scene, mode, SensitivityCallback(ext), allowlist)
}

// FilterBaseline returns the tools that survive the high-sensitivity scene baseline. It never mutates the input slice or its
// tools (the node's/list's slice may be shared and is copied by the caller's marking step afterwards). Tool names
// are the hub's canonical names at this chokepoint; the owner visibility allowlist is already canonicalized.
func FilterBaseline(tools []proto.Tool, scene toolfold.Scene, mode string, declared func(string) toolfold.Sensitivity, allowlist []string) []proto.Tool {
	out := make([]proto.Tool, 0, len(tools))
	for _, tool := range tools {
		if toolfold.BaselineDenied(scene, mode, tool.Name, declared, allowlist) {
			continue
		}
		out = append(out, tool)
	}
	return out
}
