package capability_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/capability"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// raises fails the test unless do raises the defect want ("<where>: <cause>").
func raises(t *testing.T, want string, do func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if d, ok := r.(defect.Defect); !ok || d.Error() != want {
			t.Errorf("raised %v, want the defect %q", r, want)
		}
	}()
	do()
}

// ruling is the test's own visitor: it writes a verdict as "allow", "defer", "deny write" or "deny plan".
type ruling struct{ said string }

func (r *ruling) VisitAllow()                        { r.said = "allow" }
func (r *ruling) VisitDefer()                        { r.said = "defer" }
func (r *ruling) VisitDeny(reason capability.Reason) { reason.Accept(r) }
func (r *ruling) VisitReadonlyWrite()                { r.said = "deny write" }
func (r *ruling) VisitReadonlyPlanExit()             { r.said = "deny plan" }

func said(v capability.Verdict) string {
	var r ruling
	v.Accept(&r)
	return r.said
}

// The level alone settles a card. Reads, the network and reports are within every level and never become a card;
// a read-only session's write or plan exit is refused and never becomes one; everything else goes to the card's route.
func TestDecideSettlesACardFromTheLevelAlone(t *testing.T) {
	readonly, workspace, full := capability.LevelReadonly(), capability.LevelWorkspace(), capability.LevelFull()
	for _, tc := range []struct {
		name  string
		level capability.Level
		ix    capability.Interaction
		want  string
	}{
		{"a read-only session inspects", readonly, capability.InteractionInspect(), "allow"},
		{"a read-only session reads the network", readonly, capability.InteractionNetRead(), "allow"},
		{"a read-only session reports", readonly, capability.InteractionReport(), "allow"},
		{"a read-only session writes", readonly, capability.InteractionWrite(), "deny write"},
		{"a read-only session leaves plan mode", readonly, capability.InteractionLeavePlan(), "deny plan"},
		{"a read-only session asks something else", readonly, capability.InteractionOther(), "defer"},
		{"a workspace session inspects", workspace, capability.InteractionInspect(), "allow"},
		{"a workspace session reads the network", workspace, capability.InteractionNetRead(), "allow"},
		{"a workspace session writes", workspace, capability.InteractionWrite(), "defer"},
		{"a workspace session leaves plan mode", workspace, capability.InteractionLeavePlan(), "defer"},
		{"a workspace session asks something else", workspace, capability.InteractionOther(), "defer"},
		{"a full session reports", full, capability.InteractionReport(), "allow"},
		{"a full session writes", full, capability.InteractionWrite(), "defer"},
		{"a full session asks something else", full, capability.InteractionOther(), "defer"},
	} {
		if got := said(capability.Decide(tc.level, tc.ix)); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// levelName is the test's own level visitor.
type levelName struct{ name string }

func (n *levelName) VisitReadonly()  { n.name = "readonly" }
func (n *levelName) VisitWorkspace() { n.name = "workspace" }
func (n *levelName) VisitFull()      { n.name = "full" }

func TestParseLevelKnowsTheThreeLevels(t *testing.T) {
	for _, raw := range []string{"readonly", "workspace", "full"} {
		var n levelName
		domaintest.Ok(t, capability.ParseLevel(raw)).Accept(&n)
		if n.name != raw {
			t.Errorf("ParseLevel(%q) is %s", raw, n.name)
		}
	}
	for _, raw := range []string{"", "plan", "bypassPermissions", "READONLY"} {
		if got, want := domaintest.Fails(t, capability.ParseLevel(raw)), "invalid capability.level.unknown level"; got != want {
			t.Errorf("ParseLevel(%q) fails %q, want %q", raw, got, want)
		}
	}
}

// A child runs at most at its parent's level, and sends outside only when its parent may.
func TestWithinOrdersTheLevelsAndTheOutboundSwitch(t *testing.T) {
	levels := []capability.Level{capability.LevelReadonly(), capability.LevelWorkspace(), capability.LevelFull()}
	for i, l := range levels {
		for j, ceiling := range levels {
			if got, want := l.Within(ceiling), i <= j; got != want {
				t.Errorf("level %d within %d: %v, want %v", i, j, got, want)
			}
		}
	}
	on, off := capability.OutboundOn(), capability.OutboundOff()
	if !off.Within(on) || !off.Within(off) || !on.Within(on) || on.Within(off) {
		t.Error("outbound: on is allowed only under on, off under either")
	}
}

func TestTheZeroValuesAreDefects(t *testing.T) {
	var noLevel capability.Level
	var noInteraction capability.Interaction
	var noOutbound capability.Outbound
	var noReason capability.Reason
	raises(t, "capability.Decide: the zero Level", func() { capability.Decide(noLevel, capability.InteractionInspect()) })
	raises(t, "capability.Decide: the zero Interaction", func() { capability.Decide(capability.LevelFull(), noInteraction) })
	raises(t, "capability.Level.Accept: the zero Level", func() { noLevel.Accept(&levelName{}) })
	raises(t, "capability.Level.Within: the zero Level", func() { noLevel.Within(capability.LevelFull()) })
	raises(t, "capability.Outbound.Within: the zero Outbound", func() { noOutbound.Within(capability.OutboundOn()) })
	raises(t, "capability.Reason.Accept: the zero Reason", func() { noReason.Accept(&ruling{}) })
}
