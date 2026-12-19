//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/proto"
)

// ownerOnlyCards are every value of the closed set.
func ownerOnlyCards() []ownerOnlyCard {
	return []ownerOnlyCard{ownerOnlyFormOrSecret(), ownerOnlyOwnerAction(), ownerOnlyExtensionPage(),
		ownerOnlyDecisionClass(), ownerOnlyApproval()}
}

// The closed set's values are distinct, each one owner-only, and the zero value is not.
func TestOwnerOnlyCardClosedSet(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range ownerOnlyCards() {
		if !c.ownerOnly() || seen[c.reason] {
			t.Fatalf("value %+v: owner-only %v, repeated %v", c, c.ownerOnly(), seen[c.reason])
		}
		seen[c.reason] = true
	}
	if (ownerOnlyCard{}).ownerOnly() {
		t.Fatal("the zero ownerOnlyCard is owner-only")
	}
}

// ownerOnlyTestCards are cards of every shape the classification tells apart, with the class each one is.
func ownerOnlyTestCards() []struct {
	name string
	ix   proto.Interaction
	want ownerOnlyCard
} {
	none := ownerOnlyCard{}
	perm := func(tool, summary string) proto.Interaction {
		return proto.Interaction{ID: "ix_p", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission,
			ToolName: tool, Summary: summary}
	}
	question := func(class proto.DecisionClass, text string) proto.Interaction {
		return proto.Interaction{ID: "ix_q", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxQuestion,
			DecisionClass: class, Questions: []proto.Question{{Question: text, Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}}}
	}
	with := func(ix proto.Interaction, edit func(*proto.Interaction)) proto.Interaction {
		edit(&ix)
		return ix
	}
	terminal := func(question string, options ...string) proto.Interaction {
		d := &dialogwire.Dialog{Question: question}
		for i, label := range options {
			d.Options = append(d.Options, dialogwire.Option{Key: string(rune('1' + i)), Label: label})
		}
		return proto.Interaction{ID: "ix_screen", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxScreen, Dialog: d}
	}
	reversible, irreversible := true, false
	return []struct {
		name string
		ix   proto.Interaction
		want ownerOnlyCard
	}{
		{"plain permission", perm("Bash", "Run the tests"), none},
		{"plain question", question("", "Which branch?"), none},
		{"plain plan", proto.Interaction{ID: "ix_plan", Kind: proto.IxPlan, MachineID: "mac", Plan: "Refactor the parser"}, none},
		{"direction question", question(proto.DecisionDirection, "Which goal first?"), none},
		{"owner-knows question", question(proto.DecisionOwnerKnows, "What should I call it?"), none},
		{"question mentioning delete", question("", "Should I delete the temp files?"), none},
		{"local file edit with a risk word", with(perm("Write", "Write notes.md"), func(ix *proto.Interaction) {
			ix.ToolInput = json.RawMessage(`{"file_path":"notes.md","content":"delete this line"}`)
		}), none},
		{"extension.ui card on a computer", with(perm(extmgr.UIConfirmTool, "Refresh"), func(ix *proto.Interaction) {}), none},
		{"question its asker can undo", with(question(proto.DecisionDirection, "Rename the branch?"), func(ix *proto.Interaction) { ix.Reversible = &reversible }), none},
		{"terminal dialog", terminal("Do you want to proceed?", "Yes", "No"), none},
		{"secret hand-off (its own check)", with(perm(proto.SecretHandoffTool, "Hand over a key"), func(ix *proto.Interaction) { ix.Secret = true }), none},
		{"outward settings card (its own check)", with(perm("persona_settings", "Change"), func(ix *proto.Interaction) {
			ix.ID, ix.DecisionClass = outboundSettingsCardPrefix+"1", proto.DecisionMoney
		}), none},
		{"form", with(perm("persona_settings", "Connect mail"), func(ix *proto.Interaction) { ix.Fields = []proto.Field{{Key: "user", Label: "User"}} }), ownerOnlyFormOrSecret()},
		{"secret", with(perm("secret_run", "Enter the password"), func(ix *proto.Interaction) { ix.Secret = true }), ownerOnlyFormOrSecret()},
		{"elicitation", proto.Interaction{ID: "ix_e", Kind: proto.IxElicitation, MachineID: "mac"}, ownerOnlyFormOrSecret()},
		{"elicitation on a permission", with(perm("mcp", "Sign in"), func(ix *proto.Interaction) { ix.Elicitation = &proto.Elicitation{Message: "Sign in"} }), ownerOnlyFormOrSecret()},
		{"owner action proposal", with(perm("mail_send", "Send the reply"), func(ix *proto.Interaction) { ix.OwnerProposal, ix.ApprovalBatchID = true, "batch1" }), ownerOnlyOwnerAction()},
		{"owner action batch item", with(perm("Bash", "Run"), func(ix *proto.Interaction) { ix.ApprovalBatchID = "batch1" }), ownerOnlyOwnerAction()},
		{"extension page confirmation", proto.Interaction{ID: "ix_page", Kind: proto.IxPermission, ToolName: extmgr.UIConfirmTool, SessionID: "page1", Summary: "Archive all?", DecisionClass: proto.DecisionInPerson}, ownerOnlyExtensionPage()},
		{"extension page confirmation without a class", proto.Interaction{ID: "ix_page", Kind: proto.IxPermission, ToolName: extmgr.UIConfirmTool, SessionID: "page1", Summary: "Archive all?"}, ownerOnlyExtensionPage()},
		{"money question", question(proto.DecisionMoney, "Renew the plan?"), ownerOnlyDecisionClass()},
		{"irreversible permission", with(perm("archive_agent", "Archive"), func(ix *proto.Interaction) { ix.DecisionClass = proto.DecisionIrreversible }), ownerOnlyDecisionClass()},
		{"in-person question", question(proto.DecisionInPerson, "Sign the form?"), ownerOnlyDecisionClass()},
		{"question its asker cannot undo", with(question(proto.DecisionDirection, "Drop the old table?"), func(ix *proto.Interaction) { ix.Reversible = &irreversible }), ownerOnlyDecisionClass()},
		{"permission that sends", perm("gmail_send", "Send the reply"), ownerOnlyApproval()},
		{"terminal dialog that sends", terminal("Do you want to send this message?", "Yes", "No"), ownerOnlyApproval()},
		{"terminal folder trust", terminal("Do you trust the files in this folder?", "Yes, I trust this folder", "No, exit"), ownerOnlyApproval()},
		{"unparsed terminal screen", proto.Interaction{ID: "ix_raw", MachineID: "mac", SessionID: "s1", Kind: proto.IxScreen}, ownerOnlyApproval()},
		{"permission that deletes", perm("Bash", "delete the old branch"), ownerOnlyApproval()},
		{"plan that deletes", proto.Interaction{ID: "ix_plan", Kind: proto.IxPlan, MachineID: "mac", Plan: "Delete the old records"}, ownerOnlyApproval()},
	}
}

