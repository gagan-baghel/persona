package turnrecovery

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// Local property-based verification of the bounded recovery, model selection, count inheritance and
// text-classification invariants. Generators allow negatives, maxima, duplicates, case/window/alias
// variants, cross-launcher mix-ups and polluted error text. Oracles are written from the stated
// contracts, with a small independent reference for model selection and count carry.

var recoveryBase = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// ---------- shared generators ----------

func rapidBool(t *rapid.T, name string) bool { return rapid.Bool().Draw(t, name) }

func rapidSent(t *rapid.T) int {
	return rapid.OneOf(
		rapid.Int(),
		rapid.SampledFrom([]int{math.MinInt, -2, -1, 0, 1, 2, MaxInvalidArgumentContinues, MaxInvalidArgumentContinues + 1, math.MaxInt}),
	).Draw(t, "sent")
}

func normModelID(s string) string {
	return strings.ToLower(strings.TrimSpace(proto.TrimModelWindow(s)))
}

// equivalentToCurrent is the independent contract for "same model as current": empty current means
// the launcher default row is the current choice; otherwise the row id, resolved id and aliases all
// fold through the window/case normalization.
func equivalentToCurrent(current string, m proto.AgentModel) bool {
	cur := normModelID(current)
	if cur == "" {
		return m.Default
	}
	ids := append([]string{m.ID, m.Resolved}, m.Aliases...)
	for _, id := range ids {
		if id != "" && strings.EqualFold(proto.TrimModelWindow(strings.TrimSpace(id)), cur) {
			return true
		}
	}
	return false
}

func drawCurrentModelID(t *rapid.T) string { return drawModelID(t, "current") }

func drawModelID(t *rapid.T, name string) string {
	base := rapid.SampledFrom([]string{"gemini-pro", "gemini-flash", "claude-sonnet", "claude-opus", "gpt-4o", "deepseek-v3"}).Draw(t, name+"Base")
	switch rapid.IntRange(0, 5).Draw(t, name+"Variant") {
	case 0:
		return base
	case 1:
		return strings.ToUpper(base)
	case 2:
		return "  " + base + "  "
	case 3:
		return base + "[1m]"
	case 4:
		return strings.ToUpper(base) + "[1M]"
	default:
		return "vendor/" + base
	}
}

func drawModelRows(t *rapid.T) ([]proto.AgentModel, map[string]bool) {
	n := rapid.IntRange(0, 8).Draw(t, "rowsN")
	rows := make([]proto.AgentModel, 0, n)
	unusable := map[string]bool{}
	for i := 0; i < n; i++ {
		id := drawModelID(t, "id")
		m := proto.AgentModel{
			ID:      id,
			Default: rapidBool(t, "default"),
			Custom:  rapidBool(t, "custom"),
		}
		if rapidBool(t, "hasResolved") {
			m.Resolved = drawModelID(t, "resolved")
		}
		if rapidBool(t, "hasAlias") {
			m.Aliases = []string{drawModelID(t, "alias")}
		}
		// Empty ids are legal garbage in the input and must never be selected.
		if rapidBool(t, "emptyID") {
			m.ID = ""
		}
		if m.ID != "" && rapidBool(t, "unusable") {
			unusable[m.ID] = true
		}
		rows = append(rows, m)
	}
	// Sometimes mark a random canonical id unusable even if not drawn above.
	for _, id := range []string{"gemini-pro", "gemini-flash", "claude-sonnet"} {
		if rapidBool(t, "mark"+id) {
			unusable[id] = true
		}
	}
	return rows, unusable
}

// eligibleModels is the independent reference selection set, default-priority stable order.
func eligibleModels(current string, rows []proto.AgentModel, unusable map[string]bool) []proto.AgentModel {
	var out []proto.AgentModel
	for _, m := range rows {
		if m.ID == "" || m.Custom || equivalentToCurrent(current, m) || unusable[m.ID] {
			continue
		}
		out = append(out, m)
	}
	// Stable default-first ordering matching the contract.
	stable := make([]proto.AgentModel, 0, len(out))
	for _, m := range out {
		if m.Default {
			stable = append(stable, m)
		}
	}
	for _, m := range out {
		if !m.Default {
			stable = append(stable, m)
		}
	}
	return stable
}

