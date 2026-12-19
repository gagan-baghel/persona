package threadguard

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/proto"
)

type fakePolicy struct {
	justMe       func(machine, session string) bool
	ixPolicy     func(proto.Interaction) bool
	ixSensitive  func(proto.Interaction) bool
	sessionSpace func(hintMachine, session string) bool
	spaceBlocked func(space string) bool
	notedSpaces  func(ids []string) (map[string]string, error)
	textBlocked  func(text, session string) bool
	sessionMach  func(session string) string
}

func (f fakePolicy) JustMe(m, s string) bool { return f.justMe != nil && f.justMe(m, s) }
func (f fakePolicy) IxPolicyBlocked(ix proto.Interaction) bool {
	return f.ixPolicy != nil && f.ixPolicy(ix)
}
func (f fakePolicy) IxSensitive(ix proto.Interaction) bool {
	return f.ixSensitive != nil && f.ixSensitive(ix)
}
func (f fakePolicy) SessionSpaceBlocked(m, s string) bool {
	return f.sessionSpace != nil && f.sessionSpace(m, s)
}
func (f fakePolicy) SpaceBlocked(sp string) bool { return f.spaceBlocked != nil && f.spaceBlocked(sp) }
func (f fakePolicy) NotedSpaces(ids []string) (map[string]string, error) {
	if f.notedSpaces == nil {
		return map[string]string{}, nil
	}
	return f.notedSpaces(ids)
}
func (f fakePolicy) TextBlocked(t, s string) bool { return f.textBlocked != nil && f.textBlocked(t, s) }
func (f fakePolicy) SessionMachine(s string) string {
	if f.sessionMach == nil {
		return ""
	}
	return f.sessionMach(s)
}

func TestSuppressContext(t *testing.T) {
	if Suppressed(nil) || Suppressed(context.Background()) {
		t.Fatal("unsuppressed context reported suppressed")
	}
	if !Suppressed(WithSuppress(context.Background())) {
		t.Fatal("WithSuppress context not reported suppressed")
	}
}

func TestCleanAndSameThread(t *testing.T) {
	got, err := CleanThread(db.TodoThread{Channel: " Feishu ", ChatID: " oc_1 ", ThreadID: " omt_1 ", Title: "  Release  "})
	if err != nil {
		t.Fatalf("CleanThread: %v", err)
	}
	if got.Channel != "feishu" || got.ChatID != "oc_1" || got.ThreadID != "omt_1" || got.Title != "Release" {
		t.Fatalf("unexpected cleaned thread: %+v", got)
	}
	if !SameThread(got, db.TodoThread{Channel: "feishu", ChatID: "oc_1", ThreadID: "omt_1", Title: "Other"}) {
		t.Fatal("SameThread must ignore Title")
	}
	if _, err := CleanThread(db.TodoThread{Channel: "feishu", ChatID: "", ThreadID: "omt_1"}); err == nil {
		t.Fatal("expected error for empty chat_id")
	}
	if _, err := CleanThread(db.TodoThread{Channel: "feishu", ChatID: strings.Repeat("a", 257), ThreadID: "omt_1"}); err == nil {
		t.Fatal("expected error for over-length chat_id")
	}
}

