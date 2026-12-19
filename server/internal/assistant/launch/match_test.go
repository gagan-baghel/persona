package launch_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchtest"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func mustModelID(t *testing.T, raw string) launch.ModelID {
	t.Helper()
	return domaintest.Ok(t, launch.ParseModelID(raw))
}

func mustQuery(t *testing.T, raw string) launch.ModelQuery {
	t.Helper()
	return domaintest.Ok(t, launch.ParseModelQuery(raw))
}

func mustRuntime(t *testing.T, raw string) launch.RuntimeName {
	t.Helper()
	return domaintest.Ok(t, launch.ParseRuntimeName(raw))
}

func mustChannel(t *testing.T, raw string) launch.ChannelName {
	t.Helper()
	return domaintest.Ok(t, launch.ParseChannelName(raw))
}

func mustOffer(
	t *testing.T,
	canonical string,
	efforts []launch.Effort,
	isDefault launch.ModelDefault,
	aliases ...string,
) launch.ModelOffer {
	t.Helper()
	b := launch.NewModelOfferBuilder(mustModelID(t, canonical)).
		WithFlags(isDefault, launch.ModelRecommendedYes())
	if len(efforts) > 0 {
		b = b.WithEfforts(launch.NewEffortList(efforts), opt.None[launch.Effort]())
	}
	if len(aliases) > 0 {
		qs := make([]launch.ModelQuery, 0, len(aliases))
		for _, a := range aliases {
			qs = append(qs, mustQuery(t, a))
		}
		b = b.WithAliases(launch.NewModelQueryList(qs))
	}
	return domaintest.Ok(t, b.Build())
}