// ---------- bounded recovery + model selection state machine ----------

type contCase struct {
	autonomous, mayOther bool
	sent                 int
	goOn, other          bool
}

type pickCase struct {
	current  string
	rows     []proto.AgentModel
	unusable map[string]bool
	pick     string
}

type recoverySM struct {
	autonomous bool
	mayOther   bool
	sent       int
	current    string
	rows       []proto.AgentModel
	unusable   map[string]bool

	lastCont *contCase
	lastPick *pickCase

	// bounded-walk bookkeeping
	walkContinues int
	walkOthers    int
}

func newRecoverySM(t *rapid.T) *recoverySM {
	sm := &recoverySM{}
	sm.RandomizeScenario(t)
	return sm
}

func (m *recoverySM) RandomizeScenario(t *rapid.T) {
	m.autonomous = rapidBool(t, "autonomous")
	m.mayOther = rapidBool(t, "mayOther")
	m.sent = rapidSent(t)
	m.current = rapid.OneOf(
		rapid.Just(""),
		rapid.Just("gemini-pro"),
		rapid.Just("GEMINI-FLASH[1M]"),
		rapid.Just("claude-sonnet"),
		rapid.Custom(drawCurrentModelID),
	).Draw(t, "current")
	m.rows, m.unusable = drawModelRows(t)
	m.lastCont = nil
	m.lastPick = nil
}

// Check re-validates the last decisions the actions produced.
func (m *recoverySM) Check(t *rapid.T) {
	t.Helper()
	if m.lastCont != nil {
		assertContinueInvariants(t, *m.lastCont)
	}
	if m.lastPick != nil {
		assertPickInvariants(t, *m.lastPick)
	}
}

func assertContinueInvariants(t *rapid.T, c contCase) {
	t.Helper()
	if !c.autonomous && (c.goOn || c.other) {
		t.Fatalf("non-autonomous must never continue: %+v", c)
	}
	if c.sent >= MaxInvalidArgumentContinues && c.goOn {
		t.Fatalf("sent=%d >= bound %d must stop: %+v", c.sent, MaxInvalidArgumentContinues, c)
	}
	if !c.mayOther && c.other {
		t.Fatalf("mayOtherModel=false must never return otherModel: %+v", c)
	}
	if c.other && (!c.autonomous || c.sent != 1 || !c.mayOther || !c.goOn) {
		t.Fatalf("otherModel=true outside the single same-model-then-other step: %+v", c)
	}
}

func assertPickInvariants(t *rapid.T, p pickCase) {
	t.Helper()
	eligible := eligibleModels(p.current, p.rows, p.unusable)
	if p.pick == "" {
		if len(eligible) != 0 {
			t.Fatalf("PickOtherModel returned empty but reference found %d eligible, first=%q (current=%q)",
				len(eligible), eligible[0].ID, p.current)
		}
		return
	}
	// The result must be a row id actually present in the input.
	present := false
	for _, m := range p.rows {
		if m.ID == p.pick {
			present = true
		}
	}
	if !present {
		t.Fatalf("PickOtherModel returned %q not present in input rows", p.pick)
	}
	if len(eligible) == 0 {
		t.Fatalf("returned %q but reference found no eligible model", p.pick)
	}
	want := eligible[0]
	if p.pick != want.ID {
		t.Fatalf("PickOtherModel=%q, independent default-priority reference=%q (current=%q)", p.pick, want.ID, p.current)
	}
	// Explicit hard constraints on the reference winner (the id the function returned).
	if want.ID == "" || want.Custom || p.unusable[want.ID] || equivalentToCurrent(p.current, want) {
		t.Fatalf("reference winner violates a hard constraint: %+v", want)
	}
	// Default priority: whenever an eligible default exists the winner must be default.
	hasDefault := false
	for _, m := range eligible {
		if m.Default {
			hasDefault = true
		}
	}
	if hasDefault && !want.Default {
		t.Fatalf("non-default %q selected while an eligible default exists (current=%q)", want.ID, p.current)
	}
}

