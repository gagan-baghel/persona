package taskapp

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

const taskLinkTestBase = "https://github.com/example/project"

type taskLinkFixture struct {
	id       string
	inputs   InboxTaskLinkInputs
	excluded bool
}

func taskLinkGitHub(id, kind, number string) *taskLinkFixture {
	return &taskLinkFixture{id: id, inputs: NewInboxTaskLinkInputs("github", "A comment", "", "",
		taskLinkTestBase+"/"+kind+"/"+number, "example/project#"+number,
		[]connectorwire.Tag{{Key: "repo", Value: "example/project"}})}
}

func cachedTaskLinkCloses(cache *InboxTaskLinkCache, items []*taskLinkFixture) map[string][]uint64 {
	closes := map[string][]uint64{}
	for _, it := range items {
		if !it.excluded && strings.Contains(it.inputs.fields.url, "/pull/") {
			cache.Lookup(it.id, it.inputs).AddClosingIssues(closes)
		}
	}
	return closes
}

// The uncached pass derives every ref again.
func uncachedTaskLinkCloses(items []*taskLinkFixture) map[string][]uint64 {
	closes := map[string][]uint64{}
	for _, it := range items {
		f := it.inputs.fields
		pr := InboxItemNumber(f.source, f.thread)
		if pr == 0 || it.excluded || !strings.Contains(f.url, "/pull/") {
			continue
		}
		repo, _ := ResolveInboxScope(f.source, f.thread, func(visit func(key, value string)) {
			for _, tag := range it.inputs.tags {
				visit(tag.Key, tag.Value)
			}
		})
		for _, ref := range ExtractClosingIssues(repo, pr, f.title+"\n"+f.preview+"\n"+f.context) {
			if !slices.Contains(closes[ref], pr) {
				closes[ref] = append(closes[ref], pr)
			}
		}
	}
	return closes
}

func TestInboxTaskLinkCacheMatchesUncached(t *testing.T) {
	long := strings.Repeat("Background for the report. ", 160)
	pr := taskLinkGitHub("pull", "pull", "40")
	pr.inputs.fields.title, pr.inputs.fields.preview = "Closes", "#7"
	pr.inputs.fields.context = long + "Fixes #8. Fixes #7. Closes #40. Closes example/other#9. See example/project#12."
	duplicate := taskLinkGitHub("duplicate", "pull", "40")
	duplicate.inputs.fields.context = "Fixes #7."
	excluded := taskLinkGitHub("excluded", "pull", "41")
	excluded.inputs.fields.context, excluded.excluded = "Fixes #9.", true
	issue := taskLinkGitHub("issue", "issues", "7")
	issue.inputs.fields.context = "Closes #11."
	unmatched := taskLinkGitHub("unmatched", "issues", "9")
	mail := &taskLinkFixture{id: "mail", inputs: NewInboxTaskLinkInputs("mail", "", "", long+"See "+taskLinkTestBase+"/issues/12.", "", "", nil)}
	chat := &taskLinkFixture{id: "chat", inputs: NewInboxTaskLinkInputs("larkcli", "", "", "", taskLinkTestBase+"/pull/40", "", nil)}
	items := []*taskLinkFixture{pr, duplicate, excluded, issue, unmatched, mail, chat}
	wants := []string{"closing-pr", "closing-pr", "excluded-pr", "closing-pr", "", "prose", "closing-pr"}
	idx := NewInboxTaskIndex()
	idx.Add(NewMatchTask("closing-pr", taskLinkTestBase+"/pull/40", nil, "", "", nil), nil)
	idx.Add(NewMatchTask("excluded-pr", taskLinkTestBase+"/pull/41", nil, "", "", nil), nil)
	idx.Add(NewMatchTask("prose", "", nil, "", "Follow example/project#12", nil), nil)
	wantCloses := map[string][]uint64{"github.com/example/project#7": {40}, "github.com/example/project#8": {40}}
	uncached := uncachedTaskLinkCloses(items)
	if !reflect.DeepEqual(uncached, wantCloses) {
		t.Fatalf("uncached closes = %v, want %v", uncached, wantCloses)
	}
	var cache InboxTaskLinkCache
	for round := range 2 {
		closes := cachedTaskLinkCloses(&cache, items)
		if !reflect.DeepEqual(closes, uncached) {
			t.Fatalf("round %d closes = %v, want %v", round, closes, uncached)
		}
		for i, it := range items {
			if got := idx.Match(it.inputs.MatchItem(), uncached); got != wants[i] {
				t.Fatalf("uncached match for %s = %q, want %q", it.id, got, wants[i])
			}
			if got := idx.Match(cache.Lookup(it.id, it.inputs).MatchItem(), closes); got != wants[i] {
				t.Errorf("round %d match for %s = %q, want %q", round, it.id, got, wants[i])
			}
		}
	}
}

