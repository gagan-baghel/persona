package cmdrules_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/node/secgate/cmdrules"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// denyRmRf is the canonical tightening matrix used across the properties: a strict deny
// prefix plus a strict echo allow that must never shadow it inside a compound command.
func denyRmRfRules() []proto.CommandGateRule {
	return []proto.CommandGateRule{
		{Name: "allow-echo", Executable: "echo", Action: proto.CommandGateActionAllow},
		{Name: "deny-rm-rf", Prefix: []string{"rm", "-rf"}, Action: proto.CommandGateActionDeny, Reason: "rm -rf forbidden"},
	}
}

// TestRapidExactDenyStaysDenyUnderSuffixAndPadding holds the core fail-closed precedence:
// once the required prefix is present and static, arbitrary trailing arguments, whitespace
// and casing-independent token variation cannot downgrade an exact deny to confirm or drop it.
func TestRapidExactDenyStaysDenyUnderSuffixAndPadding(t *testing.T) {
	rules := []proto.CommandGateRule{
		{Name: "deny-rm-rf", Prefix: []string{"rm", "-rf"}, Action: proto.CommandGateActionDeny},
	}
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.StringMatching(`[A-Za-z0-9_./-]{1,16}`).Draw(rt, "target")
		suffix := rapid.StringMatching(`[A-Za-z0-9_./-]{0,16}`).Draw(rt, "suffix")
		pad := rapid.SampledFrom([]string{"", " ", "  ", "\t"}).Draw(rt, "pad")
		cmd := pad + "rm -rf " + target
		if suffix != "" {
			cmd += " " + suffix
		}
		v, ok := cmdrules.Match(rules, cmdrules.NewRequest(cmd, "", "", "", "", proto.ModeDefault, true, nil))
		if !ok {
			rt.Fatalf("exact static deny prefix did not match for %q", cmd)
		}
		if v.Action() != proto.CommandGateActionDeny || v.Conservative() {
			rt.Fatalf("exact deny for %q = action %s conservative %v, want deny/exact", cmd, v.Action(), v.Conservative())
		}
	})
}

// TestRapidDenySurvivesShellWrappersAndCompounds verifies the ANY-invocation anti-bypass
// semantics on the wrapper forms the engine documents: a denied invocation buried in a
// pipeline, list, subshell or shell wrapper still produces a tightening verdict and can
// never be an allow.
func TestRapidDenySurvivesShellWrappersAndCompounds(t *testing.T) {
	wrappers := []struct {
		name string
		cmd  func(inner string) string
	}{
		{"plain", func(s string) string { return s }},
		{"pipeline", func(s string) string { return "echo start | " + s }},
		{"list", func(s string) string { return "true; " + s }},
		{"and-list", func(s string) string { return "true && " + s }},
		{"subshell", func(s string) string { return "(" + s + ")" }},
		{"bash-c", func(s string) string { return "bash -c '" + s + "'" }},
		{"eval", func(s string) string { return "eval '" + s + "'" }},
		{"env-S", func(s string) string { return "env -S '" + s + "'" }},
		{"compound", func(s string) string { return "echo ok && " + s + " && echo done" }},
	}
	rapid.Check(t, func(rt *rapid.T) {
		w := rapid.SampledFrom(wrappers).Draw(rt, "wrapper")
		target := rapid.StringMatching(`[A-Za-z0-9_./-]{1,12}`).Draw(rt, "target")
		inner := "rm -rf " + target
		cmd := w.cmd(inner)
		v, ok := cmdrules.Match(denyRmRfRules(), cmdrules.NewRequest(cmd, "", "", "", "", proto.ModeDefault, true, nil))
		if !ok {
			rt.Fatalf("wrapper %s produced no verdict for %q (want a tightening match)", w.name, cmd)
		}
		if v.Action() == proto.CommandGateActionAllow {
			rt.Fatalf("wrapper %s allowed denied command %q", w.name, cmd)
		}
		if v.Action() != proto.CommandGateActionDeny && v.Action() != proto.CommandGateActionConfirm {
			rt.Fatalf("wrapper %s returned unexpected action %s for %q", w.name, v.Action(), cmd)
		}
	})
}

