package writers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// build decodes reply as the model's answer does (JSONMax unmarshals it) and builds the minutes from read.
func build(t *testing.T, e *engine, reply string, read []minutesLine) (*Minutes, error) {
	t.Helper()
	var a minutesAnswer
	if err := json.Unmarshal([]byte(reply), &a); err != nil {
		return nil, err
	}
	r := &Recording{ID: recID, StartedAt: time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone), Duration: 600, Title: "Weekly sync"}
	return e.buildMinutes(r, a, read, goldenZone, i18n.En)
}

var overviewRead = []minutesLine{{N: 1, At: 0, Text: "first"}, {N: 2, At: 10, Text: "second"}, {N: 3, At: 20, Text: "third"},
	{N: 4, At: 30, Text: "fourth"}, {Photo: 1, At: 15, Text: "whiteboard"}}

// The summary card's own fields never cost the minutes: a malformed headline, conclusions (or one of them), a topic's
// title, group or icon is dropped (an icon becomes general); only topics that are not a list, a topic that is not an
// object or a topic's malformed points or decisions make the answer unusable, as malformed points do. Lengths are
// clipped, marks taken out, and a conclusion cites a photo only when a bullet does.
func TestMinutesOverviewLenient(t *testing.T) {
	e := ruleEngine()
	one := func(reply string) *Minutes {
		t.Helper()
		m, err := build(t, e, reply, overviewRead)
		if err != nil {
			t.Fatalf("%s: %v", reply, err)
		}
		return m
	}
	m := one(`{"headline":3,"conclusions":{},"topics":[{"title":"Export","group":5,"icon":"rocket","points":[{"text":"First **done**","line":1}]},` +
		`{"title":"Cache","icon":" Quality ","points":[{"text":"Second","line":2}]},{"title":"Load","icon":7,"decisions":[{"text":"Third","line":3}]}]}`)
	if o := m.Overview; o == nil || o.Headline != "" || o.Conclusions != nil || len(o.Groups) != 1 || o.Groups[0].Title != "" ||
		o.Groups[0].Topics[0].Icon != "general" || o.Groups[0].Topics[1].Icon != "quality" || o.Groups[0].Topics[2].Icon != "general" ||
		!slices.Equal(o.Groups[0].Topics[0].Bullets[0].Strong, []string{"done"}) {
		t.Fatalf("overview %+v", m.Overview)
	}
	writerstest.CheckOverview(t, m)

	long := strings.Repeat("长", 300)
	m = one(`{"title":"weekly SYNC","headline":"Weekly sync","conclusions":["x",{"text":5,"line":1},null,{"text":"Ok **here**","line":1},` +
		`{"text":"No citation","line":99},{"text":"Photo only","photo":1},{"text":"Photo and line","photo":1,"line":2},{"text":"Ok **here**","line":2},` +
		`{"text":"` + long + `","line":3},{"text":"Fifth","line":4},{"text":"Sixth","line":4}],` +
		`"topics":[{"title":"**` + long + `**","points":[{"text":"First","line":1}]}],` +
		`"actions":[{"what":"Send **the** notes","line":1}],"open":[{"text":"Is it **per entry**?","line":2}]}`)
	o := m.Overview
	if o == nil || o.Headline != "" || len(o.Conclusions) != minutesConclusions || o.Conclusions[0].Text != "Ok here" ||
		!writerstest.JSONEqual[MinutesConclusion](t, o.Conclusions[1], MinutesConclusion{Text: "Photo and line", At: 10}) ||
		utf8.RuneCountInString(o.Conclusions[2].Text) != minutesConclusionRunes || !strings.HasSuffix(o.Conclusions[2].Text, "…") ||
		o.Conclusions[3].Text != "Fifth" {
		t.Fatalf("conclusions %+v", o)
	}
	if title := o.Groups[0].Topics[0].Title; utf8.RuneCountInString(title) != minutesTopicRunes || strings.Contains(title, "*") {
		t.Errorf("title %q", title)
	}
	if m.Actions[0].What != "Send the notes" || m.Open[0].Text != "Is it per entry?" {
		t.Errorf("marks left in %+v %+v", m.Actions, m.Open)
	}
	writerstest.CheckOverview(t, m)

	// A photo a bullet cites: the conclusion cites it too, at its time. The headline is one line, clipped.
	m = one(`{"headline":"A\nheadline ` + long + `","conclusions":[{"text":"From the board","photo":"P1","line":1}],"topics":[{"title":"Board","points":[{"text":"Board","photo":1}]}]}`)
	if o := m.Overview; o == nil || !writerstest.JSONEqual[MinutesConclusion](t, o.Conclusions[0], MinutesConclusion{Text: "From the board", At: 15, Photo: 1}) ||
		!strings.HasPrefix(o.Headline, "A headline 长") || utf8.RuneCountInString(o.Headline) != minutesHeadlineRunes {
		t.Fatalf("overview %+v", o)
	}
	// A topic's title that is not a string leaves the overview out; the minutes stay.
	if m := one(`{"topics":[{"title":5,"points":[{"text":"First","line":1}]}]}`); m.Overview != nil || len(m.Points) != 1 {
		t.Errorf("numeric title: %+v", m)
	}
	// A topic that is not an object (null too) costs the answer, even beside a topic whose cited point would make it
	// usable; a null or missing topics is none.
	ready := `{"title":"A","points":[{"text":"Ready","line":1}]}`
	for _, unusable := range []string{`{"topics":"x"}`, `{"topics":{}}`, `{"topics":["x"]}`, `{"topics":[[]]}`,
		`{"topics":[null,` + ready + `]}`, `{"topics":[` + ready + `, null ]}`, `{"topics":[` + ready + `,5]}`, `{"topics":[true,` + ready + `]}`,
		`{"topics":[{"title":"A","points":"x"}]}`, `{"topics":[{"title":"A","points":[{"text":5,"line":1}]}]}`,
		`{"topics":[{"title":"A","decisions":[{"text":"x","line":1}],"points":[{"text":"y","line":1,"who":3}]}]}`} {
		if _, err := build(t, e, unusable, overviewRead); err == nil || !unusableAnswer(err) {
			t.Errorf("%s: %v, want an unusable answer", unusable, err)
		}
	}
	for _, none := range []string{`{"topics":null,"points":[{"text":"Ready","line":1}]}`, `{"topics":[],"points":[{"text":"Ready","line":1}]}`} {
		if m := one(none); m.Overview != nil || len(m.Points) != 1 {
			t.Errorf("%s: %+v", none, m)
		}
	}
	// A stray ** outside the texts that may carry marks (the title, the place, a name, a deadline as said) is taken
	// out too: the names still match the calendar and the transcript, so the point and the action keep their owners.
	r := &Recording{ID: recID, StartedAt: time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone), Duration: 600,
		Calendar: &recordingwire.RecordingCalendar{Attendees: []string{"Ada"}}}
	read := []minutesLine{{N: 1, At: 0, Text: "first"}, {N: 2, At: 10, Text: "Bo says second"}, {N: 3, At: 20, Text: "third, in Room 3"}}
	var a minutesAnswer
	if err := json.Unmarshal([]byte(`{"title":"**Weekly** sync","where":"**Room 3**","attendees":["**Bo**"],`+
		`"topics":[{"title":"A","points":[{"text":"First","line":1,"who":"**Ada**"},{"text":"Second","line":2,"who":"**Bo**"}]}],`+
		`"actions":[{"who":"**Bo**","what":"Send it","by":"**Friday**","due_date":"**2026-11-13**","line":3}]}`), &a); err != nil {
		t.Fatal(err)
	}
	m, err := e.buildMinutes(r, a, read, goldenZone, i18n.En)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Weekly sync" || m.Where != "Room 3" || !slices.Equal(m.Attendees, []string{"Ada", "Bo"}) ||
		m.Points[0].Who != "Ada" || m.Points[1].Who != "Bo" || m.Overview.Groups[0].Topics[0].Bullets[1].Who != "Bo" {
		t.Errorf("marks left in %+v", m)
	}
	if ac := m.Actions[0]; ac.Who != "Bo" || ac.By != "Friday" || ac.DueDate != "2026-11-13" {
		t.Errorf("action %+v", ac)
	}

	// Every item's text is at most 400 runes, the "…" of a cut counted: 399 and 400 stay whole, 401 is cut; a bullet
	// is its point word for word.
	x := func(n int) string { return strings.Repeat("x", n) }
	m = one(`{"topics":[{"title":"A","points":[{"text":"` + x(399) + `","line":1},{"text":"` + x(400) + `","line":2},` +
		`{"text":"` + x(401) + `","line":3}],"decisions":[{"text":"` + x(397) + ` **cut**","line":4}]}],` +
		`"actions":[{"what":"` + x(401) + `","line":1}],"open":[{"text":"` + x(400) + `y","line":2}]}`)
	var lengths []int
	for _, p := range m.Points {
		lengths = append(lengths, utf8.RuneCountInString(p.Text))
	}
	if !slices.Equal(lengths, []int{399, 400, 400}) || m.Points[2].Text != x(399)+"…" || m.Decisions[0].Text != x(397)+" c…" ||
		m.Overview.Groups[0].Topics[0].Bullets[3].Strong != nil || m.Actions[0].What != x(399)+"…" || m.Open[0].Text != x(399)+"…" {
		t.Errorf("clipped %v %+v %+v %+v", lengths, m.Decisions, m.Actions, m.Open)
	}
	writerstest.CheckOverview(t, m)

	// Conclusions alone are not minutes: they never count as the citation that makes an answer usable.
	if _, err := build(t, e, `{"headline":"h","conclusions":[{"text":"c","line":1}],"topics":[{"title":"A"}]}`, overviewRead); !errors.Is(err, errMinutesUnusable) {
		t.Errorf("conclusions only: %v", err)
	}
}