func TestOwnerOnlyCardOf(t *testing.T) {
	for _, tc := range ownerOnlyTestCards() {
		if got := ownerOnlyCardOf(tc.ix); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// ownerOnlyTestAnswers are answers of every shape, with whether each one only declines.
func ownerOnlyTestAnswers() []struct {
	name     string
	r        proto.Resolution
	declines bool
} {
	yes, no := true, false
	return []struct {
		name     string
		r        proto.Resolution
		declines bool
	}{
		{"dismiss", proto.Resolution{Dismiss: true}, true}, {"cancel", proto.Resolution{Cancel: true}, true},
		{"deny", proto.Resolution{Allow: &no}, true}, {"deny with a message", proto.Resolution{Allow: &no, Message: "not now"}, true},
		{"deny with blank values", proto.Resolution{Allow: &no, Values: map[string]string{"user": " "}}, true},
		{"plan sent back", proto.Resolution{Approve: &no, Feedback: "write tests first"}, true},
		{"plan sent back to keep planning", proto.Resolution{Approve: &no, Mode: "plan"}, true},
		{"elicitation declined", proto.Resolution{Action: "decline"}, true}, {"elicitation cancelled", proto.Resolution{Action: "cancel"}, true},
		{"empty", proto.Resolution{}, false}, {"allow", proto.Resolution{Allow: &yes}, false},
		{"allow always", proto.Resolution{Allow: &yes, Always: true}, false}, {"deny always", proto.Resolution{Allow: &no, Always: true}, false},
		{"approve", proto.Resolution{Approve: &yes}, false}, {"approve with a mode", proto.Resolution{Approve: &yes, Mode: "default"}, false},
		{"answers", proto.Resolution{Answers: map[string]string{"q": "Yes"}}, false}, {"dismiss with answers", proto.Resolution{Dismiss: true, Answers: map[string]string{"q": "Yes"}}, false},
		{"form values", proto.Resolution{Allow: &yes, Values: map[string]string{"user": "me"}}, false}, {"deny with typed values", proto.Resolution{Allow: &no, Values: map[string]string{"user": "me"}}, false},
		{"deny with an edited text", proto.Resolution{Allow: &no, EditedText: "changed"}, false}, {"deny with a sender", proto.Resolution{Allow: &no, SelectedSender: "bot"}, false},
		{"deny and approve", proto.Resolution{Allow: &no, Approve: &yes}, false}, {"elicitation accepted", proto.Resolution{Action: "accept", Content: map[string]any{"user": "me"}}, false},
		{"decline with content", proto.Resolution{Action: "decline", Content: map[string]any{"user": "me"}}, false},
		{"keys", proto.Resolution{Keys: []string{"enter"}}, false}, {"dismiss with keys", proto.Resolution{Dismiss: true, PreKeys: []string{"down"}}, false},
		{"option", proto.Resolution{Option: "1"}, false}, {"options", proto.Resolution{Options: []string{"1"}}, false}, {"text", proto.Resolution{Text: "yes"}, false},
	}
}

func TestAnswerOnlyDeclines(t *testing.T) {
	for _, tc := range ownerOnlyTestAnswers() {
		if got := answerOnlyDeclines(tc.r); got != tc.declines {
			t.Errorf("%s: declines %v, want %v", tc.name, got, tc.declines)
		}
	}
}

func TestExtensionAnswerRefusedTable(t *testing.T) {
	for _, card := range ownerOnlyTestCards() {
		for _, answer := range ownerOnlyTestAnswers() {
			want := ownerOnlyCard{}
			if card.want.ownerOnly() && !answer.declines {
				want = card.want
			}
			if got := extensionAnswerRefused(card.ix, answer.r); got != want {
				t.Errorf("%s / %s: %+v, want %+v", card.name, answer.name, got, want)
			}
		}
	}
}

// auditFleetMem is fleetMem with the extensions' audit log.
type auditFleetMem struct {
	*fleetMem
	mu   sync.Mutex
	rows []auditRow
}
type auditRow struct {
	extension, action, actor string
	detail                   ownerOnlyAuditDetail
}

func (a *auditFleetMem) AddExtensionAudit(_ context.Context, id, action, actor string, detail json.RawMessage) error {
	var d ownerOnlyAuditDetail
	_ = json.Unmarshal(detail, &d)
	a.mu.Lock()
	a.rows = append(a.rows, auditRow{extension: id, action: action, actor: actor, detail: d})
	a.mu.Unlock()
	return nil
}
func (a *auditFleetMem) audits() []auditRow {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]auditRow(nil), a.rows...)
}
func withExtensionAudit(ft *fleetTest) *auditFleetMem {
	st := &auditFleetMem{fleetMem: ft.st}
	ft.s.setStore(func() Store { return st })
	return st
}
func postResolve(ft *fleetTest, id, body string, ext bool) *httptest.ResponseRecorder {
	if ext {
		return postResolveAs(ft, id, body, roleExtension)
	}
	return postResolveAs(ft, id, body, "")
}

