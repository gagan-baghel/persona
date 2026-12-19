package spaceanchor

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

type contextRepo struct {
	active *db.SpaceAnchor
	rows   []db.SpaceAnchor
}

func (r *contextRepo) SpaceAnchors(context.Context, string) ([]db.SpaceAnchor, error) {
	return r.rows, nil
}
func (r *contextRepo) ActiveSpaceAnchor(context.Context, string) (db.SpaceAnchor, bool, error) {
	if r.active == nil {
		return db.SpaceAnchor{}, false, nil
	}
	return *r.active, true, nil
}
func (r *contextRepo) SpaceAnchor(context.Context, string, string) (db.SpaceAnchor, error) {
	return db.SpaceAnchor{}, db.ErrSpaceAnchorNotFound
}
func (r *contextRepo) SaveSpaceAnchor(_ context.Context, row db.SpaceAnchor, _ int64) (db.SpaceAnchor, error) {
	return row, nil
}
func (r *contextRepo) DeleteSpaceAnchor(context.Context, string, string, int64) error { return nil }

func activeFixture(t *testing.T) *db.SpaceAnchor {
	t.Helper()
	c := validCard()
	c.Active = true
	row, err := rowFromCard(c, "space-a")
	if err != nil {
		t.Fatal(err)
	}
	row.Revision = 1
	return &row
}

func TestContextZeroInjectionMatrix(t *testing.T) {
	repo := &contextRepo{}
	base := ContextRequest{Slug: "space-a", ContextSpace: "space-a", Store: repo,
		Spaces: []Space{{Slug: "space-a", ContextMode: "track"}}}
	if out := Context(context.Background(), base); out != "" {
		t.Fatalf("no active and no bound projects should not derive: %s", out)
	}
	base.Spaces[0].Projects = []string{"persona"}

	active := activeFixture(t)
	repo.active = active
	repo.rows = []db.SpaceAnchor{*active}
	if out := Context(context.Background(), base); out == "" {
		t.Fatal("valid active card was not injected")
	}
	cases := []struct {
		name string
		edit func(*ContextRequest)
	}{
		{"main session", func(r *ContextRequest) { r.Slug = ""; r.ContextSpace = "" }},
		{"other resolved space", func(r *ContextRequest) { r.ContextSpace = "space-b" }},
		{"unknown space", func(r *ContextRequest) { r.Spaces = nil }},
		{"archived", func(r *ContextRequest) { r.Spaces[0].Archived = true }},
		{"builtin health", func(r *ContextRequest) { r.Spaces[0].Builtin = true }},
		{"context none", func(r *ContextRequest) { r.Spaces[0].ContextMode = "none" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			req.Spaces = append([]Space(nil), base.Spaces...)
			tc.edit(&req)
			if out := Context(context.Background(), req); out != "" {
				t.Fatalf("expected zero injection, got:\n%s", out)
			}
		})
	}
}

func TestContextDirtyRowInjectsOnlyActionableNotice(t *testing.T) {
	row := activeFixture(t)
	row.Payload = []byte(`{"projects":[`)
	repo := &contextRepo{active: row}
	req := ContextRequest{Slug: "space-a", ContextSpace: "space-a", Store: repo,
		Spaces: []Space{{Slug: "space-a", Projects: []string{"persona"}, ContextMode: "track"}}}
	out := Context(context.Background(), req)
	if out == "" {
		t.Fatal("dirty row should produce a repair notice")
	}
	if !containsAll(strings.ToLower(out), "cannot be injected", "repair or remove") {
		t.Fatalf("not actionable: %s", out)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func TestResolveTodoSpace(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []ConversationSpace
		want string
		ok   bool
	}{
		{"no identities", nil, "", true},
		{"all agree", []ConversationSpace{NewConversationSpace("space-a", true), NewConversationSpace("space-a", true), NewConversationSpace("space-a", true)}, "space-a", true},
		{"unscoped agrees", []ConversationSpace{NewConversationSpace("", true), NewConversationSpace("", true)}, "", true},
		{"unknown", []ConversationSpace{NewConversationSpace("space-a", true), NewConversationSpace("", false)}, "", false},
		{"different spaces", []ConversationSpace{NewConversationSpace("space-a", true), NewConversationSpace("space-b", true)}, "", false},
		{"main versus space", []ConversationSpace{NewConversationSpace("", true), NewConversationSpace("space-a", true)}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResolveTodoSpace(tc.rows)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got %q,%v want %q,%v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestActiveAllowsJSONBWhitespaceExpansion(t *testing.T) {
	row := activeFixture(t)
	row.Payload = append(row.Payload, bytes.Repeat([]byte(" "), MaxCardBytes+1)...)
	if len(row.Payload) <= MaxCardBytes || len(row.Payload) > MaxStoredPayloadBytes {
		t.Fatalf("raw fixture size = %d", len(row.Payload))
	}
	repo := &contextRepo{active: row}
	card, ok, err := Active(context.Background(), repo, "space-a", []string{"persona"})
	if err != nil || !ok || card.ID != row.ID {
		t.Fatalf("Active rejected expanded JSONB: ok=%v err=%v", ok, err)
	}
}

func TestContextAssemblesActiveCardAndOtherTitles(t *testing.T) {
	active := activeFixture(t)
	other, err := rowFromCard(Card{ID: "card-2", Title: "Alternate title", Goal: "Other goal"}, "space-a")
	if err != nil {
		t.Fatal(err)
	}
	repo := &contextRepo{active: active, rows: []db.SpaceAnchor{*active, other}}
	req := ContextRequest{Slug: "space-a", ContextSpace: "space-a", Store: repo,
		Spaces: []Space{{Slug: "space-a", Projects: []string{"persona"}, ContextMode: "track"}}}
	out := Context(context.Background(), req)
	for _, want := range []string{"Current goal", "Ship the increment", "Alternate title", "Other anchors", "latest original message wins"} {
		if !strings.Contains(out, want) {
			t.Fatalf("assembled context lacks %q:\n%s", want, out)
		}
	}
}

func TestContextWrongSpaceRowNeverInjects(t *testing.T) {
	row := activeFixture(t)
	row.SpaceSlug = "space-b"
	repo := &contextRepo{active: row}
	req := ContextRequest{Slug: "space-a", ContextSpace: "space-a", Store: repo,
		Spaces: []Space{{Slug: "space-a", Projects: []string{"persona"}, ContextMode: "track"}}}
	// Active validates the card contents, then the explicit space_slug equality check rejects the mismatched row.
	if out := Context(context.Background(), req); out != "" {
		t.Fatalf("row from another space injected: %s", out)
	}
}