// Named groups only with at least 4 topics that all name one of 2 to 4 groups (names compared after cleaning,
// ignoring case); otherwise one untitled group. Topics are ordered by their first bullet, groups by their first
// topic; same-titled topics are merged into the first, which keeps its title, group and icon.
func TestMinutesOverviewGroups(t *testing.T) {
	e := ruleEngine()
	topic := func(title, group string, lines ...int) string {
		var ps []string
		for _, l := range lines {
			ps = append(ps, fmt.Sprintf(`{"text":"%s %d","line":%d}`, title, l, l))
		}
		return fmt.Sprintf(`{"title":%q,"group":%q,"icon":"progress","points":[%s]}`, title, group, strings.Join(ps, ","))
	}
	long := strings.Repeat("g", 30)
	for _, tc := range []struct {
		name   string
		topics []string
		want   []string
	}{
		{"three named", []string{topic("A", "X", 1), topic("B", "Y", 2), topic("C", "Y", 3)}, []string{": A, B, C"}},
		{"four in two, by time", []string{topic("A", "Late", 3), topic("B", "Early", 1), topic("C", "Late", 4), topic("D", "Early", 2)},
			[]string{"Early: B, D", "Late: A, C"}},
		{"one without a group", []string{topic("A", "X", 1), topic("B", "Y", 2), topic("C", "", 3), topic("D", "Y", 4)}, []string{": A, B, C, D"}},
		{"five groups", []string{topic("A", "V", 1), topic("B", "W", 2), topic("C", "X", 3), topic("D", "Y", 4), topic("E", "Z", 4)},
			[]string{": A, B, C, D, E"}},
		{"one group", []string{topic("A", "X", 1), topic("B", "X", 2), topic("C", "x", 3), topic("D", "X", 4)}, []string{": A, B, C, D"}},
		{"case and clipping", []string{topic("A", "Progress", 1), topic("B", "ops", 2), topic("C", " progress ", 3), topic("D", "**OPS**", 4)},
			[]string{"Progress: A, C", "ops: B, D"}},
		{"names equal once clipped", []string{topic("A", long+"1", 1), topic("B", long+"2", 2), topic("C", "Other", 3), topic("D", "Other", 4)},
			[]string{strings.Repeat("g", 23) + "…: A, B", "Other: C, D"}},
		{"merged topics", []string{topic("Export", "X", 3), topic("Cache", "Y", 2), topic("export", "Y", 1), topic("Load", "Y", 4)},
			[]string{": Export, Cache, Load"}},
		{"merged into four", []string{topic("A", "X", 3), topic("B", "Y", 2), topic("a", "Y", 1), topic("C", "Y", 4), topic("D", "X", 4)},
			[]string{"X: A, D", "Y: B, C"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := build(t, e, `{"topics":[`+strings.Join(tc.topics, ",")+`]}`, overviewRead)
			if err != nil {
				t.Fatal(err)
			}
			if got := writerstest.GroupsOf(m.Overview); !slices.Equal(got, tc.want) {
				t.Errorf("groups %q, want %q", got, tc.want)
			}
			writerstest.CheckOverview(t, m)
		})
	}
	// The merged topic keeps the first one's title, group and icon, and has both's bullets in time order.
	m, _ := build(t, e, `{"topics":[{"title":"Export","group":"X","icon":"risk","points":[{"text":"late","line":3}]},`+
		`{"title":"EXPORT","group":"Y","icon":"design","points":[{"text":"early","line":1}]}]}`, overviewRead)
	if tp := m.Overview.Groups[0].Topics[0]; tp.Title != "Export" || tp.Icon != "risk" || tp.Bullets[0].Text != "early" || tp.Bullets[1].Text != "late" {
		t.Errorf("merged %+v", tp)
	}
}

