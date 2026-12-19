package kb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestLexicon(t *testing.T, e *Engine, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.Store.Dir, ".lexicon.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e.ReloadLexicon()
}

func TestSearchAliasExpansionIsOptInAndSharesAndGroups(t *testing.T) {
	e := testEngine(t, nil)
	now := time.Now().UTC()
	for _, item := range []Item{
		{Kind: KindDoc, ID: "alpha-only", Title: "Alpha note", Content: "alpha without the second concept", ModifiedAt: now},
		{Kind: KindDoc, ID: "alpha-gateway", Title: "Alpha gateway", Content: "ALP gateway implementation", ModifiedAt: now},
	} {
		if err := e.Store.PutItem(&item); err != nil {
			t.Fatal(err)
		}
	}
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["阿尔法","alpha","ALP"]]}`)

	offText, _, _, _, offAlias := e.SearchCoverage("阿尔法", KindDoc, false, 10, nil)
	if offAlias || offText != "" {
		t.Fatalf("alias expansion off: expanded=%v text=%q", offAlias, offText)
	}

	e.AliasExpand = true
	onText, onTotal, _, _, onAlias := e.SearchCoverage("阿尔法", KindDoc, false, 10, nil)
	if !onAlias || !strings.Contains(onText, "docs/alpha-only.json") || !strings.Contains(onText, "docs/alpha-gateway.json") {
		t.Fatalf("alias expansion missed synonym-only documents: expanded=%v text=%q", onAlias, onText)
	}
	if onTotal < 2 {
		t.Fatalf("alias coverage total = %d, want the matching line counts", onTotal)
	}

	andText, _, _, _, andAlias := e.SearchCoverage("阿尔法 gateway", KindDoc, false, 10, nil)
	if !andAlias || strings.Contains(andText, "alpha-only") || !strings.Contains(andText, "alpha-gateway") {
		t.Fatalf("alias OR groups did not preserve query-word AND: expanded=%v text=%q", andAlias, andText)
	}
}

func TestTopicGroupsByDomainAndFallsBackToAncestor(t *testing.T) {
	e := testEngine(t, nil)
	for _, topic := range []*Topic{
		{Slug: "platform", Name: "平台"},
		{Slug: "gateway-child", Name: "网关运维", Parent: "platform"},
		{Slug: "note-match", Name: "成本", Note: "gateway and 网关"},
		{Slug: "other", Name: "Other", Note: "unrelated"},
	} {
		putTopic(t, e, topic, topicFile{Points: []TopicPoint{{ID: "p-" + topic.Slug, Kind: "fact", Text: "synthetic"}}})
	}
	items := []Entry{
		{Kind: KindTopic, ID: "gateway-child", Name: "网关运维"},
		{Kind: KindTopic, ID: "note-match", Name: "成本"},
		{Kind: KindTopic, ID: "other", Name: "Other"},
	}
	writeTestLexicon(t, e, `{"version":1,"domains":[{"id":"platform","names":["平台","Platform"],"terms":["网关","gateway"]}]}`)
	groups := e.GroupTopicsByDomain(items)
	if len(groups) != 2 || !groups[0].HasDomain() || groups[0].DomainDisplayName("en") != "Platform" || groups[0].AncestorTitle() != "" {
		t.Fatalf("domain groups = %+v", groups)
	}
	first, second := groups[0].Entries()[0].ID, groups[0].Entries()[1].ID
	if first != "gateway-child" || second != "note-match" {
		t.Fatalf("domain topic order = %v, %v", first, second)
	}
	if !groups[1].IsUncategorized() || len(groups[1].Entries()) != 1 || groups[1].Entries()[0].ID != "other" {
		t.Fatalf("uncategorized group = %+v", groups[1])
	}

	writeTestLexicon(t, e, `{"version":1}`)
	fallback := e.GroupTopicsByDomain(items)
	if len(fallback) != 3 || fallback[0].AncestorTitle() != "平台" || len(fallback[0].Entries()) != 1 || fallback[0].Entries()[0].ID != "gateway-child" {
		t.Fatalf("ancestor fallback = %+v", fallback)
	}
}

func TestEntityCandidatesUseJointAliasIndex(t *testing.T) {
	e := testEngine(t, nil)
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["阿尔法","alpha","ALP"]]}`)
	if err := e.Store.PutProject(&Project{Slug: "alpha-project", Name: "Alpha", Aliases: []string{"阿尔法项目"}, Status: "active"}); err != nil {
		t.Fatal(err)
	}
	putTopic(t, e, &Topic{Slug: "alpha-topic", Name: "Alpha topic", Aliases: []string{"alpha"}}, topicFile{})
	if err := e.Store.PutPerson(&Person{ID: "person-alpha", Name: "ALP"}); err != nil {
		t.Fatal(err)
	}
	got := e.EntityCandidates("阿尔法", KindProject, 3)
	if len(got) != 3 || got[0].Kind() != KindProject || got[0].ID() != "alpha-project" {
		t.Fatalf("preferred project candidates = %+v", got)
	}
	kinds := map[string]bool{}
	for _, candidate := range got {
		kinds[candidate.Kind()] = true
	}
	if !kinds[KindTopic] || !kinds[KindPerson] {
		t.Fatalf("joint candidates missing kinds: %+v", got)
	}
}

