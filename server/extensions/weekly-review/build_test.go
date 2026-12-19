package weeklyreview

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestWindowAndDue(test *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	ny, _ := time.LoadLocation("America/New_York")

	end := time.Date(2026, 12, 4, 17, 0, 30, 0, shanghai)
	from, to, id, week := windowAt(end, shanghai)
	if id.String() != "2026-W49" || week != 49 || !to.Equal(time.Date(2026, 12, 4, 17, 0, 0, 0, shanghai)) ||
		!from.Equal(time.Date(2026, 11, 28, 0, 0, 0, 0, shanghai)) {
		test.Fatalf("window %v–%v %s %d", from, to, id, week)
	}

	from, _, id, _ = windowAt(time.Date(2026, 12, 7, 0, 0, 0, 0, shanghai), shanghai)
	if id.String() != "2026-W49" || !from.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, shanghai)) {
		test.Fatalf("at midnight: from %v, %s", from, id)
	}

	if _, _, id, _ := windowAt(time.Date(2027, 1, 1, 12, 0, 0, 0, shanghai), shanghai); id.String() != "2026-W53" {
		test.Fatalf("new year's day: %s", id)
	}

	from, to, _, _ = windowAt(time.Date(2026, 11, 6, 12, 0, 0, 0, ny), ny)
	if !from.Equal(time.Date(2026, 10, 31, 0, 0, 0, 0, ny)) || to.Sub(from) != 6*24*time.Hour+13*time.Hour {
		test.Fatalf("across the change: %v to %v (%v)", from, to, to.Sub(from))
	}

	for _, now := range []time.Time{
		time.Date(2026, 11, 30, 0, 0, 0, 0, shanghai),
		time.Date(2026, 12, 6, 23, 59, 0, 0, shanghai),
	} {
		if got := dueIn(now, shanghai, 5, 17*60); !got.Equal(time.Date(2026, 12, 4, 17, 0, 0, 0, shanghai)) {
			test.Fatalf("due from %v: %v", now, got)
		}
	}
	if got := dueIn(time.Date(2026, 12, 2, 8, 0, 0, 0, shanghai), shanghai, 7, 23*60+30); !got.Equal(time.Date(2026, 12, 6, 23, 30, 0, 0, shanghai)) {
		test.Fatalf("Sunday due: %v", got)
	}
}

func weekFacts(loc *time.Location) (from, to time.Time, inputs facts) {
	to = time.Date(2026, 12, 4, 17, 0, 0, 0, loc)
	from = to.AddDate(0, 0, -7)
	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, loc) }
	dec := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, loc) }
	makeTodo := func(id, title, project string, cancelled bool, created, updated, closed time.Time) todo {
		return todo{ID: id, Title: title, Project: project, Cancelled: cancelled,
			Created: created, Updated: updated, Closed: closed}
	}
	inputs = facts{todosOn: true, assistantOn: true, todos: []todo{
		makeTodo("a", "Ship the sign-in redesign", "app", false, at(20, 9), dec(2, 15), dec(2, 15)),
		makeTodo("b", "Write release notes", "app", false, dec(1, 10), dec(3, 10), dec(3, 10)),
		makeTodo("c", "Old finished thing", "app", false, at(1, 9), at(10, 9), at(10, 9)),
		makeTodo("d", "Cancelled this week", "billing", true, at(25, 9), dec(1, 9), dec(1, 9)),
		makeTodo("e", "Review the billing proposal", "billing", false, at(20, 9), at(28, 9), time.Time{}),
		makeTodo("f", "Fresh open one", "", false, dec(4, 9), dec(4, 9), time.Time{}),
		makeTodo("g", "Very old open one", "", false, at(1, 9), at(2, 9), time.Time{}),
	}, messages: []wire.ActivityHour{{Date: "2026-12-01", Hour: 9, Count: 1}, {Date: "2026-12-01", Hour: 10, Count: 1}, {Date: "2026-12-02", Hour: 10, Count: 1}, {Date: "2026-12-02", Hour: 11, Count: 1}, {Date: "2026-12-03", Hour: 22, Count: 1}}}
	return from, to, inputs
}

func pageOf(pages []reviewPage, kind reviewPageKind) reviewPage {
	for _, page := range pages {
		if page.Kind == kind {
			return page
		}
	}
	return reviewPage{}
}