// strongText takes the model's marks out and keeps the places every client will find where the model marked them.
func TestStrongText(t *testing.T) {
	x := func(n int) string { return strings.Repeat("x", n) }
	long, longer := x(395), x(400)
	for _, tc := range []struct {
		in, plain string
		strong    []string
	}{
		{"QPS raised to **40K**", "QPS raised to 40K", []string{"40K"}},
		{"module X **done**", "module X done", []string{"done"}},
		{"**from 20K** to **40K**", "from 20K to 40K", []string{"from 20K", "40K"}},
		{"**a** **b** **c**", "a b c", []string{"a", "b"}},
		{"**The whole text**", "The whole text", nil},
		{"**Done**.", "Done.", nil},
		{"QPS ** 40K, ** now", "QPS 40K, now", []string{"40K"}},
		{"40K before, now **40K**", "40K before, now 40K", nil},
		{"From **20K** to 40K and **40K** holds", "From 20K to 40K and 40K holds", []string{"20K"}},
		{"From **20K** to **40K** and 40K holds", "From 20K to 40K and 40K holds", []string{"20K", "40K"}},
		{"an **unclosed mark", "an unclosed mark", nil},
		{"a **b** c **d", "a b c d", []string{"b"}},
		{"QPS ***40K***", "QPS *40K*", []string{"40K"}},
		{"****", "", nil},
		{"", "", nil},
		{"  spaced   **out**  text ", "spaced out text", []string{"out"}},
		{"line\nbreak **kept**\tout", "line break kept out", []string{"kept"}},
		{"**" + strings.Repeat("长", 21) + "** and more", strings.Repeat("长", 21) + " and more", nil},
		{"**" + strings.Repeat("长", 20) + "** and more", strings.Repeat("长", 20) + " and more", []string{strings.Repeat("长", 20)}},
		{"导出模块**已完成**。", "导出模块已完成。", []string{"已完成"}},
		{"状态**「已完成」**", "状态「已完成」", []string{"已完成"}},
		{"命中率 **92%**，延迟 **-5%**", "命中率 92%，延迟 -5%", []string{"92%", "-5%"}},
		{"ticket **#42** for **@Ada**", "ticket #42 for @Ada", []string{"#42", "@Ada"}},
		{"Load target raised to **40%.**", "Load target raised to 40%.", []string{"40%"}}, // the full stop goes out, % stays
		{"latency **(-5%)**", "latency (-5%)", []string{"-5%"}},
		{"plain text", "plain text", nil},
		// At most 400 runes, the "…" of a cut counted: 399 and 400 stay whole, 401 keeps 399 and "…".
		{x(399), x(399), nil},
		{x(400), x(400), nil},
		{x(401), x(399) + "…", nil},
		{long + " **cut here**", long + " cut…", nil}, // the cut reaches the mark: its words stay, not bold
		{x(395) + " **abcde**", x(395) + " abc…", nil},
		{x(394) + " **abcde**", x(394) + " abcde", []string{"abcde"}},    // 400: not cut
		{x(393) + " **abcde** y", x(393) + " abcde…", []string{"abcde"}}, // cut right after the mark
		{x(393) + " **abcde y**", x(393) + " abcde…", nil},               // cut inside it
		{"**kept** " + longer, "kept " + x(394) + "…", []string{"kept"}},
	} {
		plain, strong := strongText(tc.in, minutesTextRunes)
		if plain != tc.plain || !slices.Equal(strong, tc.strong) {
			t.Errorf("strongText(%q) = %q %q, want %q %q", tc.in, plain, strong, tc.plain, tc.strong)
		}
	}
	for _, tc := range []struct {
		text   string
		strong []string
		want   string
	}{
		{"a*b is **x**", []string{"a*b"}, `**a\*b** is \*\*x\*\*`},
		{"40K now, 20K last week", []string{"20K", "40K"}, "40K now, **20K** last week"},
		{"none here", []string{"", "x"}, "none here"},
	} {
		if got := cardMarkdown(tc.text, tc.strong); got != tc.want {
			t.Errorf("cardMarkdown(%q, %q) = %q, want %q", tc.text, tc.strong, got, tc.want)
		}
	}
}

