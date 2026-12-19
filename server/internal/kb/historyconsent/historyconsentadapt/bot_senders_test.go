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

// groupReadsWithBotFilter builds the current reads for the single g1 chat and the unlisted group with
// the given mention context and IgnoreBotSenders fingerprint.
func groupReadsWithBotFilter(t *testing.T, mentionCtx int, ignoreBots bool) historyconsent.CurrentReads {
	t.Helper()
	read := historyconsentadapt.ReadOf(true, false, true, true, true, 50, mentionCtx, 3650, ignoreBots)
	return historyconsent.NewCurrentReads(
		[]historyconsent.ChatRead{historyconsent.NewChatRead(historyconsentadapt.ChatID("g1"), read)},
		read,
	)
}

// A new approval records ignore_bot_senders in plan-<source>.json and restores it, so the fingerprint
// survives a restart and the same reads never widen against their own approval.
func TestIgnoreBotSendersRecordRoundTrip(t *testing.T) {
	reads := groupReadsWithBotFilter(t, 12, true)

	source := historyconsentadapt.SourceID("chat")
	plan := historyconsent.NewPlan(source)
	at := instant.At(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC))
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
	if !strings.Contains(string(raw), `"ignore_bot_senders":true`) {
		t.Fatalf("stored plan missing ignore_bot_senders: %s", raw)
	}
	restored, err := historyconsentadapt.RestorePlan(rec)
	if err != nil {
		t.Fatal(err)
	}
	if view := historyconsentadapt.WideningView(restored, reads); view.Changed {
		t.Fatalf("the same approved reads must not widen: %+v", view)
	}
}

// oldBotFilterPlanJSON is a plan record written by a build that already models the bot filter: the
// approved g1 read and the unlisted read both carry ignore_bot_senders:true.
const oldBotFilterPlanJSON = `{
  "source": "chat",
  "generated_at": "2026-12-06T10:00:00Z",
  "approved_at": "2026-12-06T10:01:00Z",
  "chats": [
    {"id":"g1","name":"Group","kind":"group","estimate":9000}
  ],
  "approved": {
    "g1": {"read":true,"personal":true,"mine":true,"mentions":true,"context":50,"mention_context":4,"ignore_bot_senders":true,"days":3650}
  },
  "approved_unlisted": {"read":true,"personal":true,"mine":true,"mentions":true,"context":50,"mention_context":4,"ignore_bot_senders":true,"days":3650}
}
`

// Turning the filter off (current reads without the flag) over an approval that had it on widens both
// the listed chat and the unlisted group, exactly like growing a context window.
func TestIgnoreBotSendersToggleOffWidensThroughAdapter(t *testing.T) {
	var rec historyconsentadapt.Record
	if err := json.Unmarshal([]byte(oldBotFilterPlanJSON), &rec); err != nil {
		t.Fatal(err)
	}
	plan, err := historyconsentadapt.RestorePlan(rec)
	if err != nil {
		t.Fatal(err)
	}
	open := groupReadsWithBotFilter(t, 4, false)
	view := historyconsentadapt.WideningView(plan, open)
	if !view.Changed || view.Count != 1 || !view.Unlisted {
		t.Fatalf("re-enabling bot mentions must widen g1 and the unlisted group: %+v", view)
	}

	// Keeping the filter on with the same shape does not widen.
	filtered := groupReadsWithBotFilter(t, 4, true)
	if view := historyconsentadapt.WideningView(plan, filtered); view.Changed {
		t.Fatalf("unchanged filtered reads must not widen: %+v", view)
	}
}

// A plan record from before the field existed has no ignore_bot_senders; it restores the zero off and
// must not be treated as a filter approval. Enabling the filter now is a narrowing (no widening), and
// the old approval still compares equal to current unfiltered reads.
func TestLegacyPlanWithoutIgnoreBotSendersStaysCompatible(t *testing.T) {
	var rec historyconsentadapt.Record
	if err := json.Unmarshal([]byte(oldMentionPlanJSON), &rec); err != nil {
		t.Fatal(err)
	}
	plan, err := historyconsentadapt.RestorePlan(rec)
	if err != nil {
		t.Fatal(err)
	}
	// The legacy approval has mention context 0 and no bot flag; current reads with the filter on and
	// the same zero mention context only narrow the sender set, so nothing widens.
	filtered := groupReadsWithBotFilter(t, 0, true)
	if view := historyconsentadapt.WideningView(plan, filtered); view.Changed {
		t.Fatalf("enabling the narrowing filter over a legacy approval must not widen: %+v", view)
	}
	// Current unfiltered reads with the legacy zero context match the legacy fingerprint on this dimension.
	open := groupReadsWithBotFilter(t, 0, false)
	if view := historyconsentadapt.WideningView(plan, open); view.Changed {
		t.Fatalf("unfiltered reads equal to the legacy fingerprint must not widen: %+v", view)
	}
}