// postResolveAs posts body as card id's answer from a caller of role ("" for a device; an extension's names itself).
func postResolveAs(ft *fleetTest, id, body, role string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/interactions/"+id+"/resolve", strings.NewReader(body))
	if role != "" {
		req.Header.Set(RoleHeader, role)
	}
	if role == roleExtension {
		req.Header.Set(ExtensionHeader, "example-ext")
	}
	w := httptest.NewRecorder()
	ft.s.fleetHandler(http.NotFoundHandler()).ServeHTTP(w, req)
	return w
}

func TestScopedResolveOfOwnerOnlyQuestions(t *testing.T) {
	now, no := time.Now().UTC(), false
	for _, tc := range []struct {
		name, settle string
		edit         func(*proto.Interaction)
	}{
		{"money question (the /choose shape)", `{"answers":{"Renew the plan?":"Yes"}}`, func(ix *proto.Interaction) { ix.DecisionClass = proto.DecisionMoney }},
		{"in-person question", `{"answers":{"Renew the plan?":"Yes"}}`, func(ix *proto.Interaction) { ix.DecisionClass = proto.DecisionInPerson }},
		{"question its asker cannot undo", `{"answers":{"Renew the plan?":"Yes"}}`, func(ix *proto.Interaction) { ix.DecisionClass, ix.Reversible = proto.DecisionDirection, &no }},
		{"form question", `{"answers":{"Renew the plan?":"Yes"},"values":{"card":"4242"}}`, func(ix *proto.Interaction) { ix.Fields = []proto.Field{{Key: "card", Label: "Card number"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ft := newFleetTest(t)
			audit, answered := withExtensionAudit(ft), make(chan proto.Resolution, 1)
			ix := proto.Interaction{ID: "ix_scoped", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxQuestion,
				Questions: []proto.Question{{Question: "Renew the plan?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}},
				CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
			tc.edit(&ix)
			go func() { r, _ := ft.s.waitInteraction(context.Background(), ix); answered <- r }()
			ft.waitPending(1)
			w := postResolveAs(ft, ix.ID, tc.settle, roleScoped)
			var body struct{ Code, Reason string }
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != http.StatusForbidden || body.Code != proto.CodeOwnerOnlyCard {
				t.Fatalf("scoped settle: %d %s", w.Code, w.Body)
			}
			if _, pending := ft.s.pendingIx(ix.ID); !pending || len(audit.audits()) != 0 {
				t.Fatalf("refused answer ended card or audited scoped credential: %+v", audit.audits())
			}
			if w := postResolveAs(ft, ix.ID, `{"dismiss":true}`, roleScoped); w.Code != http.StatusOK {
				t.Fatalf("scoped dismiss: %d %s", w.Code, w.Body)
			}
			if r := recvWithin(t, answered, 5*time.Second, "the dismiss did not reach the waiter"); r.UserAllowed() || len(r.Answers) > 0 {
				t.Fatalf("the dismiss arrived as %+v", r)
			}
		})
	}
}

func TestExtensionAlwaysMakesNoStandingGrant(t *testing.T) {
	ft := newFleetTest(t)
	s, ordinary, ownerOnly := ft.s, alwaysIx("ix_ls", "conv", "tool:Bash"), alwaysIx("ix_rm", "conv", "tool:Bash")
	ordinary.Summary, ownerOnly.Summary = "ls", "delete the old branch"
	if card := ownerOnlyCardOf(ownerOnly); card != ownerOnlyApproval() {
		t.Fatalf("fixture is not owner-only: %+v", card)
	}
	heard := map[string]chan proto.Resolution{ordinary.ID: make(chan proto.Resolution, 1), ownerOnly.ID: make(chan proto.Resolution, 1)}
	for _, ix := range []proto.Interaction{ownerOnly, ordinary} {
		go func() { r, _ := s.nodeInteraction(context.Background(), ix); heard[ix.ID] <- r }()
		ft.waitPending(map[string]int{ownerOnly.ID: 1, ordinary.ID: 2}[ix.ID])
	}
	if w := postResolve(ft, ordinary.ID, `{"allow":true,"always":true}`, true); w.Code != http.StatusOK {
		t.Fatalf("extension allow always: %d %s", w.Code, w.Body)
	}
	if r := recvWithin(t, heard[ordinary.ID], 5*time.Second, "the ordinary card was not answered"); !r.UserAllowed() || r.Always {
		t.Fatalf("the ordinary card's hook heard %+v, want a one-time allow", r)
	}
	if p := ft.waitPending(1); p[0].ID != ownerOnly.ID {
		t.Fatalf("pending %+v", p)
	}
	select {
	case r := <-heard[ownerOnly.ID]:
		t.Fatalf("the owner-only card was answered without the owner: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	if _, ok := s.alwaysAllowed(context.Background(), alwaysIx("ix_later", "conv", "tool:Bash")); ok {
		t.Fatal("an extension's Always was kept as a standing grant")
	}
}

func TestOpenForAnswerSkipsTakenCards(t *testing.T) {
	ft, now := newFleetTest(t), time.Now().UTC()
	ix := proto.Interaction{ID: "ix_money", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxQuestion,
		DecisionClass: proto.DecisionMoney, CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		Questions: []proto.Question{{Question: "Renew the plan?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}}}
	go func() { _, _ = ft.s.waitInteraction(context.Background(), ix) }()
	ft.waitPending(1)
	if _, open := ft.s.openForAnswer(ix.ID); !open {
		t.Fatal("a waiting card is not open for an answer")
	}
	if _, open := ft.s.openForAnswer("ix_unknown"); open {
		t.Fatal("an unknown card is open for an answer")
	}
	set := func(edit func(*pending)) {
		ft.s.fleet.mu.Lock()
		edit(ft.s.fleet.interactions[ix.ID])
		ft.s.fleet.mu.Unlock()
	}
	for _, tc := range []struct {
		name       string
		take, undo func(*pending)
	}{
		{"queued", func(p *pending) { p.answerDelivery = proto.QueueAnswer(time.Now()) }, func(p *pending) { p.answerDelivery = proto.AnswerDelivery{} }},
		{"being recorded", func(p *pending) { p.persisting = &questionPersistence{done: make(chan struct{})} }, func(p *pending) { p.persisting = nil }},
		{"claimed", func(p *pending) {
			p.claimed, p.resolution = true, &proto.Resolution{Answers: map[string]string{"Renew the plan?": "Yes"}}
		}, func(p *pending) { p.claimed, p.resolution = false, nil }},
	} {
		set(tc.take)
		if _, open := ft.s.openForAnswer(ix.ID); open {
			t.Fatalf("%s: still open for an answer", tc.name)
		}
		if tc.name == "claimed" {
			if w := postResolve(ft, ix.ID, `{"answers":{"Renew the plan?":"Yes"}}`, true); w.Code == http.StatusForbidden {
				t.Fatalf("an answer to a claimed card was refused as owner-only: %s", w.Body)
			}
		}
		set(tc.undo)
	}
}

func TestExtensionResolveOfOwnerOnlyCards(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name, settle, decline, reason string
		ix                            proto.Interaction
	}{
		{"form", `{"allow":true,"values":{"user":"me"}}`, `{"allow":false}`, "form_or_secret", proto.Interaction{ID: "ix_form", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, ToolName: "persona_settings", Summary: "Connect mail", Fields: []proto.Field{{Key: "user", Label: "User"}}}},
		{"owner action proposal", `{"allow":true}`, `{"allow":false}`, "owner_action", proto.Interaction{ID: "ix_owner", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, ToolName: "Bash", Summary: "Run", OwnerProposal: true, ApprovalBatchID: "batch1"}},
		{"extension page confirmation", `{"allow":true}`, `{"dismiss":true}`, "extension_page", proto.Interaction{ID: "ix_page", SessionID: "page1", Kind: proto.IxPermission, ToolName: extmgr.UIConfirmTool, Summary: "Archive all?", DecisionClass: proto.DecisionInPerson}},
		{"money question (the /choose shape)", `{"answers":{"Renew the plan?":"Yes"}}`, `{"dismiss":true}`, "decision_class", proto.Interaction{ID: "ix_money", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxQuestion, DecisionClass: proto.DecisionMoney, Questions: []proto.Question{{Question: "Renew the plan?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}}}},
		{"irreversible permission", `{"allow":true}`, `{"allow":false,"message":"not now"}`, "decision_class", proto.Interaction{ID: "ix_irrev", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, ToolName: "archive_agent", Summary: "Archive", DecisionClass: proto.DecisionIrreversible}},
		{"permission that sends as the owner", `{"allow":true}`, `{"allow":false}`, "owner_approval", proto.Interaction{ID: "ix_send", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, ToolName: "gmail_send", Summary: "Send the reply"}},
		{"plan that deletes", `{"approve":true}`, `{"approve":false,"feedback":"keep them"}`, "owner_approval", proto.Interaction{ID: "ix_plan", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPlan, ToolName: "ExitPlanMode", Plan: "Delete the old records"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ft, ix, answered := newFleetTest(t), tc.ix, make(chan proto.Resolution, 1)
			audit := withExtensionAudit(ft)
			ix.CreatedAt, ix.ExpiresAt = now, now.Add(time.Hour)
			go func() { r, _ := ft.s.waitInteraction(context.Background(), ix); answered <- r }()
			ft.waitPending(1)
			w := postResolve(ft, ix.ID, tc.settle, true)
			var body struct{ Code, Reason, Error string }
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != http.StatusForbidden || body.Code != proto.CodeOwnerOnlyCard || body.Reason != tc.reason || body.Error == "" {
				t.Fatalf("extension settle: %d %s", w.Code, w.Body)
			}
			if _, pending := ft.s.pendingIx(ix.ID); !pending || len(answered) != 0 {
				t.Fatalf("refused answer ended card or reached waiter (pending=%v answered=%d)", pending, len(answered))
			}
			if rows := audit.audits(); len(rows) != 1 || rows[0].extension != "example-ext" || rows[0].action != ownerOnlyCardAudit ||
				rows[0].actor != "extension:example-ext" || rows[0].detail.InteractionID != ix.ID || rows[0].detail.Reason != tc.reason || rows[0].detail.Route != "resolve" {
				t.Fatalf("audit: %+v", rows)
			}
			if w := postResolve(ft, ix.ID, tc.decline, true); w.Code != http.StatusOK {
				t.Fatalf("extension decline: %d %s", w.Code, w.Body)
			}
			if r := recvWithin(t, answered, 5*time.Second, "the decline did not reach the waiter"); r.UserAllowed() || len(r.Answers) > 0 {
				t.Fatalf("the decline arrived as %+v", r)
			}
			waitUntil(t, func() bool {
				ft.st.fmu.Lock()
				defer ft.st.fmu.Unlock()
				return ft.st.endedBy[ix.ID] == db.EndedByExtension
			})
		})
	}
}

func TestOwnerOnlyCardsDeviceAndOrdinaryAnswersUnchanged(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name, body string
		ix         proto.Interaction
		ext        bool
	}{
		{"device allows an irreversible permission", `{"allow":true}`, proto.Interaction{ID: "ix_irrev", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, ToolName: "archive_agent", Summary: "Archive", DecisionClass: proto.DecisionIrreversible}, false},
		{"device answers a money question", `{"answers":{"Renew the plan?":"Yes"}}`, proto.Interaction{ID: "ix_money", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxQuestion, DecisionClass: proto.DecisionMoney, Questions: []proto.Question{{Question: "Renew the plan?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}}}, false},
		{"device fills a form", `{"allow":true,"values":{"user":"me"}}`, proto.Interaction{ID: "ix_form", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, ToolName: "persona_settings", Summary: "Connect mail", Fields: []proto.Field{{Key: "user", Label: "User"}}}, false},
		{"extension allows an ordinary permission", `{"allow":true}`, proto.Interaction{ID: "ix_bash", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxPermission, OutwardWrite: true, ToolName: "Bash", Summary: "Run the tests"}, true},
		{"extension answers an ordinary question", `{"answers":{"Which branch?":"main"}}`, proto.Interaction{ID: "ix_q", MachineID: "mac", SessionID: "s1", Cwd: "/code/app", Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Which branch?", Options: []proto.QuestionOption{{Label: "main"}}}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ft := newFleetTest(t)
			audit, ix, answered := withExtensionAudit(ft), tc.ix, make(chan proto.Resolution, 1)
			ix.CreatedAt, ix.ExpiresAt = now, now.Add(time.Hour)
			go func() { r, _ := ft.s.waitInteraction(context.Background(), ix); answered <- r }()
			ft.waitPending(1)
			if w := postResolve(ft, ix.ID, tc.body, tc.ext); w.Code != http.StatusOK {
				t.Fatalf("answer: %d %s", w.Code, w.Body)
			}
			if r := recvWithin(t, answered, 5*time.Second, "the answer did not reach the waiter"); (!r.UserAllowed() && len(r.Answers) == 0) || len(audit.audits()) != 0 {
				t.Fatalf("answer=%+v audits=%+v", r, audit.audits())
			}
		})
	}
}

func TestExtensionReanswerOfOwnerOnlyCard(t *testing.T) {
	df := newDelegateFleet(t, func(DelegateParams) (DelegateResult, error) { return DelegateResult{}, nil })
	audit, ix := withExtensionAudit(df.fleetTest), delegateQuestion("ix_money_re")
	ix.Cwd, ix.DecisionClass = "/code/app", proto.DecisionMoney
	res := &proto.Resolution{Answers: map[string]string{"用哪个分支？": "feat/x"}, AnsweredBy: proto.AnsweredByAssistant}
	df.st.fmu.Lock()
	df.st.recs = append(df.st.recs, db.InteractionRecord{Interaction: ix, Status: "resolved", Resolution: res})
	df.st.status[ix.ID], df.st.res[ix.ID] = "resolved", res
	df.st.fmu.Unlock()
	post := func(ext bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/interactions/"+ix.ID+"/reanswer", strings.NewReader(`{"answers":{"用哪个分支？":"main"}}`))
		if ext {
			req.Header.Set(RoleHeader, roleExtension)
			req.Header.Set(ExtensionHeader, "example-ext")
		}
		w := httptest.NewRecorder()
		df.s.fleetHandler(http.NotFoundHandler()).ServeHTTP(w, req)
		return w
	}
	w := post(true)
	var body struct{ Code, Reason string }
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != http.StatusForbidden || body.Code != proto.CodeOwnerOnlyCard || body.Reason != "decision_class" || len(df.f.sentToAgents()) != 0 {
		t.Fatalf("extension reanswer: %d %s sent=%q", w.Code, w.Body, df.f.sentToAgents())
	}
	if rows := audit.audits(); len(rows) != 1 || rows[0].detail.Route != "reanswer" || rows[0].detail.Reason != "decision_class" {
		t.Fatalf("audit: %+v", rows)
	}
	if w := post(false); w.Code != http.StatusOK || len(df.f.sentToAgents()) != 1 {
		t.Fatalf("device reanswer: %d %s sent=%q", w.Code, w.Body, df.f.sentToAgents())
	}
}