// Decide draws a fresh sent value and checks the decision invariants.
func (m *recoverySM) Decide(t *rapid.T) {
	m.sent = rapidSent(t)
	goOn, other := InvalidArgumentContinue(m.autonomous, m.sent, m.mayOther)
	m.lastCont = &contCase{m.autonomous, m.mayOther, m.sent, goOn, other}
	assertContinueInvariants(t, *m.lastCont)
}

// Pick runs model selection on the current roster and checks every hard invariant.
func (m *recoverySM) Pick(t *rapid.T) {
	pick := PickOtherModel(m.current, m.rows, func(id string) bool { return m.unusable[id] })
	m.lastPick = &pickCase{m.current, m.rows, m.unusable, pick}
	assertPickInvariants(t, *m.lastPick)
}

// Walk performs a complete autonomous recovery walk from sent=0 and proves the strict bound.
func (m *recoverySM) Walk(t *rapid.T) {
	m.autonomous = true
	m.walkContinues = 0
	m.walkOthers = 0
	sent := 0
	seenOther := false
	for step := 0; step < 5; step++ {
		goOn, other := InvalidArgumentContinue(true, sent, m.mayOther)
		if !goOn {
			break
		}
		m.walkContinues++
		if other {
			m.walkOthers++
			seenOther = true
			if sent != 1 {
				t.Fatalf("other-model continue at sent=%d, want only sent==1", sent)
			}
		}
		sent++
	}
	if m.walkContinues > MaxInvalidArgumentContinues {
		t.Fatalf("walk allowed %d continues, bound is %d", m.walkContinues, MaxInvalidArgumentContinues)
	}
	if m.walkOthers > 1 {
		t.Fatalf("walk switched to another model %d times, at most 1", m.walkOthers)
	}
	// With the alternative available the shape must be same-model then other-model then stop.
	if m.mayOther && m.walkContinues != 2 {
		t.Fatalf("mayOther walk continues=%d, want exactly 2", m.walkContinues)
	}
	if !m.mayOther && m.walkContinues != 1 {
		t.Fatalf("fixed-model walk continues=%d, want exactly 1", m.walkContinues)
	}
	if seenOther && m.walkOthers != 1 {
		t.Fatal("other step not counted exactly once")
	}
}

// TestRapidRecoveryStateMachine interleaves scenario randomization, single decisions, model picks
// and bounded walks.
func TestRapidRecoveryStateMachine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sm := newRecoverySM(t)
		t.Repeat(rapid.StateMachineActions(sm))
	})
}

// TestRapidInvalidArgumentContinueProperties exhaustively checks the bounded decision over random
// autonomous/sent/mayOther combinations.
func TestRapidInvalidArgumentContinueProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		autonomous := rapidBool(t, "autonomous")
		sent := rapidSent(t)
		mayOther := rapidBool(t, "mayOther")
		goOn, other := InvalidArgumentContinue(autonomous, sent, mayOther)
		c := contCase{autonomous, mayOther, sent, goOn, other}
		assertContinueInvariants(t, c)

		// Exact contract shape for the non-negative range, as a cross-check on the implications.
		if autonomous && sent >= 0 {
			wantGo := sent == 0 || (sent == 1 && mayOther)
			if goOn != wantGo {
				t.Fatalf("goOn=%v want %v for autonomous sent=%d mayOther=%v", goOn, wantGo, sent, mayOther)
			}
			if other != (sent == 1 && mayOther) {
				t.Fatalf("other=%v want %v", other, sent == 1 && mayOther)
			}
		}
	})
}