func TestMatchModelAllEightSteps(t *testing.T) {
	standardEfforts := []launch.Effort{launch.EffortLow(), launch.EffortMedium(), launch.EffortHigh()}

	baseOffers := launch.NewModelOfferList([]launch.ModelOffer{
		mustOffer(t, "claude-opus-5-5", standardEfforts, launch.ModelDefaultYes()),
		mustOffer(t, "gpt-6.2-sol", standardEfforts, launch.ModelDefaultNo()),
		mustOffer(t, "gpt-6.2-astra", standardEfforts, launch.ModelDefaultNo()),
		mustOffer(t, "gemini-4-neon", standardEfforts, launch.ModelDefaultYes()),
		mustOffer(t, "gemini-4-spark", standardEfforts, launch.ModelDefaultNo()),
	})
	baseCandidates := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
		launch.CatalogStateKnown(),
		launch.ModelPolicyFixed(),
	).WithOffers(baseOffers).Build())

	t.Run("step 1 exact canonical ID", func(t *testing.T) {
		m := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "claude-opus-5-5"), opt.None[launch.Effort](), baseCandidates))
		got := launchtest.ReadMatch(m)
		if got.Canonical != "claude-opus-5-5" || got.Step != "exact" || got.Verification != "verified" {
			t.Fatalf("got %+v, want exact verified claude-opus-5-5", got)
		}
	})

	t.Run("step 2 case-insensitive, 1M marker, and gateway route prefix", func(t *testing.T) {
		m := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gw/vendor/Claude-Opus-5-5[1m]"), opt.None[launch.Effort](), baseCandidates))
		got := launchtest.ReadMatch(m)
		if got.Canonical != "claude-opus-5-5" || got.WireModel != "claude-opus-5-5[1m]" || got.Step != "normalized" {
			t.Fatalf("got %+v, want normalized claude-opus-5-5 with [1m] wire marker", got)
		}
	})

	t.Run("step 3 normalized key with stripped separators and optional family prefix", func(t *testing.T) {
		m1 := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "opus5.5"), opt.None[launch.Effort](), baseCandidates))
		got1 := launchtest.ReadMatch(m1)
		if got1.Canonical != "claude-opus-5-5" || got1.Step != "key" {
			t.Fatalf("opus5.5 got %+v, want key match claude-opus-5-5", got1)
		}

		m2 := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gpt6.2sol"), opt.None[launch.Effort](), baseCandidates))
		got2 := launchtest.ReadMatch(m2)
		if got2.Canonical != "gpt-6.2-sol" || got2.Step != "key" {
			t.Fatalf("gpt6.2sol got %+v, want key match gpt-6.2-sol", got2)
		}
	})

	t.Run("step 4 effort suffix split succeeds and detects explicit effort conflict", func(t *testing.T) {
		m := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gemini-4-neon-high"), opt.None[launch.Effort](), baseCandidates))
		got := launchtest.ReadMatch(m)
		if got.Canonical != "gemini-4-neon" || got.Effort != "high" || got.Step != "effort_suffix" {
			t.Fatalf("got %+v, want effort_suffix gemini-4-neon + high", got)
		}

		// Same explicit effort agrees and succeeds.
		mSame := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gemini-4-neon-high"), opt.Some(launch.EffortHigh()), baseCandidates))
		if gotSame := launchtest.ReadMatch(mSame); gotSame.Effort != "high" {
			t.Fatalf("same effort got %+v, want high", gotSame)
		}

		// Conflicting explicit effort fails cleanly.
		res := launch.MatchModel(mustQuery(t, "gemini-4-neon-high"), opt.Some(launch.EffortLow()), baseCandidates)
		if gotCode := domaintest.Fails(t, res); gotCode != "conflict launch.model.effort_conflict" {
			t.Fatalf("conflict fail = %q", gotCode)
		}
		_, errFail := outcome.Unpack(res)
		detail := launchtest.ReadFailure(errFail)
		if detail.Kind != "effort_conflict" || detail.RequestedEffort != "low" || !slices.Equal(detail.SupportedEfforts, []string{"high"}) {
			t.Fatalf("unexpected conflict detail: %+v", detail)
		}
	})

	t.Run("step 5 unique prefix match folds 1M variants", func(t *testing.T) {
		offers := launch.NewModelOfferList([]launch.ModelOffer{
			mustOffer(t, "gemini-4-neon", standardEfforts, launch.ModelDefaultNo()),
			mustOffer(t, "gemini-4-neon[1m]", standardEfforts, launch.ModelDefaultNo()),
			mustOffer(t, "claude-opus-5-5", standardEfforts, launch.ModelDefaultNo()),
		})
		cands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyFixed(),
		).WithOffers(offers).Build())

		m := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gemini4-neo"), opt.None[launch.Effort](), cands))
		got := launchtest.ReadMatch(m)
		if got.Canonical != "gemini-4-neon" || got.Step != "unique_prefix" {
			t.Fatalf("got %+v, want unique_prefix gemini-4-neon", got)
		}
	})

	t.Run("step 6 bare family picks family default, else first listed, and never emits raw family", func(t *testing.T) {
		// Default gemini model wins even when another gemini model exists.
		mDefault := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gemini"), opt.None[launch.Effort](), baseCandidates))
		if got := launchtest.ReadMatch(mDefault); got.Canonical != "gemini-4-neon" || got.Step != "bare_family" {
			t.Fatalf("gemini got %+v, want bare_family gemini-4-neon", got)
		}

		// No default GPT model -> picks first listed GPT model.
		mFirst := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gpt"), opt.None[launch.Effort](), baseCandidates))
		if got := launchtest.ReadMatch(mFirst); got.Canonical != "gpt-6.2-sol" || got.Step != "bare_family" {
			t.Fatalf("gpt got %+v, want bare_family gpt-6.2-sol", got)
		}

		// Bare family missing from a known catalog is refused (never passed raw).
		claudeOnly := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyPassthrough(),
		).WithOffers(launch.NewModelOfferList([]launch.ModelOffer{
			mustOffer(t, "claude-opus-5-5", standardEfforts, launch.ModelDefaultYes()),
		})).Build())
		res := launch.MatchModel(mustQuery(t, "gemini"), opt.None[launch.Effort](), claudeOnly)
		if gotCode := domaintest.Fails(t, res); gotCode != "missing launch.model.not_found" {
			t.Fatalf("missing bare family = %q, want missing launch.model.not_found", gotCode)
		}

		// Unknown catalog + matching native family defers to runtime default (never emits "gemini").
		unknownGemini := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateUnknown(),
			launch.ModelPolicyPassthrough(),
		).WithNativeFamily(launch.ModelFamilyGemini()).Build())
		mNative := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gemini"), opt.None[launch.Effort](), unknownGemini))
		if got := launchtest.ReadMatch(mNative); !got.RuntimeDefault || got.Canonical != "" || got.WireModel != "" || got.Step != "bare_family" {
			t.Fatalf("unknown catalog bare family got %+v, want runtime default with empty wire model", got)
		}
	})

	t.Run("step 7 declared alias or unique default disambiguates ambiguous prefix", func(t *testing.T) {
		aliasOffers := launch.NewModelOfferList([]launch.ModelOffer{
			mustOffer(t, "gpt-6.2-sol", standardEfforts, launch.ModelDefaultNo(), "gpt-6.2"),
			mustOffer(t, "gpt-6.2-astra", standardEfforts, launch.ModelDefaultNo()),
		})
		aliasCands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyFixed(),
		).WithOffers(aliasOffers).Build())

		mAlias := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gpt6.2"), opt.None[launch.Effort](), aliasCands))
		if got := launchtest.ReadMatch(mAlias); got.Canonical != "gpt-6.2-sol" || got.Step != "disambiguated" {
			t.Fatalf("alias disambiguation got %+v, want disambiguated gpt-6.2-sol", got)
		}

		defaultOffers := launch.NewModelOfferList([]launch.ModelOffer{
			mustOffer(t, "gpt-6.2-sol", standardEfforts, launch.ModelDefaultYes()),
			mustOffer(t, "gpt-6.2-astra", standardEfforts, launch.ModelDefaultNo()),
		})
		defaultCands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyFixed(),
		).WithOffers(defaultOffers).Build())

		mDef := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "gpt6.2"), opt.None[launch.Effort](), defaultCands))
		if got := launchtest.ReadMatch(mDef); got.Canonical != "gpt-6.2-sol" || got.Step != "disambiguated" {
			t.Fatalf("default disambiguation got %+v, want disambiguated gpt-6.2-sol", got)
		}
	})

	t.Run("step 8 ambiguous prefix without disambiguation fails with candidates, available list, and alternatives", func(t *testing.T) {
		alts := launch.NewExecAlternativeList([]launch.ExecAlternative{
			launch.NewExecAlternative(mustRuntime(t, "codex"), mustChannel(t, "native:codex"), launch.EdgeTierNative()),
		})
		cands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyFixed(),
		).WithOffers(baseOffers).WithAlternatives(alts).Build())

		res := launch.MatchModel(mustQuery(t, "gpt6.2"), opt.None[launch.Effort](), cands)
		if gotCode := domaintest.Fails(t, res); gotCode != "conflict launch.model.ambiguous" {
			t.Fatalf("ambiguous fail = %q", gotCode)
		}
		_, errFail := outcome.Unpack(res)
		detail := launchtest.ReadFailure(errFail)
		if detail.Kind != "model_ambiguous" || detail.Query != "gpt6.2" {
			t.Fatalf("unexpected detail: %+v", detail)
		}
		if !slices.Equal(detail.Candidates, []string{"gpt-6.2-sol", "gpt-6.2-astra"}) {
			t.Fatalf("candidates = %v, want [gpt-6.2-sol gpt-6.2-astra]", detail.Candidates)
		}
		if len(detail.RefusalModels) != 5 || detail.RefusalOverflow != 0 {
			t.Fatalf("refusal models = %v (overflow %d), want 5 (overflow 0)", detail.RefusalModels, detail.RefusalOverflow)
		}
		if len(detail.Alternatives) != 1 || detail.Alternatives[0].Runtime != "codex" {
			t.Fatalf("alternatives = %+v, want 1 codex alternative", detail.Alternatives)
		}
	})

	t.Run("step 8 never guesses across model versions", func(t *testing.T) {
		offers := launch.NewModelOfferList([]launch.ModelOffer{
			mustOffer(t, "gpt-6.1-sol", standardEfforts, launch.ModelDefaultYes()),
		})
		cands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyFixed(),
		).WithOffers(offers).Build())

		res := launch.MatchModel(mustQuery(t, "gpt-6.2"), opt.None[launch.Effort](), cands)
		if gotCode := domaintest.Fails(t, res); gotCode != "missing launch.model.not_found" {
			t.Fatalf("cross-version fail = %q, want missing launch.model.not_found", gotCode)
		}
	})

	t.Run("step 8 unknown catalog and passthrough channels preserve ID verbatim", func(t *testing.T) {
		unknownCands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateUnknown(),
			launch.ModelPolicyFixed(),
		).Build())
		mUnv := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "custom-model-v9"), opt.None[launch.Effort](), unknownCands))
		if got := launchtest.ReadMatch(mUnv); got.Canonical != "custom-model-v9" || got.Verification != "unverified" || !mUnv.IsUnverified() {
			t.Fatalf("unknown catalog got %+v", got)
		}

		ptCands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyPassthrough(),
		).WithOffers(baseOffers).Build())
		mPT := domaintest.Ok(t, launch.MatchModel(mustQuery(t, "custom-model-v9"), opt.None[launch.Effort](), ptCands))
		if got := launchtest.ReadMatch(mPT); got.Canonical != "custom-model-v9" || got.Verification != "passthrough" || !mPT.IsPassthrough() {
			t.Fatalf("passthrough got %+v", got)
		}
	})

	t.Run("step 8 refusal catalog caps display at 8 models with exact overflow count", func(t *testing.T) {
		var many []launch.ModelOffer
		for i := 1; i <= 11; i++ {
			many = append(many, mustOffer(t, "synth-model-"+strconv.Itoa(i), standardEfforts, launch.ModelDefaultNo()))
		}
		cands := domaintest.Ok(t, launch.NewModelCandidatesBuilder(
			launch.CatalogStateKnown(),
			launch.ModelPolicyFixed(),
		).WithOffers(launch.NewModelOfferList(many)).Build())

		res := launch.MatchModel(mustQuery(t, "nonexistent-model"), opt.None[launch.Effort](), cands)
		_, errFail := outcome.Unpack(res)
		detail := launchtest.ReadFailure(errFail)
		if len(detail.RefusalModels) != 8 || detail.RefusalOverflow != 3 {
			t.Fatalf("refusal cap = %d shown, %d overflow; want 8 shown, 3 overflow", len(detail.RefusalModels), detail.RefusalOverflow)
		}
	})
}

