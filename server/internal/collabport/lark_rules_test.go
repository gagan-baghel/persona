package collabport

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/collabwire"
)

// White-box tests for the stateless Feishu command/interjection/pair/roster
// rules moved out of internal/extmgr. Behavioral coverage through the manager's
// routes and fake bot stays in extmgr/collab_lark_test.go; these pin the pure
// parsing and fingerprint contracts.

func TestLarkCommand(t *testing.T) {
	for _, c := range []struct {
		in, topic string
		names     []string
		ok        bool
	}{
		{"/圆桌 发布节奏", "发布节奏", nil, true},
		{"/圆桌 发布节奏 成员：Fable、Carbon", "发布节奏", []string{"Fable", "Carbon"}, true},
		{"/roundtable release members: Fable, Carbon", "release", []string{"Fable", "Carbon"}, true},
		{"/roundtable release 成员:Fable，Carbon", "release", []string{"Fable", "Carbon"}, true},
		{"/圆桌 成员：Fable", "", nil, false},
		{"/roundtables x", "", nil, false},
	} {
		topic, names, ok := LarkCommand(c.in)
		if ok != c.ok || topic != c.topic || !slices.Equal(names, c.names) {
			t.Errorf("%q → %q %q %v, want %q %q %v", c.in, topic, names, ok, c.topic, c.names, c.ok)
		}
	}
}

func TestLarkInterjection(t *testing.T) {
	for _, c := range []struct{ in, kind, name, extra string }{
		{"停", LarkKindStop, "", ""},
		{"/stop", LarkKindStop, "", ""},
		{"总结。", LarkKindSummary, "", ""},
		{"/summary", LarkKindSummary, "", ""},
		{"/ask Fable 看看回滚", LarkKindAsk, "Fable", "看看回滚"},
		{"让 Carbon 再看一下", LarkKindAsk, "Carbon", ""},
		{"让Carbon再看一下，重点是性能", LarkKindAsk, "Carbon", "重点是性能"},
		{"停一下我想想", LarkKindTakeover, "", "停一下我想想"},
		{"/asking x", LarkKindTakeover, "", "/asking x"},
	} {
		kind, name, extra := LarkInterjection(c.in)
		if kind != c.kind || name != c.name || extra != c.extra {
			t.Errorf("%q → %s %q %q, want %s %q %q", c.in, kind, name, extra, c.kind, c.name, c.extra)
		}
	}
}

func TestLarkTrimFullWidthSlash(t *testing.T) {
	if got := LarkTrim("  ／roundtable x  "); got != "/roundtable x" {
		t.Fatalf("full-width slash trim = %q", got)
	}
	if got := LarkTrim(" /stop "); got != "/stop" {
		t.Fatalf("ascii trim = %q", got)
	}
}

func TestLarkPairFingerprint(t *testing.T) {
	at := time.Date(2026, 12, 19, 1, 2, 3, 456, time.UTC)
	// Disabled or incomplete pairing has no grant fingerprint.
	if got := LarkPair(false, "app", "feishu", "ou_owner", at); got != "" {
		t.Fatalf("disabled pair = %q, want empty", got)
	}
	if got := LarkPair(true, "", "feishu", "ou_owner", at); got != "" {
		t.Fatalf("missing app id = %q, want empty", got)
	}
	if got := LarkPair(true, "app", "feishu", "", at); got != "" {
		t.Fatalf("missing owner = %q, want empty", got)
	}
	first := LarkPair(true, "app", "feishu", "ou_owner", at)
	if first == "" {
		t.Fatal("complete pair produced an empty digest")
	}
	if got := LarkPair(true, "app", "feishu", "ou_owner", at); got != first {
		t.Fatal("pair fingerprint is not stable")
	}
	for _, tc := range []struct {
		name string
		args func() (bool, string, string, string, time.Time)
	}{
		{"app id", func() (bool, string, string, string, time.Time) { return true, "app2", "feishu", "ou_owner", at }},
		{"domain", func() (bool, string, string, string, time.Time) { return true, "app", "lark", "ou_owner", at }},
		{"owner", func() (bool, string, string, string, time.Time) { return true, "app", "feishu", "ou_other", at }},
		{"pair time", func() (bool, string, string, string, time.Time) {
			return true, "app", "feishu", "ou_owner", at.Add(time.Second)
		}},
	} {
		if got := LarkPair(tc.args()); got == first {
			t.Fatalf("%s change did not change the fingerprint", tc.name)
		}
	}
}