// TestRapidPickOtherModelProperties checks selection soundness and default priority over random
// rosters.
func TestRapidPickOtherModelProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		current := rapid.OneOf(
			rapid.Just(""),
			rapid.Just("gemini-pro"),
			rapid.Just("claude-sonnet[1m]"),
			rapid.Custom(drawCurrentModelID),
		).Draw(t, "current")
		rows, unusable := drawModelRows(t)
		pick := PickOtherModel(current, rows, func(id string) bool { return unusable[id] })
		assertPickInvariants(t, pickCase{current, rows, unusable, pick})
	})
}

// ---------- CarryCounts ----------

type waitKind int

const (
	waitRandom waitKind = iota
	waitBare400
	waitClipped400
	waitDesync
	wait503
	waitTokenLimit
)

func drawWaitText(t *rapid.T, kind waitKind) string {
	switch kind {
	case waitBare400:
		return rapid.SampledFrom([]string{
			"INVALID_ARGUMENT (code 400): Request contains an invalid argument.",
			"Request contains an invalid argument.",
			"Request contains an invalid argument. (not run: run_command, call_tool)",
		}).Draw(t, "bare400")
	case waitClipped400:
		return "INVALID_ARGUMENT (code 400): Request contains an invalid argument (not run: tool_alpha, tool_beta, …"
	case waitDesync:
		return rapid.SampledFrom([]string{
			"agent executor error: expected pending tool step at index 7, got status CORTEX_STEP_STATUS_CANCELED (not run: mcp_x, run_command)",
			"agent executor error: expected tool step at index 6, got CORTEX_STEP_TYPE_PLANNER_RESPONSE",
			"agent executor error: expected pending tool step at index 5, got status CORTEX_STEP_STATUS_DONE",
		}).Draw(t, "desync")
	case wait503:
		return "API Error: 503 Service Unavailable"
	case waitTokenLimit:
		return "INVALID_ARGUMENT (code 400): Request contains an invalid argument: The input token count exceeds the maximum."
	default:
		return rapid.String().Draw(t, "randomWait")
	}
}

func drawWorkState(t *rapid.T, blocked bool) proto.WorkState {
	phase := proto.WorkPhase(proto.WorkBlocked)
	if !blocked {
		phase = proto.WorkPhase(rapid.SampledFrom([]string{string(proto.WorkDone), string(proto.WorkWorking), "other"}).Draw(t, "phase"))
	}
	w := proto.WorkState{
		Phase: phase,
		On:    rapid.SampledFrom([]string{proto.WaitTransient, proto.WaitUser, "", "external"}).Draw(t, "on"),
	}
	if rapidBool(t, "hasResets") {
		w.ResetsAt = recoveryBase.Add(time.Duration(rapid.Int64Range(-3600, 3600).Draw(t, "sec")) * time.Second)
	}
	return w
}

