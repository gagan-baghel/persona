package rulebooks

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/memrecall"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// leaderKept is everything a leader's section asked of what is behind it, in order: the Host's leader and direction
// questions, the owner checks it made, the ledger lists it read (each with whether it read the personal rules) and the
// lines it logged.
type leaderKept struct {
	asked  []string
	owner  []string
	lists  []leaderList
	logged []string
}

type leaderList struct {
	params   proto.AssistantEntriesParams
	personal bool
}

// leaderDirection is a direction as the Host's DirectionProject answers it.
type leaderDirection struct {
	project string
	open    bool
}

// leaderHost is the fake Host with leaders and their directions behind it. It records each leader and direction
// question in kept.
type leaderHost struct {
	fakeHost
	leaders    map[string]bool
	directions map[string]leaderDirection
	kept       *leaderKept
}

func (h leaderHost) IsLeader(_ context.Context, id string) bool {
	h.kept.asked = append(h.kept.asked, "leader "+id)
	return h.leaders[id]
}

func (h leaderHost) DirectionProject(_ context.Context, id string) (string, bool) {
	h.kept.asked = append(h.kept.asked, "direction "+id)
	d := h.directions[id]
	return d.project, d.open
}

// leaderStore is the ledger as the section reads it: each rulebook's rules by slug, and a slug in fail fails. It records
// each list in kept.
type leaderStore struct {
	*platformtest.MemStore
	rules map[string][]proto.AssistantEntry
	fail  map[string]error
	kept  *leaderKept
}

func (s leaderStore) ListAssistantEntries(_ context.Context, p proto.AssistantEntriesParams, personal bool) (proto.AssistantEntriesResult, error) {
	s.kept.lists = append(s.kept.lists, leaderList{params: p, personal: personal})
	slug := strings.TrimPrefix(p.Tag, proto.RulebookTagPrefix)
	if err := s.fail[slug]; err != nil {
		return proto.AssistantEntriesResult{}, err
	}
	out := []proto.AssistantEntry{}
	for _, e := range s.rules[slug] {
		if personal || !e.Scope.Personal {
			out = append(out, e)
		}
	}
	return proto.AssistantEntriesResult{Entries: out}, nil
}

func (leaderStore) AppendAssistantEntry(context.Context, proto.AssistantEntry) (proto.AssistantEntry, error) {
	return proto.AssistantEntry{}, errors.New("the leader's section never writes")
}

func (leaderStore) AssistantEntry(context.Context, string) (proto.AssistantEntry, error) {
	return proto.AssistantEntry{}, errors.New("the leader's section never reads one entry")
}