func TestLarkFindSkipsOwnerAndHumans(t *testing.T) {
	seats := []collabwire.GroupMember{
		{ParticipantID: OwnerParticipantID, DisplayName: "Owner", Kind: collabwire.ParticipantKindHuman},
		{ParticipantID: "claude", DisplayName: "Claude", Kind: collabwire.ParticipantKindCodingAgent},
		{ParticipantID: "codex", DisplayName: "Codex", Kind: collabwire.ParticipantKindCodingAgent},
	}
	if _, ok := LarkFind(seats, "owner"); ok {
		t.Fatal("the fixed owner must not be selectable")
	}
	m, ok := LarkFind(seats, "@CODEX")
	if !ok || m.ParticipantID != "codex" {
		t.Fatalf("case/at-prefixed find = %+v %v", m, ok)
	}
	if _, ok := LarkFind(seats, "Nobody"); ok {
		t.Fatal("unknown name matched")
	}
}

func TestLarkRosterClearsIdentityAndJoinTime(t *testing.T) {
	joined := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seats := []collabwire.GroupMember{
		{GroupID: "grp_template", ParticipantID: "claude", DisplayName: "Claude", JoinedAt: joined},
		{GroupID: "grp_template", ParticipantID: "codex", DisplayName: "Codex", JoinedAt: joined},
	}
	want := LarkRoster(seats)
	if want == "" {
		t.Fatal("roster digest empty")
	}
	// The created private group carries a different group id and join time but
	// the same member identity: the pinned roster must stay equal.
	created := []collabwire.GroupMember{
		{GroupID: "grp_private", ParticipantID: "claude", DisplayName: "Claude", JoinedAt: joined.Add(time.Hour)},
		{GroupID: "grp_private", ParticipantID: "codex", DisplayName: "Codex", JoinedAt: joined.Add(time.Hour)},
	}
	if got := LarkRoster(created); got != want {
		t.Fatalf("roster changed with group id/join time: %s != %s", got, want)
	}
	changed := []collabwire.GroupMember{
		{GroupID: "grp_private", ParticipantID: "claude", DisplayName: "Claude", JoinedAt: joined},
		{GroupID: "grp_private", ParticipantID: "gpt", DisplayName: "GPT", JoinedAt: joined},
	}
	if got := LarkRoster(changed); got == want {
		t.Fatal("roster did not change when the seat set changed")
	}
}

func TestLarkSelectedSeats(t *testing.T) {
	seats := []collabwire.GroupMember{
		{ParticipantID: "host", Role: collabwire.GroupMemberRoleChair},
		{ParticipantID: "claude", Role: collabwire.GroupMemberRoleMember},
		{ParticipantID: "codex", Role: collabwire.GroupMemberRoleMember},
		{ParticipantID: "observer", Role: collabwire.GroupMemberRoleObserver},
	}
	got := LarkSelectedSeats("host", []collabwire.ParticipantID{"codex"}, seats)
	var ids []string
	for _, m := range got {
		ids = append(ids, string(m.ParticipantID))
	}
	if !slices.Equal(ids, []string{"host", "codex"}) {
		t.Fatalf("selected = %v, want host,codex", ids)
	}
}

func TestBuildLarkRequestPlan(t *testing.T) {
	seats := []collabwire.GroupMember{
		{ParticipantID: "host", DisplayName: "Host", Role: collabwire.GroupMemberRoleChair},
		{ParticipantID: "claude", DisplayName: "Claude", Role: collabwire.GroupMemberRoleMember},
		{ParticipantID: "codex", DisplayName: "Codex", Role: collabwire.GroupMemberRoleMember},
	}
	// nil names: chair plus every speaker, in seat order.
	chair, order, members, roster, err := BuildLarkRequestPlan(seats, nil)
	if err != nil {
		t.Fatal(err)
	}
	if chair != "host" || !slices.Equal(order, []collabwire.ParticipantID{"claude", "codex"}) {
		t.Fatalf("plan chair/order = %q %v", chair, order)
	}
	if !slices.Equal(members, []string{"Host", "Claude", "Codex"}) {
		t.Fatalf("members = %v", members)
	}
	if roster == "" {
		t.Fatal("roster empty")
	}
	// An explicit name selects just that speaker.
	_, order, _, _, err = BuildLarkRequestPlan(seats, []string{"codex"})
	if err != nil || !slices.Equal(order, []collabwire.ParticipantID{"codex"}) {
		t.Fatalf("named plan order = %v err=%v", order, err)
	}
	// A name matching nobody fails with the template sentinel.
	if _, _, _, _, err := BuildLarkRequestPlan(seats, []string{"Fable"}); err != ErrLarkTemplate {
		t.Fatalf("unknown name err = %v, want ErrLarkTemplate", err)
	}
}

