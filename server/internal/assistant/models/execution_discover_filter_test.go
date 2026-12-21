package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestModelPatternMatch(t *testing.T) {
	for _, tc := range []struct {
		pattern, id string
		want        bool
	}{
		{"*-region", "vendor/claude-opus-5-5-region", true},
		{"*-region", "vendor/claude-opus-5-5", false},
		{"vendor/*", "vendor/claude-opus-5-5", true},
		{"vendor/*", "claude-opus-5-5", false},
		{"VENDOR/*", "vendor/m", true},
		{"claude-*", "claude-opus-5-5", true},
		{"claude-opus-5-?", "claude-opus-5-5", true},
		{"claude-opus-5-?", "claude-opus-5-55", false},
		{"*opus*", "vendor/claude-opus-5-5-region", true},
		{"m", "m", true},
		{"m", "mm", false}, // no star: exactly that id
		{"*", "anything", true},
		{"a*b*c", "axxbyyc", true},
		{"a*b*c", "axxbyy", false},
	} {
		if got := matchModelPattern(tc.pattern, strings.ToLower(tc.id)); got != tc.want {
			t.Errorf("%q ~ %q = %v, want %v", tc.pattern, tc.id, got, tc.want)
		}
	}
	f := parseDiscoveryFilter([]string{" vendor/* ", "", "vendor/*", "plain-*"}, []string{"*-region"})
	if len(f.include) != 2 {
		t.Fatalf("patterns not cleaned: %+v", f)
	}
	for id, want := range map[string]bool{"vendor/claude-opus-5-5": true, "vendor/claude-opus-5-5-region": false, "plain-1": true, "other": false} {
		if f.Keep(id) != want {
			t.Errorf("Keep(%q) = %v", id, !want)
		}
	}
	if !(discoveryFilter{}).Keep("x") || !parseDiscoveryFilter(nil, []string{"y"}).Keep("x") {
		t.Fatal("an empty include keeps everything not excluded")
	}
}

func TestDiscoveryFilterValidation(t *testing.T) {
	endpoints := []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}}
	ok := []*proto.ModelDiscover{
		{Include: []string{"vendor/*"}, Exclude: []string{"*-region", "m?"}},
		{Efforts: []string{"low", "high"}, DefaultEffort: "high"},
		{Efforts: []string{"low", "medium"}},
	}
	for _, d := range ok {
		if !validModelDiscover(d, endpoints) {
			t.Errorf("rejected %+v", d)
		}
	}
	many := make([]string, maxModelPatterns+1)
	for i := range many {
		many[i] = fmt.Sprintf("p%d*", i)
	}
	bad := []*proto.ModelDiscover{
		{Include: []string{" "}},
		{Exclude: []string{"has space*"}},
		{Include: many},
		{Include: []string{strings.Repeat("a", maxModelPatternLen+1)}},
		{Efforts: []string{"turbo"}},
		{Efforts: []string{"low", "low"}},
		{Efforts: []string{"low"}, DefaultEffort: "high"},
		{DefaultEffort: "high"},
	}
	for _, d := range bad {
		if validModelDiscover(d, endpoints) {
			t.Errorf("accepted %+v", d)
		}
	}
}

func TestCatalogEffortsReadPastVendorAndChannelSuffix(t *testing.T) {
	want := func(id string) []string {
		c, ok := CatalogModel(id)
		if !ok || len(c.Efforts) == 0 {
			t.Fatalf("catalog fixture %q has no levels", id)
		}
		return proto.ProjectEfforts(c.Efforts, proto.EffortLevels)
	}
	claude := want("claude-opus-5-5")
	other := want("glm-5.3")
	for id, levels := range map[string][]string{
		"claude-opus-5-5":                        claude,
		"vendor/claude-opus-5-5":                 claude,
		"vendor/claude-opus-5-5-region":          claude,
		"claude-opus-5-5-region":                 claude,
		"vendor/claude-opus-5-5-region-tier":     claude,
		"vendor/claude-opus-5-5-20260101-region": claude,
		"vendor/glm-5.3-region":                  other,
		"glm-5.3-region":                         other,
	} {
		if got := catalogEfforts(id); !slices.Equal(got, levels) {
			t.Errorf("catalogEfforts(%q) = %v, want %v", id, got, levels)
		}
	}
	// The catalog decides: a variant it lists is that variant, not a stripped base.
	if got, flash := catalogEfforts("vendor/qwen3.8-flash-region"), want("qwen3.8-flash"); !slices.Equal(got, flash) {
		t.Errorf("flash variant: %v, want %v", got, flash)
	}
	if catalogClaudeEfforts("vendor/claude-opus-5-5-region") == nil {
		t.Error("the launcher-row fallback misses a serving-channel suffix")
	}
	for _, id := range []string{"unknown-model-region", "vendor/x-region", "totally-new"} {
		if got := catalogEfforts(id); got != nil {
			t.Errorf("catalogEfforts(%q) = %v, want none", id, got)
		}
	}
	for id, ok := range map[string]bool{"mm-region": true, "m-region": false, "vendor/m-1": false, "vendor-x/model": false, "a-b": false, "x-": false} {
		if _, got := stripFamilySuffix(id); got != ok {
			t.Errorf("stripFamilySuffix(%q) = %v, want %v", id, got, ok)
		}
	}
}