// A leader's section: the rulebooks whose audience names the leader, whose project is the one of the leader's open
// direction and that ask for the snapshot, in the order saved, each read once with whether the conversation is the
// owner's own; a rulebook that cannot be read is logged and left out, one with no active rule too. The rules it keeps go
// into the turn's dedup by id and by the root's normalized text and compact text; the ones left out to fit do not. The
// section asks whether the conversation leads first, and asks nothing more of a conversation that does not lead or
// when there is no rulebook.
func TestLeaderSectionReadsTheLeadersRulebooks(t *testing.T) {
	ctx := context.Background()
	book := func(slug string, a assistantwire.RulebookAudience) assistantwire.RulebookConfig {
		return assistantwire.RulebookConfig{Slug: slug, Title: "Rules " + slug, Audience: a}
	}
	leader := assistantwire.RulebookAudience{Roles: []string{"leader"}, InjectSnapshot: true}
	lead := book("lead-rules", leader)
	lead.SnapshotMaxBytes = 1 // past the size: only the hard lines stay
	alpha := book("alpha-rules", assistantwire.RulebookAudience{Roles: []string{"leader"}, Project: "alpha", InjectSnapshot: true})
	books := []assistantwire.RulebookConfig{lead, book("not-in-snapshot", assistantwire.RulebookAudience{Roles: []string{"leader"}}),
		alpha, book("other-leader", assistantwire.RulebookAudience{Roles: []string{"leader:lead-2"}, InjectSnapshot: true}),
		book("broken", leader), book("empty", leader)}
	rule := func(slug, id string, priority int, text string) proto.AssistantEntry {
		return proto.AssistantEntry{ID: proto.AssistantEntryID(id), Type: "rule", Text: text, Status: "active",
			Rule: &proto.AssistantEntryRule{Rulebook: slug, Key: id, Priority: priority}}
	}
	hard := rule("lead-rules", "r-hard", 95, "Check  the REVIEW\n date.")
	hard.Rule.CompactText = "**Review** first"
	personal := rule("lead-rules", "r-personal", 90, "A personal rule.")
	personal.Scope.Personal = true
	soft := rule("lead-rules", "r-soft", 1, "A soft rule that does not fit.")
	project := rule("alpha-rules", "r-alpha", 1, "An alpha rule.")
	gone := rule("empty", "r-gone", 1, "A withdrawn rule.")
	gone.Status = "superseded"
	readErr := errors.New("ledger unreadable")
	normalize := func(s string) string { return "norm:" + strings.ToLower(s) }
	lists := func(personal bool, slugs ...string) []leaderList {
		var out []leaderList
		for _, slug := range slugs {
			out = append(out, leaderList{params: proto.AssistantEntriesParams{Limit: 200, Status: "all", Type: "rule",
				Tag: proto.RulebookTagPrefix + slug}, personal: personal})
		}
		return out
	}
	if answerlang.Of("en") == "" {
		t.Fatal("the test needs a language other than the default")
	}
	for _, c := range []struct {
		name      string
		session   string
		machine   string
		installed bool
		direction leaderDirection
		books     []prompts.LeaderRulebook // the kept rules of each rendered rulebook, by Markdown
		kept      []proto.AssistantEntry
		want      leaderKept
	}{
		{name: "the owner's own leader with an open direction", session: "lead-1", machine: "own-box", installed: true,
			direction: leaderDirection{"alpha", true},
			books:     []prompts.LeaderRulebook{{Slug: "lead-rules", Omitted: 1}, {Slug: "alpha-rules"}},
			kept:      []proto.AssistantEntry{hard, personal, project},
			want: leaderKept{asked: []string{"leader lead-1", "direction lead-1"}, owner: []string{"own-box/lead-1"},
				lists:  lists(true, "lead-rules", "alpha-rules", "broken", "empty"),
				logged: []string{"rulebooks: broken left out of a leader's context: ledger unreadable"}}},
		{name: "another computer's", session: "lead-1", machine: "work-box", installed: true,
			direction: leaderDirection{"alpha", true},
			books:     []prompts.LeaderRulebook{{Slug: "lead-rules", Omitted: 1}, {Slug: "alpha-rules"}},
			kept:      []proto.AssistantEntry{hard, project},
			want: leaderKept{asked: []string{"leader lead-1", "direction lead-1"}, owner: []string{"work-box/lead-1"},
				lists:  lists(false, "lead-rules", "alpha-rules", "broken", "empty"),
				logged: []string{"rulebooks: broken left out of a leader's context: ledger unreadable"}}},
		{name: "an ended direction keeps no project", session: "lead-1", machine: "own-box", installed: true,
			direction: leaderDirection{"alpha", false},
			books:     []prompts.LeaderRulebook{{Slug: "lead-rules", Omitted: 1}},
			kept:      []proto.AssistantEntry{hard, personal},
			want: leaderKept{asked: []string{"leader lead-1", "direction lead-1"}, owner: []string{"own-box/lead-1"},
				lists:  lists(true, "lead-rules", "broken", "empty"),
				logged: []string{"rulebooks: broken left out of a leader's context: ledger unreadable"}}},
		{name: "not a leader", session: "side-1", machine: "own-box", installed: true,
			want: leaderKept{asked: []string{"leader side-1"}}},
		{name: "no rulebook", session: "lead-1", machine: "own-box",
			want: leaderKept{asked: []string{"leader lead-1"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := &leaderKept{}
			base := platformtest.NewBase(t)
			base.SetHello(assistantwire.Hello{Locale: "en"})
			base.SetStore(leaderStore{MemStore: &platformtest.MemStore{}, kept: got,
				rules: map[string][]proto.AssistantEntry{"lead-rules": {soft, hard, personal}, "alpha-rules": {project},
					"broken": {rule("broken", "r-broken", 1, "Unread.")}, "empty": {gone}},
				fail: map[string]error{"broken": readErr}})
			h := leaderHost{fakeHost: fakeHost{FakeBase: base, installed: c.installed, rulebooks: books}, kept: got,
				leaders:    map[string]bool{"lead-1": true, "lead-2": true},
				directions: map[string]leaderDirection{"lead-1": c.direction}}
			owners := func(_ context.Context, machine, session string) bool {
				got.owner = append(got.owner, machine+"/"+session)
				return machine == "own-box"
			}
			dedup := memrecall.NewTurnDedup()
			text := New(h).LeaderSection(ctx, c.machine, c.session, dedup, owners, normalize)
			got.logged = base.Logs()

			now := time.Now()
			want := prompts.LeaderRulebooks{Language: answerlang.Of("en")}
			wantDedup := memrecall.NewTurnDedup()
			for _, b := range c.books {
				cfg := lead
				if b.Slug == alpha.Slug {
					cfg = alpha
				}
				var rules []proto.AssistantEntry
				for _, e := range c.kept {
					if e.Rule.Rulebook == b.Slug {
						rules = append(rules, e)
						wantDedup.Add(string(e.ID), normalize(e.Text))
						if e.Rule.CompactText != "" {
							wantDedup.Add("", normalize(e.Rule.CompactText))
						}
					}
				}
				b.Markdown = Render(cfg, rules, now).ActiveMarkdown
				want.Books = append(want.Books, b)
			}
			if wantText := prompts.RenderLeaderRulebooks(want); text != wantText {
				t.Errorf("section:\n%s\nwant:\n%s", text, wantText)
			}
			if !reflect.DeepEqual(dedup, wantDedup) {
				t.Errorf("dedup %+v, want %+v", dedup, wantDedup)
			}
			if !reflect.DeepEqual(*got, c.want) {
				t.Errorf("asked and read:\n%+v\nwant:\n%+v", *got, c.want)
			}
			if again := New(h).LeaderSection(ctx, c.machine, c.session, nil, owners, normalize); again != text {
				t.Errorf("without a turn's dedup:\n%s\nwant:\n%s", again, text)
			}
		})
	}
}

// A writer role names a leader by its conversation id or its direction's project, ended or not: only the leader's
// section reads the project of an open direction alone.
func TestWriterRoleReadsAnEndedDirectionsProject(t *testing.T) {
	ctx := context.Background()
	cfg := assistantwire.RulebookConfig{Slug: "alpha-rules", Title: "Alpha", Writers: assistantwire.RulebookWriters{
		Roles: []string{"leader:alpha"}}}
	for _, d := range []leaderDirection{{"alpha", true}, {"alpha", false}} {
		kept := &leaderKept{}
		h := leaderHost{fakeHost: fakeHost{FakeBase: platformtest.NewBase(t)}, kept: kept,
			leaders: map[string]bool{"lead-1": true}, directions: map[string]leaderDirection{"lead-1": d}}
		if !New(h).rulebookWriterRole(ctx, cfg, "box/lead-1") {
			t.Errorf("direction %+v: the leader of project alpha is not its writer", d)
		}
		if want := []string{"leader lead-1", "direction lead-1"}; !reflect.DeepEqual(kept.asked, want) {
			t.Errorf("direction %+v: asked %v, want %v", d, kept.asked, want)
		}
	}
}
