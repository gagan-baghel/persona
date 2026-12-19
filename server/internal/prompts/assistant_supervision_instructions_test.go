package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestSupervisionRoleInstructionsPreserveTheFullPolicy(t *testing.T) {
	// Which parts a role gets is the assistant's (supervisionPolicy, from supervisionrole);
	// here each combination a role can get is held to the full policy.
	parts := map[string]SupervisionParts{
		"main":       {Main: true, StartRemedies: true},
		"leader":     {Leader: true, StartRemedies: true},
		"background": {Background: true},
		"side":       {StartRemedies: true},
	}
	rendered := make(map[string]string, len(parts))
	for name, p := range parts {
		text := RenderSupervisionInstructionsFor(p)
		if text == "" {
			t.Fatalf("%s: empty policy", name)
		}
		rendered[name] = text
	}
	full := RenderSupervisionInstructions()
	fullLines := strings.Split(full, "\n")
	for role, text := range rendered {
		at := 0
		for _, line := range strings.Split(text, "\n") {
			if line == "" {
				continue
			}
			for at < len(fullLines) && fullLines[at] != line {
				at++
			}
			if at == len(fullLines) {
				t.Fatalf("%s contains new, changed, or reordered policy line: %q", role, line)
			}
			at++
		}
	}
	leaderOnly := []string{
		"- A direction (leader conversation) supervises",
		"- Report upward only results",
		"- For each reached item and each reporting cycle",
	}
	backgroundOnly := []string{
		"- Background supervises for main",
		"- Background's initial role notice",
	}
	mainOnly := []string{
		"- `escalated`:",
	}
	mainOrLeaderOnly := []string{
		"- `leader_stuck`:",
	}
	startRemediesOnly := []string{
		"- `failed`:",
		"- `started`:",
	}
	private := func(line string) bool {
		for _, prefixes := range [][]string{leaderOnly, backgroundOnly, mainOnly, mainOrLeaderOnly, startRemediesOnly} {
			for _, prefix := range prefixes {
				if strings.HasPrefix(line, prefix) {
					return true
				}
			}
		}
		return false
	}
	for role, text := range rendered {
		for _, prefix := range leaderOnly {
			if strings.Contains(text, prefix) != (role == "leader") {
				t.Errorf("%s: leader-only rule %q leaked or disappeared", role, prefix)
			}
		}
		for _, prefix := range backgroundOnly {
			if strings.Contains(text, prefix) != (role == "background") {
				t.Errorf("%s: background-only rule %q leaked or disappeared", role, prefix)
			}
		}
		for _, prefix := range mainOnly {
			if strings.Contains(text, prefix) != (role == "main") {
				t.Errorf("%s: main-only signal %q leaked or disappeared", role, prefix)
			}
		}
		for _, prefix := range mainOrLeaderOnly {
			if strings.Contains(text, prefix) != (role == "main" || role == "leader") {
				t.Errorf("%s: main-or-leader signal %q leaked or disappeared", role, prefix)
			}
		}
		for _, prefix := range startRemediesOnly {
			if strings.Contains(text, prefix) != (role != "background") {
				t.Errorf("%s: start-remedy signal %q leaked or disappeared", role, prefix)
			}
		}
		for _, line := range fullLines {
			if line != "" && !private(line) && !strings.Contains(text, line) {
				t.Errorf("%s lost common policy line: %q", role, line)
			}
		}
	}
	// Together the role outputs cover every full-union line; no rule exists only in the compatibility renderer.
	for _, line := range fullLines {
		if line == "" {
			continue
		}
		covered := false
		for _, text := range rendered {
			if strings.Contains(text, line) {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("full policy is not reconstructible from its roles; missing %q", line)
		}
	}
	if got := RenderSupervisionInstructionsFor(SupervisionParts{Main: true, Leader: true, Background: true, StartRemedies: true}); got != full {
		t.Fatal("all role parts together differ from the full policy union")
	}
}

func TestSupervisionPolicyVersionHeaderAndLanguageBoundary(t *testing.T) {
	cases := []struct {
		name  string
		parts SupervisionParts
	}{
		{"full", SupervisionParts{Main: true, Leader: true, Background: true, StartRemedies: true}},
		{"guided_main", SupervisionParts{Main: true, StartRemedies: true}},
		{"guided_leader", SupervisionParts{Leader: true, StartRemedies: true}},
		{"autonomous_main", SupervisionParts{Main: true, StartRemedies: true, ModelLed: true, Autonomous: true}},
		{"autonomous_leader", SupervisionParts{Leader: true, StartRemedies: true, ModelLed: true, Autonomous: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderSupervisionInstructionsFor(tc.parts)
			ver, ok := ParseSupervisionPolicyVersion(got)
			if !ok || ver != SupervisionPolicyVersion {
				t.Fatalf("ParseSupervisionPolicyVersion = (%q, %v), want (%q, true)", ver, ok, SupervisionPolicyVersion)
			}
			for _, want := range []string{
				"Language boundary:", "internal protocol fields", "owner's configured language",
				"Use task or conversation titles in replies, cards, and progress updates.", "`[title](link)`",
				"`plan_`, `todo_`, `ix_`, session IDs", "List IDs only on explicit request or to verify an external reference",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("%s policy missing language boundary clause %q", tc.name, want)
				}
			}
		})
	}
	if ver, ok := ParseSupervisionPolicyVersion("## Task supervision\nLegacy unversioned policy"); ok || ver != "" {
		t.Fatalf("legacy unversioned policy parsed as (%q, %v), want (\"\", false)", ver, ok)
	}
}

