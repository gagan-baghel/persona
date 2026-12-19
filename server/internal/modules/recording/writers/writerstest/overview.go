package writerstest

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// overviewFixtures is the shared fixture the mock hub, the iPhone and the web check too.
const overviewFixtures = "spec/fixtures/minutes-overview/cases.json"

type overviewCase struct {
	Name  string `json:"name"`
	Input struct {
		Minutes json.RawMessage `json:"minutes"`
	} `json:"input"`
	Expected struct {
		Layout   string          `json:"layout"`
		Overview json.RawMessage `json:"overview"`
		Markdown *string         `json:"markdown"`
	} `json:"expected"`
}

func OverviewCases(t *testing.T, root string) map[string]overviewCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, overviewFixtures))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Version int            `json:"version"`
		Cases   []overviewCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil || file.Version != 1 || len(file.Cases) == 0 {
		t.Fatalf("fixtures: version %d, %d cases, %v", file.Version, len(file.Cases), err)
	}
	out := map[string]overviewCase{}
	for _, c := range file.Cases {
		if _, dup := out[c.Name]; dup || c.Name == "" {
			t.Fatalf("case name %q twice or empty", c.Name)
		}
		out[c.Name] = c
	}
	return out
}

// JSONEqual: a and b are the same JSON once decoded into T (and so in T's field order).
func JSONEqual[T any](t *testing.T, a, b any) bool {
	t.Helper()
	norm := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var x T
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(x)
		return string(out)
	}
	return norm(a) == norm(b)
}