func TestInboxTaskLinkCacheClosingVisibilityChanges(t *testing.T) {
	pr := taskLinkGitHub("pull", "pull", "40")
	pr.inputs.fields.context = "Fixes #7."
	issue := taskLinkGitHub("issue", "issues", "7")
	idx := NewInboxTaskIndex()
	idx.Add(NewMatchTask("closing-pr", taskLinkTestBase+"/pull/40", nil, "", "", nil), nil)
	var cache InboxTaskLinkCache
	item := cache.Lookup(issue.id, issue.inputs).MatchItem()
	for _, step := range []struct {
		excluded bool
		want     string
	}{{true, ""}, {false, "closing-pr"}, {true, ""}} {
		pr.excluded = step.excluded
		closes := cachedTaskLinkCloses(&cache, []*taskLinkFixture{pr, issue})
		if step.excluded && len(closes) != 0 {
			t.Errorf("excluded PR contributed closing issues: %v", closes)
		}
		if got := idx.Match(item, closes); got != step.want {
			t.Errorf("excluded=%t: match = %q, want %q", step.excluded, got, step.want)
		}
	}
}

func TestInboxTaskLinkCacheInvalidatesText(t *testing.T) {
	idx := NewInboxTaskIndex()
	idx.Add(NewMatchTask("first", "", nil, "", "Follow example/project#7", nil), nil)
	idx.Add(NewMatchTask("second", "", nil, "", "Follow example/project#8", nil), nil)
	for _, field := range []struct {
		name string
		get  func(*inboxTaskLinkFields) *string
	}{
		{"Title", func(f *inboxTaskLinkFields) *string { return &f.title }},
		{"Preview", func(f *inboxTaskLinkFields) *string { return &f.preview }},
		{"Context", func(f *inboxTaskLinkFields) *string { return &f.context }},
	} {
		t.Run(field.name, func(t *testing.T) {
			pr := taskLinkGitHub("pull", "pull", "40")
			mail := &taskLinkFixture{id: "mail", inputs: NewInboxTaskLinkInputs("mail", "", "", "", "", "", nil)}
			var cache InboxTaskLinkCache
			padding := strings.Repeat("Background. ", 160)
			for _, tc := range []struct{ number, want string }{{"7", "first"}, {"8", "second"}} {
				content := padding + "Fixes " + taskLinkTestBase + "/issues/" + tc.number
				*field.get(&pr.inputs.fields), *field.get(&mail.inputs.fields) = content, content
				closes := cachedTaskLinkCloses(&cache, []*taskLinkFixture{pr, mail})
				want := map[string][]uint64{"github.com/example/project#" + tc.number: {40}}
				if !reflect.DeepEqual(closes, want) {
					t.Errorf("closes = %v, want %v", closes, want)
				}
				if got := idx.Match(cache.Lookup(mail.id, mail.inputs).MatchItem(), closes); got != tc.want {
					t.Errorf("match = %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestInboxTaskLinkCacheInvalidatesConnector(t *testing.T) {
	pr := taskLinkGitHub("pull", "pull", "40")
	pr.inputs.fields.context = "Fixes #7. Fixes #40."
	issue := taskLinkGitHub("issue", "issues", "7")
	issue.inputs.fields.url = ""
	items := []*taskLinkFixture{pr, issue}
	idx := NewInboxTaskIndex()
	idx.Add(NewMatchTask("project", taskLinkTestBase+"/pull/40", nil, "", "", nil), nil)
	idx.Add(NewMatchTask("other", "https://github.com/example/other/pull/40", nil, "", "", nil), nil)
	idx.Add(NewMatchTask("issue", "", nil, "", taskLinkTestBase+"/issues/8", nil), nil)
	var cache InboxTaskLinkCache
	check := func(wantCloses map[string][]uint64, wantIssue, wantPR string) {
		t.Helper()
		closes := cachedTaskLinkCloses(&cache, items)
		if !reflect.DeepEqual(closes, wantCloses) {
			t.Errorf("closes = %v, want %v", closes, wantCloses)
		}
		if got := idx.Match(cache.Lookup(issue.id, issue.inputs).MatchItem(), closes); got != wantIssue {
			t.Errorf("issue match = %q, want %q", got, wantIssue)
		}
		if got := idx.Match(cache.Lookup(pr.id, pr.inputs).MatchItem(), closes); got != wantPR {
			t.Errorf("PR item match = %q, want %q", got, wantPR)
		}
	}
	check(map[string][]uint64{"github.com/example/project#7": {40}}, "project", "project")
	pr.inputs.tags[0].Value, issue.inputs.tags[0].Value = "example/other", "example/other"
	check(map[string][]uint64{"github.com/example/other#7": {40}}, "other", "project")
	pr.inputs.fields.thread = "example/project#7"
	check(map[string][]uint64{"github.com/example/other#40": {7}}, "", "project")
	pr.inputs.fields.url = taskLinkTestBase + "/issues/8"
	check(map[string][]uint64{}, "", "issue")
}

func TestInboxTaskLinkCacheDerivesFromSavedInputs(t *testing.T) {
	pr := taskLinkGitHub("pull", "pull", "40")
	pr.inputs.tags[0].Value = "example/tagged"
	pr.inputs.fields.context = "Fixes #7."
	var cache InboxTaskLinkCache
	entry := cache.Lookup(pr.id, pr.inputs)
	// Change the caller's data before the entry first parses match or closing refs.
	pr.inputs.tags[0].Value = "example/other"
	pr.inputs.fields.thread = "example/other#41"
	pr.inputs.fields.url = "https://github.com/example/other/pull/41"
	pr.inputs.fields.context = "Fixes #8."
	if repo, number := entry.Scope(); repo != "example/tagged" || number != 40 {
		t.Errorf("saved scope = (%q, %d), want example/tagged#40", repo, number)
	}
	match := entry.MatchItem()
	if !slices.Equal(match.prs, []string{"github.com/example/project#40"}) || match.thread != "github.com/example/tagged#40" {
		t.Errorf("match derived from saved inputs = %+v", match)
	}
	if got := entry.closingIssues(); !slices.Equal(got, []string{"github.com/example/tagged#7"}) {
		t.Errorf("closes derived from saved inputs = %v, want example/tagged#7", got)
	}
	if got := entry.inputs.tags[0].Value; got != "example/tagged" {
		t.Errorf("saved tag = %q, want example/tagged", got)
	}
}

func TestInboxTaskLinkCacheRefreshesEqualText(t *testing.T) {
	pr := taskLinkGitHub("pull", "pull", "40")
	pr.inputs.fields.context = strings.Repeat("Background. ", 160) + "Fixes #7."
	var cache InboxTaskLinkCache
	entry := cache.Lookup(pr.id, pr.inputs)
	pr.inputs.fields.context = strings.Clone(pr.inputs.fields.context)
	if got := cache.Lookup(pr.id, pr.inputs); got != entry {
		t.Fatal("equal text in a new string should reuse the cached entry")
	}
	if unsafe.StringData(entry.inputs.fields.context) != unsafe.StringData(pr.inputs.fields.context) {
		t.Error("the entry kept the previous text buffer")
	}
	pr.inputs.tags[0].Value = "example/other"
	if got := cache.Lookup(pr.id, pr.inputs); got == entry {
		t.Error("a hit should retain the owned tag copy")
	}
}

func TestInboxTaskLinkCacheWarmHitAllocations(t *testing.T) {
	padding := strings.Repeat("Background. ", 160)
	pr := taskLinkGitHub("pull", "pull", "40")
	pr.inputs.fields.context = padding + "Fixes #7."
	mail := NewInboxTaskLinkInputs("mail", "", "", padding+"See "+taskLinkTestBase+"/issues/7.", "", "", nil)
	var cache InboxTaskLinkCache
	cache.Lookup("mail", mail).MatchItem()
	cache.Lookup(pr.id, pr.inputs).closingIssues()
	if got := testing.AllocsPerRun(100, func() {
		if len(cache.Lookup("mail", mail).MatchItem().refs) == 0 ||
			len(cache.Lookup(pr.id, pr.inputs).closingIssues()) == 0 {
			t.Fatal("warm lookup lost refs")
		}
	}); got != 0 {
		t.Errorf("warm lookup plus ref access allocated %v times, want 0", got)
	}
}

func TestInboxTaskLinkCachePrunesDeletedItems(t *testing.T) {
	var cache InboxTaskLinkCache
	removed, kept := taskLinkGitHub("removed", "pull", "40"), taskLinkGitHub("kept", "issues", "7")
	oldRemoved, oldKept := cache.Lookup(removed.id, removed.inputs), cache.Lookup(kept.id, kept.inputs)
	cache.Prune(func(id string) bool { return id == kept.id })
	if cache.entries[removed.id] != nil || cache.Lookup(kept.id, kept.inputs) != oldKept {
		t.Fatal("the pass should evict the deleted item and reuse the surviving entry")
	}
	if got := cache.Lookup(removed.id, removed.inputs); got == oldRemoved {
		t.Error("a reinserted item should get a new entry")
	}
}

func BenchmarkInboxTaskLinkPass(b *testing.B) {
	const taskCount, itemCount = 200, 2000
	padding := strings.Repeat("Background for the report. ", 160)
	items := make([]*taskLinkFixture, 0, itemCount)
	for i := range itemCount {
		num := strconv.Itoa(i + 1)
		id := "item-" + num
		issue := strconv.Itoa(itemCount + i + 1)
		if i%4 == 0 {
			pr := taskLinkGitHub(id, "pull", num)
			pr.inputs.fields.context = padding + "Fixes #" + issue + "."
			items = append(items, pr)
		} else {
			inputs := NewInboxTaskLinkInputs("mail", "", "", padding+"See "+taskLinkTestBase+"/issues/"+issue+".", "", "", nil)
			items = append(items, &taskLinkFixture{id: id, inputs: inputs})
		}
	}
	idx := NewInboxTaskIndex()
	for i := range taskCount {
		num := strconv.Itoa(i + 1)
		idx.Add(NewMatchTask("task-"+num, taskLinkTestBase+"/pull/"+num, nil, "",
			"Follow "+taskLinkTestBase+"/issues/"+strconv.Itoa(itemCount+i+1), nil), nil)
	}

	// Match every fixture. The Inbox pass only matches open items that have no task link.
	benchmark := func(b *testing.B, pass func() int) {
		b.Helper()
		if got := pass(); got != taskCount {
			b.Fatalf("got %d matches, want %d", got, taskCount)
		}
		b.ReportAllocs()
		for b.Loop() {
			if got := pass(); got != taskCount {
				b.Fatalf("got %d matches, want %d", got, taskCount)
			}
		}
	}
	b.Run("uncached", func(b *testing.B) {
		benchmark(b, func() int {
			closes := uncachedTaskLinkCloses(items)
			matches := 0
			for _, it := range items {
				if idx.Match(it.inputs.MatchItem(), closes) != "" {
					matches++
				}
			}
			return matches
		})
	})
	b.Run("warm_cache", func(b *testing.B) {
		var cache InboxTaskLinkCache
		benchmark(b, func() int {
			closes := cachedTaskLinkCloses(&cache, items)
			matches := 0
			for _, it := range items {
				if idx.Match(cache.Lookup(it.id, it.inputs).MatchItem(), closes) != "" {
					matches++
				}
			}
			return matches
		})
	})
}