func TestPages(test *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	from, to, inputs := weekFacts(loc)
	pages, uses := pagesOf("en", loc, from, to, inputs)
	var kinds []reviewPageKind
	for _, page := range pages {
		kinds = append(kinds, page.Kind)
	}
	if want := []reviewPageKind{reviewPageKindSummary, reviewPageKindDone, reviewPageKindStuck, reviewPageKindEffort, reviewPageKindRhythm, reviewPageKindSources}; !slices.Equal(kinds, want) {
		test.Fatalf("pages %v", kinds)
	}
	summary := pageOf(pages, reviewPageKindSummary)

	if summary.Lead != "2 done, 2 new." || len(summary.Measures) != 3 || summary.Measures[2].Value != 5 ||
		summary.Measures[2].Unit != reviewUnitMessages {
		test.Fatalf("summary %+v", summary)
	}
	done := pageOf(pages, reviewPageKindDone)
	if len(done.Items) != 2 || done.Items[0].Text != "Write release notes" || done.Items[0].At != "2026-12-03T10:00:00+08:00" {
		test.Fatalf("done %+v", done)
	}
	stuck := pageOf(pages, reviewPageKindStuck)
	if stuck.Lead != "2 open to-dos have not changed in three days or more." || len(stuck.Items) != 2 ||
		stuck.Items[0].Text != "Very old open one" || stuck.Items[1].Detail != "Unchanged for 6 days" {
		test.Fatalf("stuck %+v", stuck)
	}
	effort := pageOf(pages, reviewPageKindEffort)

	if len(effort.Measures) != 3 || effort.Measures[0].Label != "app" || effort.Measures[0].Value != 2 ||
		effort.Measures[1].Label != "billing" || effort.Measures[2].Label != "No project" ||
		effort.Lead != "app took the most: 40% of the to-dos worked on." {
		test.Fatalf("effort %+v", effort)
	}
	rhythm := pageOf(pages, reviewPageKindRhythm)
	if len(rhythm.Days) != 8 || rhythm.Days[0].Date != "2026-11-27" ||
		rhythm.Days[4].Hours[9] != 1 || rhythm.Lead != "5 messages to Persona, most between 09:00 and 12:00." {
		test.Fatalf("rhythm %+v", rhythm)
	}

	if rhythm.Days[0].Hours[16] != 0 {
		test.Fatalf("first day %v", rhythm.Days[0].Hours)
	}
	if len(uses) != 6 || !uses[0].Used || uses[0].Count != 7 || !uses[1].Used || uses[1].Count != 5 || uses[2].Used || uses[5].Used {
		test.Fatalf("uses %+v", uses)
	}
	if sources := pageOf(pages, reviewPageKindSources); sources.Lead != "From 2026-11-27 17:00 to 2026-12-04 17:00." || len(sources.Items) != 6 {
		test.Fatalf("sources %+v", sources)
	}
}

func TestPagesFollowTheSources(test *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	from, to, inputs := weekFacts(loc)

	off := inputs
	off.assistantOn, off.messages = false, nil
	pages, uses := pagesOf("en", loc, from, to, off)
	if pageOf(pages, reviewPageKindRhythm).Kind != (reviewPageKind{}) || len(pageOf(pages, reviewPageKindSummary).Measures) != 2 || uses[1].Used ||
		uses[1].Note != "Switched off in the review's settings" || pageOf(pages, reviewPageKindSources).Items[1].Detail != uses[1].Note {
		test.Fatalf("assistant off: %+v %+v", pages, uses)
	}

	failed := inputs
	failed.todos, failed.todosErr = nil, errors.New("store down")
	pages, uses = pagesOf("en", loc, from, to, failed)
	for _, kind := range []reviewPageKind{reviewPageKindDone, reviewPageKindStuck, reviewPageKindEffort} {
		if pageOf(pages, kind).Kind != (reviewPageKind{}) {
			test.Errorf("%s page from to-dos that failed", kind)
		}
	}
	if uses[0].Used || uses[0].Note != "Could not be read this time" || pageOf(pages, reviewPageKindSummary).Lead != "You wrote to Persona 5 times this week." {
		test.Fatalf("to-dos failed: %+v %+v", pageOf(pages, reviewPageKindSummary), uses)
	}
	if failed.nothingRead() {
		test.Fatal("the messages were read")
	}
	failed.messagesErr = errors.New("down too")
	if !failed.nothingRead() {
		test.Fatal("nothing was read")
	}
	none := facts{}
	if none.nothingRead() {
		test.Fatal("every source off is not a failure")
	}
	pages, _ = pagesOf("zh-Hans", loc, from, to, none)
	if len(pages) != 2 || pages[0].Lead != messages["zh-Hans"]["lead_summary_empty"] {
		test.Fatalf("everything off: %+v", pages)
	}
}