// Whatever the model writes: no ** is left, the text is the text without marks on one line, at most two places of
// 1 to 20 runes are kept, each found where it is by the clients' rule, none the whole text or with a space or
// punctuation at its ends; a text without marks is the same text, clipped, with none.
func FuzzStrongText(f *testing.F) {
	for _, s := range []string{"QPS raised to **40K**", "**a** **b** **c**", "40K before **40K**", "***x***", "** **", "a**", "**「完成」**",
		"From **20K** to 40K and **40K**", "**" + strings.Repeat("y", 30) + "**", "é **é**"} {
		f.Add(s, 400)
		f.Add(s, 5)
	}
	f.Fuzz(func(t *testing.T, s string, n int) {
		if !utf8.ValidString(s) || n < 1 || n > 1000 {
			return // the model's words come through JSON: valid UTF-8
		}
		plain, strong := strongText(s, n)
		if strings.Contains(plain, "**") {
			t.Fatalf("%q: ** left in %q", s, plain)
		}
		if want := cardLine(s, n); plain != want || utf8.RuneCountInString(plain) > n {
			t.Fatalf("%q: %q, want %q", s, plain, want)
		}
		if !strings.Contains(s, "**") && strong != nil {
			t.Fatalf("%q: strong %q without marks", s, strong)
		}
		if len(strong) > minutesStrongMax || len(strongSpans(plain, strong)) != len(strong) {
			t.Fatalf("%q: strong %q in %q", s, strong, plain)
		}
		whole := strings.TrimFunc(plain, strongEdge)
		for _, x := range strong {
			r, _ := utf8.DecodeRuneInString(x)
			l, _ := utf8.DecodeLastRuneInString(x)
			if n := utf8.RuneCountInString(x); n < 1 || n > minutesStrongRunes || x == whole || strongEdge(r) || strongEdge(l) {
				t.Fatalf("%q: strong %q in %q", s, x, plain)
			}
		}
	})
}