func TestFitChannelModelsKeepsOwnedThenListed(t *testing.T) {
	var models []proto.ChannelModel
	for _, id := range []string{"stale", "a", "mine", "b", "c"} {
		models = append(models, proto.ChannelModel{Canonical: id})
	}
	listed := map[string]bool{"a": true, "b": true, "c": true}
	owned := map[string]bool{"mine": true}
	got, over := fitChannelModels(models, listed, owned, 3)
	ids := []string{}
	for _, m := range got {
		ids = append(ids, m.Canonical)
	}
	if over != 2 || !slices.Equal(ids, []string{"a", "mine", "b"}) {
		t.Fatalf("kept %v, over %d", ids, over)
	}
	if got, over := fitChannelModels(models, listed, owned, 10); len(got) != 5 || over != 0 {
		t.Fatal("under the limit changed the list")
	}
}

// discoveryGateway serves a /v1/models list of n models in pages of 100, the last two carrying effort metadata the
// way few gateways do; extra are appended verbatim.
func discoveryGateway(t *testing.T, n int, extra ...string) *httptest.Server {
	t.Helper()
	var all []string
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("vendor/model-%03d-region", i)
		if i >= n-2 {
			all = append(all, fmt.Sprintf(`{"id":%q,"effort":{"levels":["low","high"],"default":"high","via":"param"}}`, id))
			continue
		}
		all = append(all, fmt.Sprintf(`{"id":%q,"effort":null}`, id))
	}
	all = append(all, extra...)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := 0
		if after := r.URL.Query().Get("after_id"); after != "" {
			fmt.Sscanf(after, "page-%d", &start)
		}
		end := min(start+discoveryPageLimit, len(all))
		more := end < len(all)
		fmt.Fprintf(w, `{"data":[%s],"has_more":%t,"last_id":"page-%d"}`, strings.Join(all[start:end], ","), more, end)
	}))
}

func saveDiscoveryChannel(t *testing.T, mux http.Handler, url, discover string) {
	t.Helper()
	body := fmt.Sprintf(`{"base_url":%q,"api_key":%q,"endpoints":["anthropic_messages"],
		"model_policy":{"mode":"passthrough","discover":%s}}`, url, fakeKey, discover)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
}

