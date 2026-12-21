package outboundreceipt

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func receiptRecord(id string, at time.Time, outcome proto.Resolution) db.InteractionRecord {
	return db.InteractionRecord{Interaction: proto.Interaction{ID: id, Kind: proto.IxPermission, OutwardWrite: true},
		Status: "resolved", ResolvedAt: &at, Resolution: &outcome}
}

func TestSelectVerifiedSendAndDenial(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	resolved := start.Add(30 * time.Second)
	allow := &proto.Resolution{Allow: boolPtr(true)}
	records := []db.InteractionRecord{receiptRecord("ix-sent", resolved, *allow)}
	sends := []db.SentAsUser{{Action: "POST /conversations/example/messages", MessageRef: "om_sent", At: resolved.Add(time.Minute),
		LetThrough: []byte(`{"kind":"card","interaction_id":"ix-sent"}`)}}
	got := SelectAll(records, sends, time.Time{}, start, nil, func(id string) bool { return true })
	if len(got) != 1 || got[0].Code != CodeSent || got[0].Title != "Message sent" {
		t.Fatalf("verified send = %+v", got)
	}

	deny := &proto.Resolution{Allow: boolPtr(false)}
	records = []db.InteractionRecord{receiptRecord("ix-denied", resolved, *deny)}
	got = SelectAll(records, nil, time.Time{}, start, nil, func(string) bool { return true })
	if len(got) != 1 || got[0].Code != CodeDeclined || got[0].Title != "Send not approved" {
		t.Fatalf("denied send = %+v", got)
	}

	for _, outcome := range []string{"outcome_unknown", "failed_or_unknown"} {
		unkRec := []db.InteractionRecord{receiptRecord("ix-unk-"+outcome, resolved, *allow)}
		unkSends := []db.SentAsUser{{Action: "message_send", At: resolved.Add(time.Minute),
			LetThrough: []byte(`{"kind":"card","interaction_id":"ix-unk-` + outcome + `","outcome":"` + outcome + `"}`)}}
		got = SelectAll(unkRec, unkSends, time.Time{}, start, nil, func(string) bool { return true })
		if len(got) != 1 || got[0].Code != CodeUnknown {
			t.Fatalf("outcome=%q receipt = %+v, want CodeUnknown", outcome, got)
		}
	}
}

func TestSelectLedgerRowWithoutOutcomeIsSuccessfulWrite(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	resolved := start.Add(30 * time.Second)
	allow := true
	rec := receiptRecord("ix-reply", resolved, proto.Resolution{Allow: &allow})
	for _, tc := range []struct {
		name   string
		action string
		ref    string
		code   string
	}{
		{name: "lark thread reply has no message ref", action: "POST /messages/om_1/replies", code: CodeSent},
		{name: "external doc write", action: "github.issues.create", code: CodeActionCompleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sends := []db.SentAsUser{{Action: tc.action, MessageRef: tc.ref, At: resolved.Add(time.Second),
				LetThrough: []byte(`{"kind":"card","interaction_id":"ix-reply"}`)}}
			got := SelectAll([]db.InteractionRecord{rec}, sends, time.Time{}, start, nil, func(string) bool { return true })
			if len(got) != 1 || got[0].Code != tc.code {
				t.Fatalf("receipt=%+v, want code %s", got, tc.code)
			}
		})
	}
}

func TestSelectDoesNotCallWithdrawalDenialOrReuseOldTurn(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	resolved := start.Add(30 * time.Second)
	withdrawn := proto.Resolution{Dismiss: true, Reason: proto.DismissedWithdrawn}
	records := []db.InteractionRecord{receiptRecord("ix-withdrawn", resolved, withdrawn)}
	got := SelectAll(records, nil, time.Time{}, start, nil, func(string) bool { return true })
	if len(got) != 1 || got[0].Code != CodeEndedWithoutExecution || got[0].Title != "Approval ended without execution" {
		t.Fatalf("withdrawal = %+v", got)
	}
	old := resolved.Add(-2 * time.Minute)
	records[0].ResolvedAt = &old
	if got := SelectAll(records, nil, time.Time{}, start, nil, func(string) bool { return true }); len(got) != 0 {
		t.Fatal("an approval resolved before this turn must not produce a later receipt")
	}
	if got := SelectAll(records, nil, resolved.Add(time.Minute), time.Time{}, nil, func(string) bool { return true }); len(got) != 0 {
		t.Fatal("a pre-horizon record with zero turn start must not become eligible")
	}
}

