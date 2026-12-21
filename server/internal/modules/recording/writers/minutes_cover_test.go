package writers

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
)

// coverParts on its own: a merged answer that cites every stretch the parts cite, and read every note, is kept as it is; a bare stretch
// gains the parts' items there, joining the merged topic of the same title, else a topic of their own while the card
// has room (in the closest topic's group), else the closest topic; a decision, action or open question the merged
// answer words about the same way stays out; a merged item citing a line no note cites covers nothing; and read gains
// only the kept items' lines.
func TestCoverParts(t *testing.T) {
	lines := func(from, to int) []minutesLine {
		var out []minutesLine
		for n := from; n <= to; n++ {
			out = append(out, minutesLine{N: n, At: float64(n) * 60, Text: "line"})
		}
		return out
	}
	parse := func(s string) minutesAnswer {
		var a minutesAnswer
		if err := json.Unmarshal([]byte(s), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	parts := []partAnswer{
		{lines: lines(1, 20), ans: parse(`{"topics":[{"title":"Alpha","points":[{"text":"a1","line":1},{"text":"a2","line":12}]}],
		  "decisions":[{"text":"Ship **alpha** on Monday","line":13}]}`)},
		{lines: lines(21, 40), ans: parse(`{"topics":[{"title":"Beta","icon":"release","points":[{"text":"b1","line":26}],"decisions":[{"text":"keep beta","line":27}]},
		  {"title":"Alpha","points":[{"text":"a3","line":33}]}],
		  "actions":[{"who":"Cleo","what":"Send the report","line":38}],"open":[{"text":"Who reviews it?","line":39}]}`)},
	}
	merged := parse(`{"topics":[{"title":"Alpha","group":"Work","points":[{"text":"a","line":1}]},
	  {"title":"Gamma","group":"Other","points":[{"text":"g","line":24}]}],
	  "decisions":[{"text":"Ship alpha on Monday","line":2}],"open":[{"text":"x","line":40}]}`)
	read := []minutesLine{parts[0].lines[0], parts[1].lines[3]} // lines 1 and 24: what the notes cite (2 and 40 are not)
	got, gotRead, gaps := coverParts(merged, read, parts)
	// Minutes 10-14 (a2; the decision "Ship alpha" has the same words as a merged one) and 25-39 (b1, keep beta, a3, the
	// action, the open question) are bare; 0-4 and 20-24 are not; 40 is cited by nothing read.
	if len(gaps) != 2 || gaps[0].items != 1 || gaps[1].items != 5 {
		t.Errorf("gaps %+v", gaps)
	}
	titles := func() (out []string) {
		for _, tp := range got.Topics {
			var items []string
			for _, p := range tp.Points {
				items = append(items, p.Text)
			}
			for _, d := range tp.Decisions {
				items = append(items, "d:"+d.Text)
			}
			out = append(out, fmt.Sprintf("%s/%s/%s: %s", tp.Title, tp.Group, tp.Icon, strings.Join(items, ",")))
		}
		return out
	}
	want := []string{"Alpha/Work/: a,a2,a3", "Gamma/Other/: g", "Beta/Other/release: b1,d:keep beta"}
	if got := titles(); !slices.Equal(got, want) {
		t.Errorf("topics %q", got)
	}
	if len(got.Decisions) != 1 || len(got.Actions) != 1 || len(got.Open) != 2 {
		t.Errorf("decisions %+v actions %+v open %+v", got.Decisions, got.Actions, got.Open)
	}
	var ns []int
	for _, l := range gotRead {
		ns = append(ns, l.N)
	}
	if !slices.Equal(ns, []int{1, 12, 24, 26, 27, 33, 38, 39}) {
		t.Errorf("read %v", ns)
	}
	// Covered all over: nothing changes.
	full := parse(`{"topics":[{"title":"All","points":[{"text":"x","line":1},{"text":"y","line":12},{"text":"z","line":26},
	  {"text":"w","line":33},{"text":"v","line":38}]}]}`)
	var all []minutesLine
	for _, p := range parts {
		all = append(all, p.lines...)
	}
	if _, _, gaps := coverParts(full, all, parts); len(gaps) != 0 {
		t.Errorf("covered: gaps %+v", gaps)
	}
	// A note the merging call never read (the per-part cap left it out) comes back even where the merged answer cites
	// something, unless the merged answer has it in about the same words.
	unseen := []partAnswer{{lines: lines(1, 20), ans: parse(`{"topics":[{"title":"Alpha","points":[{"text":"a1","line":1},
	  {"text":"Read latency stays around **2.5 ms**","line":3},{"text":"The alpha rollout is on track.","line":4}]}]}`)}}
	got, gotRead, _ = coverParts(parse(`{"topics":[{"title":"Alpha","points":[{"text":"The alpha rollout is on track","line":1}]}]}`),
		read[:1], unseen)
	if pts := got.Topics[0].Points; len(pts) != 2 || pts[1].Text != "Read latency stays around **2.5 ms**" || len(gotRead) != 2 {
		t.Errorf("unseen notes: %+v, read %d lines", pts, len(gotRead))
	}
	// The same task for two people is two actions; for the same person (any case), or with nobody named, one.
	owners := []partAnswer{{lines: lines(1, 40), ans: parse(`{"actions":[{"who":"Bob","what":"Update the dashboard","line":31},
	  {"who":"alice","what":"Update the dashboard.","line":32},{"who":"","what":"update the dashboard","line":33}]}`)}}
	got, _, _ = coverParts(parse(`{"actions":[{"who":"Alice","what":"Update the dashboard","line":1}]}`), read, owners)
	var who []string
	for _, a := range got.Actions {
		who = append(who, a.Who)
	}
	if !slices.Equal(who, []string{"Alice", "Bob"}) {
		t.Errorf("actions for %q", who)
	}
	// A merged topic that keeps nothing (it cites a line no note carries) takes no room on the card until a kept item
	// joins it, and once the card is full a new title joins the closest topic (#28751).
	withBeta := minutesAnswer{}
	for i := range minutesTopics - 1 {
		withBeta.Topics = append(withBeta.Topics, answerTopic{Title: modelText(fmt.Sprint("T", i)), Points: []answerPoint{{Text: "x", Line: 1}}})
	}
	withBeta.Topics = append(withBeta.Topics, answerTopic{Title: "Beta", Points: []answerPoint{{Text: "y", Line: 2}}})
	betaGamma := []partAnswer{{lines: lines(1, 40), ans: parse(`{"topics":[{"title":"Beta","points":[{"text":"b","line":26}]},
	  {"title":"Gamma","points":[{"text":"c","line":33}]}]}`)}}
	got, gotRead, _ = coverParts(withBeta, read, betaGamma)
	titled := map[string]bool{}
	for _, tp := range got.Topics {
		for _, p := range tp.Points {
			if slices.ContainsFunc(gotRead, func(l minutesLine) bool { return l.N == int(p.Line) }) {
				titled[strings.ToLower(string(tp.Title))] = true
			}
		}
	}
	if len(titled) > minutesTopics || !titled["beta"] || len(got.Topics) != minutesTopics {
		t.Errorf("%d topics keep items, %d topics: %v", len(titled), len(got.Topics), titled)
	}
	// No room for another topic: the kept items join the closest one.
	crowded := minutesAnswer{}
	for i := range minutesTopics {
		crowded.Topics = append(crowded.Topics, answerTopic{Title: modelText(fmt.Sprint("T", i)), Points: []answerPoint{{Text: "x", Line: 1}}})
	}
	crowded.Topics[minutesTopics-1].Points = []answerPoint{{Text: "x", Line: 24}}
	got, _, _ = coverParts(crowded, read, parts)
	if len(got.Topics) != minutesTopics || len(got.Topics[minutesTopics-1].Points) != 3 || len(got.Topics[minutesTopics-1].Decisions) != 1 {
		t.Errorf("crowded: %d topics, the last %+v", len(got.Topics), got.Topics[minutesTopics-1])
	}
}

// partTail: the lines after the last one an answer cites, when they last 10 minutes or more and hold a quarter of the
// part's text.
func TestPartTail(t *testing.T) {
	var lines []minutesLine
	for n := 1; n <= 40; n++ {
		lines = append(lines, minutesLine{N: n, At: float64(n) * 60, Text: "some words said"})
	}
	answer := func(line int) minutesAnswer {
		return minutesAnswer{Topics: answerTopics{{Title: "t", Points: []answerPoint{{Text: "x", Line: modelLine(line)}}}}}
	}
	if tail := partTail(lines, answer(25)); len(tail) != 15 || tail[0].N != 26 {
		t.Errorf("stopped at 25: %d lines", len(tail))
	}
	for _, n := range []int{32, 40} { // 8 minutes left, or none
		if tail := partTail(lines, answer(n)); tail != nil {
			t.Errorf("stopped at %d: %d lines", n, len(tail))
		}
	}
	if tail := partTail(lines, minutesAnswer{}); tail != nil {
		t.Errorf("nothing cited: %d lines", len(tail))
	}
	// An action counts as much as a point; a debate's position too.
	a := minutesAnswer{Actions: []answerAction{{What: "x", Line: 38}}}
	if tail := partTail(lines, a); tail != nil {
		t.Errorf("action at 38: %d lines", len(tail))
	}
}

// spreadN keeps the first and the last and spreads the rest; sameText sees the same words in other marks and spaces,
// and never the same item in other figures.
func TestSpreadNAndSameText(t *testing.T) {
	s := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for n, want := range map[int][]int{1: {1}, 2: {1, 10}, 3: {1, 5, 10}, 4: {1, 4, 7, 10}, 10: s, 12: s} {
		if got := spreadN(s, n); !slices.Equal(got, want) {
			t.Errorf("spreadN %d: %v", n, got)
		}
	}
	if spreadN(s, 0) != nil {
		t.Error("spreadN 0")
	}
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Ship **alpha** on Monday", "ship alpha on Monday.", true},
		{"默认索引周一切换到新格式", "默认索引 **周一** 切换到新格式", true},
		{"Send the capacity report", "Review the on-call rota", false},
		{"Latency target **12 ms**", "Latency target 20 ms", false},
		{"decision 418", "decision 378", false},
		{"", "", false},
	} {
		if got := sameText(c.a, c.b) >= minutesSameText; got != c.same {
			t.Errorf("sameText(%q, %q) = %.2f", c.a, c.b, sameText(c.a, c.b))
		}
	}
}

// An empty merged topic without a group, taken up by an item kept from a part, joins the group of the merged topic
// closest in time, so a grouped summary card keeps its named groups (#28751).
func TestCoverPartsGroupsARevivedTopic(t *testing.T) {
	var lines []minutesLine
	for n := 1; n <= 40; n++ {
		lines = append(lines, minutesLine{N: n, At: float64(n) * 60, Text: "line"})
	}
	var merged, part minutesAnswer
	if err := json.Unmarshal([]byte(`{"title":"t","topics":[
	  {"title":"A1","group":"Work","points":[{"text":"a1","line":1}]},{"title":"A2","group":"Work","points":[{"text":"a2","line":5}]},
	  {"title":"B1","group":"Other","points":[{"text":"b1","line":24}]},{"title":"B2","group":"Other","points":[{"text":"b2","line":28}]},
	  {"title":"Beta","points":[{"text":"no note says this","line":99}]}]}`), &merged); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"topics":[{"title":"Beta","points":[{"text":"beta","line":33}]}]}`), &part); err != nil {
		t.Fatal(err)
	}
	read := []minutesLine{lines[0], lines[4], lines[23], lines[27]} // what the notes cite
	got, gotRead, _ := coverParts(merged, read, []partAnswer{{lines: lines, ans: part}})
	if g := string(got.Topics[4].Group); g != "Other" {
		t.Errorf("Beta's group %q", g)
	}
	e := ruleEngine()
	r := &Recording{ID: recID, StartedAt: time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone), Duration: 2400}
	m, err := e.buildMinutes(r, got, gotRead, goldenZone, i18n.En)
	if err != nil {
		t.Fatal(err)
	}
	if gs := writerstest.GroupsOf(m.Overview); !slices.Equal(gs, []string{"Work: A1, A2", "Other: B1, B2, Beta"}) {
		t.Errorf("groups %q", gs)
	}
}
