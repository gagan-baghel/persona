package memrecall

import (
	"slices"
	"strings"
	"testing"
)

func TestChannelIsolation(t *testing.T) {
	card := func(id string, tags ...string) RecallEntry { return makeRecallEntry(id, id, "world", tags, 620, 0) }
	a, b := "portrait:dim:guardrails:01234567", "portrait:dim:identity_stage:89abcdef"
	entries := []RecallEntry{card(a, "track:portrait"), card(b), card("general"), card("work", "track:work"), card("fact", "track:life"), card("noise", "scope:project:demo"), card("dual", "track:work", "track:portrait")}
	for _, tc := range []struct {
		q       Query
		project string
		want    []string
	}{
		{Query{channel: routeWork}, "", []string{"general", "work", "noise"}},
		{Query{personal: true}, "", []string{a, b, "fact", "general"}},
		{Query{tag: "生活"}, "", []string{"fact", a, b, "general"}}, // i18n-ignore
		{Query{personal: true}, "demo", []string{"noise", "general", "work"}},
	} {
		got := selectedRawIDs(tc.q.Select(false, entries, tc.project, "", nil, "", 3072, nil))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%+v: got %v want %v", tc, got, tc.want)
		}
	}
}

func TestExactSpaceAndRenderedBudget(t *testing.T) {
	short := "space:alpha"
	long := short + "-extra"
	entries := []RecallEntry{
		makeRecallEntry("wrong", short, "world", []string{long}, 999, 0).WithOrigin("alpha-extra"),
		makeRecallEntry("large", strings.Repeat("x", 750)+" (from: example source)", "world", []string{short}, 900, 1).WithMatchText("short"),
		makeRecallEntry("exact", strings.Repeat("x", 768), "world", []string{" Space:ALPHA "}, 800, 2),
		makeRecallEntry("origin", "ok", "world", nil, 700, 3).WithOrigin(" ALPHA "),
	}
	for _, budget := range []int{768, 770} {
		got := selectedRawIDs((Query{channel: routeLife, tag: short}).Select(true, entries, "", "", nil, "", budget, nil))
		want := []string{"exact"}
		if budget == 770 {
			want = append(want, "origin")
		}
		if !slices.Equal(got, want) {
			t.Errorf("budget %d: %v", budget, got)
		}
	}
	if hits, _, _ := ScoreEntry(short, "", []string{long}, nil, []string{short}); hits != 0 {
		t.Fatal("space prefix matched")
	}
}

func TestExplicitPersonalTerms(t *testing.T) {
	for _, term := range []string{"个人", "生活", "用户侧写", "personal", "life", "user profile", "profile", "persona", "個人", "プロフィール"} { // i18n-ignore
		if !IsDiscriminativeTerm(term) {
			t.Error(term)
		}
	}
	if !EntityStopwords["个人"] {
		t.Fatal("automatic stopword lost")
	} // i18n-ignore
}

func TestSpaceIntentUsesVisibleExactTracks(t *testing.T) {
	entries := []RecallEntry{makeRecallEntry("fact", "fact", "world", []string{"space:demo", "track:life"}, 620, 0)}
	if (Query{}).InSpace("demo", true, entries).route("", "", nil) != routeLife {
		t.Fatal("missing life context")
	}
	if (Query{}).InSpace("dem", true, entries).route("", "", nil) != routeAuto {
		t.Fatal("prefix selected a channel")
	}
	if (Query{}).InSpace("demo", true, entries).route("project", "", nil) != routeWork {
		t.Fatal("project did not win")
	}
	if (Query{channel: routeAll}).InSpace("demo", true, entries).route("", "", nil) != routeAll {
		t.Fatal("explicit channel lost")
	}
}

func TestChannelSummaryIsolation(t *testing.T) {
	for _, snr := range []bool{false, true} {
		entries := []RecallEntry{}
		for _, id := range []string{"portrait:values_beliefs", "profile:overview", "memory-extension:PROFILE:summary", "lr-keep"} {
			entries = append(entries, makeRecallEntry(id, id, "world", []string{"deploy"}, 980, 0))
		}
		for _, tag := range []string{"", "deploy"} {
			got := (Query{channel: routeWork, tag: tag}).Select(snr, entries, "", "", nil, "", 3072, nil)
			if !slices.Equal(selectedRawIDs(got), []string{"lr-keep"}) {
				t.Fatalf("work snr=%v %q: %v", snr, tag, selectedRawIDs(got))
			}
		}
	}
}