// TestRapidCarryCountsInheritance verifies the phase/reset gating, same-kind isolation and
// same-launcher rate-limit carry with random states and counters.
func TestRapidCarryCountsInheritance(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur := drawWorkState(t, rapidBool(t, "curBlocked"))
		prev := drawWorkState(t, rapidBool(t, "prevBlocked"))
		invalidArg := rapidBool(t, "invalidArg")
		desync := rapidBool(t, "desync")
		rateLimited := rapidBool(t, "rateLimited")
		turnErrorAfterWork := rapidBool(t, "turnErrorAfterWork")
		launcher := rapid.SampledFrom([]string{"agy", "claude", "codex", ""}).Draw(t, "launcher")
		prevLauncher := rapid.SampledFrom([]string{"agy", "claude", "codex", ""}).Draw(t, "prevLauncher")
		prevRetries := rapid.IntRange(0, 9).Draw(t, "prevRetries")
		prevWakes := rapid.IntRange(0, 9).Draw(t, "prevWakes")
		prevRate := rapid.IntRange(0, 9).Draw(t, "prevRate")

		kind := rapid.SampledFrom([]waitKind{waitRandom, waitBare400, waitClipped400, waitDesync, wait503, waitTokenLimit}).Draw(t, "waitKind")
		prev.Wait = drawWaitText(t, kind)

		retries, wakes, rateRetries, rateLauncher := CarryCounts(
			cur, prev, turnErrorAfterWork, invalidArg, desync, rateLimited,
			launcher, prevLauncher, prevRetries, prevWakes, prevRate)

		bothBlocked := cur.Phase == proto.WorkBlocked && prev.Phase == proto.WorkBlocked
		sameResetPresence := cur.ResetsAt.IsZero() == prev.ResetsAt.IsZero()

		// Hard gate: unless both blocked and reset-presence matches, nothing is inherited.
		if !bothBlocked || !sameResetPresence {
			if retries != 0 || wakes != 0 || rateRetries != 0 || rateLauncher != "" {
				t.Fatalf("counts inherited across invalid gate: cur=%+v prev=%+v -> %d,%d,%d,%q",
					cur, prev, retries, wakes, rateRetries, rateLauncher)
			}
			return
		}

		// Limit (usage-reset) mode carries only retries under its own time rule; never wakes/rate.
		if !cur.ResetsAt.IsZero() {
			wantRetries := 0
			if !turnErrorAfterWork && !cur.ResetsAt.After(prev.ResetsAt) {
				wantRetries = prevRetries
			}
			if retries != wantRetries || wakes != 0 || rateRetries != 0 || rateLauncher != "" {
				t.Fatalf("limit-mode carry mismatch: got %d,%d,%d,%q want retries=%d", retries, wakes, rateRetries, rateLauncher, wantRetries)
			}
			return
		}

		// Non-limit mode: counts carry only when the wait "On" state matches.
		if prev.On != cur.On {
			if retries != 0 || wakes != 0 || rateRetries != 0 || rateLauncher != "" {
				t.Fatalf("counts carried across differing On: cur.On=%q prev.On=%q -> %d,%d,%d,%q",
					cur.On, prev.On, retries, wakes, rateRetries, rateLauncher)
			}
			return
		}

		// Same On: wakes always carry; retries carry only for the same error kind.
		if wakes != prevWakes {
			t.Fatalf("wakes=%d want prevWakes=%d in same-On branch", wakes, prevWakes)
		}
		sameKind := true
		switch {
		case invalidArg && kind == waitRandom:
			// Arbitrary text: decide compatibility with the canonical bare-400 wait classifier.
			sameKind = InvalidArgumentWaitWords(prev.Wait)
		case invalidArg:
			sameKind = kind == waitBare400 || kind == waitClipped400
		case desync && kind == waitRandom:
			sameKind = DesyncWords(prev.Wait)
		case desync:
			sameKind = kind == waitDesync
		}
		if !sameKind {
			if retries != 0 {
				t.Fatalf("cross-kind contamination: invalidArg=%v desync=%v kind=%v prev.Wait=%q retries=%d want 0",
					invalidArg, desync, kind, prev.Wait, retries)
			}
		} else if retries != prevRetries {
			t.Fatalf("same-kind retries=%d want %d", retries, prevRetries)
		}

		// Rate-limit counts: exact conjunction including launcher equality and transient On.
		wantRate := 0
		wantLauncher := ""
		if cur.On == proto.WaitTransient && rateLimited && prevLauncher == launcher {
			wantRate = prevRate
			wantLauncher = prevLauncher
		}
		if rateRetries != wantRate || rateLauncher != wantLauncher {
			t.Fatalf("rate-limit carry mismatch: got %d,%q want %d,%q (on=%q rl=%v launcher=%q prev=%q)",
				rateRetries, rateLauncher, wantRate, wantLauncher, cur.On, rateLimited, launcher, prevLauncher)
		}
	})
}

// TestRapidCarryCountsCrossLauncher specifically hammers the launcher isolation.
func TestRapidCarryCountsCrossLauncher(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		launcher := rapid.SampledFrom([]string{"agy", "claude", "codex"}).Draw(t, "launcher")
		prevLauncher := rapid.SampledFrom([]string{"agy", "claude", "codex"}).Draw(t, "prevLauncher")
		cur := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient}
		prev := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient, Wait: bareText}
		_, _, rate, gotLauncher := CarryCounts(cur, prev, false, true, false, true, launcher, prevLauncher, 1, 0, 3)
		if launcher != prevLauncher {
			if rate != 0 || gotLauncher != "" {
				t.Fatalf("cross-launcher leak: %q vs %q -> rate=%d launcher=%q", launcher, prevLauncher, rate, gotLauncher)
			}
		} else if rate != 3 || gotLauncher != launcher {
			t.Fatalf("same-launcher rate count not carried: %q -> %d,%q", launcher, rate, gotLauncher)
		}
	})
}

