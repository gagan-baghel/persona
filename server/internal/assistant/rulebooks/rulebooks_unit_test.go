package rulebooks

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The rulebooks' tests that need no Service: the rendering, the setting's check, an entry's scope and id, and the
// strict copy of the write's params.

func TestRenderRulebookIsDeterministic(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	past, soon, later := now.Add(-time.Hour), now.Add(48*time.Hour), now.Add(30*24*time.Hour)
	compact := exampleRule("e-compact", "style", "a.compact", 5, "A long form of the rule.")
	compact.Rule.CompactText = "Short form."
	expired := exampleRule("e-expired", "style", "a.expired", 99, "An expired rule.")
	expired.ExpiresAt = past
	expiring := exampleRule("e-expiring", "safety", "b.expiring", 1, "Expires soon.")
	expiring.ExpiresAt = soon
	review := exampleRule("e-review", "safety", "b.review", 1, "Review this.")
	review.Rule.ReviewBy = "2026-11-30"
	review.ExpiresAt = later
	wrong := exampleRule("e-wrong", "style", "a.wrong", 1, "Marked wrong.")
	wrong.Status = "wrong"
	wrong.Rule.SupersedeNote = "Not what the owner said."
	foreign := exampleRule("e-foreign", "style", "a.foreign", 50, "Another rulebook.")
	foreign.Rule.Rulebook = "other-book"
	entries := []proto.AssistantEntry{
		review, exampleRule("e-ungrouped", "", "z.none", 0, "No group."),
		exampleRule("e-low", "style", "a.low", 1, "Low priority."),
		exampleRule("e-high", "style", "a.high", 9, "High priority."),
		exampleRule("e-tie-b", "style", "a.tie", 3, "Tie, second id."),
		exampleRule("e-tie-a", "style", "a.tie", 3, "Tie, first id."),
		compact, expired, expiring, wrong, foreign,
		exampleRule("e-extra", "extra", "c.extra", 0, "A group the rulebook does not list."),
	}
	r := Render(exampleRulebook(), entries, now)
	want := "# Example rules\n\nRead-only view.\n\n## style\n\n- High priority.\n- Short form.\n- Tie, first id.\n- Tie, second id.\n- Low priority.\n" +
		"\n## safety\n\n- Expires soon.\n- Review this.\n\n## extra\n\n- A group the rulebook does not list.\n\n## Other\n\n- No group.\n"
	if r.ActiveMarkdown != want {
		t.Fatalf("active markdown:\n%s\nwant:\n%s", r.ActiveMarkdown, want)
	}
	if r.ActiveCount != 9 || r.ActiveBytes != len(want) || r.ActiveLines != strings.Count(want, "\n") || len(r.ActiveSHA256) != 64 {
		t.Fatalf("counts: %+v", r)
	}
	if !slices.Equal(r.ExpiringSoon, []string{"e-expiring"}) || !slices.Equal(r.ReviewDue, []string{"e-review"}) {
		t.Fatalf("expiring %v, review %v", r.ExpiringSoon, r.ReviewDue)
	}
	if !strings.Contains(r.HistoryMarkdown, "- [expired] An expired rule. (key a.expired)") ||
		!strings.Contains(r.HistoryMarkdown, "- [wrong] Marked wrong. (key a.wrong): Not what the owner said.") ||
		strings.Contains(r.HistoryMarkdown+r.ActiveMarkdown, "Another rulebook") {
		t.Fatalf("history:\n%s", r.HistoryMarkdown)
	}
	slices.Reverse(entries)
	if again := Render(exampleRulebook(), entries, now); again.ActiveSHA256 != r.ActiveSHA256 || again.HistoryMarkdown != r.HistoryMarkdown {
		t.Fatal("rendering depends on the input order")
	}
	empty := Render(exampleRulebook(), nil, now)
	if empty.ActiveCount != 0 || empty.HistoryMarkdown != "" || empty.ExpiringSoon == nil || empty.ReviewDue == nil {
		t.Fatalf("empty: %+v", empty)
	}
}

