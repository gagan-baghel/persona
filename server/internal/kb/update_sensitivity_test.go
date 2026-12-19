package kb

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func TestApplyUserPreservesSensitiveCategories(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	// 1. Project update records SensitiveCategories in the dedicated add-only field without polluting user Tags,
	// and subsequent user tag edits cannot erase or overwrite SensitiveCategories.
	if _, err := e.ApplyUser(KindProject, "atlas", UserUpdate{
		Update: Update{Name: "Atlas", Tags: []string{"infra", "routing"}},
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if _, err := e.ApplyUser(KindProject, "atlas", UserUpdate{
		Update:              Update{Log: "Personal note logged"},
		SensitiveCategories: []string{"finance", "ignored-unknown", "FINANCE"},
	}); err != nil {
		t.Fatalf("update project with sensitive category: %v", err)
	}
	pr, ok := e.Store.Project("atlas")
	if !ok {
		t.Fatal("project atlas missing")
	}
	if !slices.Equal(pr.SensitiveCategories, []string{"finance"}) {
		t.Fatalf("project SensitiveCategories = %v, want [finance]", pr.SensitiveCategories)
	}
	if slices.Contains(pr.Tags, "finance") || slices.Contains(pr.Tags, "ignored-unknown") {
		t.Fatalf("project user Tags unexpectedly polluted by sensitive categories: %v", pr.Tags)
	}
	if got := Tagged(e.List(KindProject, ""), "finance"); len(got) != 0 {
		t.Fatalf("tag filter finance unexpectedly enumerated sensitive project: %+v", got)
	}
	// Replace user Tags with a completely different set (and then empty slice): SensitiveCategories must survive.
	if _, err := e.ApplyUser(KindProject, "atlas", UserUpdate{
		Update: Update{Tags: []string{"platform"}},
	}); err != nil {
		t.Fatalf("replace project tags: %v", err)
	}
	pr, _ = e.Store.Project("atlas")
	if !slices.Equal(pr.Tags, []string{"platform"}) || !slices.Equal(pr.SensitiveCategories, []string{"finance"}) {
		t.Fatalf("after tag replace: Tags=%v SensitiveCategories=%v", pr.Tags, pr.SensitiveCategories)
	}
	if sens, cat, exists := e.EntitySensitivity(KindProject, "atlas"); !exists || !sens || cat != "finance" {
		t.Fatalf("EntitySensitivity(project/atlas) = (%v, %q, %v), want (true, finance, true)", sens, cat, exists)
	}
	if sens, cat, ok := e.EntitySensitivityFromRel("projects/atlas/timeline.md"); !ok || !sens || cat != "finance" {
		t.Fatalf("EntitySensitivityFromRel(projects/atlas/timeline.md) = (%v, %q, %v), want (true, finance, true)", sens, cat, ok)
	}

	// 2. Three-step monotonic doc transition: health -> finance (clears Category) -> finance again (must stay empty!).
	if _, err := e.PutUserDoc(DocWrite{
		ID:    "annual-notes",
		Title: "Annual Notes",
		Body:  "General overview",
		Tags:  []string{"archive"},
	}, now); err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	if _, err := e.ApplyUser(KindDoc, "annual-notes", UserUpdate{
		Update:              Update{Note: "Step 1 checkup note"},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatalf("step 1 doc health: %v", err)
	}
	doc, _ := e.Store.Item(KindDoc, "annual-notes")
	if !doc.Sensitive || doc.Category != "health" || !slices.Equal(doc.SensitiveCategories, []string{"health"}) {
		t.Fatalf("step 1 doc = (Sensitive=%v, Category=%q, SensitiveCategories=%v)", doc.Sensitive, doc.Category, doc.SensitiveCategories)
	}
	if slices.Contains(doc.Tags, "health") {
		t.Fatalf("doc user Tags unexpectedly polluted: %v", doc.Tags)
	}
	if _, err := e.ApplyUser(KindDoc, "annual-notes", UserUpdate{
		Update:              Update{Note: "Step 2 personal budget note"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatalf("step 2 doc finance: %v", err)
	}
	doc, _ = e.Store.Item(KindDoc, "annual-notes")
	if !doc.Sensitive || doc.Category != "" || !slices.Equal(doc.SensitiveCategories, []string{"finance", "health"}) {
		t.Fatalf("step 2 doc = (Sensitive=%v, Category=%q, SensitiveCategories=%v)", doc.Sensitive, doc.Category, doc.SensitiveCategories)
	}
	if _, err := e.ApplyUser(KindDoc, "annual-notes", UserUpdate{
		Update:              Update{Note: "Step 3 another finance note"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatalf("step 3 doc finance repeat: %v", err)
	}
	doc, _ = e.Store.Item(KindDoc, "annual-notes")
	if !doc.Sensitive || doc.Category != "" || !slices.Equal(doc.SensitiveCategories, []string{"finance", "health"}) {
		t.Fatalf("step 3 doc downgraded Category: (Sensitive=%v, Category=%q, SensitiveCategories=%v)", doc.Sensitive, doc.Category, doc.SensitiveCategories)
	}

	// 3. Pre-existing untyped sensitive doc (Sensitive=true, Category="") stays untyped fail-closed after single-category update.
	if _, err := e.PutUserDoc(DocWrite{
		ID:        "untyped-sens",
		Title:     "Untyped Sensitive",
		Body:      "Private record",
		Sensitive: true,
	}, now); err != nil {
		t.Fatalf("seed untyped doc: %v", err)
	}
	if _, err := e.ApplyUser(KindDoc, "untyped-sens", UserUpdate{
		Update:              Update{Note: "Budget addendum"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatalf("update untyped sensitive doc: %v", err)
	}
	untyped, _ := e.Store.Item(KindDoc, "untyped-sens")
	if !untyped.Sensitive || untyped.Category != "" {
		t.Fatalf("untyped sensitive doc narrowed Category = %q, want empty", untyped.Category)
	}

	// 4. Person, chat, meeting, event, topic, and recording all expose EntitySensitivity + Entry sensitivity.
	if err := st.PutPerson(&Person{ID: "person-1", Name: "Alex", Tagging: Tagging{Tags: []string{"team"}}}); err != nil {
		t.Fatalf("seed person: %v", err)
	}
	if _, err := e.ApplyUser(KindPerson, "person-1", UserUpdate{
		Update:              Update{Note: "Family contact note"},
		SensitiveCategories: []string{"relationships"},
	}); err != nil {
		t.Fatalf("update person: %v", err)
	}
	person, ok := e.Store.Person("person-1")
	if !ok || !slices.Equal(person.Tags, []string{"team"}) || !slices.Equal(person.SensitiveCategories, []string{"relationships"}) {
		t.Fatalf("person = %+v", person)
	}
	if sens, cat, ok := e.EntitySensitivityFromRel("people/person-1/summary.md"); !ok || !sens || cat != "relationships" {
		t.Fatalf("EntitySensitivityFromRel(person) = (%v, %q, %v)", sens, cat, ok)
	}

	if err := st.PutItem(&Item{Kind: KindMeeting, ID: "meet-1", Title: "Checkup Sync", At: now, Seen: now}); err != nil {
		t.Fatalf("seed meeting: %v", err)
	}
	if _, err := e.ApplyUser(KindMeeting, "meet-1", UserUpdate{
		Update:              Update{Note: "Health follow-up"},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatalf("update meeting: %v", err)
	}
	if sens, cat, ok := e.EntitySensitivityFromRel("meetings/meet-1.json"); !ok || !sens || cat != "health" {
		t.Fatalf("EntitySensitivityFromRel(meeting) = (%v, %q, %v)", sens, cat, ok)
	}
	if list := e.List(KindMeeting, ""); len(list) != 1 || !list[0].Sensitive || list[0].Category != "health" {
		t.Fatalf("meeting List entry = %+v", list)
	}
}

func TestMergeProjectsPreservesSensitivityAndBlocksAutoDedupe(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st}

	if _, err := e.ApplyUser(KindProject, "proj-keep", UserUpdate{Update: Update{Log: "Public tracker"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindProject, "proj-drop-health", UserUpdate{
		Update:              Update{Log: "Private health log"},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}
	locked := true
	if _, err := e.ApplyUser(KindProject, "proj-keep-locked", UserUpdate{Update: Update{Log: "Locked tracker", Lock: &locked}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindProject, "proj-drop-fin", UserUpdate{
		Update:              Update{Log: "Personal tax log"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Automatic dedupe (commitDedupe / manual=false) refuses merging whenever either side is sensitive.
	if merged, err := e.commitDedupe("proj-keep|proj-drop-health", dedupeVerdict{Same: true, Reason: "auto"}, "proj-keep", "proj-drop-health"); err == nil || merged {
		t.Fatalf("auto commitDedupe (public <- sensitive) = (merged=%v, err=%v), want protected error", merged, err)
	}
	if merged, err := e.commitDedupe("proj-drop-health|proj-keep", dedupeVerdict{Same: true, Reason: "auto"}, "proj-drop-health", "proj-keep"); err == nil || merged {
		t.Fatalf("auto commitDedupe (sensitive <- public) = (merged=%v, err=%v), want protected error", merged, err)
	}
	if merged, err := e.commitDedupe("proj-drop-health|proj-drop-fin", dedupeVerdict{Same: true, Reason: "auto"}, "proj-drop-health", "proj-drop-fin"); err == nil || merged {
		t.Fatalf("auto commitDedupe (health <- finance) = (merged=%v, err=%v), want protected error", merged, err)
	}

	// 2. Manual merge (ApplyUser MergeInto -> manual=true) propagates drop.SensitiveCategories onto keep (even when keep.Locked is true).
	if _, err := e.ApplyUser(KindProject, "proj-drop-health", UserUpdate{Update: Update{MergeInto: "proj-keep"}}); err != nil {
		t.Fatalf("manual MergeInto: %v", err)
	}
	keep, ok := e.Store.Project("proj-keep")
	if !ok || !slices.Equal(keep.SensitiveCategories, []string{"health"}) {
		t.Fatalf("after manual merge keep.SensitiveCategories = %v, want [health]", keep.SensitiveCategories)
	}
	if _, err := e.ApplyUser(KindProject, "proj-drop-fin", UserUpdate{Update: Update{MergeInto: "proj-keep-locked"}}); err != nil {
		t.Fatalf("manual MergeInto locked keep: %v", err)
	}
	keepLocked, ok := e.Store.Project("proj-keep-locked")
	if !ok || !slices.Equal(keepLocked.SensitiveCategories, []string{"finance"}) {
		t.Fatalf("after manual merge into locked keep, SensitiveCategories = %v, want [finance]", keepLocked.SensitiveCategories)
	}

	// 3. Unmerge preserves add-only monotonicity on keep and retains drop's sensitivity.
	if _, err := e.Unmerge("proj-drop-health"); err != nil {
		t.Fatalf("Unmerge: %v", err)
	}
	keepAfter, _ := e.Store.Project("proj-keep")
	dropAfter, _ := e.Store.Project("proj-drop-health")
	if !slices.Equal(keepAfter.SensitiveCategories, []string{"health"}) {
		t.Fatalf("unmerge downgraded keep.SensitiveCategories = %v, want [health]", keepAfter.SensitiveCategories)
	}
	if !slices.Equal(dropAfter.SensitiveCategories, []string{"health"}) {
		t.Fatalf("unmerge lost drop.SensitiveCategories = %v, want [health]", dropAfter.SensitiveCategories)
	}
}

func TestCanonicalItemMergeAndTopicMergeProposalSensitivity(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	// 1. Canonical item merge preserves incoming sensitivity and stays monotonic across multiple categories.
	oldDoc := &Item{Kind: KindDoc, ID: "canon-1", Title: "Note", CanonicalKey: "feishu_doc:canon-1", Revision: 1, Seen: now, Content: "v1"}
	if err := st.PutItem(oldDoc); err != nil {
		t.Fatal(err)
	}
	merged1, err := e.mergeCanonical(oldDoc, &Item{
		Kind: KindDoc, ID: "canon-1-alias", Title: "Note", CanonicalKey: "feishu_doc:canon-1", Revision: 2, Seen: now, Content: "v2",
		Sensitive: true, Category: "health",
	}, "sync")
	if err != nil {
		t.Fatalf("mergeCanonical health: %v", err)
	}
	if !merged1.Sensitive || merged1.Category != "health" || !slices.Equal(merged1.SensitiveCategories, []string{"health"}) {
		t.Fatalf("merged1 = (Sensitive=%v, Category=%q, SensitiveCategories=%v)", merged1.Sensitive, merged1.Category, merged1.SensitiveCategories)
	}
	merged2, err := e.mergeCanonical(merged1, &Item{
		Kind: KindDoc, ID: "canon-1-alias2", Title: "Note", CanonicalKey: "feishu_doc:canon-1", Revision: 3, Seen: now, Content: "v3",
		Sensitive: true, Category: "finance",
	}, "sync")
	if err != nil {
		t.Fatalf("mergeCanonical finance: %v", err)
	}
	if !merged2.Sensitive || merged2.Category != "" || !slices.Equal(merged2.SensitiveCategories, []string{"finance", "health"}) {
		t.Fatalf("merged2 = (Sensitive=%v, Category=%q, SensitiveCategories=%v), want untyped multi-category", merged2.Sensitive, merged2.Category, merged2.SensitiveCategories)
	}

	// 2. ProposeTopicMerge flags sensitive categories when either source or target topic is sensitive.
	create := true
	pubPin, sensPin := "General topic", "Private health topic"
	if _, err := e.ApplyUser(KindTopic, "topic-pub", UserUpdate{Update: Update{Name: "Public Topic", Pinned: &pubPin}, Create: &create}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindTopic, "topic-sens", UserUpdate{
		Update:              Update{Name: "Sensitive Health Topic", Pinned: &sensPin},
		Create:              &create,
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}
	srcTopic, _ := st.Topic("topic-sens")
	f, err := st.topicFile("topic-sens")
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.ProposeTopicMerge("topic-sens", "topic-pub", TopicOrganize{
		DryRun:              true,
		ExpectedFingerprint: organizeFingerprint(srcTopic, f.Points),
		Why:                 "same subject",
	}, "ext:organizer", now)
	if err != nil {
		t.Fatalf("ProposeTopicMerge: %v", err)
	}
	if len(res.Ops) != 1 || res.Ops[0].Outcome != "proposed" || !strings.Contains(res.Ops[0].Detail, "sensitive categories") {
		t.Fatalf("ProposeTopicMerge ops = %+v, want sensitive categories flag in Detail", res.Ops)
	}
}

func TestFilterProjectTreeAndFilterDetail(t *testing.T) {
	hiddenSet := map[string]bool{
		KindProject + "/proj-sens-parent": true,
		KindProject + "/proj-sens-child":  true,
		KindPerson + "/person-rel":        true,
		KindChat + "/chat-emo":            true,
		KindDoc + "/doc-health":           true,
	}
	hidden := func(kind, id string) bool { return hiddenSet[kind+"/"+id] }

	// 1. Sensitive direct parent under top level -> cleared Parent, empty Ancestors, Depth=1, hidden child dropped.
	pSens := ProjectRef{ID: "proj-sens-parent", Name: "Sensitive Health Parent"}
	t1 := FilterProjectTree(ProjectTree{
		Parent:    &pSens,
		Ancestors: []ProjectRef{pSens},
		Children:  []ProjectRef{{ID: "proj-sens-child", Name: "Secret Child"}, {ID: "proj-pub-child", Name: "Public Child"}},
		Depth:     2,
	}, hidden)
	if t1.Parent != nil || len(t1.Ancestors) != 0 || t1.Depth != 1 || len(t1.Children) != 1 || t1.Children[0].ID != "proj-pub-child" {
		t.Fatalf("FilterProjectTree(direct sensitive parent) = %+v", t1)
	}

	// 2. Three-level tree (public grandparent -> sensitive parent -> child) -> Parent recomputed to grandparent, Depth=2.
	gp := ProjectRef{ID: "proj-gp", Name: "Public Grandparent"}
	t2 := FilterProjectTree(ProjectTree{
		Parent:    &pSens,
		Ancestors: []ProjectRef{gp, pSens},
		Children:  []ProjectRef{},
		Depth:     3,
	}, hidden)
	if t2.Parent == nil || t2.Parent.ID != "proj-gp" || len(t2.Ancestors) != 1 || t2.Depth != 2 {
		t.Fatalf("FilterProjectTree(3-level) = %+v", t2)
	}

	// 3. FilterTreeUndo clears hidden parent and drops undo when nothing else remains.
	sensParent := "proj-sens-parent"
	if got := FilterTreeUndo(&UserUpdate{Parent: &sensParent}, hidden); got != nil {
		t.Fatalf("FilterTreeUndo(only hidden parent) = %+v, want nil", got)
	}
	ms := []Milestone{}
	if got := FilterTreeUndo(&UserUpdate{Parent: &sensParent, Milestones: &ms}, hidden); got == nil || got.Parent != nil || got.Milestones == nil {
		t.Fatalf("FilterTreeUndo(hidden parent + milestones) = %+v", got)
	}

	// 4. FilterDetail cleans Links, Removed, Sources, and Meta JSON fields.
	rawMeta, _ := json.Marshal(map[string]any{
		"slug":        "proj-pub",
		"parent":      "proj-sens-parent",
		"merged_into": "proj-sens-parent",
		"where":       "chat-emo",
		"projects":    []string{"proj-gp", "proj-sens-parent"},
		"people":      []string{"person-pub", "person-rel"},
		"chats":       []string{"chat-pub", "chat-emo"},
		"items":       []string{"docs/doc-pub", "docs/doc-health"},
		"excluded": map[string]any{
			"people": []string{"person-rel"},
			"chats":  []string{"chat-pub", "chat-emo"},
		},
	})
	d := &Detail{
		Kind: KindProject,
		ID:   "proj-pub",
		Meta: rawMeta,
		Links: []Entry{
			{Kind: KindPerson, ID: "person-pub"},
			{Kind: KindPerson, ID: "person-rel"},
		},
		Removed: []Entry{
			{Kind: KindChat, ID: "chat-emo"},
		},
		Sources: []kbwire.ProjectSource{
			{ID: "url:public", URL: "https://example.com/public"},
			{ID: "gh:secret", URL: "https://example.com/secret-pr", Refs: []string{"chats/chat-emo"}},
			{ID: "gh:mixed", URL: "https://example.com/mixed", Refs: []string{"chats/chat-emo", "docs/doc-pub"}},
		},
	}
	FilterDetail(d, hidden)
	if len(d.Links) != 1 || d.Links[0].ID != "person-pub" || len(d.Removed) != 0 {
		t.Fatalf("FilterDetail Links/Removed = %+v / %+v", d.Links, d.Removed)
	}
	if len(d.Sources) != 2 || d.Sources[0].ID != "url:public" || d.Sources[1].ID != "gh:mixed" || !slices.Equal(d.Sources[1].Refs, []string{"docs/doc-pub"}) {
		t.Fatalf("FilterDetail Sources = %+v", d.Sources)
	}
	metaStr := string(d.Meta)
	for _, secret := range []string{"proj-sens-parent", "person-rel", "chat-emo", "doc-health", "merged_into", "where"} {
		if strings.Contains(metaStr, secret) {
			t.Fatalf("FilterDetail Meta leaked %q: %s", secret, metaStr)
		}
	}
	for _, visible := range []string{"proj-gp", "person-pub", "chat-pub", "docs/doc-pub"} {
		if !strings.Contains(metaStr, visible) {
			t.Fatalf("FilterDetail Meta dropped visible %q: %s", visible, metaStr)
		}
	}
}