func TestChannelRenderedQuotas(t *testing.T) {
	large := makeRecallEntry("portrait:identity_stage", strings.Repeat("a", 760)+" (from: example source)", "world", []string{"atlas"}, 990, 0).WithMatchText("atlas")
	other := makeRecallEntry("lr-shared", "atlas", "workflow", []string{"atlas"}, 800, 1)
	for _, tc := range []struct {
		entries []RecallEntry
		want    string
	}{
		{[]RecallEntry{large}, large.rawID}, {[]RecallEntry{large, other}, other.rawID},
	} {
		got := Automatic("atlas").Select(true, tc.entries, "", "", nil, "", 3072, nil)
		if !slices.Equal(selectedRawIDs(got), []string{tc.want}) {
			t.Fatalf("auto %v", selectedRawIDs(got))
		}
	}
	for _, e := range []RecallEntry{large, makeRecallEntry("lr-shared", strings.Repeat("r", 1188), "interaction", nil, 700, 0), makeRecallEntry("fact", strings.Repeat("f", 940), "world", []string{"track:life"}, 620, 0), makeRecallEntry("person:example", strings.Repeat("p", 990), "people", nil, 800, 0)} {
		for _, c := range []channel{routeLife, routePortrait, routePeople, routeAll} {
			if got := (Query{channel: c}).Select(true, []RecallEntry{e}, "", "", nil, "", 3072, nil); len(got) != 1 {
				t.Errorf("%s dropped %s", c.name, e.rawID)
			}
		}
	}
	var cards []RecallEntry
	for i, id := range []string{"guardrails", "identity_stage", "values_beliefs", "thinking_decision", "communication_cognition", "non_work_interests"} {
		cards = append(cards, makeRecallEntry("portrait:dim:"+id+":abcd1234", strings.Repeat(string(rune('a'+i)), 512), "world", []string{"track:portrait"}, 700-i, i))
	}
	cards = append(cards, other)
	for budget, want := range map[int]int{3072: 6, 3071: 6, 0: 0, -1: 0} {
		got := (Query{channel: routePortrait}).Select(true, cards, "", "", nil, "", budget, nil)
		total := 0
		for _, e := range got {
			total += len(e.Text())
		}
		if len(got) != want || total > max(0, budget) || budget == 3072 && total != budget || budget == 3071 && got[5].Layer() != LayerRule {
			t.Errorf("budget=%d bytes=%d ids=%v", budget, total, selectedRawIDs(got))
		}
	}
}

func TestSelectorRanksWithoutFallback(t *testing.T) {
	entries := []RecallEntry{
		makeRecallEntry("lr-tagged", "first", "workflow", []string{" SPACE:Alpha "}, 680, 0),
		makeRecallEntry("origin", "second", "world", nil, 990, 1).WithOrigin(" Alpha "),
		makeRecallEntry("prefix", "space:alpha", "world", []string{"space:alpha-extra"}, 999, 2).WithOrigin("alpha-extra"),
	}
	for _, c := range []channel{routeAuto, routeWork, routeAll, routeLife} {
		got := (Query{channel: c, tag: " Space:ALPHA "}).Select(false, entries, "", "", nil, "", 3072, nil)
		if !slices.Equal(selectedRawIDs(got), []string{"origin", "lr-tagged"}) || got[0].Layer() != LayerFact || got[1].Layer() != LayerRule || got[0].MatchTier() != MatchTierStrong {
			t.Errorf("%s got %v", c.name, got)
		}
	}
	if hits, _, exact := ScoreEntry("", "", entries[0].tags, nil, []string{" Space:ALPHA "}); hits != 1 || exact != 1 {
		t.Fatal("normalized subject mismatch")
	}
}

func TestSpaceDoesNotOverrideSearch(t *testing.T) {
	entries := []RecallEntry{
		makeRecallEntry("fact", "hiking", "world", []string{"space:demo", "track:life"}, 940, 0),
		makeRecallEntry("portrait:guardrails", "boundaries", "world", []string{"space:demo", "track:portrait"}, 800, 1),
		makeRecallEntry("work", "deploy", "workflow", []string{"space:other", "track:work"}, 900, 2),
		makeRecallEntry("contact", "people", "people", nil, 700, 3),
	}
	for _, tc := range []struct {
		c          channel
		tag, first string
	}{
		{routeAuto, "deploy", "work"}, {routeAuto, "space:other deploy", "work"}, {routeAuto, "space:demo", "fact"},
		{routeAuto, "space:demo 个人", "portrait:guardrails"}, {routeLife, "people", "contact"}, // i18n-ignore
		{routeAuto, "生活 hiking", "fact"}, {routeAuto, "个人 boundaries", "portrait:guardrails"}, // i18n-ignore
	} {
		q := (Query{channel: tc.c, tag: tc.tag}).InSpace(" DEMO ", true, entries)
		got := q.Select(false, entries, "", "", nil, "", 3072, nil)
		if len(got) == 0 || got[0].Entry().RawID() != tc.first || tc.tag == "people" && len(got) != 1 {
			t.Errorf("%q got %v", tc.tag, selectedRawIDs(got))
		}
	}
	for _, word := range []string{"我的画像", "我是谁", "兴趣", "价值观"} { // i18n-ignore
		if intent(word) != routePortrait {
			t.Error(word)
		}
	}
}