func TestPostable(t *testing.T) {
	cases := []struct {
		name string
		row  db.TodoDecisionRow
		want bool
	}{
		{"thread echo", db.TodoDecisionRow{Source: db.DecisionThread}, false},
		{"private chat verify reply", db.TodoDecisionRow{Source: db.DecisionManual, SourceMessage: "feishu-om_1"}, false},
		{"manual app decision", db.TodoDecisionRow{Source: db.DecisionManual}, true},
		{"card decision", db.TodoDecisionRow{Source: db.DecisionCard}, true},
		{"agent decision", db.TodoDecisionRow{Source: db.DecisionAgent}, true},
		{"outcome decision", db.TodoDecisionRow{Source: db.DecisionOutcome}, true},
		{"reported decision", db.TodoDecisionRow{Source: db.DecisionReported}, true},
	}
	for _, tc := range cases {
		if got := Postable(tc.row); got != tc.want {
			t.Errorf("%s: Postable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAgentName(t *testing.T) {
	if got := AgentName("."); got != "" {
		t.Fatalf("dot = %q, want empty", got)
	}
	if got := AgentName(" / "); got != "" {
		t.Fatalf("slash = %q, want empty", got)
	}
	if got := AgentName("  Fix\nlogin  "); got != "Fix login" {
		t.Fatalf("normal = %q, want Fix login", got)
	}
}

func TestAskEvent(t *testing.T) {
	q := proto.Interaction{Kind: proto.IxQuestion, SessionTitle: "Fix login", Summary: "Clear cache?"}
	if ev := AskEvent(q, false, false, false); ev.Kind != larkhost.ThreadAgentNeeds || ev.Agent != "Fix login" || ev.Text != "Clear cache?" || ev.DM {
		t.Fatalf("no-card question: %+v", ev)
	}
	perm := proto.Interaction{Kind: proto.IxPermission, SessionTitle: "Fix login", Summary: "rm -rf /tmp/x"}
	if ev := AskEvent(perm, false, false, false); ev.Text != "" || ev.DM {
		t.Fatalf("no-card permission must omit summary: %+v", ev)
	}
	if ev := AskEvent(q, true, false, false); !ev.DM || ev.Text != "" {
		t.Fatalf("DM card: %+v", ev)
	}
	if ev := AskEvent(q, true, false, true); ev.DM || ev.Text != "" {
		t.Fatalf("other-topic card: %+v", ev)
	}
}

func TestInteractionBlockedAndCardContext(t *testing.T) {
	p := fakePolicy{
		justMe:       func(m, s string) bool { return m == "mac" && s == "justme" },
		ixPolicy:     func(ix proto.Interaction) bool { return identity.SpaceAt(ix.Cwd) == identity.SpaceHealth },
		sessionSpace: func(_, s string) bool { return s == "health_sess" },
		ixSensitive:  func(ix proto.Interaction) bool { return ix.Summary == "sensitive" },
	}
	cases := []struct {
		name string
		ix   proto.Interaction
		want bool
	}{
		{"normal work card", proto.Interaction{MachineID: "mac", SessionID: "work", Cwd: "/home/u/repo", Summary: "branch?"}, false},
		{"private card", proto.Interaction{MachineID: "mac", SessionID: "work", Private: true}, true},
		{"just-me session", proto.Interaction{MachineID: "mac", SessionID: "justme"}, true},
		{"health cwd", proto.Interaction{MachineID: "mac", SessionID: "work", Cwd: "/home/u/.persona/health/notes"}, true},
		{"health session", proto.Interaction{MachineID: "mac", SessionID: "health_sess", Cwd: "/home/u/repo"}, true},
		{"sensitive content", proto.Interaction{MachineID: "mac", SessionID: "work", Summary: "sensitive"}, true},
	}
	for _, tc := range cases {
		if got := InteractionBlocked(tc.ix, p); got != tc.want {
			t.Errorf("%s: InteractionBlocked = %v, want %v", tc.name, got, tc.want)
		}
		ctx := CardContext(context.Background(), true, tc.ix, p)
		if Suppressed(ctx) != tc.want {
			t.Errorf("%s: CardContext(hasThread=true) suppressed = %v, want %v", tc.name, Suppressed(ctx), tc.want)
		}
		if Suppressed(CardContext(context.Background(), false, tc.ix, p)) {
			t.Errorf("%s: CardContext(hasThread=false) unexpectedly suppressed", tc.name)
		}
	}
}

func TestTodoBlocked(t *testing.T) {
	isHealth := func(sp string) bool { return sp == identity.SpaceHealth }

	t.Run("normal todo allowed", func(t *testing.T) {
		p := fakePolicy{spaceBlocked: isHealth}
		if TodoBlocked(p, false, "conv_main", "", []Agent{NewAgent("mac", "sess_work", "/home/u/work")}, "mac", "sess_work", "", "Ship release-1", "mac") {
			t.Fatal("normal todo unexpectedly blocked")
		}
	})

	t.Run("todo policy blocked", func(t *testing.T) {
		if !TodoBlocked(fakePolicy{}, true, "", "", nil, "", "", "", "") {
			t.Fatal("todoPolicyBlocked must block")
		}
	})

	t.Run("source space blocked", func(t *testing.T) {
		p := fakePolicy{spaceBlocked: isHealth}
		if !TodoBlocked(p, false, "", "", nil, "mac", "sess_h", identity.SpaceHealth, "") {
			t.Fatal("source space in health must block")
		}
	})

	t.Run("health agent link cwd blocked", func(t *testing.T) {
		p := fakePolicy{spaceBlocked: isHealth}
		if !TodoBlocked(p, false, "", "", []Agent{NewAgent("mac", "sess_h", "/home/u/.persona/health/sub")}, "", "", "", "") {
			t.Fatal("health agent cwd must block")
		}
	})

	t.Run("source session space blocked", func(t *testing.T) {
		p := fakePolicy{sessionSpace: func(m, s string) bool { return m == "mac" && s == "sess_h" }}
		if !TodoBlocked(p, false, "", "", nil, "mac", "sess_h", "", "") {
			t.Fatal("source session in health space must block")
		}
	})

	t.Run("noted health space blocked and store errors fail closed", func(t *testing.T) {
		p := fakePolicy{
			spaceBlocked: isHealth,
			notedSpaces: func([]string) (map[string]string, error) {
				return map[string]string{"sess_noted_health": identity.SpaceHealth}, nil
			},
		}
		if !TodoBlocked(p, false, "", "", nil, "", "sess_noted_health", "", "") {
			t.Fatal("noted health space must block")
		}
		p.notedSpaces = func([]string) (map[string]string, error) { return nil, errors.New("db down") }
		if !TodoBlocked(p, false, "", "", nil, "", "sess_noted_health", "", "") {
			t.Fatal("noted spaces store error must fail closed")
		}
	})

	t.Run("just-me origin or agent blocked", func(t *testing.T) {
		p := fakePolicy{justMe: func(m, s string) bool { return m == "mac" && s == "conv_jm" }}
		if !TodoBlocked(p, false, "conv_jm", "", nil, "", "", "", "", "mac") {
			t.Fatal("just-me origin must block")
		}
		pAgent := fakePolicy{justMe: func(m, s string) bool { return m == "mac" && s == "ag_jm" }}
		if !TodoBlocked(pAgent, false, "", "", []Agent{NewAgent("mac", "ag_jm", "/home/u/work")}, "", "", "", "") {
			t.Fatal("just-me agent must block")
		}
	})

	t.Run("sensitive outbound text blocked", func(t *testing.T) {
		var seenSID string
		p := fakePolicy{
			textBlocked: func(text, sid string) bool {
				seenSID = sid
				return text == "lab results"
			},
		}
		if !TodoBlocked(p, false, "conv_main", "", nil, "", "", "", "lab results") {
			t.Fatal("sensitive outbound text must block")
		}
		if seenSID != "conv_main" {
			t.Fatalf("TextBlocked sid = %q, want conv_main", seenSID)
		}
		if !TodoBlocked(p, false, "", "sup_1", nil, "", "", "", "lab results") {
			t.Fatal("sensitive outbound text with supervisor fallback must block")
		}
		if seenSID != "sup_1" {
			t.Fatalf("TextBlocked supervisor fallback sid = %q, want sup_1", seenSID)
		}
	})

	t.Run("supervisor just-me and noted-spaces dedup", func(t *testing.T) {
		var queried []string
		p := fakePolicy{
			justMe: func(m, s string) bool { return m == "box" && s == "sup_jm" },
			sessionMach: func(s string) string {
				if s == "sup_jm" {
					return "box"
				}
				return ""
			},
			spaceBlocked: isHealth,
			notedSpaces: func(ids []string) (map[string]string, error) {
				queried = append([]string(nil), ids...)
				return map[string]string{}, nil
			},
		}
		if !TodoBlocked(p, false, "", "sup_jm", nil, "", "", "", "") {
			t.Fatal("just-me supervisor via SessionMachine must block")
		}
		if TodoBlocked(p, false, "", "", []Agent{NewAgent("mac", "s1", ""), NewAgent("mac", "s1", "")}, "mac", "s1", "", "   ") {
			t.Fatal("normal duplicate session should not block")
		}
		if len(queried) != 1 || queried[0] != "s1" {
			t.Fatalf("NotedSpaces ids = %v, want [s1]", queried)
		}
	})
}
