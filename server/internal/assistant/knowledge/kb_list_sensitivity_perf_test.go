package knowledge

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

type countingGrant struct {
	docGrant
	hides int
}

func (g *countingGrant) Hides(sensitive bool, category string) bool {
	g.hides++
	return g.docGrant.Hides(sensitive, category)
}

func TestKBListAndRecentJudgeEachEntryOnce(t *testing.T) {
	cg := &countingGrant{}
	f := newFakeHub()
	f.grants = map[string]DocGrant{"counter": cg}
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
	ctx := assistantwire.WithEntriesReader(context.Background(), "counter")
	e, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	const total = 12
	for i := 0; i < total; i++ {
		it := &kb.Item{
			Kind:  kb.KindDoc,
			ID:    fmt.Sprintf("doc-%02d", i),
			Title: fmt.Sprintf("Document %02d", i),
			At:    now,
			Seen:  now,
			Tags:  []string{"work"},
		}
		switch {
		case i == 0:
			it.Sensitive = true // explicitly untyped sensitive
		case i == 1:
			it.Sensitive = true
			it.SensitiveCategories = []string{"health", "finance"}
		case i < 6:
			it.Sensitive = true
			it.Category = "health"
		}
		if err := e.Store.PutItem(it); err != nil {
			t.Fatalf("seed %s: %v", it.ID, err)
		}
	}

	call := func(method, params string) any {
		t.Helper()
		out, ok, err := s.Request(ctx, method, []byte(params))
		if !ok || err != nil {
			t.Fatalf("%s: ok=%v err=%v", method, ok, err)
		}
		return out
	}

	cg.hides = 0
	out := call(assistantwire.MethodKBList, `{"kind":"docs","tag":"work","limit":5}`)
	if cg.hides != 6 {
		t.Fatalf("kb.list grant decisions = %d, want 6 (one pass over six sensitive rows)", cg.hides)
	}
	list := out.(assistantwire.KBListResult)
	if list.Total != 6 || len(list.Items) != 5 {
		t.Fatalf("kb.list visible total=%d page=%d, want 6 and 5", list.Total, len(list.Items))
	}

	cg.hides = 0
	since := now.Add(-time.Hour).Format(time.RFC3339)
	out = call(assistantwire.MethodKBRecent, `{"since":"`+since+`","kinds":["docs"],"limit":5}`)
	if cg.hides != 6 {
		t.Fatalf("kb.recent grant decisions = %d, want 6 (one pass over six sensitive rows)", cg.hides)
	}
	recent := out.(assistantwire.KBRecentResult)
	if recent.Total != 6 || len(recent.Items) != 5 {
		t.Fatalf("kb.recent visible total=%d page=%d, want 6 and 5", recent.Total, len(recent.Items))
	}
}