// cleanOverview is the clients' reading of an overview ("Clients"), for the shared fixture: nil when no bullet is
// left. Each conclusion and bullet is its words as segments (the bold rule is strongSpans), its at (nil: no time) and
// photo (nil: none).
func cleanOverview(raw json.RawMessage) map[string]any {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	groups, ok := o["groups"].([]any)
	if !ok {
		return nil
	}
	text := func(x map[string]any) (string, bool) {
		s, ok := x["text"].(string)
		return s, ok && strings.TrimSpace(s) != ""
	}
	strong := func(x map[string]any) []string {
		var out []string
		list, _ := x["strong"].([]any)
		for _, s := range list {
			if s, ok := s.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	segments := func(s string, strong []string) []any {
		out := []any{}
		at := 0
		for _, sp := range strongSpans(s, strong) {
			if sp[0] > at {
				out = append(out, map[string]any{"text": s[at:sp[0]], "bold": false})
			}
			out = append(out, map[string]any{"text": s[sp[0]:sp[1]], "bold": true})
			at = sp[1]
		}
		if at < len(s) {
			out = append(out, map[string]any{"text": s[at:], "bold": false})
		}
		return out
	}
	at := func(x map[string]any) any {
		if f, ok := x["at"].(float64); ok && f >= 0 {
			return f
		}
		return nil
	}
	photo := func(x map[string]any) any {
		if f, ok := x["photo"].(float64); ok && f > 0 && f == math.Trunc(f) {
			return f
		}
		return nil
	}
	out := map[string]any{"headline": nil, "conclusions": []any{}, "groups": []any{}}
	if h, ok := o["headline"].(string); ok && strings.TrimSpace(h) != "" {
		out["headline"] = h
	}
	list, _ := o["conclusions"].([]any)
	for _, c := range list {
		c, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if s, ok := text(c); ok {
			out["conclusions"] = append(out["conclusions"].([]any), map[string]any{"segments": segments(s, strong(c)), "at": at(c), "photo": photo(c)})
		}
	}
	for _, g := range groups {
		g, ok := g.(map[string]any)
		if !ok {
			continue
		}
		topics, ok := g["topics"].([]any)
		if !ok {
			continue
		}
		title, _ := g["title"].(string)
		var kept []any
		for _, tp := range topics {
			tp, ok := tp.(map[string]any)
			if !ok {
				continue
			}
			bullets, ok := tp["bullets"].([]any)
			name, named := tp["title"].(string)
			if !ok || !named || strings.TrimSpace(name) == "" {
				continue
			}
			icon, _ := tp["icon"].(string)
			if !slices.Contains(minutesTopicIcons, icon) {
				icon = "general"
			}
			var bs []any
			for _, b := range bullets {
				b, ok := b.(map[string]any)
				if !ok {
					continue
				}
				s, ok := text(b)
				if !ok {
					continue
				}
				var who any
				if w, ok := b["who"].(string); ok {
					who = w
				}
				decision, _ := b["decision"].(bool)
				bs = append(bs, map[string]any{"segments": segments(s, strong(b)), "at": at(b), "photo": photo(b), "who": who, "decision": decision})
			}
			if len(bs) > 0 {
				kept = append(kept, map[string]any{"title": name, "icon": icon, "bullets": bs})
			}
		}
		if len(kept) > 0 {
			out["groups"] = append(out["groups"].([]any), map[string]any{"title": title, "topics": kept})
		}
	}
	if len(out["groups"].([]any)) == 0 {
		return nil
	}
	return out
}

// The shared fixture (spec/fixtures/minutes-overview), as the clients read it: the layout each case gets, what is
// left of its overview and its bold segments; and, for the cases the hub writes (or reads as none), the hub's
// Markdown of the same minutes, byte for byte. The hub reads an overview it cannot decode as none.
func TestMinutesOverviewFixture(t *testing.T) {
	cases := writerstest.OverviewCases(t, "../../../../..")
	for _, name := range []string{"legacy_only", "rich", "one_group", "repeated_figure", "unknown_icon", "strong_not_found", "empty_topic",
		"overview_empty_object", "overview_string", "overview_null", "groups_not_array", "nothing_left", "malformed_members", "figure_signs",
		"photo_numbers"} {
		if _, ok := cases[name]; !ok {
			t.Errorf("no case %s", name)
		}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(c.Input.Minutes, &fields); err != nil {
				t.Fatal(err)
			}
			got := cleanOverview(fields["overview"])
			layout := "legacy"
			if got != nil {
				layout = "overview"
			}
			if layout != c.Expected.Layout {
				t.Fatalf("layout %s, want %s", layout, c.Expected.Layout)
			}
			var want any
			if err := json.Unmarshal(c.Expected.Overview, &want); err != nil {
				t.Fatal(err)
			}
			if got != nil || want != nil {
				a, _ := json.Marshal(got)
				b, _ := json.Marshal(want)
				if string(a) != string(b) {
					t.Errorf("overview\n got %s\nwant %s", a, b)
				}
			}
			// The legacy fields decode whatever the overview is.
			var m Minutes
			if err := json.Unmarshal(c.Input.Minutes, &m); err != nil {
				t.Fatalf("the minutes do not decode: %v", err)
			}
			if c.Expected.Markdown == nil {
				return
			}
			if (m.Overview != nil) != (layout == "overview") {
				t.Errorf("the hub reads an overview: %v, the layout is %s", m.Overview != nil, layout)
			}
			if md := renderMinutes(&m, m.Start, m.Start.Location()); md != *c.Expected.Markdown {
				t.Errorf("markdown:\n%s\n--- want ---\n%s", md, *c.Expected.Markdown)
			}
			if name == "rich" || name == "one_group" || name == "figure_signs" { // the others break what the hub guarantees on purpose
				writerstest.CheckOverview(t, &m)
			}
		})
	}
}

