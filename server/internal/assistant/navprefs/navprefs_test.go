package navprefs_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/navprefs"
)

// KeepSections on its own: where the cards of a list that names no section go among the stored sections.
func TestKeepSections(t *testing.T) {
	card := func(id string) navprefs.OverviewPlace { return navprefs.OverviewPlace{Extension: "example", ID: id} }
	section := func(id string) navprefs.OverviewPlace { return navprefs.OverviewPlace{Section: id} }
	show := func(l []navprefs.OverviewPlace) string {
		var out []string
		for _, c := range l {
			out = append(out, c.Section+c.ID)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		stored, list []navprefs.OverviewPlace
		want         string
	}{
		{nil, []navprefs.OverviewPlace{card("a")}, "a"},
		{[]navprefs.OverviewPlace{card("a"), card("b")}, []navprefs.OverviewPlace{card("b"), card("a")}, "b a"},
		{[]navprefs.OverviewPlace{section("s"), card("a"), section("t"), card("b")}, []navprefs.OverviewPlace{card("b"), card("a"), card("c")}, "s b t a c"},
		{[]navprefs.OverviewPlace{section("s"), section("t")}, []navprefs.OverviewPlace{card("a")}, "s t a"},
		{[]navprefs.OverviewPlace{card("a"), section("s"), card("b")}, []navprefs.OverviewPlace{card("c")}, "c s"},
		{[]navprefs.OverviewPlace{section("s")}, nil, ""},
		{[]navprefs.OverviewPlace{section("s"), card("a")}, []navprefs.OverviewPlace{section("t"), card("a")}, "t a"},
	} {
		if got := show(navprefs.KeepSections(c.stored, c.list)); got != c.want {
			t.Errorf("navprefs.KeepSections(%s, %s) = %q, want %q", show(c.stored), show(c.list), got, c.want)
		}
	}
}

// CheckTabs (#24479): page keys as the start page's, each once, at most TabsMost; an empty list is every pin taken off
// and is kept as such by the route, so it passes here too.
func TestCheckTabs(t *testing.T) {
	for _, ok := range [][]string{nil, {}, {"inbox"}, {"inbox", "p:example-today/today", "todos"}} {
		if err := navprefs.CheckTabs(ok); err != nil {
			t.Errorf("CheckTabs(%v): %v, want no error", ok, err)
		}
	}
	tooMany := make([]string, 0, navprefs.TabsMost+1)
	for i := range navprefs.TabsMost + 1 {
		tooMany = append(tooMany, fmt.Sprintf("page%d", i))
	}
	for _, bad := range [][]string{{""}, {"Not A Key"}, {"../settings"}, {"p:only-extension"}, {"inbox", "inbox"}, tooMany} {
		if err := navprefs.CheckTabs(bad); err == nil {
			t.Errorf("CheckTabs(%.40v): no error, want one", bad)
		}
	}
}

// Pages.Check and CheckOverview (#9071, #9745): the shapes the apps write. The route's own refusal is
// `TestNavigationSidebarPages` and `TestNavigationOverview`.
func TestPagesCheck(t *testing.T) {
	long := strings.Repeat("长", 41)
	for _, bad := range []navprefs.Pages{
		{Order: []string{""}},
		{Order: []string{"Not A Key"}},
		{Groups: []navprefs.Group{{ID: "work"}, {ID: "work"}}},
		{Groups: []navprefs.Group{{ID: "u:x1"}}},
		{Groups: []navprefs.Group{{ID: "Work Bench", Title: "x"}}},
		{Groups: []navprefs.Group{{ID: "u:x1", Title: long}}},
		{Removed: []string{"u:x1"}},
		{Assign: map[string]string{"inbox": "Not An Id"}},
		{Order: slices.Repeat([]string{"home"}, navprefs.PagesMost+1)},
	} {
		if err := bad.Check(); err == nil {
			t.Errorf("Check(%.60v): no error, want one", bad)
		}
	}
	ok := navprefs.Pages{Order: []string{"inbox", "p:example-today/today"}, Shown: []string{"kb"}, Hidden: []string{"todos"},
		Groups: []navprefs.Group{{ID: ""}, {ID: "workbench", Title: "Work"}, {ID: "u:a1b2", Title: "生活"}},
		Assign: map[string]string{"inbox": "workbench"}, Removed: []string{"assets"}}
	if err := ok.Check(); err != nil {
		t.Errorf("Check(a whole arrangement): %v, want no error", err)
	}
}

func TestOverviewSavedPageAndLegacyReset(t *testing.T) {
	var stored navprefs.Record
	start := "home"
	stored.Apply(navprefs.Record{Start: &start})
	if stored.Overview != nil {
		t.Fatal("an unrelated edit initialized Overview")
	}
	page := navprefs.OverviewPlace{Extension: "-pages", ID: "g_0123456789abcdef", Span: "full"}
	hidden := navprefs.OverviewPlace{Section: "optional", Hidden: true}
	apply := func(list []navprefs.OverviewPlace) {
		t.Helper()
		change := navprefs.Record{Overview: &list}
		if err := change.Check(); err != nil {
			t.Fatal(err)
		}
		sent := stored.Apply(change)
		if sent.Overview == nil || !slices.Equal(*sent.Overview, *stored.Overview) {
			t.Fatal("the broadcast must carry the stored arrangement")
		}
	}
	apply([]navprefs.OverviewPlace{hidden, page})
	page.Hidden = true
	apply([]navprefs.OverviewPlace{page})
	if !slices.Equal(*stored.Overview, []navprefs.OverviewPlace{hidden, page}) {
		t.Fatalf("cards-only update lost section or page choices: %+v", *stored.Overview)
	}
	apply([]navprefs.OverviewPlace{})
	if *stored.Overview == nil || len(*stored.Overview) != 0 {
		t.Fatalf("reset must persist an explicit empty list: %+v", stored.Overview)
	}
}

func TestCheckOverviewShapes(t *testing.T) {
	card := navprefs.OverviewPlace{Extension: "example-quota", ID: "left"}
	for _, bad := range [][]navprefs.OverviewPlace{
		{{Extension: "-pages", ID: "g_123"}},
		{{Extension: "-other", ID: "g_0123456789abcdef"}},
		{{Extension: "-pages", ID: "pg_0123456789abcdef"}},
		{{Extension: "example-quota"}},
		{{Extension: "example/quota", ID: "left"}},
		{{Extension: "example-quota", ID: strings.Repeat("x", 33)}},
		{{Extension: "example-quota", ID: "left", Span: "wide"}},
		{card, {Extension: "example-quota", ID: "left", Span: "full"}},
		{{Section: "Needs You"}},
		{{Section: "needs_you", ID: "left"}},
		slices.Repeat([]navprefs.OverviewPlace{card}, navprefs.OverviewMost+1),
	} {
		if err := navprefs.CheckOverview(bad); err == nil {
			t.Errorf("CheckOverview(%.60v): no error, want one", bad)
		}
	}
	if err := navprefs.CheckOverview([]navprefs.OverviewPlace{card, {Section: "needs_you"}, {Extension: "example-today", ID: "agenda", Hidden: true, Span: "half"}}); err != nil {
		t.Errorf("CheckOverview(a whole arrangement): %v, want no error", err)
	}
}

// Record.Check and Record.Apply (#9071, #24479): a body carries at least one field and each is of its shape; applying
// one takes in only the fields it carries and says only those, so an app holding an unsent change of another keeps it.
func TestRecordCheckAndApply(t *testing.T) {
	start, tabs := "inbox", []string{"inbox"}
	if err := (navprefs.Record{}).Check(); err == nil {
		t.Error("a body of no fields: no error, want one")
	}
	bad := "Not A Key"
	for _, r := range []navprefs.Record{{Start: &bad}, {Tabs: &[]string{"inbox", "inbox"}}, {Pages: &navprefs.Pages{Order: []string{""}}}} {
		if err := r.Check(); err == nil {
			t.Errorf("Check(%v): no error, want one", r)
		}
	}
	if err := (navprefs.Record{Start: &start, Tabs: &tabs}).Check(); err != nil {
		t.Errorf("a whole body: %v, want no error", err)
	}
	kept := navprefs.Pages{Order: []string{"kb"}}
	n := navprefs.Record{Start: &start, Pages: &kept}
	changed := n.Apply(navprefs.Record{Tabs: &tabs})
	if n.Start != &start || n.Pages != &kept || n.Tabs == nil || (*n.Tabs)[0] != "inbox" {
		t.Fatalf("applying the tabs changed another field: %+v", n)
	}
	if changed.Tabs == nil || changed.Start != nil || changed.Pages != nil {
		t.Fatalf("applying the tabs says %v, want the tabs alone", changed)
	}
	sections := []navprefs.OverviewPlace{{Section: "needs_you"}, {Extension: "example", ID: "a"}}
	n.Overview = &sections
	changed = n.Apply(navprefs.Record{Overview: &[]navprefs.OverviewPlace{{Extension: "example", ID: "b"}}})
	if got := *n.Overview; len(got) != 2 || got[0].Section != "needs_you" || got[1].ID != "b" {
		t.Fatalf("a list of only cards lost the sections: %+v", got)
	}
	if changed.Overview == nil || changed.Tabs != nil {
		t.Fatalf("applying Overview says %v, want Overview alone", changed)
	}
}