func TestGrantHiderEntrySensitivityAllKindsAndMemoizedEvidence(t *testing.T) {
	kinds := []string{
		kb.KindDoc, kb.KindMeeting, kb.KindEvent, kb.KindProject,
		kb.KindPerson, kb.KindChat, kb.KindTopic, kb.KindRecording,
	}
	health := make([]kb.Entry, 0, len(kinds)+2)
	for _, kind := range kinds {
		health = append(health, kb.Entry{Kind: kind, ID: kind + "-health", Sensitive: true, Category: "health"})
	}
	untyped := kb.Entry{Kind: kb.KindDoc, ID: "doc-untyped", Sensitive: true}
	multi := kb.Entry{Kind: kb.KindDoc, ID: "doc-multi", Sensitive: true}
	public := kb.Entry{Kind: kb.KindDoc, ID: "doc-public"}

	for _, tc := range []struct {
		name        string
		grant       DocGrant
		wantHealth  int
		wantSpecial bool
	}{
		{name: "health grant allows one category", grant: docGrant{categories: []string{"health"}}, wantHealth: len(kinds)},
		{name: "plain grant denies sensitive", grant: docGrant{}, wantHealth: 0},
		{name: "nil grant denies sensitive", grant: nil, wantHealth: 0},
		{name: "owner allows untyped and multi", grant: docGrant{owner: true}, wantHealth: len(kinds), wantSpecial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := kb.NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			h := grantHider{e: &kb.Engine{Store: st}, grant: tc.grant}
			visible := kb.FilterVisibleSensitive(health, h.entryHidden)
			if len(visible) != tc.wantHealth {
				t.Fatalf("visible health entries = %d, want %d", len(visible), tc.wantHealth)
			}
			for _, en := range []kb.Entry{untyped, multi} {
				got := kb.FilterVisibleSensitive([]kb.Entry{en}, h.entryHidden)
				if tc.wantSpecial && len(got) != 1 {
					t.Fatalf("%s hidden from owner", en.ID)
				}
				if !tc.wantSpecial && len(got) != 0 {
					t.Fatalf("%s visible without an owner grant", en.ID)
				}
			}
			if got := kb.FilterVisibleSensitive([]kb.Entry{public}, h.entryHidden); len(got) != 1 {
				t.Fatalf("public entry hidden: %+v", got)
			}
			if h.memo.Len() != 0 {
				t.Fatalf("entry filtering cached %d linked-entity lookups", h.memo.Len())
			}
		})
	}

	calls := map[string]int{}
	var memo kb.VisibilityMemo
	hidden := func(kind, id string) bool {
		return memo.Hidden(kind, id, func() bool {
			calls[kind+"\x00"+id]++
			return true
		})
	}
	entries := []kb.Entry{
		{
			Kind: kb.KindProject,
			ID:   "proj-one",
			Sources: []kbwire.ProjectSource{
				{Refs: []string{"chats/chat-shared", "chats/chat-shared", "projects/proj-shared"}},
				{ID: "chats/chat-shared"},
			},
			Freshness: &kbwire.ProjectFreshness{
				Evidence: []kbwire.ProjectEvidenceRef{{Ref: "chats/chat-shared"}, {SourceID: "projects/proj-shared"}},
				Fields: map[string]kbwire.ProjectFieldFreshness{
					"summary": {Cutoff: &kbwire.ProjectCutoff{Sources: []kbwire.ProjectEvidenceRef{{Ref: "chats/chat-shared"}}}},
				},
			},
		},
		{
			Kind:    kb.KindProject,
			ID:      "proj-two",
			Sources: []kbwire.ProjectSource{{ID: "chats/chat-shared"}},
		},
	}
	page := kb.ScrubEntryEvidence(entries, hidden)
	for i, en := range page {
		if len(en.Sources) != 0 || (en.Freshness != nil && len(en.Freshness.Evidence) != 0) {
			t.Fatalf("page entry %d retained hidden evidence: %+v", i, en)
		}
	}
	if got := calls[kb.KindChat+"\x00chat-shared"]; got != 1 {
		t.Fatalf("shared chat lookups = %d, want 1", got)
	}
	if got := calls[kb.KindProject+"\x00proj-shared"]; got != 1 {
		t.Fatalf("shared project lookups = %d, want 1", got)
	}
	if got := memo.Len(); got != 2 {
		t.Fatalf("cached linked-entity decisions = %d, want 2", got)
	}
	if len(entries[0].Sources) != 2 || entries[0].Freshness == nil || len(entries[0].Freshness.Evidence) != 2 {
		t.Fatal("ScrubEntryEvidence mutated the unfiltered source entries")
	}
}

func TestHideForGrantCachesStoreResolution(t *testing.T) {
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &kb.Engine{Store: st}
	if err := st.PutItem(&kb.Item{Kind: kb.KindDoc, ID: "doc-health", Title: "Health", Sensitive: true, Category: "health"}); err != nil {
		t.Fatal(err)
	}
	cg := &countingGrant{}
	h := &grantHider{e: e, grant: cg}
	for i := 0; i < 5; i++ {
		if !h.hidden(kb.KindDoc, "doc-health") {
			t.Fatal("sensitive document visible without a grant")
		}
	}
	if cg.hides != 1 {
		t.Fatalf("grant decisions for repeated hidden lookups = %d, want 1", cg.hides)
	}
}