// A name the runtime resolves itself (Claude Code's tier aliases) with no model pinned to it in the catalog goes to the
// runtime as it is on a passthrough channel, however many offers it is a prefix of (#26169).
func TestMatchModelRuntimeAliasGoesVerbatim(t *testing.T) {
	offers := launch.NewModelOfferList([]launch.ModelOffer{
		mustOffer(t, "claude-opus-5-5", nil, launch.ModelDefaultNo()),
		mustOffer(t, "claude-opus-4-8", nil, launch.ModelDefaultNo()),
		mustOffer(t, "claude-sonnet-5-5", nil, launch.ModelDefaultNo(), "sonnet"),
		mustOffer(t, "claude-sonnet-5", nil, launch.ModelDefaultNo()),
	})
	own := launch.NewModelQueryList([]launch.ModelQuery{mustQuery(t, "opus"), mustQuery(t, "sonnet")})
	candidates := func(policy launch.ModelPolicy) launch.ModelCandidates {
		return domaintest.Ok(t, launch.NewModelCandidatesBuilder(launch.CatalogStateKnown(), policy).
			WithOffers(offers).WithRuntimeAliases(own).Build())
	}
	passthrough := candidates(launch.ModelPolicyPassthrough())
	match := func(raw string, cands launch.ModelCandidates) outcome.Of[launch.ModelMatch, launch.Fail] {
		return launch.MatchModel(mustQuery(t, raw), opt.None[launch.Effort](), cands)
	}

	for _, raw := range []string{"opus", "Opus", "opus[1m]"} {
		got := launchtest.ReadMatch(domaintest.Ok(t, match(raw, passthrough)))
		if got.Canonical != raw || got.WireModel != raw || got.Step != "passthrough" || got.Verification != "passthrough" {
			t.Fatalf("%s got %+v, want it sent as it is", raw, got)
		}
	}
	// What the catalog declares for the name is the catalog's answer, and wins.
	if got := launchtest.ReadMatch(domaintest.Ok(t, match("sonnet", passthrough))); got.Canonical != "claude-sonnet-5-5" ||
		got.Step != "disambiguated" || got.Verification != "verified" {
		t.Fatalf("declared alias got %+v, want disambiguated claude-sonnet-5-5", got)
	}
	// Any other name that fits several offers is still ambiguous, and so is the alias where the channel takes only
	// what it lists.
	if code := domaintest.Fails(t, match("claude-opus", passthrough)); code != "conflict launch.model.ambiguous" {
		t.Fatalf("a prefix of several offers = %q, want conflict launch.model.ambiguous", code)
	}
	if code := domaintest.Fails(t, match("opus", candidates(launch.ModelPolicyFixed()))); code != "conflict launch.model.ambiguous" {
		t.Fatalf("the alias on a fixed channel = %q, want conflict launch.model.ambiguous", code)
	}
}

