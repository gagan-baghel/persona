package memrecall

import (
	"slices"
	"testing"
)

func TestNormalizeProject(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  Proj-Alpha \t ", "proj-alpha"},
		{"   \t\n ", ""},
		{"scope:project:Proj-Alpha", "proj-alpha"},
		{"  SCOPE:PROJECT:  Proj-Alpha  ", "proj-alpha"},
		{"project:Proj-Beta", "proj-beta"},
		{"scope:project:project:Proj-Gamma", "proj-gamma"},
		{"scope:project:", ""},
		{"scope:project:   ", ""},
		{"global", ""},
		{"scope:project:GLOBAL", ""},
		{"  Alpha   Platform ", "alpha platform"},
	}
	for _, tc := range cases {
		if got := NormalizeProject(tc.in); got != tc.want {
			t.Errorf("NormalizeProject(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestEntryProjectMatch verifies unified project matching invariants:
// prefix scope:project:<slug> and bare slug/display name equivalence, other-project
// exclusion without bare-mention bleed, multi-tag handling, and global preservation.
func TestEntryProjectMatch(t *testing.T) {
	cases := []struct {
		name      string
		subjects  []string
		slug      string
		projName  string
		wantScope bool
		wantMatch bool
	}{
		{"prefix exact slug", []string{"scope:project:proj-alpha", "deploy"}, "proj-alpha", "Alpha Platform", true, true},
		{"prefix case and whitespace normalized", []string{"  SCOPE:PROJECT: Proj-Alpha  "}, "  PROJ-ALPHA ", "", true, true},
		{"prefix exact display name", []string{"scope:project:Alpha Platform"}, "proj-alpha", "Alpha Platform", true, true},
		{"prefix non-matching other project", []string{"scope:project:proj-beta", "deploy"}, "proj-alpha", "Alpha Platform", true, false},
		{"prefix other project with bare target mention does not bleed", []string{"scope:project:proj-beta", "proj-alpha", "Alpha Platform"}, "proj-alpha", "Alpha Platform", true, false},
		{"prefix superstring is not a match", []string{"scope:project:proj-alpha-v2"}, "proj-alpha", "", true, false},
		{"multi-tag keeps match after other project", []string{"scope:project:proj-beta", "scope:project:proj-alpha", "deploy"}, "proj-alpha", "", true, true},
		{"multi-tag global plus other project excluded", []string{"scope:global", "scope:project:proj-beta"}, "proj-alpha", "", true, false},
		{"bare slug exact match equivalent to prefix", []string{"proj-alpha", "deploy"}, "proj-alpha", "Alpha Platform", false, true},
		{"bare display name exact match equivalent to prefix", []string{"Alpha  Platform", "deploy"}, "proj-alpha", "Alpha Platform", false, true},
		{"bare other project remains unscoped global", []string{"proj-beta", "deploy"}, "proj-alpha", "Alpha Platform", false, false},
		{"empty project prefix ignored as global", []string{"scope:project:", "scope:project:   "}, "proj-alpha", "", false, false},
		{"global tag only preserved", []string{"scope:global", "deploy"}, "proj-alpha", "", false, false},
		{"no tags preserved", nil, "proj-alpha", "", false, false},
		{"empty filter still detects explicit project scope", []string{"scope:project:proj-alpha"}, "", "", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hasScope, matches := EntryProjectMatch(tc.subjects, tc.slug, tc.projName)
			if hasScope != tc.wantScope || matches != tc.wantMatch {
				t.Fatalf("EntryProjectMatch(%v, %q, %q) = (%v, %v), want (%v, %v)",
					tc.subjects, tc.slug, tc.projName, hasScope, matches, tc.wantScope, tc.wantMatch)
			}
		})
	}
}

// TestResolveProject verifies project matching with leader auto-fallback and non-inference for main/unbound sessions.
func TestResolveProject(t *testing.T) {
	cases := []struct {
		name      string
		explicit  string
		isLeader  bool
		boundSlug string
		boundName string
		wantSlug  string
		wantName  string
	}{
		{"main empty explicit stays empty", "", false, "proj-alpha", "Alpha Platform", "", ""},
		{"main explicit normalized", "  Proj-Beta ", false, "proj-alpha", "Alpha Platform", "proj-beta", ""},
		{"leader empty explicit falls back to bound project", "", true, "proj-alpha", "Alpha Platform", "proj-alpha", "Alpha Platform"},
		{"leader explicit matching bound keeps display name", "  SCOPE:PROJECT:Proj-Alpha ", true, "proj-alpha", "Alpha Platform", "proj-alpha", "Alpha Platform"},
		{"leader explicit other project overrides bound", "  Proj-Beta ", true, "proj-alpha", "Alpha Platform", "proj-beta", ""},
		{"leader without bound project stays empty", "", true, "", "", "", ""},
		{"leader bound display name only fallback", "", true, "", "Alpha Platform", "alpha platform", "Alpha Platform"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSlug, gotName := ResolveProject(tc.explicit, tc.isLeader, tc.boundSlug, tc.boundName)
			if gotSlug != tc.wantSlug || gotName != tc.wantName {
				t.Fatalf("ResolveProject(%q, %v, %q, %q) = (%q, %q), want (%q, %q)",
					tc.explicit, tc.isLeader, tc.boundSlug, tc.boundName, gotSlug, gotName, tc.wantSlug, tc.wantName)
			}
		})
	}
}

func TestUniqueQueryTermsAndScoreEntry(t *testing.T) {
	terms := UniqueQueryTerms("  Deploy \t ALPHA deploy rollback ")
	want := []string{"deploy", "alpha", "rollback"}
	if !slices.Equal(terms, want) {
		t.Fatalf("UniqueQueryTerms = %v, want %v", terms, want)
	}
	matched, subj, exact := ScoreEntry(
		"Verify proj-alpha deploy checklist",
		"workflow",
		[]string{"alpha", "deploy-notes"},
		[]string{"ops"},
		[]string{"alpha", "deploy", "workflow", "absent"},
	)
	if matched != 3 || subj != 3 || exact != 2 {
		t.Fatalf("ScoreEntry = (%d, %d, %d), want (3, 3, 2)", matched, subj, exact)
	}
}

func TestResolveProjectWithContext(t *testing.T) {
	catalog := []KnownProject{
		NewKnownProject("proj-alpha", "Alpha Platform", "alpha-core", "星尘引擎"),
		NewKnownProject("proj-alpha-v2", "Alpha Next"),
		NewKnownProject("proj-beta", "Beta Console", "beta-ui"),
		NewKnownProject("proj-shared-a", "Shared A", "ambig-alias"),
		NewKnownProject("proj-shared-b", "Shared B", "ambig-alias"),
		NewKnownProject("runtime", "Runtime"),
		NewKnownProject("ab", "AB"),
		NewKnownProject("proj-mixed", "Mixed Tool", "go工具", "工具go"),
	}
	cases := []struct {
		name      string
		explicit  string
		isLeader  bool
		boundSlug string
		boundName string
		ctx       ProjectContext
		wantSlug  string
		wantName  string
	}{
		{
			name:     "explicit project always wins over non-leader context",
			explicit: "  Proj-Beta ",
			ctx:      NewProjectContext([]KnownProject{NewKnownProject("proj-alpha", "Alpha Platform")}, "check proj-alpha", "", catalog),
			wantSlug: "proj-beta",
			wantName: "",
		},
		{
			name:      "leader keeps bound project unchanged regardless of context",
			isLeader:  true,
			boundSlug: "proj-alpha",
			boundName: "Alpha Platform",
			ctx:       NewProjectContext([]KnownProject{NewKnownProject("proj-beta", "Beta Console")}, "check proj-beta", "", catalog),
			wantSlug:  "proj-alpha",
			wantName:  "Alpha Platform",
		},
		{
			name:     "non-leader single workspace or task binding auto-fills and enriches name",
			ctx:      NewProjectContext([]KnownProject{NewKnownProject("proj-alpha", "")}, "check deploy logs", "", catalog),
			wantSlug: "proj-alpha",
			wantName: "Alpha Platform",
		},
		{
			name:     "non-leader single binding plus same project in message stays unique",
			ctx:      NewProjectContext([]KnownProject{NewKnownProject("proj-alpha", "Alpha Platform")}, "check proj-alpha deploy", "", catalog),
			wantSlug: "proj-alpha",
			wantName: "Alpha Platform",
		},
		{
			name:     "non-leader single binding plus different known project in message fails open",
			ctx:      NewProjectContext([]KnownProject{NewKnownProject("proj-alpha", "Alpha Platform")}, "compare with proj-beta", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name: "non-leader multiple distinct bound projects fails open",
			ctx: NewProjectContext([]KnownProject{
				NewKnownProject("proj-alpha", "Alpha Platform"),
				NewKnownProject("proj-beta", "Beta Console"),
			}, "check status", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader single-turn query hits unique slug in mixed prose",
			ctx:      NewProjectContext(nil, "请检查一下proj-alpha的发布配置", "", catalog),
			wantSlug: "proj-alpha",
			wantName: "Alpha Platform",
		},
		{
			name:     "non-leader single-turn query hits unique alias",
			ctx:      NewProjectContext(nil, "review alpha-core retry rules", "", catalog),
			wantSlug: "proj-alpha",
			wantName: "Alpha Platform",
		},
		{
			name:     "non-leader single-turn query hits unique CJK alias",
			ctx:      NewProjectContext(nil, "帮我查一下星尘引擎的回滚策略", "", catalog),
			wantSlug: "proj-alpha",
			wantName: "Alpha Platform",
		},
		{
			name:     "non-leader identifier boundary prevents alpha matching alpha-v2",
			ctx:      NewProjectContext(nil, "check proj-alpha-v2 rollout", "", catalog),
			wantSlug: "proj-alpha-v2",
			wantName: "Alpha Next",
		},
		{
			name:     "non-leader recall tag hits unique known project",
			ctx:      NewProjectContext(nil, "general question", "scope:project:proj-beta", catalog),
			wantSlug: "proj-beta",
			wantName: "Beta Console",
		},
		{
			name:     "non-leader explicit project tag matches short slug in catalog",
			ctx:      NewProjectContext(nil, "", "scope:project:ab", catalog),
			wantSlug: "ab",
			wantName: "AB",
		},
		{
			name:     "non-leader two distinct projects in query strictly fails open",
			ctx:      NewProjectContext(nil, "sync proj-alpha and proj-beta configs", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader ambiguous alias shared by two projects fails open",
			ctx:      NewProjectContext(nil, "inspect ambig-alias errors", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader generic or short project name in free text fails open",
			ctx:      NewProjectContext(nil, "check runtime and ab settings", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader unknown project mention fails open",
			ctx:      NewProjectContext(nil, "check proj-unknown status", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader empty context fails open",
			ctx:      NewProjectContext(nil, "", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader explicit global sentinel opts out of auto-binding",
			explicit: "global",
			ctx:      NewProjectContext([]KnownProject{NewKnownProject("proj-alpha", "Alpha Platform")}, "check proj-alpha", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader explicit scope:project:global sentinel opts out of auto-binding",
			explicit: "scope:project:GLOBAL",
			ctx:      NewProjectContext(nil, "check proj-alpha", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader mixed ASCII-CJK alias matches on boundary",
			ctx:      NewProjectContext(nil, "请检查go工具的配置", "", catalog),
			wantSlug: "proj-mixed",
			wantName: "Mixed Tool",
		},
		{
			name:     "non-leader mixed ASCII-CJK alias rejects ASCII prefix bleed",
			ctx:      NewProjectContext(nil, "请检查django工具的配置", "", catalog),
			wantSlug: "",
			wantName: "",
		},
		{
			name:     "non-leader mixed CJK-ASCII alias rejects ASCII suffix bleed",
			ctx:      NewProjectContext(nil, "请检查工具golang的配置", "", catalog),
			wantSlug: "",
			wantName: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSlug, gotName := ResolveProjectWithContext(tc.explicit, tc.isLeader, tc.boundSlug, tc.boundName, tc.ctx)
			if gotSlug != tc.wantSlug || gotName != tc.wantName {
				t.Fatalf("ResolveProjectWithContext() = (%q, %q), want (%q, %q)", gotSlug, gotName, tc.wantSlug, tc.wantName)
			}
		})
	}
}

func TestOrderForAssemblyAndSelectProjectEntries(t *testing.T) {
	type item struct {
		id       string
		standing bool
		rank     int
		tags     []string
	}
	items := []item{
		{id: "non-high", standing: false, rank: 900, tags: []string{"scope:project:proj-alpha"}},
		{id: "stand-low", standing: true, rank: 100, tags: []string{"scope:project:proj-alpha"}},
		{id: "stand-high", standing: true, rank: 500, tags: []string{"scope:project:proj-beta"}},
	}
	OrderForAssembly(items, func(x item) bool { return x.standing }, func(x item) int { return x.rank })
	gotOrder := []string{items[0].id, items[1].id, items[2].id}
	if want := []string{"non-high", "stand-low", "stand-high"}; !slices.Equal(gotOrder, want) {
		t.Fatalf("OrderForAssembly = %v, want %v", gotOrder, want)
	}
	dedup := NewTurnDedup()
	dedup.Add("stand-low", "")
	picked := SelectProjectEntries(items, "proj-alpha", "", dedup, func(x item) (string, string, []string, int) {
		return x.id, "", x.tags, x.rank
	})
	if len(picked) != 1 || picked[0].id != "non-high" {
		t.Fatalf("SelectProjectEntries = %+v, want [non-high]", picked)
	}
}

func TestSelectRecallOrRecent(t *testing.T) {
	entries := []RecallEntry{
		NewRecallEntry("e1", "e1", "oldest entry", "world", nil, nil, "ext-a", 100, 0),
		NewRecallEntry("e2", "e2", "middle entry", "world", nil, nil, "ext-a", 200, 1),
		NewRecallEntry("e3", "e3", "newest entry", "world", nil, nil, "ext-a", 300, 2),
	}
	led := NewTurnRecallLedger(4)
	led.BeginTurn("sess-1", nil)
	got := SelectRecallOrRecent(true, entries, "", "", "", led, "sess-1", len("middle entry")+len("newest entry"), nil)
	if len(got) != 2 || got[0].ID() != "e2" || got[1].ID() != "e3" {
		t.Fatalf("SelectRecallOrRecent first call = %+v, want [e2, e3]", got)
	}
	// Repeat call in same turn skips already-committed e2/e3 and picks e1.
	got2 := SelectRecallOrRecent(true, entries, "", "", "", led, "sess-1", 1024, nil)
	if len(got2) != 1 || got2[0].ID() != "e1" {
		t.Fatalf("SelectRecallOrRecent second call = %+v, want [e1]", got2)
	}
}