// ---------- text classification ----------

func drawDesyncText(t *rapid.T) string {
	idx := rapid.IntRange(0, 20).Draw(t, "idx")
	status := rapid.SampledFrom([]string{"CORTEX_STEP_STATUS_DONE", "CORTEX_STEP_STATUS_CANCELED", "CORTEX_STEP_STATUS_CANCELLED", "CORTEX_STEP_STATUS_RUNNING"}).Draw(t, "status")
	typ := rapid.SampledFrom([]string{"CORTEX_STEP_TYPE_PLANNER_RESPONSE", "CORTEX_STEP_TYPE_TOOL_CALL"}).Draw(t, "type")
	withTools := rapid.Bool().Draw(t, "tools")
	tools := ""
	if withTools {
		tools = " (not run: mcp_github_search, run_command, call_mcp_tool)"
	}
	shape := rapid.IntRange(0, 1).Draw(t, "shape")
	if shape == 0 {
		return "agent executor error: expected pending tool step at index " + itoa(idx) + ", got status " + status + tools
	}
	return "agent executor error: expected tool step at index " + itoa(idx) + ", got " + typ + tools
}

func itoa(n int) string { return strconv.Itoa(n) }

// TestRapidDesyncImplications verifies collision -> words && no tools for every string, including
// random noise and structured variants.
func TestRapidDesyncImplications(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.OneOf(
			rapid.String(),
			rapid.Custom(drawDesyncText),
			rapid.SampledFrom([]string{desyncText, doneText, plannerText}),
		).Draw(t, "text")
		collision := DesyncCollision(s)
		words := DesyncWords(s)
		tools := DesyncTools(s)
		if collision {
			if !words {
				t.Fatalf("DesyncCollision(%q)=true but DesyncWords=false", s)
			}
			if tools != nil {
				t.Fatalf("collision variant %q must report nil tools, got %v", s, tools)
			}
		}
		// The cancelled variant is the only one allowed to name not-run tools.
		if tools != nil {
			if !strings.Contains(strings.ToUpper(s), "CANCEL") {
				t.Fatalf("tools reported for non-cancelled text %q -> %v", s, tools)
			}
			if DesyncCollision(s) {
				t.Fatalf("cancelled text %q classified as collision", s)
			}
		}
	})
}

// TestRapidInvalidArgumentImplications checks the words/wait-words nesting and pollution rejection.
func TestRapidInvalidArgumentImplications(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.OneOf(
			rapid.String(),
			rapid.SampledFrom([]string{bareText, "Request contains an invalid argument.", bareText + " (not run: run_command)"}),
		).Draw(t, "text")
		if InvalidArgumentWords(s) && !InvalidArgumentWaitWords(s) {
			t.Fatalf("InvalidArgumentWords(%q)=true but WaitWords=false", s)
		}
	})
}