// A part's notes for the merging call: every point and decision it gave, in a topic or not, those of a titled topic
// tagged with it, without marks; each section in the order of what it cites before the per-part cap, which keeps
// notes spread over the whole part, its first and last included (#28751), not a whole topic; a part's headline and
// conclusions are not read.
func TestMinutesNotesForMerge(t *testing.T) {
	chunk := []minutesLine{{N: 5, At: 40}, {N: 6, At: 50}, {Photo: 2, At: 55}, {N: 7, At: 60}, {N: 8, At: 70}}
	var a minutesAnswer
	if err := json.Unmarshal([]byte(`{"headline":"partheadline","conclusions":[{"text":"partconclusion","line":5}],
	  "topics":[{"title":"Late","points":[{"text":"late **one**","line":8},{"text":"later","line":9}]},
	            {"title":"**Early**","points":[{"text":"early","line":5}],"decisions":[{"text":"board","photo":2},{"text":"decided","line":7}]},
	            {"title":"","points":[{"text":"untitled","line":6}]}],
	  "points":[{"text":"outside","line":7}],"open":[{"text":"open **q**","line":8},{"text":"first q","line":5}],
	  "where":"**Room 3**","attendees":["**Bo**"],"actions":[{"who":"**Bo**","what":"**send** it","by":"**Friday**","line":6}]}`), &a); err != nil {
		t.Fatal(err)
	}
	p := notesForMerge(2, a, chunk, time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone), goldenZone, 3)
	show := func(list []prompts.KBMinutesNote) string {
		var out []string
		for _, n := range list {
			out = append(out, n.Text+"〈"+n.Topic+"〉")
		}
		return strings.Join(out, " | ")
	}
	if got := show(p.Points); got != "early〈Early〉 | untitled〈〉 | late one〈Late〉" {
		t.Errorf("points %s", got)
	}
	if got := show(p.Decisions); got != "board〈Early〉 | decided〈Early〉" || p.Decisions[0].Photo != 2 {
		t.Errorf("decisions %s", got)
	}
	if got := show(p.Open); got != "first q〈〉 | open q〈〉" {
		t.Errorf("open %s", got)
	}
	if raw, _ := json.Marshal(p); strings.Contains(string(raw), "partheadline") || strings.Contains(string(raw), "partconclusion") {
		t.Errorf("a part's headline or conclusions in its notes: %s", raw)
	}
	// Notes carry no marks: not in the texts, the place, the names or a deadline either.
	if raw, _ := json.Marshal(p); strings.Contains(string(raw), "**") || p.Where != "Room 3" || !slices.Equal(p.Attendees, []string{"Bo"}) ||
		len(p.Actions) != 1 || p.Actions[0].Who != "Bo" || p.Actions[0].By != "Friday" || p.Actions[0].Text != "send it" {
		t.Errorf("marks in the notes: %s", raw)
	}
}