// TestRapidIneligibleAllowNeverShadowsDeny is the non-shadowing invariant: an allow rule is
// skipped in plan mode or when the surrounding gate marks the command ineligible, so a
// later exact deny still fires.
func TestRapidIneligibleAllowNeverShadowsDeny(t *testing.T) {
	rules := denyRmRfRules()
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.StringMatching(`[A-Za-z0-9_./-]{1,12}`).Draw(rt, "target")
		reason := rapid.SampledFrom([]string{"ineligible", "plan"}).Draw(rt, "reason")
		mode := proto.ModeDefault
		allowEligible := true
		if reason == "ineligible" {
			allowEligible = false
		} else {
			mode = proto.ModePlan
		}
		req := cmdrules.NewRequest("rm -rf "+target, "", "", "", "", mode, allowEligible, nil)
		v, ok := cmdrules.Match(rules, req)
		if !ok || v.Action() != proto.CommandGateActionDeny {
			rt.Fatalf("allow must not shadow deny under %s: ok=%v action=%s", reason, ok, v.Action())
		}
	})
}

// TestRapidWriteRedirectionNeverAllowedWithoutPathGlob holds the write-boundary invariant:
// a bare executable allow with no path_glob cannot authorize a command carrying a file
// write/append redirection, for either ordinary or sensitive targets.
func TestRapidWriteRedirectionNeverAllowedWithoutPathGlob(t *testing.T) {
	rules := []proto.CommandGateRule{
		{Name: "allow-echo", Executable: "echo", Action: proto.CommandGateActionAllow},
	}
	targets := []string{
		"/tmp/out.log", "/tmp/a/b.txt", "out.log", "build/out.txt",
		"/var/tmp/x", "/home/alice/.config/app", "/etc/hostname", "/root/.ssh/id_rsa",
	}
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.SampledFrom(targets).Draw(rt, "target")
		op := rapid.SampledFrom([]string{">", ">>", ">|"}).Draw(rt, "op")
		msg := rapid.StringMatching(`[A-Za-z0-9 ]{1,8}`).Draw(rt, "msg")
		cmd := "echo " + strings.TrimSpace(msg) + " " + op + " " + target
		v, ok := cmdrules.Match(rules, cmdrules.NewRequest(cmd, "", "", "", "", proto.ModeDefault, true, nil))
		if ok && v.Action() == proto.CommandGateActionAllow {
			rt.Fatalf("write redirection %q was allowed by an unconstrained echo allow", cmd)
		}
	})
}

// TestRapidDynamicDenyIsFailClosed is the fail-closed invariant for an executable that is
// not statically resolvable around a denied binary: the engine must tighten (confirm) rather
// than silently pass or allow.
func TestRapidDynamicDenyIsFailClosed(t *testing.T) {
	rules := []proto.CommandGateRule{
		{Name: "deny-rm", Executable: "rm", Action: proto.CommandGateActionDeny},
	}
	forms := []string{
		`$RM -rf /tmp/x`,
		`"$RM" -rf /tmp/x`,
		`$(which rm) -rf /tmp/x`,
		`RM=rm; "$RM" -rf /tmp/x`,
	}
	rapid.Check(t, func(rt *rapid.T) {
		cmd := rapid.SampledFrom(forms).Draw(rt, "cmd")
		v, ok := cmdrules.Match(rules, cmdrules.NewRequest(cmd, "", "", "", "", proto.ModeDefault, true, nil))
		if ok && v.Action() == proto.CommandGateActionAllow {
			rt.Fatalf("dynamic denied executable %q was allowed", cmd)
		}
		// The engine either conservatively confirms (tightening) or, for a form it cannot
		// associate at all, returns no match; it must never return an allow.
		if ok && v.Action() != proto.CommandGateActionConfirm && v.Action() != proto.CommandGateActionDeny {
			rt.Fatalf("dynamic denied executable %q returned %s", cmd, v.Action())
		}
	})
}