func TestAliasExpansionNotReportedWithoutStageOneHits(t *testing.T) {
	e := testEngine(t, nil)
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["阿尔法","alpha"]]}`)
	text, _, _, _, expanded := e.SearchCoverage("阿尔法", KindDoc, false, 10, nil)
	if expanded || text != "" {
		t.Fatalf("empty alias search reported expansion: expanded=%v text=%q", expanded, text)
	}
}

func TestLexiconDotfileNeverEntersSearchResults(t *testing.T) {
	e := testEngine(t, nil)
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["hiddenmarker","other"]]}`)
	e.AliasExpand = true
	text, _, _, _, _ := e.SearchCoverage("hiddenmarker", "", false, 10, nil)
	if strings.Contains(text, ".lexicon") || strings.Contains(text, "hiddenmarker") {
		t.Fatalf("lexicon file entered search: %q", text)
	}
}

func TestAliasExpansionKeepsMixedScriptOriginalRecall(t *testing.T) {
	e := testEngine(t, nil)
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["alpha","阿尔法"],["api","application"]]}`)
	for _, item := range []Item{
		{Kind: KindDoc, ID: "mixed-alpha", Title: "Release", Content: "上线alpha版本"},
		{Kind: KindDoc, ID: "mixed-api", Title: "Gateway", Content: "API网关"},
	} {
		if err := e.Store.PutItem(&item); err != nil {
			t.Fatal(err)
		}
	}
	e.AliasExpand = true
	for query, want := range map[string]string{"alpha": "docs/mixed-alpha.json", "api": "docs/mixed-api.json"} {
		report := e.searchTiered(query, false, 10, nil)
		if !report.AliasExpanded || report.Fallback || !reportHasPath(report, want) {
			t.Fatalf("mixed-script query %q lost original recall: expanded=%v fallback=%v hits=%+v", query, report.AliasExpanded, report.Fallback, report.Hits)
		}
	}
}

func TestAliasExpansionMatchesAlternativeAdjacentToChinese(t *testing.T) {
	e := testEngine(t, nil)
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["阿尔法","alpha"]]}`)
	if err := e.Store.PutItem(&Item{Kind: KindDoc, ID: "mixed-script-alternative", Title: "Release", Content: "上线alpha版本"}); err != nil {
		t.Fatal(err)
	}
	e.AliasExpand = true
	report := e.searchTiered("阿尔法", false, 10, nil)
	if !report.AliasExpanded || report.Fallback || !reportHasPath(report, "docs/mixed-script-alternative.json") {
		t.Fatalf("alternative alpha next to Chinese lost recall: expanded=%v fallback=%v hits=%+v", report.AliasExpanded, report.Fallback, report.Hits)
	}
}

func TestAliasFieldWeightUsesSameBoundaryMatchAsSearch(t *testing.T) {
	groups := [][]string{{"阿尔法", "alpha", "alp"}}
	// "alpine" contains alp but is not a valid alternative hit. The summary's original word must determine the weight.
	line := `{"title":"alpine notes","summary":"阿尔法 confirmed"}`
	if got := fieldWeightAlias("docs/synthetic.json", line, groups); got != 2 {
		t.Fatalf("alias field weight = %v, want summary weight 2", got)
	}
	if got := fieldWeightAlias("docs/synthetic.json", `{"title":"ALPHA plan"}`, groups); got != 4 {
		t.Fatalf("folded alias title weight = %v, want title weight 4", got)
	}
}

func TestAliasExpansionDoesNotNarrowOriginalResults(t *testing.T) {
	e := testEngine(t, nil)
	writeTestLexicon(t, e, `{"version":1,"equivalents":[["alpha","阿尔法"]]}`)
	for _, item := range []Item{
		{Kind: KindDoc, ID: "deployment", Title: "Deployment", Content: "alpha deployment notes"},
		{Kind: KindDoc, ID: "alias-only", Title: "Alias", Content: "阿尔法 deploy notes"},
	} {
		if err := e.Store.PutItem(&item); err != nil {
			t.Fatal(err)
		}
	}
	e.AliasExpand = false
	before := e.searchTiered("alpha deploy", false, 20, nil)
	if !reportHasPath(before, "docs/deployment.json") {
		t.Fatalf("default search did not find deployment: %+v", before.Hits)
	}
	e.AliasExpand = true
	after := e.searchTiered("alpha deploy", false, 20, nil)
	if !after.AliasExpanded || after.Fallback {
		t.Fatalf("expanded query did not use the strict first stage: expanded=%v fallback=%v", after.AliasExpanded, after.Fallback)
	}
	for path := range reportPaths(before) {
		if !reportHasPath(after, path) {
			t.Errorf("expanded search lost %s: before=%v after=%v", path, reportPaths(before), reportPaths(after))
		}
	}
	if len(after.Hits) < len(before.Hits) {
		t.Fatalf("expanded hits = %d, fewer than default %d", len(after.Hits), len(before.Hits))
	}
	if !reportHasPath(after, "docs/deployment.json") || !reportHasPath(after, "docs/alias-only.json") {
		t.Fatalf("expanded results missing original or alias-only document: %+v", after.Hits)
	}
}

func reportHasPath(report searchReport, path string) bool {
	for _, hit := range report.Hits {
		if hit.Path == path {
			return true
		}
	}
	return false
}

func reportPaths(report searchReport) map[string]bool {
	out := make(map[string]bool, len(report.Hits))
	for _, hit := range report.Hits {
		out[hit.Path] = true
	}
	return out
}