func TestParseValidationAndZeroValueDefects(t *testing.T) {
	if got := domaintest.Fails(t, launch.ParseModelID("bad model with spaces")); got != "invalid launch.model.invalid model" {
		t.Fatalf("bad model ID = %q", got)
	}
	if got := domaintest.Fails(t, launch.ParseModelID("-leading-dash")); got != "invalid launch.model.invalid model" {
		t.Fatalf("leading dash = %q", got)
	}
	if got := domaintest.Fails(t, launch.ParseModelID("model;rm")); got != "invalid launch.model.invalid model" {
		t.Fatalf("shell char = %q", got)
	}
	// Leading tilde + alnum is allowed (gateway latest alias).
	_ = domaintest.Ok(t, launch.ParseModelID("~vendor/model-latest"))

	var zeroMatch launch.ModelMatch
	assertDefect(t, "launch.ModelMatch.IsVerified: the zero ModelMatch", func() {
		_ = zeroMatch.IsVerified()
	})
	var zeroSource launch.Source
	assertDefect(t, "launch.Source.IsExplicit: the zero Source", func() {
		_ = zeroSource.IsExplicit()
	})
	var zeroCap launch.Capability
	assertDefect(t, "launch.Capability.Exceeds: a zero Capability", func() {
		_ = zeroCap.Exceeds(launch.CapabilityReadonly())
	})
}

func assertDefect(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		d, ok := r.(defect.Defect)
		if !ok || d.Error() != want {
			t.Fatalf("recovered %v, want defect %q", r, want)
		}
	}()
	fn()
}