func TestCleanRulebooks(t *testing.T) {
	out, err := cleanRulebooks([]assistantwire.RulebookConfig{{Slug: " example-book "}})
	if err != nil || out[0].Slug != "example-book" || out[0].Title != "example-book" {
		t.Fatalf("defaults: %+v %v", out, err)
	}
	for name, c := range map[string]assistantwire.RulebookConfig{
		"path slug":        {Slug: "../rules", Title: "x"},
		"upper slug":       {Slug: "Rules", Title: "x"},
		"path target":      {Slug: "ok", Title: "x", Materialize: assistantwire.RulebookMaterialize{Enabled: true, TargetSlug: "dir/file.md"}},
		"path machine":     {Slug: "ok", Title: "x", Materialize: assistantwire.RulebookMaterialize{MachineID: "a/b"}},
		"unknown role":     {Slug: "ok", Title: "x", Writers: assistantwire.RulebookWriters{Roles: []string{"anyone"}}},
		"empty leader":     {Slug: "ok", Title: "x", Audience: assistantwire.RulebookAudience{Roles: []string{"leader:"}}},
		"duplicate grp":    {Slug: "ok", Title: "x", Groups: []string{"a", "a"}},
		"negative limit":   {Slug: "ok", Title: "x", MaxLines: -1},
		"any not personal": {Slug: "ok", Title: "x", Scope: assistantwire.RulebookScope{Executor: "any"}},
	} {
		if _, err := cleanRulebooks([]assistantwire.RulebookConfig{c}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := cleanRulebooks([]assistantwire.RulebookConfig{{Slug: "a", Title: "x"}, {Slug: "a", Title: "y"}}); err == nil {
		t.Error("a slug listed twice was accepted")
	}
	b, _ := json.Marshal(exampleRulebook())
	for _, field := range []string{`"slug"`, `"title"`, `"groups"`, `"scope"`, `"audience"`, `"writers"`, `"header_notice"`, `"materialize"`} {
		if !strings.Contains(string(b), field) {
			t.Errorf("RulebookConfig JSON lacks %s: %s", field, b)
		}
	}
}

func TestRulebookScope(t *testing.T) {
	cfg := assistantwire.RulebookConfig{Scope: assistantwire.RulebookScope{Project: []string{"example-project"}, Personal: true}}
	got := rulebookScope(cfg, proto.AssistantEntryScope{})
	if got.Executor != "assistant" || !slices.Equal(got.Project, []string{"example-project"}) || !got.Personal {
		t.Fatalf("scope: %+v", got)
	}
	if rulebookRecordID("write", "ext-a", "key-1") != rulebookRecordID("write", "ext-a", "key-1") ||
		rulebookRecordID("write", "ext-a", "key-1") == rulebookRecordID("write", "ext-b", "key-1") ||
		rulebookRecordID("write", "ext-a", "") == rulebookRecordID("write", "ext-a", "") {
		t.Fatal("record ids: an idempotency key must be stable per extension, and a missing one random")
	}
}

// TestEntriesWriteRawParamsSync guards the strict-decoding copy of
// assistantwire.EntriesWriteParams: a field added to the wire params must be
// mirrored in entriesWriteRawParams too, instead of being silently dropped at
// the write boundary.
func TestEntriesWriteRawParamsSync(t *testing.T) {
	raw := reflect.TypeFor[entriesWriteRawParams]()
	wire := reflect.TypeFor[assistantwire.EntriesWriteParams]()
	if raw.NumField() != wire.NumField() {
		t.Fatalf("field count raw=%d wire=%d; keep entriesWriteRawParams in sync with assistantwire.EntriesWriteParams",
			raw.NumField(), wire.NumField())
	}
	for i := 0; i < wire.NumField(); i++ {
		rf, wf := raw.Field(i), wire.Field(i)
		if rf.Name != wf.Name {
			t.Errorf("field %d name raw=%q wire=%q", i, rf.Name, wf.Name)
		}
		if got, want := rf.Tag.Get("json"), wf.Tag.Get("json"); got != want {
			t.Errorf("%s json tag raw=%q wire=%q", wf.Name, got, want)
		}
		// Only Entry changes Go type: the raw envelope holds its bytes in the
		// opaque entriesWriteRawEntry for a separate
		// AssistantEntry.UnmarshalJSONStrict pass.
		if wf.Name == "Entry" {
			if rf.Type != reflect.TypeFor[entriesWriteRawEntry]() {
				t.Errorf("raw Entry type = %v, want entriesWriteRawEntry", rf.Type)
			}
			if wf.Type != reflect.TypeFor[proto.AssistantEntry]() {
				t.Errorf("wire Entry type = %v, want proto.AssistantEntry", wf.Type)
			}
			continue
		}
		if rf.Type != wf.Type {
			t.Errorf("%s Go type raw=%v wire=%v", wf.Name, rf.Type, wf.Type)
		}
	}
}