func TestLarkDigestStable(t *testing.T) {
	if LarkDigest([]string{"a", "b"}) != LarkDigest([]string{"a", "b"}) {
		t.Fatal("digest not stable")
	}
	if LarkDigest([]string{"a"}) == LarkDigest([]string{"b"}) {
		t.Fatal("digest collided for different inputs")
	}
}

func TestLarkDestinationAndOwnership(t *testing.T) {
	// Topic binding matches the exact root in topic mode.
	if !LarkMatchesDestination("oc", "om_root", LarkModeTopic, "oc", "om_root", LarkModeTopic) {
		t.Fatal("topic binding should match its root")
	}
	// A different root in the same topic does not.
	if LarkMatchesDestination("oc", "om_root", LarkModeTopic, "oc", "om_other", LarkModeTopic) {
		t.Fatal("topic binding matched a different root")
	}
	// An ordinary-chat binding ignores the root.
	if !LarkMatchesDestination("oc", "om_old", LarkModeChat, "oc", "om_new", LarkModeChat) {
		t.Fatal("chat binding should match the chat regardless of root")
	}
	// A topic binding must not answer an ordinary-chat message.
	if LarkMatchesDestination("oc", "om_root", LarkModeTopic, "oc", "om_root", LarkModeChat) {
		t.Fatal("thread shape mismatch must not match")
	}
	if LarkInThread("") != true || LarkInThread(LarkModeTopic) != true || LarkInThread(LarkModeChat) != false {
		t.Fatal("in-thread mode classification wrong")
	}
	run := collabwire.GroupRunID("run-1")
	follow := collabwire.GroupRunID("follow-1")
	if !LarkOwnsRun(run, follow, run) || !LarkOwnsRun(run, follow, follow) {
		t.Fatal("bound run/followup should be owned")
	}
	if LarkOwnsRun(run, follow, "") || LarkOwnsRun(run, follow, "other") {
		t.Fatal("empty or unrelated run must not be owned")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestLarkReceiptEventClassification(t *testing.T) {
	if st, msg, ok := LarkClassifyReceiptEvent(collabwire.CollabEventKindPhaseChanged,
		string(collabwire.RoundtablePhaseConfirmed), ""); !ok || st != LarkReceiptStarted || msg != "" {
		t.Fatalf("confirmed phase = %d %q %v", st, msg, ok)
	}
	if st, _, ok := LarkClassifyReceiptEvent(collabwire.CollabEventKindPhaseChanged,
		string(collabwire.RoundtablePhaseFeedbackWindow), ""); !ok || st != LarkReceiptFeedback {
		t.Fatalf("feedback phase = %d %v", st, ok)
	}
	if _, _, ok := LarkClassifyReceiptEvent(collabwire.CollabEventKindPhaseChanged, "other", ""); ok {
		t.Fatal("unknown phase produced a receipt")
	}
	if st, msg, ok := LarkClassifyReceiptEvent(collabwire.CollabEventKindMessageAppended, "", "om_1"); !ok || st != 0 || msg != "om_1" {
		t.Fatalf("message appended = %d %q %v", st, msg, ok)
	}
	if _, _, ok := LarkClassifyReceiptEvent(collabwire.CollabEventKindMessageAppended, "", ""); ok {
		t.Fatal("message event without an id produced a receipt")
	}
	for _, kind := range []collabwire.CollabEventKind{collabwire.CollabEventKindOwnerTakeover, collabwire.CollabEventKindRunStopped} {
		if st, _, ok := LarkClassifyReceiptEvent(kind, "", ""); !ok || st != LarkReceiptFinished {
			t.Fatalf("%s = %d %v", kind, st, ok)
		}
	}
	if _, _, ok := LarkClassifyReceiptEvent(collabwire.CollabEventKind("some_other_event"), "", ""); ok {
		t.Fatal("unknown event kind produced a receipt")
	}
}

func TestLarkFinishNoticeKey(t *testing.T) {
	cases := []struct {
		status collabwire.GroupRunStatus
		reason collabwire.RunStopReason
		follow bool
		want   string
	}{
		{collabwire.GroupRunStatusConverged, "", false, "hub-collab.lark_finished"},
		{collabwire.GroupRunStatusConverged, "", true, "hub-collab.lark_answered"},
		{collabwire.GroupRunStatusWaitingDecision, "", false, "hub-collab.lark_decision_needed"},
		{collabwire.GroupRunStatusPaused, "", false, "hub-collab.lark_paused"},
		{collabwire.GroupRunStatusStopped, collabwire.RunStopReasonDispatchDenied, false, "hub-collab.lark_denied"},
		{collabwire.GroupRunStatusStopped, collabwire.RunStopReasonDispatchFailed, false, "hub-collab.lark_failed"},
		{collabwire.GroupRunStatusStopped, collabwire.RunStopReasonDispatchInterrupted, false, "hub-collab.lark_failed"},
		{collabwire.GroupRunStatusStopped, "other", false, "hub-collab.lark_stopped"},
		{collabwire.GroupRunStatusQueued, "", false, ""},
	}
	for _, c := range cases {
		if got := LarkFinishNoticeKey(c.status, c.reason, c.follow); got != c.want {
			t.Errorf("%s/%s follow=%v → %q, want %q", c.status, c.reason, c.follow, got, c.want)
		}
	}
}

func TestLarkReconcileReceiptStatus(t *testing.T) {
	if got := LarkReconcileReceiptStatus(collabwire.GroupRunStatusRunning, collabwire.RoundtablePhaseFeedbackWindow); got != LarkReceiptFeedback {
		t.Fatalf("feedback running = %d", got)
	}
	if got := LarkReconcileReceiptStatus(collabwire.GroupRunStatusRunning, ""); got != LarkReceiptStarted {
		t.Fatalf("plain running = %d", got)
	}
	if got := LarkReconcileReceiptStatus(collabwire.GroupRunStatusConverged, ""); got != LarkReceiptFinished {
		t.Fatalf("converged = %d", got)
	}
}

func TestLarkChangeValid(t *testing.T) {
	// A plain enable+template change carries no action ids.
	if _, ok := LarkChangeValid(boolPtr(true), nil, true, "", "", "", "", ""); !ok {
		t.Fatal("enable+template change rejected")
	}
	// Exactly one action is valid without an enable/template field.
	if _, ok := LarkChangeValid(nil, nil, false, "r1", "", "", "", ""); !ok {
		t.Fatal("single action rejected")
	}
	// Two actions is invalid.
	if _, ok := LarkChangeValid(nil, nil, false, "r1", "r2", "", "", ""); ok {
		t.Fatal("two actions accepted")
	}
	// Enable plus an action is invalid.
	if _, ok := LarkChangeValid(boolPtr(true), nil, false, "r1", "", "", "", ""); ok {
		t.Fatal("enable plus action accepted")
	}
	// enable_requests resolves into enabled.
	enabled, ok := LarkChangeValid(nil, boolPtr(false), false, "", "", "", "", "")
	if !ok || enabled == nil || *enabled != false {
		t.Fatalf("enable_requests resolution = %v %v", enabled, ok)
	}
	// Both legacy and new enable flags are rejected.
	if _, ok := LarkChangeValid(boolPtr(true), boolPtr(false), false, "", "", "", "", ""); ok {
		t.Fatal("both enabled and enable_requests accepted")
	}
	// Nothing at all is invalid (the HTTP layer also rejects an empty body).
	if _, ok := LarkChangeValid(nil, nil, false, "", "", "", "", ""); ok {
		t.Fatal("empty change accepted")
	}
}

func TestLarkPreviewTextCapsRunes(t *testing.T) {
	text := strings.Repeat("字", LarkPreviewMaxRunes+50)
	got := LarkPreviewText("Host", text)
	if !strings.HasPrefix(got, "[Host] ") {
		t.Fatalf("prefix missing: %q", got[:16])
	}
	body := strings.TrimPrefix(got, "[Host] ")
	runes := []rune(body)
	if len(runes) != LarkPreviewMaxRunes+1 || runes[len(runes)-1] != '…' {
		t.Fatalf("preview not capped to %d runes + ellipsis: %d", LarkPreviewMaxRunes, len(runes))
	}
	if got := LarkPreviewText("Host", "  hello  "); got != "[Host] hello" {
		t.Fatalf("trim/format = %q", got)
	}
}