func TestChannelRankAndDedup(t *testing.T) {
	entries := []RecallEntry{
		makeRecallEntry("body", "atlas cedar", "people", nil, 990, 0),
		makeRecallEntry("partial", "atlas", "world", []string{"atlas"}, 999, 1),
		makeRecallEntry("substring", "cedar", "world", []string{"atlas-x"}, 900, 2),
		makeRecallEntry("exact", "cedar example", "world", []string{"atlas"}, 620, 3),
		makeRecallEntry("exact", "cedar duplicate", "world", []string{"atlas"}, 500, 4),
		makeRecallEntry("duplicate", " CEDAR   example ", "world", []string{"atlas"}, 400, 5),
	}
	for _, c := range []channel{routePeople, routeAll} {
		got := (Query{channel: c, tag: "atlas cedar"}).Select(false, entries, "", "", nil, "", 3072, nil)
		if !slices.Equal(selectedRawIDs(got), []string{"exact", "substring", "body", "partial"}) || got[0].MatchTier() != MatchTierStrong {
			t.Errorf("%s %v", c.name, selectedRawIDs(got))
		}
	}
	person := makeRecallEntry(" Memory-Extension:PERSON:one ", "contact", " People ", nil, 200, 0)
	got := (Query{channel: routePeople}).Select(true, []RecallEntry{entries[1], person}, "", "", nil, "", 3072, nil)
	if len(got) != 2 || got[0].ID() != person.ID() {
		t.Fatal("person priority lost")
	}
	for _, term := range []string{"profile", "persona", "个人", "用户侧写", "プロフィール"} { // i18n-ignore
		if _, _, _, strong := ScoreEntryDetail(term, "", nil, nil, []string{term}); strong {
			t.Errorf("weak body %q promoted", term)
		}
		if _, _, _, strong := ScoreEntryDetail("", "", []string{term}, nil, []string{term}); !strong {
			t.Errorf("explicit subject %q suppressed", term)
		}
	}
}

func TestAllWithProjectKeepsEveryLayer(t *testing.T) {
	entries := []RecallEntry{
		makeRecallEntry("lr-work", strings.Repeat("w", 1000), "workflow", []string{"scope:project:alpha", "track:work"}, 999, 0),
		makeRecallEntry("portrait:overview", "profile", "world", []string{"track:portrait"}, 810, 1),
		makeRecallEntry("fact", "fact", "world", []string{"track:life"}, 700, 2),
		makeRecallEntry("other", "another project", "world", []string{"scope:project:beta"}, 900, 3),
	}
	q, ok := ParseQuery("", "all", false, true)
	if !ok {
		t.Fatal("all rejected with a project")
	}
	got := q.Select(true, entries, "alpha", "", nil, "", 3072, nil)
	if !slices.Equal(selectedRawIDs(got), []string{"lr-work", "portrait:overview", "fact"}) {
		t.Fatal(selectedRawIDs(got))
	}
	e := entries[0].WithOrigin(" ALPHA ")
	if h, _, exact, _ := e.score([]string{" space:Alpha "}); h != 1 || exact != 1 {
		t.Fatal("origin was not scored as an exact space")
	}
}

func TestChannelTurnDedup(t *testing.T) {
	ledger := NewTurnRecallLedger(1)
	ledger.BeginTurn("session", nil)
	q := Query{channel: routePortrait}
	cards := []RecallEntry{makeRecallEntry("portrait:dim:guardrails:01234567", "same summary", "world", nil, 620, 0)}
	if got := q.Select(true, cards, "", "", ledger, "session", 3072, nil); len(got) != 1 {
		t.Fatal(got)
	}
	cards[0] = makeRecallEntry("portrait:dim:guardrails:89abcdef", "Same  summary", "world", nil, 630, 0)
	if got := q.Select(true, cards, "", "", ledger, "session", 3072, nil); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSceneMatchRetainsProjectAndSpaceChecks(t *testing.T) {
	hit := makeRecallEntry("sample", "verify assumptions", "world", []string{"scope:project:alpha"}, 800, 0).WithSceneMatch(true).WithOrigin("team")
	q := Query{tag: "milestone", channel: routeAll}
	for _, snr := range []bool{true, false} {
		selectFor := func(q Query, project string, entry RecallEntry) int {
			return len(q.Select(snr, []RecallEntry{entry}, project, "", nil, "", 3072, nil))
		}
		if selectFor(q, "alpha", hit) != 1 || selectFor(q, "beta", hit) != 0 || selectFor(q, "alpha", hit.WithSceneMatch(false)) != 0 || selectFor(Query{tag: "space:other milestone", channel: routeAll}, "alpha", hit) != 0 {
			t.Fatal("semantic hit lost or scope widened")
		}
	}
}