func refreshDiscovery(t *testing.T, mux http.Handler) proto.DiscoveryReport {
	t.Helper()
	code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/refresh-models", `{}`)
	if code != 200 {
		t.Fatal(code, raw)
	}
	var out struct {
		OK        bool                  `json:"ok"`
		Discovery proto.DiscoveryReport `json:"discovery"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || !out.OK {
		t.Fatalf("%v %s", err, raw)
	}
	return out.Discovery
}

func modelNamed(t *testing.T, models []proto.ChannelModel, id string) proto.ChannelModel {
	t.Helper()
	i := slices.IndexFunc(models, func(m proto.ChannelModel) bool { return m.Canonical == id })
	if i < 0 {
		t.Fatalf("%s not listed", id)
	}
	return models[i]
}

// An upstream listing 264 models (more than a channel's 256) refreshes: it keeps 256, says how many it left out, and
// keeps the levels the upstream declared.
func TestDiscoveryOverLimitKeepsWhatFitsAndReports(t *testing.T) {
	s, mux := launcherTestService(t)
	gateway := discoveryGateway(t, 264)
	defer gateway.Close()
	saveDiscoveryChannel(t, mux, gateway.URL, `{"path":"/v1/models"}`)
	report := refreshDiscovery(t, mux)
	if report.Listed != 264 || report.Kept != maxChannelModels || report.OverLimit != 264-maxChannelModels || report.Limit != maxChannelModels {
		t.Fatalf("report %+v", report)
	}
	c := storedChannelNamedB1(t, s, "gw")
	if len(c.Models) != maxChannelModels || c.ModelPolicy.LastDiscovery == nil || *c.ModelPolicy.LastDiscovery != report {
		t.Fatalf("stored %d models, report %+v", len(c.Models), c.ModelPolicy.LastDiscovery)
	}
	if c.Models[0].Canonical != "vendor/model-000-region" || c.Models[maxChannelModels-1].Canonical != "vendor/model-255-region" {
		t.Fatal("did not keep the upstream's first models in order")
	}
	// The read-only report survives a save that does not send it, and cannot be forged by one.
	body := fmt.Sprintf(`{"base_url":%q,"endpoints":["anthropic_messages"],"model_policy":{"mode":"passthrough","discover":{"path":"/v1/models"},"last_discovery":{"listed":1,"kept":1,"limit":1}}}`, gateway.URL)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	if got := storedChannelNamedB1(t, s, "gw").ModelPolicy.LastDiscovery; got == nil || *got != report {
		t.Fatalf("save changed the report: %+v", got)
	}
}

// The filter keeps the list to what is wanted, and when it brings the list under the limit nothing is left out.
func TestDiscoveryFilterAppliesAndShrinksAnEarlierList(t *testing.T) {
	s, mux := launcherTestService(t)
	gateway := discoveryGateway(t, 0,
		`{"id":"vendor/claude-opus-5-5"}`, `{"id":"vendor/claude-opus-5-5-region"}`, `{"id":"vendor/glm-5.3-region"}`,
		`{"id":"other/claude-opus-5-5"}`)
	defer gateway.Close()
	saveDiscoveryChannel(t, mux, gateway.URL, `{"path":"/v1/models"}`)
	if r := refreshDiscovery(t, mux); r.Kept != 4 || r.Filtered != 0 {
		t.Fatalf("unfiltered %+v", r)
	}
	saveDiscoveryChannel(t, mux, gateway.URL, `{"path":"/v1/models","include":["vendor/*"],"exclude":["*-region"]}`)
	r := refreshDiscovery(t, mux)
	if r.Listed != 4 || r.Filtered != 3 || r.Kept != 1 || r.OverLimit != 0 {
		t.Fatalf("filtered %+v", r)
	}
	c := storedChannelNamedB1(t, s, "gw")
	if len(c.Models) != 1 || c.Models[0].Canonical != "vendor/claude-opus-5-5" {
		t.Fatalf("an earlier discovery's skipped models stayed: %+v", c.Models)
	}
}

// 264 listed, a filter that skips the serving-channel copies: everything left fits, so nothing is over the limit.
func TestDiscoveryFilterBringsAnOversizedListUnderTheLimit(t *testing.T) {
	_, mux := launcherTestService(t)
	gateway := discoveryGateway(t, 264)
	defer gateway.Close()
	saveDiscoveryChannel(t, mux, gateway.URL, `{"path":"/v1/models","exclude":["vendor/model-2??-region"]}`)
	r := refreshDiscovery(t, mux)
	if r.Listed != 264 || r.Filtered != 64 || r.Kept != 200 || r.OverLimit != 0 {
		t.Fatalf("report %+v", r)
	}
}

// Models that declare no levels take the catalog's (a Claude and a non-Claude family, behind a vendor prefix and a
// serving-channel suffix), unknown ones take the channel's defaults, a declared one keeps its own, and what the owner
// ticked or cleared by hand stays across refreshes.
func TestDiscoveryFillsEffortsAndKeepsOwnerChoices(t *testing.T) {
	s, mux := launcherTestService(t)
	gateway := discoveryGateway(t, 0,
		`{"id":"vendor/claude-opus-5-5-region","effort":null}`,
		`{"id":"vendor/glm-5.3-region"}`,
		`{"id":"vendor/house-model-region"}`,
		`{"id":"vendor/declared-region","effort":{"levels":["high"],"default":"high","via":"param"}}`,
		`{"id":"vendor/plain-none","effort":{"via":"none"}}`)
	defer gateway.Close()
	saveDiscoveryChannel(t, mux, gateway.URL, `{"path":"/v1/models","efforts":["low","medium","high"],"default_effort":"medium"}`)
	if r := refreshDiscovery(t, mux); r.Filled != 3 || r.Kept != 5 {
		t.Fatalf("report %+v", r)
	}
	c := storedChannelNamedB1(t, s, "gw")
	claudeRow, _ := CatalogModel("claude-opus-5-5")
	glmRow, _ := CatalogModel("glm-5.3")
	claude := modelNamed(t, c.Models, "vendor/claude-opus-5-5-region")
	if !slices.Equal(claude.Efforts, proto.ProjectEfforts(claudeRow.Efforts, proto.EffortLevels)) || claude.DefaultEffort != claudeRow.DefaultEffort {
		t.Fatalf("claude %+v", claude)
	}
	glm := modelNamed(t, c.Models, "vendor/glm-5.3-region")
	if !slices.Equal(glm.Efforts, proto.ProjectEfforts(glmRow.Efforts, proto.EffortLevels)) || glm.DefaultEffort != glmRow.DefaultEffort {
		t.Fatalf("glm %+v", glm)
	}
	house := modelNamed(t, c.Models, "vendor/house-model-region")
	if !slices.Equal(house.Efforts, []string{"low", "medium", "high"}) || house.DefaultEffort != "medium" {
		t.Fatalf("channel defaults %+v", house)
	}
	if d := modelNamed(t, c.Models, "vendor/declared-region"); !slices.Equal(d.Efforts, []string{"high"}) {
		t.Fatalf("declared levels replaced: %+v", d)
	}
	if n := modelNamed(t, c.Models, "vendor/plain-none"); len(n.Efforts) != 0 {
		t.Fatalf("a no-effort model got levels: %+v", n)
	}
	// The owner ticks only "high" on the Claude row and clears the levels of the house model, then refreshes twice.
	view := c.View(nil)
	for i := range view.Models {
		switch view.Models[i].Canonical {
		case "vendor/claude-opus-5-5-region":
			view.Models[i].Efforts, view.Models[i].DefaultEffort = []string{"high"}, "high"
		case "vendor/house-model-region":
			view.Models[i].Efforts, view.Models[i].DefaultEffort = nil, ""
		}
	}
	b, _ := json.Marshal(view)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", string(b)); code != 200 {
		t.Fatal(code, raw)
	}
	refreshDiscovery(t, mux)
	refreshDiscovery(t, mux)
	c = storedChannelNamedB1(t, s, "gw")
	if m := modelNamed(t, c.Models, "vendor/claude-opus-5-5-region"); !slices.Equal(m.Efforts, []string{"high"}) || m.DefaultEffort != "high" {
		t.Fatalf("hand-ticked levels overwritten: %+v", m)
	}
	if m := modelNamed(t, c.Models, "vendor/house-model-region"); len(m.Efforts) != 0 {
		t.Fatalf("hand-cleared levels came back: %+v", m)
	}
	// Changing the channel's defaults leaves the owner's choice alone and does not replace the catalog's levels.
	// Settings saves the whole channel, its models included.
	view = storedChannelNamedB1(t, s, "gw").View(nil)
	view.ModelPolicy.Discover.Efforts, view.ModelPolicy.Discover.DefaultEffort = []string{"high", "max"}, "max"
	b, _ = json.Marshal(view)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", string(b)); code != 200 {
		t.Fatal(code, raw)
	}
	refreshDiscovery(t, mux)
	c = storedChannelNamedB1(t, s, "gw")
	if m := modelNamed(t, c.Models, "vendor/house-model-region"); len(m.Efforts) != 0 {
		t.Fatalf("hand-cleared levels came back after a defaults change: %+v", m)
	}
	if m := modelNamed(t, c.Models, "vendor/glm-5.3-region"); !slices.Equal(m.Efforts, proto.ProjectEfforts(glmRow.Efforts, proto.EffortLevels)) {
		t.Fatalf("catalog levels replaced by defaults: %+v", m)
	}
}