// TestRapidPolluted400NeverBare builds cause-bearing prefix/suffix pollution and requires it to
// never be classified as the bare 400.
func TestRapidPolluted400NeverBare(t *testing.T) {
	causes := []string{
		"The input token count exceeds the maximum number of tokens allowed.",
		"Unable to process input image.",
		"Request was canceled by the user.",
		"Authentication failed: invalid api key.",
		"context window exceeded.",
		"INVALID_MEDIA",
		"permission denied for tool.",
		"rate limit exceeded, retry later.",
	}
	prefixes := []string{
		"API Error: 400 ",
		"FAILED_PRECONDITION (code 400): ",
		"Error: ",
		"[upstream] ",
	}
	rapid.Check(t, func(t *rapid.T) {
		base := rapid.SampledFrom([]string{
			"INVALID_ARGUMENT (code 400): Request contains an invalid argument.",
			"Request contains an invalid argument.",
			"INVALID_ARGUMENT (code 400): Request contains an invalid argument (not run: run_command).",
		}).Draw(t, "base")
		cause := rapid.SampledFrom(causes).Draw(t, "cause")
		form := rapid.IntRange(0, 4).Draw(t, "form")
		var s string
		switch form {
		case 0:
			s = base + " " + cause
		case 1:
			s = cause + " " + base
		case 2:
			s = rapid.SampledFrom(prefixes).Draw(t, "prefix") + base + " " + cause
		case 3:
			s = base + " (" + cause + ")"
		default:
			s = base + "\n" + cause + "\n"
		}
		if InvalidArgumentWords(s) {
			t.Fatalf("cause-polluted 400 misread as bare: %q", s)
		}
	})
}

// TestRapidUpstreamGateInvariants checks the account-exhaustion and assistant/invalidArgument gates.
func TestRapidUpstreamGateInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		derived := rapid.SampledFrom([]string{proto.TurnErrorUpstreamUnavailable, "", "other", proto.TurnErrorUpstreamInvalidArgument}).Draw(t, "derived")
		recorded := rapid.SampledFrom([]string{proto.TurnErrorUpstreamUnavailable, "", "other"}).Draw(t, "recorded")
		account := rapidBool(t, "account")
		capacity := rapidBool(t, "capacity")
		assistant := rapidBool(t, "assistant")
		localNetwork := rapidBool(t, "localNetwork")
		gatewayFailure := rapidBool(t, "gatewayFailure")
		invalidArg := rapidBool(t, "invalidArg")

		early := EarlyUpstreamStop(derived, recorded, account, capacity)
		backup := GatewayBackupAllowed(assistant, account, localNetwork, gatewayFailure, invalidArg)

		if account {
			if early {
				t.Fatal("accountExhausted must disable EarlyUpstreamStop")
			}
			if backup {
				t.Fatal("accountExhausted must disable GatewayBackupAllowed")
			}
		}
		if (!assistant || invalidArg) && backup {
			t.Fatalf("GatewayBackupAllowed for assistant=%v invalidArg=%v: %v", assistant, invalidArg, backup)
		}
		// Exact formula cross-check.
		if early != (!account && !capacity && RepeatedUpstreamFailure(derived, recorded)) {
			t.Fatal("EarlyUpstreamStop diverges from its formula")
		}
		if backup != (assistant && !account && !localNetwork && gatewayFailure && !invalidArg) {
			t.Fatal("GatewayBackupAllowed diverges from its formula")
		}
	})
}

// TestRapidDesyncCollisionToolsAreConsistent exercises the collision/tools nesting on generated
// cancelled variants with arbitrary tool-list lengths and spacing.
func TestRapidDesyncCollisionToolsAreConsistent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// The runtime "not run" list grammar accepts at most 8 names (first plus 7 repeats).
		names := rapid.SliceOfN(rapid.StringMatching(`[a-z][\w.:-]{0,40}`), 0, 8).Draw(t, "tools")
		list := strings.Join(names, ", ")
		text := "agent executor error: expected pending tool step at index " + itoa(rapid.IntRange(0, 99).Draw(t, "i")) +
			", got status CORTEX_STEP_STATUS_CANCELLED"
		if list != "" {
			text += " (not run: " + list + ")"
		}
		if !DesyncWords(text) {
			t.Fatalf("constructed cancelled desync not recognized: %q", text)
		}
		if DesyncCollision(text) {
			t.Fatalf("cancelled variant must not collide: %q", text)
		}
		tools := DesyncTools(text)
		if list == "" {
			if tools != nil {
				t.Fatalf("no tool list but got %v", tools)
			}
			return
		}
		if strings.Join(tools, ", ") != list {
			t.Fatalf("tools=%v want %q", tools, list)
		}
	})
}
