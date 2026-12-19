package kb

import (
	"testing"
	"time"
)

// Suggest ranks the projects a conversation's title and tags name: an exact tag beats a mention in the title, aliases
// count, and ignored, merged and too-generic matches never do (#31854).
func TestProjectLookupSuggest(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for _, p := range []*Project{
		{Slug: "release-train", Name: "Release Train", Aliases: []string{"ship it"}, Status: "active", Updated: at},
		{Slug: "weather-app", Name: "Weather App", Aliases: []string{"forecast"}, Status: "active", Updated: at},
		{Slug: "old-weather", Name: "Old Weather", Status: "ignored", Updated: at},
		{Slug: "gone", Name: "Forecast Old", Status: "merged", MergedInto: "weather-app", Updated: at},
		{Slug: "ai", Name: "AI", Status: "active", Updated: at},
	} {
		if err := st.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	l := e.ProjectLookup()

	got := l.Suggest([]string{"1214 | fix | release train checklist", "forecast"}, 3)
	if s := suggestedSlugs(got); len(s) != 2 || s[0] != "weather-app" || s[1] != "release-train" {
		t.Fatalf("suggestions = %+v", suggestedSlugs(got))
	}
	if got := l.Suggest([]string{"Old Weather", "ai"}, 3); len(got) != 0 {
		t.Fatalf("ignored or generic projects were suggested: %v", suggestedSlugs(got))
	}
	if got := l.Suggest([]string{"release train and the weather app"}, 1); len(got) != 1 {
		t.Fatalf("limit not kept: %v", suggestedSlugs(got))
	}
	if got := l.Suggest(nil, 3); got != nil {
		t.Fatalf("no words should suggest nothing, got %v", suggestedSlugs(got))
	}
}

func suggestedSlugs(list []*Project) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.Slug)
	}
	return out
}
