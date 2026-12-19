package models

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
)

func readTierProfileCatalog(t *testing.T, c *Component) ModelProfiles {
	t.Helper()
	profiles, _, err := c.ReadModelProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return profiles
}

// An older client renames a tier by sending it in the flat shape under its new name: it keeps its candidates and
// aliases. Deleting a tier and adding an unrelated one in the same save hands nothing over (#15010).
func TestModelProfilePutRenameKeepsCandidatesAndAliases(t *testing.T) {
	c, h := newProfileRouteTestComponent(t)
	ctx := t.Context()
	seed := func(tiers map[string]ModelTier) {
		t.Helper()
		if _, err := c.SaveModelProfile(ctx, nil, "custom", ProfileActor{Kind: "hub"}, func(p *ModelProfile, _ bool) error {
			p.Name, p.Tiers = "Custom", tiers
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	core := ModelTier{Launcher: "first", Model: "m-first", Description: "Core",
		Candidates: []TierCandidate{{Launcher: "first", Model: "m-first"}, {Launcher: "second", Model: "m-second"}}, Aliases: []string{"strong"}}
	dev := ModelTier{Launcher: "codex", Description: "Dev", Aliases: []string{"standard"}}
	profile := func() *ModelProfile {
		t.Helper()
		ps := readTierProfileCatalog(t, c)
		for i := range ps.Profiles {
			if ps.Profiles[i].ID == "custom" {
				return &ps.Profiles[i]
			}
		}
		t.Fatal("no profile custom")
		return nil
	}
	put := func(tiers string) int {
		t.Helper()
		ps := readTierProfileCatalog(t, c)
		body := `{"revision":` + strconv.FormatInt(ps.Revision, 10) + `,"name":"Custom","tiers":` + tiers + `}`
		return h.do(http.MethodPut, "/api/v1/model-profiles/custom", body).Code
	}

	// A pure rename.
	seed(map[string]ModelTier{"core": core})
	if code := put(`{"lead":{"launcher":"first","model":"m-first","description":"Core"}}`); code != http.StatusOK {
		t.Fatalf("rename: %d", code)
	}
	p := profile()
	if _, ok := p.Tiers["core"]; ok {
		t.Fatalf("the old name stayed: %+v", p.Tiers)
	}
	if lead := p.Tiers["lead"]; !slices.Equal(lead.Aliases, []string{"strong"}) || !slices.Equal(lead.Candidates, core.Candidates) {
		t.Fatalf("rename lost candidates or aliases: %+v", lead)
	}
	if own, ok := p.LookupTier("strong"); !ok || own != "lead" {
		t.Fatalf("strong resolves to %q %v", own, ok)
	}

	// A rename that also changes the launcher, the description unchanged: candidate 0 is the new one, the rest stay.
	seed(map[string]ModelTier{"core": core})
	if code := put(`{"lead":{"launcher":"other","description":"Core"}}`); code != http.StatusOK {
		t.Fatalf("rename and edit: %d", code)
	}
	lead := profile().Tiers["lead"]
	if want := []TierCandidate{{Launcher: "other"}, {Launcher: "second", Model: "m-second"}}; !slices.Equal(lead.Candidates, want) ||
		!slices.Equal(lead.Aliases, []string{"strong"}) {
		t.Fatalf("rename and edit: %+v", lead)
	}

	// Deleting core and adding an unrelated tier on the same launcher and model hands it nothing.
	seed(map[string]ModelTier{"core": core})
	if code := put(`{"review":{"launcher":"first","model":"m-first","description":"Review"}}`); code != http.StatusOK {
		t.Fatalf("delete and add: %d", code)
	}
	p = profile()
	if review := p.Tiers["review"]; review.Aliases != nil || review.Candidates != nil {
		t.Fatalf("an unrelated new tier inherited: %+v", review)
	}
	if _, ok := p.LookupTier("strong"); ok {
		t.Fatal("strong still resolves after its tier was deleted")
	}

	// Two tiers renamed at once each keep their own aliases; two unrelated new ones get none.
	seed(map[string]ModelTier{"core": core, "dev": dev})
	if code := put(`{"x":{"launcher":"c","description":"E"},"y":{"launcher":"d","description":"F"}}`); code != http.StatusOK {
		t.Fatalf("two new: %d", code)
	}
	if p = profile(); p.Tiers["x"].Aliases != nil || p.Tiers["y"].Aliases != nil {
		t.Fatalf("unrelated new tiers inherited: %+v", p.Tiers)
	}
	seed(map[string]ModelTier{"core": core, "dev": dev})
	if code := put(`{"x":{"launcher":"first","model":"m-first","description":"Core"},"y":{"launcher":"codex","description":"Dev"}}`); code != http.StatusOK {
		t.Fatalf("two renames: %d", code)
	}
	if p = profile(); !slices.Equal(p.Tiers["x"].Aliases, []string{"strong"}) || !slices.Equal(p.Tiers["y"].Aliases, []string{"standard"}) {
		t.Fatalf("two renames: %+v", p.Tiers)
	}
}

// An alias the older client cannot see gives way to a tier name it sends: adding a tier named strong while core
// answers to strong saves, and strong then names the new tier. An alias a client sends itself that is another tier's
// name is still refused (#15010).
func TestModelProfilePutHiddenAliasGivesWay(t *testing.T) {
	c, h := newProfileRouteTestComponent(t)
	ctx := t.Context()
	seed := func(tiers map[string]ModelTier) {
		t.Helper()
		if _, err := c.SaveModelProfile(ctx, nil, "custom", ProfileActor{Kind: "hub"}, func(p *ModelProfile, _ bool) error {
			p.Name, p.Tiers = "Custom", tiers
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	core := ModelTier{Launcher: "first", Description: "Core", Aliases: []string{"strong", "lead"}}
	dev := ModelTier{Launcher: "codex", Description: "Dev", Aliases: []string{"standard"}}
	tiers := func() map[string]ModelTier {
		t.Helper()
		ps := readTierProfileCatalog(t, c)
		for _, p := range ps.Profiles {
			if p.ID == "custom" {
				return p.Tiers
			}
		}
		t.Fatal("no profile custom")
		return nil
	}
	put := func(body string) int {
		t.Helper()
		ps := readTierProfileCatalog(t, c)
		return h.do(http.MethodPut, "/api/v1/model-profiles/custom",
			`{"revision":`+strconv.FormatInt(ps.Revision, 10)+`,"name":"Custom","tiers":`+body+`}`).Code
	}

	// An older client adds a tier named strong: core keeps its other alias and strong is the new tier, also on the
	// next read (the seeded-name migration leaves it, since core exists).
	seed(map[string]ModelTier{"core": core, "dev": dev})
	if code := put(`{"core":{"launcher":"first","description":"Core"},"dev":{"launcher":"codex","description":"Dev"},` +
		`"strong":{"launcher":"x","model":"m2"}}`); code != http.StatusOK {
		t.Fatalf("adding strong: %d", code)
	}
	got := tiers()
	if !slices.Equal(got["core"].Aliases, []string{"lead"}) || got["strong"].Model != "m2" || !slices.Equal(got["dev"].Aliases, []string{"standard"}) {
		t.Fatalf("adding strong: %+v", got)
	}
	p := &ModelProfile{Tiers: got}
	if own, _ := p.LookupTier("strong"); own != "strong" {
		t.Fatalf("strong resolves to %q", own)
	}
	if own, _ := p.LookupTier("lead"); own != "core" {
		t.Fatalf("lead resolves to %q", own)
	}

	// The same for standard against dev: dev keeps no aliases at all.
	seed(map[string]ModelTier{"core": core, "dev": dev})
	if code := put(`{"core":{"launcher":"first","description":"Core"},"dev":{"launcher":"codex","description":"Dev"},` +
		`"standard":{"launcher":"y"}}`); code != http.StatusOK {
		t.Fatalf("adding standard: %d", code)
	}
	if got = tiers(); got["dev"].Aliases != nil || got["standard"].Launcher != "y" {
		t.Fatalf("adding standard: %+v", got)
	}

	// A hidden alias also gives way to an alias another tier sends itself.
	seed(map[string]ModelTier{"core": core, "dev": dev})
	if code := put(`{"core":{"launcher":"first","description":"Core"},"dev":{"launcher":"codex","aliases":["standard","lead"]}}`); code != http.StatusOK {
		t.Fatalf("sent alias over a hidden one: %d", code)
	}
	if got = tiers(); !slices.Equal(got["core"].Aliases, []string{"strong"}) || !slices.Equal(got["dev"].Aliases, []string{"standard", "lead"}) {
		t.Fatalf("sent alias over a hidden one: %+v", got)
	}

	// Renaming core to strong from an older client is accepted, and the seeded-name migration reads it back as core
	// answering to strong (a known quirk of the read-time migration, as before this change).
	seed(map[string]ModelTier{"core": core})
	if code := put(`{"strong":{"launcher":"first","description":"Core"}}`); code != http.StatusOK {
		t.Fatalf("rename core to strong: %d", code)
	}
	if got = tiers(); len(got) != 1 || !slices.Contains(got["core"].Aliases, "strong") {
		t.Fatalf("rename core to strong read back as %+v", got)
	}

	// Sent explicitly, an alias that is another tier's name is still refused.
	seed(map[string]ModelTier{"core": core, "dev": dev})
	if code := put(`{"core":{"launcher":"first","aliases":["dev"]},"dev":{"launcher":"codex"}}`); code != http.StatusBadRequest {
		t.Fatalf("explicit alias dev on core: %d", code)
	}
	if got = tiers(); !slices.Equal(got["core"].Aliases, core.Aliases) {
		t.Fatalf("a refused PUT changed the tiers: %+v", got)
	}
}
