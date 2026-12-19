package foldadapt

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// TestFilterBaselineScenes covers the proto-aware list edge of the high-sensitivity policy with synthetic
// tools: Ordinary/Space/Agent drop built-in and declared S2, Main keeps them (the folding plan then defers them into
// the search snapshot), fold mode keeps them, and an explicit allowlist grant keeps a granted S2 tool.
func TestFilterBaselineScenes(t *testing.T) {
	tools := []proto.Tool{
		{Name: "ask_user", Description: "ask"},
		{Name: "todo_list", Description: "todos"},
		{Name: "secret_run", Description: "privileged run"},
		{Name: "computer_run", Description: "desktop control"},
		{Name: "ext_vault_read", Description: "extension credential read"},
		{Name: "mail_send", Description: "outward send"},
	}
	declared := SensitivityFromDeclarations(map[string]string{"ext_vault_read": "high"})

	names := func(ts []proto.Tool) map[string]bool {
		out := map[string]bool{}
		for _, t := range ts {
			out[t.Name] = true
		}
		return out
	}

	for _, scene := range []toolfold.Scene{toolfold.SceneOrdinary, toolfold.SceneSpace, toolfold.SceneAgent} {
		got := names(FilterBaseline(tools, scene, toolfold.SensitiveModeExclude, declared, nil))
		for _, s2 := range []string{"secret_run", "computer_run", "ext_vault_read"} {
			if got[s2] {
				t.Errorf("%s list must exclude S2 %s", scene.Name(), s2)
			}
		}
		for _, keep := range []string{"ask_user", "todo_list", "mail_send"} {
			if !got[keep] {
				t.Errorf("%s list must keep normal/outward %s", scene.Name(), keep)
			}
		}
	}

	// Main and Leader keep S2 in the list: the folding decision marks them deferred so search can discover them.
	for _, scene := range []toolfold.Scene{toolfold.SceneMain, toolfold.SceneLeader} {
		got := names(FilterBaseline(tools, scene, toolfold.SensitiveModeExclude, declared, nil))
		for _, s2 := range []string{"secret_run", "computer_run", "ext_vault_read"} {
			if !got[s2] {
				t.Errorf("%s must keep S2 %s for folded discovery", scene.Name(), s2)
			}
		}
	}

	// fold mode is the fallback: no baseline exclusion in any scene.
	got := names(FilterBaseline(tools, toolfold.SceneOrdinary, toolfold.SensitiveModeFold, declared, nil))
	for _, name := range []string{"secret_run", "computer_run", "ext_vault_read"} {
		if !got[name] {
			t.Errorf("fold mode must keep %s in the list", name)
		}
	}

	// An explicit owner allowlist grant overrides the exclusion for the granted name only.
	allowed := names(FilterBaseline(tools, toolfold.SceneAgent, toolfold.SensitiveModeExclude, declared,
		[]string{"secret_run", "ask_user"}))
	if !allowed["secret_run"] {
		t.Error("allowlist-granted S2 must survive the baseline filter")
	}
	if allowed["computer_run"] || allowed["ext_vault_read"] {
		t.Error("only the allowlisted S2 name may survive; other S2 tools stay excluded")
	}

	// The input slice is not mutated or aliased in a way the caller could observe.
	original := len(tools)
	_ = FilterBaseline(tools, toolfold.SceneOrdinary, toolfold.SensitiveModeExclude, declared, nil)
	if len(tools) != original || tools[2].Name != "secret_run" {
		t.Fatal("FilterBaseline must not mutate the input slice")
	}
}

// TestSensitivityFromDeclarations covers the manifest map callback composition and defensive defaults.
func TestSensitivityFromDeclarations(t *testing.T) {
	if got := SensitivityFromDeclarations(nil); got != nil {
		t.Fatal("empty declaration map must yield a nil callback (built-in table only)")
	}
	cb := SensitivityFromDeclarations(map[string]string{
		"ext_vault_read": "high",
		"ext_mail_send":  "outward",
		"ext_bad":        "critical", // parser would reject this at install; the callback defaults to normal
	})
	if cb("ext_vault_read") != toolfold.SensitivityHigh {
		t.Error("declared high must resolve to High")
	}
	if cb("ext_mail_send") != toolfold.SensitivityOutward {
		t.Error("declared outward must resolve to Outward")
	}
	if cb("ext_bad") != toolfold.SensitivityNormal {
		t.Error("invalid declaration value must default to Normal")
	}
	// The declaration callback supplies only manifest classes; composition with the exact built-in table happens
	// in toolfold.SensitivityOf, which is what the production BaselineDenied/FilterBaseline path calls.
	if got := toolfold.SensitivityOf("secret_run", cb); got != toolfold.SensitivityHigh {
		t.Errorf("built-in S2 must stay High after composition, got %s", got)
	}
}