func TestEffortFoldsTheRest(test *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	to := time.Date(2026, 12, 4, 17, 0, 0, 0, loc)
	from := to.AddDate(0, 0, -7)
	var inputs facts
	inputs.todosOn = true
	for index, name := range []string{"p1", "p1", "p2", "p3", "p4", "p5", "p6", "p7"} {
		inputs.todos = append(inputs.todos, todo{ID: string(rune('a' + index)), Title: "t", Project: name,
			Created: to.Add(-time.Hour), Updated: to.Add(-time.Hour)})
	}
	effort := pageOf(func() []reviewPage { page, _ := pagesOf("en", loc, from, to, inputs); return page }(), reviewPageKindEffort)
	if len(effort.Measures) != effortBars || effort.Measures[0].Label != "p1" || effort.Measures[effortBars-1].Label != "Other projects" ||
		effort.Measures[effortBars-1].Value != 2 {
		test.Fatalf("effort %+v", effort.Measures)
	}
}

const digestNarrative = "```json\n" + `{"highlights":[{"text":"Sign-in redesign shipped","detail":"Tests pass"},{"text":"  "},{"text":"Billing proposal drafted"}],` +
	`"next":[{"text":"Send the billing proposal"}],` +
	`"scripts":{"summary":"Here is your week.","highlights":"Two things stood out.","next":"Start with billing.","sources":"This is what I read.","later":"not a page"}}` + "\n```"

func TestReadNarrative(test *testing.T) {
	result, ok := readNarrative(digestNarrative)
	if !ok || len(result.Highlights) != 3 || result.Scripts["next"] != "Start with billing." {
		test.Fatalf("fenced %+v %v", result, ok)
	}
	for _, bad := range []string{"", "no JSON here", "{}", `{"highlights": "one"}`, "} backwards {"} {
		if _, ok := readNarrative(bad); ok {
			test.Errorf("%q read", bad)
		}
	}
	many := narrative{Scripts: map[string]string{"summary": strings.Repeat("x", scriptMax+10)}}
	for range highlightsMax + 3 {
		many.Highlights = append(many.Highlights, narrativeItem{Text: "a"})
	}
	pages := withNarrative("en", []reviewPage{{Kind: reviewPageKindSummary}, {Kind: reviewPageKindSources}}, many)
	if len(pages) != 3 || len(pages[1].Items) != highlightsMax || len(pages[0].Script) != scriptMax {
		test.Fatalf("bounds %+v", pages)
	}
	if got := clip("☀☀☀", 4); got != "☀" {
		test.Fatalf("clip %q", got)
	}
}

func TestMeetingBrief(test *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	review := reviewData{ID: weekID("2026-W49"), Title: "Week 49 review", From: "2026-11-28T00:00:00+08:00", To: "2026-12-04T17:00:00+08:00",
		Pages: []reviewPage{
			{Kind: reviewPageKindSummary, Title: "The week in numbers", Lead: "12 done, 8 new.",
				Script: "You finished twelve to-dos this week and added eight."},
			{Kind: reviewPageKindStuck, Title: "Stuck", Script: "One thing has not moved.",
				Items: []reviewItem{{Text: "Review the billing proposal", Detail: "Unchanged for 6 days"}}},
		}}

	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		got := brief(language(lang), "", loc, review)
		file := filepath.Join("testdata", "brief."+lang+".golden")
		want, err := os.ReadFile(file)
		if err != nil {
			test.Fatal(err)
		}
		if got != string(want) {
			test.Fatalf("%s changed", file)
		}
	}

	long := review
	long.Pages = nil
	for range 40 {
		long.Pages = append(long.Pages, reviewPage{Title: "Page", Script: strings.Repeat("x", 1000)})
	}
	if got := brief(language("en"), "", loc, long); len(got) > briefMax+2000 || !strings.Contains(got, "## Page") {
		test.Fatalf("long brief: %d bytes", len(got))
	}

	if got := brief(language("en"), "Nova", loc, review); !strings.Contains(got, "Nova is on a phone call") || strings.Contains(got, "Persona is") {
		test.Fatalf("named brief:\n%s", got)
	}
	named := testService(test, time.Date(2026, 12, 5, 10, 0, 0, 0, loc))
	answer(named.host, "style.resolve", func(wire.StylePlace) (wire.StyleResolution, error) {
		return wire.StyleResolution{Level: wire.StyleLevelNone, AssistantName: "Nova"}, nil
	})
	answer(named.host, "model.complete", func(input wire.ModelCompleteParams) (wire.ModelCompleteResult, error) {
		if !strings.Contains(input.System, "You write what Nova says") {
			test.Error("missing assistant name")
		}
		return modelAnswer(digestNarrative), nil
	})
	if len(named.narrate(test.Context(), "en", review.Pages, nil)) <= len(review.Pages) {
		test.Error("missing narrative")
	}
}