// overviewProblems are the guarantees ("The `overview` field") m's overview breaks.
func overviewProblems(m *recordingwire.Minutes) []string {
	var bad []string
	add := func(f string, a ...any) { bad = append(bad, fmt.Sprintf(f, a...)) }
	for _, p := range m.Points {
		if strings.Contains(p.Text, "**") {
			add("point %q has **", p.Text)
		}
	}
	for _, d := range m.Decisions {
		if strings.Contains(d.Text, "**") {
			add("decision %q has **", d.Text)
		}
	}
	o := m.Overview
	if o == nil {
		return bad
	}
	noMarks := func(what, s string, most int) {
		if strings.Contains(s, "**") {
			add("%s %q has **", what, s)
		}
		if utf8.RuneCountInString(s) > most {
			add("%s %q is over %d", what, s, most)
		}
	}
	strongOK := func(text string, strong []string) {
		if len(strong) > minutesStrongMax {
			add("strong %q of %q", strong, text)
		}
		rest := text
		for _, s := range strong {
			var found bool
			_, rest, found = strings.Cut(rest, s)
			if !found {
				add("missing or out of order: %q in %q", s, text)
			}
			if n := utf8.RuneCountInString(s); n < 1 || n > minutesStrongRunes || s == text {
				add("strong %q of %q", s, text)
			}
		}
	}
	noMarks("headline", o.Headline, minutesHeadlineRunes)
	if strings.EqualFold(o.Headline, m.Title) && o.Headline != "" {
		add("headline is the title")
	}
	if len(o.Groups) == 0 || len(o.Groups) > minutesGroupsMax || len(o.Groups) == 1 && o.Groups[0].Title != "" {
		add("%d groups", len(o.Groups))
	}
	var bullets []recordingwire.MinutesBullet
	cites := map[int]bool{}
	topics := 0
	lastGroup := math.Inf(-1)
	for _, g := range o.Groups {
		noMarks("group", g.Title, minutesGroupRunes)
		if len(o.Groups) > 1 && g.Title == "" {
			add("an untitled group among %d", len(o.Groups))
		}
		if len(g.Topics) == 0 {
			add("group %q has no topic", g.Title)
			continue
		}
		if f := firstAt(g.Topics[0]); f < lastGroup {
			add("group %q out of order", g.Title)
		} else {
			lastGroup = f
		}
		lastTopic := math.Inf(-1)
		for _, tp := range g.Topics {
			topics++
			noMarks("topic", tp.Title, minutesTopicRunes)
			if tp.Title == "" || !slices.Contains(minutesTopicIcons, tp.Icon) || len(tp.Bullets) == 0 {
				add("topic %+v", tp)
				continue
			}
			if firstAt(tp) < lastTopic {
				add("topic %q out of order", tp.Title)
			}
			lastTopic = firstAt(tp)
			for i, b := range tp.Bullets {
				noMarks("bullet", b.Text, minutesTextRunes)
				strongOK(b.Text, b.Strong)
				if i > 0 && b.At < tp.Bullets[i-1].At {
					add("bullet %q out of order", b.Text)
				}
				if b.Decision && b.Who != "" {
					add("decision %q has a who", b.Text)
				}
				if b.Photo > 0 {
					cites[b.Photo] = true
				}
				bullets = append(bullets, b)
			}
		}
	}
	if topics > minutesTopics {
		add("%d topics", topics)
	}
	for i := 0; i < len(o.Groups); i++ {
		for j := i + 1; j < len(o.Groups); j++ {
			if strings.EqualFold(o.Groups[i].Title, o.Groups[j].Title) {
				add("group %q twice", o.Groups[i].Title)
			}
		}
	}
	if len(o.Conclusions) > minutesConclusions {
		add("%d conclusions", len(o.Conclusions))
	}
	for _, c := range o.Conclusions {
		noMarks("conclusion", c.Text, minutesConclusionRunes)
		strongOK(c.Text, c.Strong)
		if c.Photo > 0 && !cites[c.Photo] {
			add("conclusion %q cites photo %d no bullet cites", c.Text, c.Photo)
		}
	}
	// One to one: every point and decision is one bullet, every bullet one of them.
	var mirror []recordingwire.MinutesBullet
	for _, p := range m.Points {
		mirror = append(mirror, recordingwire.MinutesBullet{Text: p.Text, At: p.At, Photo: p.Photo, Who: p.Who})
	}
	for _, d := range m.Decisions {
		mirror = append(mirror, recordingwire.MinutesBullet{Text: d.Text, At: d.At, Photo: d.Photo, Decision: true})
	}
	key := func(b recordingwire.MinutesBullet) string {
		return fmt.Sprintf("%v|%q|%v|%d|%q", b.Decision, b.Text, b.At, b.Photo, b.Who)
	}
	var got, want []string
	for _, b := range bullets {
		got = append(got, key(b))
	}
	for _, b := range mirror {
		want = append(want, key(b))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		add("bullets %v, items %v", got, want)
	}
	return bad
}

func CheckOverview(t *testing.T, m *recordingwire.Minutes) {
	t.Helper()
	for _, p := range overviewProblems(m) {
		t.Error(p)
	}
}

// GroupsOf is each group's title and its topics' titles, "title: a, b".
func GroupsOf(o *recordingwire.MinutesOverview) []string {
	var out []string
	if o == nil {
		return nil
	}
	for _, g := range o.Groups {
		var ts []string
		for _, tp := range g.Topics {
			ts = append(ts, tp.Title)
		}
		out = append(out, g.Title+": "+strings.Join(ts, ", "))
	}
	return out
}

// Check the output against the client contract independently of the writer's limits.
const (
	minutesHeadlineRunes   = 120
	minutesStrongMax       = 2
	minutesStrongRunes     = 20
	minutesGroupsMax       = 4
	minutesGroupRunes      = 24
	minutesTopicRunes      = 40
	minutesTextRunes       = 400
	minutesTopics          = 12
	minutesConclusions     = 4
	minutesConclusionRunes = 200
)

var minutesTopicIcons = []string{"progress", "schedule", "release", "performance", "metrics", "tooling", "quality", "design", "people", "customer", "budget", "risk", "general"}

func firstAt(t recordingwire.MinutesTopic) float64 {
	if len(t.Bullets) == 0 {
		return 0
	}
	return t.Bullets[0].At
}