func TestSelectSkipsAssistantAnsweredAndClaimedCandidate(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	resolved := start.Add(30 * time.Second)
	auto := proto.Resolution{Allow: boolPtr(true), AnsweredBy: proto.AnsweredByAssistant}
	records := []db.InteractionRecord{receiptRecord("ix-auto", resolved, auto)}
	sends := []db.SentAsUser{{Action: "message_send", MessageRef: "om_auto", At: resolved.Add(time.Second),
		LetThrough: []byte(`{"kind":"card","interaction_id":"ix-auto"}`)}}
	if got := SelectAll(records, sends, time.Time{}, start, nil, func(string) bool { return true }); len(got) != 0 {
		t.Fatal("assistant-answered approval must not be described as an owner receipt, even with a send row")
	}
	deny := proto.Resolution{Allow: boolPtr(false)}
	records = append(records, receiptRecord("ix-newest", resolved, deny), receiptRecord("ix-next", resolved, deny))
	calls := 0
	got := SelectAll(records, nil, time.Time{}, start, nil, func(string) bool {
		calls++
		return calls > 1
	})
	if len(got) != 1 || got[0].Title != "Send not approved" || calls != 2 {
		t.Fatalf("claimed newest candidate blocked selection: %+v calls=%d", got, calls)
	}
}

func TestSelectDetachedApprovalUsesContinuationMarker(t *testing.T) {
	resolved := time.Now().Add(-2 * time.Minute)
	allow := true
	rec := receiptRecord("ix-detached", resolved, proto.Resolution{Allow: &allow})
	sends := []db.SentAsUser{{Action: "POST /conversations/c/messages", MessageRef: "om_1", At: resolved.Add(time.Minute),
		LetThrough: []byte(`{"kind":"card","interaction_id":"ix-detached"}`)}}
	turnStart := resolved.Add(200 * time.Millisecond)
	if got := SelectAll([]db.InteractionRecord{rec}, sends, time.Time{}, turnStart, nil, func(string) bool { return true }); len(got) != 0 {
		t.Fatal("detached approval without continuation marker must not tie to the new turn")
	}
	items := []proto.Item{{Role: "user", TS: turnStart.Add(-100 * time.Millisecond), Text: `<persona-approval-result>{"id":"ix-detached","status":"applied","kind":"approval","summary":""}</persona-approval-result>
Retry now.`}}
	continued := ContinuationIDs(items, turnStart)
	if got := SelectAll([]db.InteractionRecord{rec}, sends, time.Time{}, turnStart, continued, func(string) bool { return true }); len(got) != 1 {
		t.Fatal("detached approval with continuation marker was missed")
	}
	stale := []proto.Item{{Role: "user", TS: turnStart.Add(-time.Minute), Text: items[0].Text}}
	if got := ContinuationIDs(stale, turnStart); len(got) != 0 {
		t.Fatalf("stale timestamp marker accepted: %v", got)
	}
	zeroTS := []proto.Item{{Role: "user", Text: items[0].Text}}
	if got := ContinuationIDs(zeroTS, turnStart); len(got) != 0 {
		t.Fatalf("zero-timestamp marker accepted: %v", got)
	}
}

func TestSelectAllReturnsEveryUnclaimedCard(t *testing.T) {
	start := time.Now().Add(-5 * time.Minute)
	t1, t2 := start.Add(time.Minute), start.Add(2*time.Minute)
	allow := true
	a := receiptRecord("ix-a", t1, proto.Resolution{Allow: &allow})
	b := receiptRecord("ix-b", t2, proto.Resolution{Dismiss: true, Reason: proto.DismissedWithdrawn})
	sends := []db.SentAsUser{{Action: "POST /conversations/c/messages", MessageRef: "om_1", At: t1.Add(time.Second),
		LetThrough: []byte(`{"kind":"card","interaction_id":"ix-a"}`)}}
	got := SelectAll([]db.InteractionRecord{a, b}, sends, time.Time{}, start, nil, func(string) bool { return true })
	if len(got) != 2 {
		t.Fatalf("receipts=%d, want both card outcomes", len(got))
	}
}

func TestSelectAllDefersPendingAllowedAndDoesNotClaimID(t *testing.T) {
	resolved := time.Now().Add(-time.Minute)
	allow := true
	rec := receiptRecord("ix-pending", resolved, proto.Resolution{Allow: &allow})
	sends := []db.SentAsUser{{Action: "POST /conversations/c/messages", At: resolved.Add(time.Second),
		LetThrough: []byte(`{"kind":"card","interaction_id":"ix-pending","outcome":"pending"}`)}}
	claims := map[string]bool{}
	claim := func(id string) bool {
		if claims[id] {
			return false
		}
		claims[id] = true
		return true
	}
	if got := SelectAll([]db.InteractionRecord{rec}, sends, time.Now().Add(-time.Hour), time.Time{}, nil, claim); len(got) != 0 {
		t.Fatalf("pending receipt returned early: %+v", got)
	}
	if len(claims) != 0 {
		t.Fatalf("pending outcome consumed claim: %v", claims)
	}

	sends[0].LetThrough = []byte(`{"kind":"card","interaction_id":"ix-pending","outcome":"sent"}`)
	sends[0].MessageRef = "om_late"
	got := SelectAll([]db.InteractionRecord{rec}, sends, time.Now().Add(-time.Hour), time.Time{}, nil, claim)
	if len(got) != 1 || got[0].Code != CodeSent {
		t.Fatalf("late terminal receipt = %+v", got)
	}
}

func boolPtr(v bool) *bool { return &v }