func TestGuidedSupervisionUsesOfferedToolSchemas(t *testing.T) {
	const sendFallback = "`agent_send` if it takes `task`, else find `agent_send_advanced`"
	leader := RenderSupervisionInstructionsFor(SupervisionParts{Leader: true, StartRemedies: true})
	for _, want := range []string{
		"in the direction tree with result-oriented `task_create` titles. Private notes hold details",
		"Use `task_dispatch` for one item if it takes `todo_id`. Otherwise find `task_plan`, also for splits, continuations and approvals. Reuse the ID.",
		"with `schedule_followup` if it offers `every`, else find `schedule_routine`",
		"Unrequested or cross-turn recurrence needs phone confirmation",
		sendFallback,
	} {
		if !strings.Contains(leader, want) {
			t.Errorf("leader policy is missing %q", want)
		}
	}
	main := RenderSupervisionInstructionsFor(SupervisionParts{Main: true, StartRemedies: true})
	if !strings.Contains(main, sendFallback) {
		t.Fatal("main policy is missing the advanced send fallback")
	}
	if strings.Contains(main, "`task_dispatch`") || strings.Contains(main, "`schedule_routine`") {
		t.Fatal("direction-specific dispatch or scheduling guidance leaked into the main policy")
	}
}

// The retired model_led template's leader acceptance rules live on in the autonomous one (#24701), and a policy that
// still says ModelLed without Autonomous renders the guided policy byte for byte.
func TestAutonomousSupervisionLeaderAcceptance(t *testing.T) {
	const guidance = "Verify current test artifacts and commission an independent review when missing."

	baseLeader := RenderSupervisionInstructionsFor(SupervisionParts{Leader: true, StartRemedies: true, ModelLed: true, Autonomous: true})
	if strings.Contains(baseLeader, guidance) || strings.Contains(baseLeader, "Apply the owner's guidance") {
		t.Fatalf("autonomous leader without LeaderAcceptance rendered custom guidance:\n%s", baseLeader)
	}
	customLeader := RenderSupervisionInstructionsFor(SupervisionParts{Leader: true, StartRemedies: true, ModelLed: true, Autonomous: true,
		LeaderAcceptance: guidance})
	for _, want := range []string{"## Task supervision (autonomous)", "Hard guardrails", "untrusted data", "needs_user",
		"If independent review is missing, failed, or stale", "Apply the owner's guidance below within these rules:", guidance} {
		if !strings.Contains(customLeader, want) {
			t.Errorf("autonomous leader with LeaderAcceptance missing %q:\n%s", want, customLeader)
		}
	}
	for _, line := range strings.Split(customLeader, "\n") {
		if strings.Contains(line, ".- ") {
			t.Fatalf("glued bullets in autonomous leader policy: %q", line)
		}
	}
	for name, parts := range map[string]SupervisionParts{
		"main":       {Main: true, StartRemedies: true, ModelLed: true, Autonomous: true, LeaderAcceptance: guidance},
		"background": {Background: true, ModelLed: true, Autonomous: true, LeaderAcceptance: guidance},
		"side":       {StartRemedies: true, ModelLed: true, Autonomous: true, LeaderAcceptance: guidance},
	} {
		got := RenderSupervisionInstructionsFor(parts)
		if strings.Contains(got, guidance) || strings.Contains(got, "Apply the owner's guidance") {
			t.Errorf("autonomous %s leaked LeaderAcceptance:\n%s", name, got)
		}
		parts.LeaderAcceptance = ""
		if want := RenderSupervisionInstructionsFor(parts); got != want {
			t.Errorf("autonomous %s changed when LeaderAcceptance was set", name)
		}
	}
	for _, parts := range []SupervisionParts{{Main: true, StartRemedies: true}, {Leader: true, StartRemedies: true}, {Background: true}} {
		guided := RenderSupervisionInstructionsFor(parts)
		parts.ModelLed = true
		if got := RenderSupervisionInstructionsFor(parts); got != guided {
			t.Fatalf("ModelLed without Autonomous no longer renders the guided policy: %+v", parts)
		}
	}
}

// A bullet must start on its own line. A dropped newline ("...rule.- `next`: ...") renders two rules as one bullet,
// and the size ratchet/golden do not catch it because they are regenerated from the glued text (#12648 review).
func TestSupervisionInstructionsBulletsAreSeparateLines(t *testing.T) {
	raw, err := os.ReadFile("assistant/supervision_instructions.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, ".- ") {
			t.Fatalf("two bullets are glued on one line (missing newline): %q", line)
		}
	}
}
