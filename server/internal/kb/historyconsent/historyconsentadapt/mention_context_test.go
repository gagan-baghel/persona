package historyconsentadapt_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/kb/historyconsent"
	"github.com/nwverse/persona/server/internal/kb/historyconsent/historyconsentadapt"
)

// planCapture records the decided plan from a Decided's visitor.
type planCapture struct{ plan historyconsent.Plan }

func (c *planCapture) VisitDecidedPlan(p historyconsent.Plan) { c.plan = p }
func (c *planCapture) VisitEvent(historyconsent.Event)        {}

// oldMentionPlanJSON is a plan record written before mention context existed: the approved group read has mine
// context 50 and mentions on but no mention_context field (restores as zero).
const oldMentionPlanJSON = `{
  "source": "chat",
  "generated_at": "2026-12-01T10:00:00Z",
  "approved_at": "2026-12-01T10:01:00Z",
  "chats": [
    {"id":"g1","name":"Group","kind":"group","estimate":9000}
  ],
  "approved": {
    "g1": {"read":true,"personal":true,"mine":true,"mentions":true,"context":50,"days":3650}
  },
  "approved_unlisted": {"read":true,"personal":true,"mine":true,"mentions":true,"context":50,"days":3650}
}
`

func currentGroupReads(t *testing.T, mentionCtx int) historyconsent.CurrentReads {
	t.Helper()
	read := historyconsentadapt.ReadOf(true, false, true, true, true, 50, mentionCtx, 3650, false)
	return historyconsent.NewCurrentReads(
		[]historyconsent.ChatRead{historyconsent.NewChatRead(historyconsentadapt.ChatID("g1"), read)},
		read,
	)
}

// The exact gate the kb_history_plan tool and the driver run: an old approval without mention context is outgrown
// by a current read that adds a mention window, so the approval is taken back; the same read with zero context does
// not widen.
func TestMentionContextWidensOldApprovalThroughAdapter(t *testing.T) {
	var rec historyconsentadapt.Record
	if err := json.Unmarshal([]byte(oldMentionPlanJSON), &rec); err != nil {
		t.Fatal(err)
	}
	plan, err := historyconsentadapt.RestorePlan(rec)
	if err != nil {
		t.Fatal(err)
	}
	if view := historyconsentadapt.WideningView(plan, currentGroupReads(t, 0)); view.Changed {
		t.Fatalf("zero mention context must not widen an old approval: %+v", view)
	}
	view := historyconsentadapt.WideningView(plan, currentGroupReads(t, 50))
	if !view.Changed || view.Count != 1 || !view.Unlisted {
		t.Fatalf("mention context 50 must widen the listed chat and the unlisted group: %+v", view)
	}
}

// A new approval records mention_context in the plan JSON and restores it, so the fingerprint survives a restart.
func TestMentionContextRecordRoundTrip(t *testing.T) {
	read := historyconsentadapt.ReadOf(true, false, true, true, true, 50, 12, 3650, false)
	reads := historyconsent.NewCurrentReads(
		[]historyconsent.ChatRead{historyconsent.NewChatRead(historyconsentadapt.ChatID("g1"), read)}, read)

	source := historyconsentadapt.SourceID("chat")
	plan := historyconsent.NewPlan(source)
	at := instant.At(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC))
	decided, fail := outcome.Unpack(historyconsent.Decide(plan, historyconsentadapt.ApproveCommand(reads, at)))
	if fail != nil {
		t.Fatalf("approve: %v", fail)
	}
	capture := &planCapture{}
	decided.Accept(capture)
	rec := historyconsentadapt.StorePlan(capture.plan)
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"mention_context":12`) {
		t.Fatalf("stored plan missing mention_context: %s", raw)
	}
	restored, err := historyconsentadapt.RestorePlan(rec)
	if err != nil {
		t.Fatal(err)
	}
	if view := historyconsentadapt.WideningView(restored, reads); view.Changed {
		t.Fatalf("the same approved reads must not widen: %+v", view)
	}
}
