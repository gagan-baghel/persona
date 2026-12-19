package kb

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestEvolveProjectRoleIsColdStartOnlyWithOwnerSpeech(t *testing.T) {
	e := testEngine(t, nil)
	now := time.Now().UTC()
	chat := &Chat{ID: "synthetic-group", Name: "Synthetic group", Kind: "group"}

	if id := e.evolveProject("Alpha", "short", nil, "Model role", chat, true, "Progress", now); id != "alpha" {
		t.Fatalf("project id = %q", id)
	}
	p, _ := e.Store.Project("alpha")
	if p.MyRole != "" {
		t.Fatalf("role written without owner speech: %q", p.MyRole)
	}
	e.evolveProject("Alpha", "short", nil, "Second role", chat, true, "More progress", now.Add(time.Minute))
	p, _ = e.Store.Project("alpha")
	if p.MyRole != "" {
		t.Fatalf("second role replaced an empty value without owner speech: %q", p.MyRole)
	}

	chat.Mine = true
	e.evolveProject("Alpha", "short", nil, "Owner role", chat, true, "Owner spoke", now.Add(2*time.Minute))
	e.evolveProject("Alpha", "short", nil, "Later role", chat, true, "Owner spoke again", now.Add(3*time.Minute))
	p, _ = e.Store.Project("alpha")
	if p.MyRole != "Owner role" {
		t.Fatalf("cold-start role = %q, want first owner-speech value", p.MyRole)
	}

	if err := e.Store.PutPerson(&Person{ID: "person-self", Name: "Synthetic owner", Status: "self"}); err != nil {
		t.Fatal(err)
	}
	selfChat := &Chat{ID: "self-chat", Name: "Self chat", Kind: "group", People: []string{"person-self"}}
	e.evolveProject("Beta", "short", nil, "Self role", selfChat, true, "Progress", now)
	beta, _ := e.Store.Project("beta")
	if beta.MyRole != "Self role" {
		t.Fatalf("self-person speech did not seed role: %q", beta.MyRole)
	}

	locked := &Project{Slug: "locked", Name: "Locked", Kind: "short", Status: "active", Created: now,
		Tagging: Tagging{LockedFields: []string{"my_role"}}}
	if err := e.Store.PutProject(locked); err != nil {
		t.Fatal(err)
	}
	e.evolveProject("Locked", "short", nil, "Must not write", chat, true, "Progress", now)
	got, _ := e.Store.Project("locked")
	if got.MyRole != "" {
		t.Fatalf("locked empty role was written: %q", got.MyRole)
	}
}

func TestRefreshProjectsWritesAndPreservesMyRole(t *testing.T) {
	reply := `{"summary":"## Goal\nSynthetic goal","one_line":"Active","goal":"Synthetic goal","my_role":"Owner leads synthesis","kind":"short","status":"active","importance":"P1","relevance":80,"tags":["synthetic"]}`
	e := testEngine(t, &scriptModel{replies: []string{reply}})
	now := time.Now().UTC()
	p := &Project{Slug: "alpha", Name: "Alpha", Kind: "short", Status: "active", Dirty: true, Created: now}
	if err := e.Store.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutSummary(KindProject, p.Slug, "old summary"); err != nil {
		t.Fatal(err)
	}
	if n := e.RefreshProjects(context.Background(), 1); n != 1 {
		t.Fatalf("RefreshProjects = %d, want 1", n)
	}
	got, _ := e.Store.Project("alpha")
	if got.MyRole != "Owner leads synthesis" {
		t.Fatalf("refreshed my_role = %q", got.MyRole)
	}

	if _, err := e.ApplyUser(KindProject, "alpha", UserUpdate{Update: Update{MyRole: "User-written role"}}); err != nil {
		t.Fatal(err)
	}
	got, _ = e.Store.Project("alpha")
	got.Dirty = true
	if err := e.Store.PutProject(got); err != nil {
		t.Fatal(err)
	}
	if n := e.RefreshProjects(context.Background(), 1); n != 1 {
		t.Fatalf("second RefreshProjects = %d, want 1", n)
	}
	locked, _ := e.Store.Project("alpha")
	if locked.MyRole != "User-written role" {
		t.Fatalf("locked my_role replaced: %q", locked.MyRole)
	}
}

func TestProjectMemoryByUsesOriginAndAgent(t *testing.T) {
	agent := projectMemoryBy(ProjectMemoryRecord{Origin: OriginAgent, Agent: "synthetic-worker"}, i18n.En)
	if !strings.Contains(agent, "synthetic-worker") || !strings.Contains(agent, "agent") {
		t.Fatalf("agent attribution = %q", agent)
	}
	user := projectMemoryBy(ProjectMemoryRecord{Origin: OriginHuman}, i18n.En)
	if !strings.Contains(strings.ToLower(user), "user") {
		t.Fatalf("human attribution = %q", user)
	}
}

func TestPersonSummaryUsesOwnerNamedLocalization(t *testing.T) {
	e := testEngine(t, nil)
	e.Owner = "Synthetic Owner"
	e.OwnerLanguage = func() i18n.Lang { return i18n.En }
	dm := &Chat{ID: "synthetic-dm", Name: "Synthetic DM", Kind: "dm"}
	if err := e.Store.PutChat(dm); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutSummary(KindChat, dm.ID, "Private synthetic context"); err != nil {
		t.Fatal(err)
	}
	person := &Person{ID: "person-1", Name: "Synthetic Person", Chats: []string{dm.ID},
		Pinned: "Confirmed synthetic fact", Projects: []string{"synthetic-project"},
		Importance: "P2", Relevance: 42, Tags: []string{"synthetic"}}
	if err := e.Store.PutProject(&Project{Slug: "synthetic-project", Name: "Synthetic Project", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutPerson(person); err != nil {
		t.Fatal(err)
	}
	e.WritePersonSummary(person.ID)
	summary := e.Store.Summary(KindPerson, person.ID)
	for _, want := range []string{
		"## Confirmed facts\nConfirmed synthetic fact",
		"## Projects\n- Synthetic Project（projects/synthetic-project）",
		"## Chats\n- Synthetic DM（chats/synthetic-dm，dm）",
		"Relevance to Synthetic Owner 42", "## Private chats with Synthetic Owner", "Private synthetic context",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("person summary missing %q:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "与我相关性") || strings.Contains(summary, "和我的私聊") {
		t.Fatalf("old ambiguous attribution remains:\n%s", summary)
	}
}