// A deleted photo takes the bullets and conclusions citing it with its items: an empty topic goes, then an empty
// group, the group rule is applied again, and the overview goes once no topic is left.
func TestMinutesOverviewPhotoDropped(t *testing.T) {
	b := func(text string, at float64, photo int) MinutesBullet {
		return MinutesBullet{Text: text, At: at, Photo: photo}
	}
	m := &Minutes{Title: "t",
		Points: []MinutesPoint{{Text: "a", At: 1, Photo: 1}, {Text: "b", At: 2}, {Text: "c", At: 3}, {Text: "d", At: 4, Photo: 2}, {Text: "e", At: 5}},
		Overview: &MinutesOverview{
			Conclusions: []MinutesConclusion{{Text: "from the board", At: 1, Photo: 1}, {Text: "said", At: 2}},
			Groups: []MinutesGroup{
				{Title: "X", Topics: []MinutesTopic{{Title: "A", Icon: "general", Bullets: []MinutesBullet{b("a", 1, 1)}},
					{Title: "B", Icon: "general", Bullets: []MinutesBullet{b("b", 2, 0)}}}},
				{Title: "Y", Topics: []MinutesTopic{{Title: "C", Icon: "general", Bullets: []MinutesBullet{b("c", 3, 0)}},
					{Title: "D", Icon: "general", Bullets: []MinutesBullet{b("d", 4, 2), b("e", 5, 0)}}}},
			}}}
	writerstest.CheckOverview(t, m)
	dropPhotos(m, func(n int) bool { return n == 1 })
	if got := writerstest.GroupsOf(m.Overview); !slices.Equal(got, []string{": B, C, D"}) || len(m.Overview.Conclusions) != 1 || len(m.Points) != 4 {
		t.Fatalf("after photo 1: %q %+v", got, m.Overview.Conclusions)
	}
	writerstest.CheckOverview(t, m)
	dropPhotos(m, func(n int) bool { return n == 2 })
	if got := writerstest.GroupsOf(m.Overview); !slices.Equal(got, []string{": B, C, D"}) || len(m.Overview.Groups[0].Topics[2].Bullets) != 1 {
		t.Fatalf("after photo 2: %q", got)
	}
	writerstest.CheckOverview(t, m)
	only := &Minutes{Points: []MinutesPoint{{Text: "a", At: 1, Photo: 3}}, Actions: []MinutesAction{{ID: "a1", What: "x", At: 2}},
		Overview: &MinutesOverview{Headline: "h", Conclusions: []MinutesConclusion{{Text: "c", At: 1, Photo: 3}},
			Groups: []MinutesGroup{{Topics: []MinutesTopic{{Title: "A", Icon: "general", Bullets: []MinutesBullet{b("a", 1, 3)}}}}}}}
	dropPhotos(only, func(n int) bool { return n == 3 })
	if only.Overview != nil || len(only.Points) != 0 || len(only.Actions) != 1 {
		t.Fatalf("nothing left: %+v", only)
	}
	if got := renderMinutes(only, time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone), goldenZone); strings.Contains(got, "AI") {
		t.Errorf("markdown:\n%s", got)
	}
}
