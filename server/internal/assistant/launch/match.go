package launch

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// ModelOffer is one model offered on a target (machine, runtime, channel) pair.
// The zero ModelOffer is no offer; only ModelOfferBuilder.Build makes one.
type ModelOffer struct {
	canonical     ModelID
	displayName   opt.Option[LabelText]
	family        opt.Option[ModelFamily]
	efforts       EffortList
	defaultEffort opt.Option[Effort]
	tier          EdgeTier
	wireModel     opt.Option[ModelID]
	effortWire    EffortWire
	effortModels  EffortModelList
	isDefault     ModelDefault
	recommended   ModelRecommended
	aliases       ModelQueryList
}

// ModelOfferBuilder builds a ModelOffer step by step. The zero ModelOfferBuilder is an incomplete builder that Build refuses.
type ModelOfferBuilder struct{ modelOfferBuilder ModelOffer }

// NewModelOfferBuilder starts a ModelOffer for canonical with defaults (EdgeTierNative, EffortWireCLIFlag, non-default, recommended).
func NewModelOfferBuilder(canonical ModelID) ModelOfferBuilder {
	return ModelOfferBuilder{
		modelOfferBuilder: ModelOffer{
			canonical:   canonical,
			tier:        EdgeTierNative(),
			effortWire:  EffortWireCLIFlag(),
			isDefault:   ModelDefaultNo(),
			recommended: ModelRecommendedYes(),
		},
	}
}

// WithDisplayName sets the human-readable display name.
func (b ModelOfferBuilder) WithDisplayName(name LabelText) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.displayName = opt.Some(name)
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// WithFamily sets the model family explicitly (otherwise inferred from the canonical ID).
func (b ModelOfferBuilder) WithFamily(family ModelFamily) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.family = opt.Some(family)
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// WithEfforts sets the supported efforts (weakest first) and optional default effort.
func (b ModelOfferBuilder) WithEfforts(efforts EffortList, defaultEffort opt.Option[Effort]) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.efforts = efforts
	o.defaultEffort = defaultEffort
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// WithWire sets the edge tier, optional upstream wire model ID, and effort wire mechanism.
func (b ModelOfferBuilder) WithWire(tier EdgeTier, wireModel opt.Option[ModelID], effortWire EffortWire) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.tier = tier
	o.wireModel = wireModel
	o.effortWire = effortWire
	if tier == EdgeTierBridgedExperimental() {
		o.recommended = ModelRecommendedNo()
	}
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// WithFlags sets whether the offer is the default and whether it is recommended.
func (b ModelOfferBuilder) WithFlags(isDefault ModelDefault, recommended ModelRecommended) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.isDefault = isDefault
	o.recommended = recommended
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// WithAliases sets explicit channel/launcher disambiguation aliases pointing to this canonical model.
func (b ModelOfferBuilder) WithAliases(aliases ModelQueryList) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.aliases = aliases
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// WithEffortModels sets explicit per-effort concrete wire model IDs for EffortWireModelSuffix folding.
func (b ModelOfferBuilder) WithEffortModels(models EffortModelList) ModelOfferBuilder {
	o := b.modelOfferBuilder
	o.effortModels = models
	return ModelOfferBuilder{modelOfferBuilder: o}
}

// Build validates and constructs the ModelOffer.
func (b ModelOfferBuilder) Build() (out outcome.Of[ModelOffer, Fail]) {
	o := b.modelOfferBuilder
	var parts []fail.Invalid
	parts = wrong(parts, o.canonical != (ModelID{}), "launch.offer.no_canonical", "canonical")
	parts = wrong(parts, o.tier != (EdgeTier{}), "launch.offer.no_tier", "tier")
	parts = wrong(parts, o.effortWire != (EffortWire{}), "launch.offer.no_effort_wire", "effortWire")
	parts = wrong(parts, o.isDefault != (ModelDefault{}), "launch.offer.no_default_flag", "isDefault")
	parts = wrong(parts, o.recommended != (ModelRecommended{}), "launch.offer.no_recommended_flag", "recommended")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	if o.family.IsNone() {
		o.family = inferModelFamily(o.canonical.modelID)
	}
	return out.Ok(o)
}

// ModelOfferVisitor is told the fields of one ModelOffer.
type ModelOfferVisitor interface {
	VisitModelOfferIdentity(canonical ModelID, displayName opt.Option[LabelText], family opt.Option[ModelFamily])
	VisitModelOfferCapabilities(efforts EffortList, defaultEffort opt.Option[Effort], tier EdgeTier, recommended ModelRecommended)
}

// Accept tells v the identity and capabilities of o; the zero ModelOffer is a defect.
func (o ModelOffer) Accept(v ModelOfferVisitor) {
	if o.canonical == (ModelID{}) {
		defect.Raise("launch.ModelOffer.Accept", "the zero ModelOffer")
	}
	v.VisitModelOfferIdentity(o.canonical, o.displayName, o.family)
	v.VisitModelOfferCapabilities(o.efforts, o.defaultEffort, o.tier, o.recommended)
}

func (o ModelOffer) effectiveFamily() opt.Option[ModelFamily] {
	if !o.family.IsNone() {
		return o.family
	}
	return inferModelFamily(o.canonical.modelID)
}

func (o ModelOffer) effectiveWireModel() ModelID {
	return opt.Fold(o.wireModel, func(m ModelID) ModelID { return m }, func() ModelID { return o.canonical })
}

// ModelCandidates is the live candidate set for a target (machine, runtime, channel) pair handed to MatchModel.
// The zero ModelCandidates is unset; only ModelCandidatesBuilder.Build makes one.
type ModelCandidates struct {
	state          CatalogState
	policy         ModelPolicy
	offers         ModelOfferList
	nativeFamily   opt.Option[ModelFamily]
	alternatives   ExecAlternativeList
	runtimeAliases ModelQueryList
}

// ModelCandidatesBuilder constructs a ModelCandidates value. The zero ModelCandidatesBuilder is an incomplete builder that Build refuses.
type ModelCandidatesBuilder struct{ modelCandidatesBuilder ModelCandidates }

// NewModelCandidatesBuilder starts a ModelCandidates with catalog state and channel model policy.
func NewModelCandidatesBuilder(state CatalogState, policy ModelPolicy) ModelCandidatesBuilder {
	return ModelCandidatesBuilder{
		modelCandidatesBuilder: ModelCandidates{
			state:  state,
			policy: policy,
		},
	}
}

// WithOffers sets the candidate offers available on this (machine, runtime, channel) pair.
func (b ModelCandidatesBuilder) WithOffers(offers ModelOfferList) ModelCandidatesBuilder {
	c := b.modelCandidatesBuilder
	c.offers = offers
	return ModelCandidatesBuilder{modelCandidatesBuilder: c}
}

// WithNativeFamily sets the runtime's native model family (used for bare-family resolution when catalog is unknown).
func (b ModelCandidatesBuilder) WithNativeFamily(family ModelFamily) ModelCandidatesBuilder {
	c := b.modelCandidatesBuilder
	c.nativeFamily = opt.Some(family)
	return ModelCandidatesBuilder{modelCandidatesBuilder: c}
}

// WithAlternatives sets up to 3 alternative (runtime, channel) pairs that can run the requested model if matching fails.
func (b ModelCandidatesBuilder) WithAlternatives(alts ExecAlternativeList) ModelCandidatesBuilder {
	c := b.modelCandidatesBuilder
	c.alternatives = capAlternatives(alts)
	return ModelCandidatesBuilder{modelCandidatesBuilder: c}
}

// WithRuntimeAliases sets the names the pair's runtime resolves itself and nothing in the catalog pins to a model
// (Claude Code's tier aliases on a computer whose model menu has no row for them). On a passthrough channel such a
// name goes to the runtime as it is, however many offers it is a prefix of.
func (b ModelCandidatesBuilder) WithRuntimeAliases(aliases ModelQueryList) ModelCandidatesBuilder {
	c := b.modelCandidatesBuilder
	c.runtimeAliases = aliases
	return ModelCandidatesBuilder{modelCandidatesBuilder: c}
}

// Build validates and constructs ModelCandidates.
func (b ModelCandidatesBuilder) Build() (out outcome.Of[ModelCandidates, Fail]) {
	c := b.modelCandidatesBuilder
	var parts []fail.Invalid
	parts = wrong(parts, c.state != (CatalogState{}), "launch.candidates.no_state", "state")
	parts = wrong(parts, c.policy != (ModelPolicy{}), "launch.candidates.no_policy", "policy")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(c)
}

// MatchStep records which of the 8 deterministic matching rules matched a model query.
// The zero MatchStep is unset.
type MatchStep struct{ matchStep uint8 }

// MatchStepExact is step 1: exact canonical ID match.
func MatchStepExact() MatchStep { return MatchStep{matchStep: 1} }

// MatchStepNormalized is step 2: case-insensitive, 1M marker, or gateway route prefix match.
func MatchStepNormalized() MatchStep { return MatchStep{matchStep: 2} }

// MatchStepKey is step 3: normalized key (stripped separators, optional family prefix) unique match.
func MatchStepKey() MatchStep { return MatchStep{matchStep: 3} }

// MatchStepEffortSuffix is step 4: split "<base>-<effort>" suffix into canonical model + effort.
func MatchStepEffortSuffix() MatchStep { return MatchStep{matchStep: 4} }

// MatchStepUniquePrefix is step 5: unique normalized key prefix match across distinct canonical models.
func MatchStepUniquePrefix() MatchStep { return MatchStep{matchStep: 5} }

// MatchStepBareFamily is step 6: bare family name resolved to that family's default or first listed model.
func MatchStepBareFamily() MatchStep { return MatchStep{matchStep: 6} }

// MatchStepDisambiguated is step 7: declared channel alias or default marker disambiguation.
func MatchStepDisambiguated() MatchStep { return MatchStep{matchStep: 7} }

// MatchStepPassthrough is step 8 passthrough: unverified (unknown catalog) or passthrough channel verbatim emit.
func MatchStepPassthrough() MatchStep { return MatchStep{matchStep: 8} }

// MatchStepVisitor is told which matching step succeeded.
type MatchStepVisitor interface {
	VisitMatchStepExact()
	VisitMatchStepNormalized()
	VisitMatchStepKey()
	VisitMatchStepEffortSuffix()
	VisitMatchStepUniquePrefix()
	VisitMatchStepBareFamily()
	VisitMatchStepDisambiguated()
	VisitMatchStepPassthrough()
}

// Accept tells v which step succeeded; the zero MatchStep is a defect.
func (s MatchStep) Accept(v MatchStepVisitor) {
	switch s.matchStep {
	case 1:
		v.VisitMatchStepExact()
	case 2:
		v.VisitMatchStepNormalized()
	case 3:
		v.VisitMatchStepKey()
	case 4:
		v.VisitMatchStepEffortSuffix()
	case 5:
		v.VisitMatchStepUniquePrefix()
	case 6:
		v.VisitMatchStepBareFamily()
	case 7:
		v.VisitMatchStepDisambiguated()
	case 8:
		v.VisitMatchStepPassthrough()
	default:
		defect.Raise("launch.MatchStep.Accept", "the zero MatchStep")
	}
}

// Verification records whether the matched model was verified against a live catalog.
// The zero Verification is unset.
type Verification struct{ verification uint8 }

// VerificationVerified means the model was verified in the live candidate catalog.
func VerificationVerified() Verification { return Verification{verification: 1} }

// VerificationUnverified means the catalog could not be read; the ID is passed through unverified.
func VerificationUnverified() Verification { return Verification{verification: 2} }

// VerificationPassthrough means the channel has passthrough policy and accepts arbitrary IDs verbatim.
func VerificationPassthrough() Verification { return Verification{verification: 3} }

// VerificationVisitor is told how a match was verified.
type VerificationVisitor interface {
	VisitVerificationVerified()
	VisitVerificationUnverified()
	VisitVerificationPassthrough()
}

// Accept tells v the verification status; the zero Verification is a defect.
func (m Verification) Accept(v VerificationVisitor) {
	switch m.verification {
	case 1:
		v.VisitVerificationVerified()
	case 2:
		v.VisitVerificationUnverified()
	case 3:
		v.VisitVerificationPassthrough()
	default:
		defect.Raise("launch.Verification.Accept", "the zero Verification")
	}
}

// ModelTarget says whether a match yields a concrete ModelID or defers to the runtime's own default
// (ensuring a bare family name is never emitted as a wire model ID).
// The zero ModelTarget is unset.
type ModelTarget struct{ modelTarget uint8 }

// ModelTargetExplicit means ModelMatch carries a concrete canonical ModelID.
func ModelTargetExplicit() ModelTarget { return ModelTarget{modelTarget: 1} }

// ModelTargetRuntimeDefault means the runtime uses its own default model (bare family name is never emitted).
func ModelTargetRuntimeDefault() ModelTarget { return ModelTarget{modelTarget: 2} }

// IsRuntimeDefault reports whether this match defers to the runtime's own default.
func (f ModelTarget) IsRuntimeDefault() bool {
	if f.modelTarget == 0 {
		defect.Raise("launch.ModelTarget.IsRuntimeDefault", "the zero ModelTarget")
	}
	return f.modelTarget == 2
}

// ModelMatch is the deterministic result of MatchModel.
// The zero ModelMatch is no match; only MatchModel makes one.
type ModelMatch struct {
	canonical     opt.Option[ModelID]
	wireModel     opt.Option[ModelID]
	target        ModelTarget
	matchedEffort opt.Option[Effort]
	step          MatchStep
	verification  Verification
	tier          EdgeTier
	efforts       EffortList
	effortWire    EffortWire
	effortModels  EffortModelList
	oneMillion    Feature
}

// IsVerified reports whether the matched model was verified against a known catalog.
func (m ModelMatch) IsVerified() bool {
	m.known("launch.ModelMatch.IsVerified")
	return m.verification == VerificationVerified()
}

// IsUnverified reports whether the catalog was unreadable and the model ID was passed through unverified.
func (m ModelMatch) IsUnverified() bool {
	m.known("launch.ModelMatch.IsUnverified")
	return m.verification == VerificationUnverified()
}

// IsPassthrough reports whether the match passed through verbatim on a passthrough channel.
func (m ModelMatch) IsPassthrough() bool {
	m.known("launch.ModelMatch.IsPassthrough")
	return m.verification == VerificationPassthrough()
}

// ModelMatchVisitor is told the matched model details.
type ModelMatchVisitor interface {
	VisitModelMatchIdentity(canonical opt.Option[ModelID], wireModel opt.Option[ModelID], target ModelTarget, matchedEffort opt.Option[Effort])
	VisitModelMatchMeta(step MatchStep, verification Verification, tier EdgeTier, effortWire EffortWire)
}

// Accept tells v the match identity and metadata; the zero ModelMatch is a defect.
func (m ModelMatch) Accept(v ModelMatchVisitor) {
	m.known("launch.ModelMatch.Accept")
	v.VisitModelMatchIdentity(m.canonical, m.wireModel, m.target, m.matchedEffort)
	v.VisitModelMatchMeta(m.step, m.verification, m.tier, m.effortWire)
}

func (m ModelMatch) known(op string) {
	if m.step == (MatchStep{}) {
		defect.Raise(op, "the zero ModelMatch")
	}
}

// MatchModel resolves query against candidates using the 8-step deterministic matching order:
//  1. Exact canonical ID match.
//  2. Case-insensitive, trailing [1m] marker, and gateway route ("/") suffix match.
//  3. Normalized key match (lowercase, stripped "-_./ ", optional family prefix stripped on candidates).
//  4. Effort suffix split ("<base>-<effort>" when the suffix is a supported effort variant; conflicts with an explicit
//     different effort fail explicitly).
//  5. Unique normalized key prefix match across distinct canonical models (1M and effort variants fold to one model).
//  6. Bare family name ("claude", "gemini", "gpt") -> declared family default or first listed model of that family
//     (never emitted raw as a model ID).
//  7. Declared channel/launcher alias or single default disambiguation among ambiguous matches; on a passthrough
//     channel, a name the runtime resolves itself (WithRuntimeAliases) goes to it verbatim instead.
//  8. Structured failure (ambiguous with candidate list, or not found) carrying the target catalog and alternatives;
//     or verbatim passthrough only when the catalog is unknown or the channel uses passthrough policy (non-family IDs).
func MatchModel(query ModelQuery, explicitEffort opt.Option[Effort], candidates ModelCandidates) (out outcome.Of[ModelMatch, Fail]) {
	if query == (ModelQuery{}) {
		return out.Err(invalidOne("launch.model.invalid", "model"))
	}
	if candidates.state == (CatalogState{}) || candidates.policy == (ModelPolicy{}) {
		return out.Err(invalidOne("launch.candidates.invalid", "candidates"))
	}
	raw := query.modelQuery
	offers := candidates.offers.modelOfferList
	bareFam, isBareFamily := parseBareFamily(raw)

	// Step 1: Exact canonical ID match.
	for _, o := range offers {
		if o.canonical.modelID == raw {
			return out.Ok(buildVerifiedMatch(o, explicitEffort, MatchStepExact(), toggle1M(raw)))
		}
	}

	// Step 2: Case-insensitive, [1m] window marker, and gateway route "/" suffix match.
	step2Hits := matchStep2Normalized(raw, offers)
	if len(step2Hits) == 1 {
		return out.Ok(buildVerifiedMatch(step2Hits[0], explicitEffort, MatchStepNormalized(), toggle1M(raw)))
	}

	// Step 3: Normalized key match (lowercase, drop - _ . / space; candidate may drop leading family word).
	step3Hits := matchStep3Key(raw, offers)
	if len(step3Hits) == 1 {
		return out.Ok(buildVerifiedMatch(step3Hits[0], explicitEffort, MatchStepKey(), toggle1M(raw)))
	}

	// Step 4: Input carries a thinking effort suffix ("<base>-<effort>").
	step4Base, step4Effort, hasEffortSuffix := splitEffortSuffix(trimModelWindow(raw))
	if hasEffortSuffix && !isBareFamily {
		step4Hits := matchBaseForEffort(step4Base, step4Effort, offers)
		if len(step4Hits) == 1 {
			conflict := false
			var explicitVal Effort
			explicitEffort.Match(func(e Effort) {
				if e != step4Effort && e != EffortAuto() {
					conflict = true
					explicitVal = e
				}
			}, func() {})
			if conflict {
				return out.Err(effortConflictFailure{
					Conflict:       fail.NewConflict(fail.NewCode("launch.model.effort_conflict")),
					query:          query,
					matched:        step4Hits[0].canonical,
					suffixEffort:   step4Effort,
					explicitEffort: explicitVal,
				})
			}
			return out.Ok(buildVerifiedMatch(step4Hits[0], opt.Some(step4Effort), MatchStepEffortSuffix(), toggle1M(raw)))
		}
	}

	// Step 5: Unique normalized key prefix match across distinct canonical models (bare family handled in step 6).
	var prefixHits []ModelOffer
	if !isBareFamily {
		prefixHits = matchStep5Prefix(raw, offers)
		if len(prefixHits) == 1 {
			return out.Ok(buildVerifiedMatch(prefixHits[0], explicitEffort, MatchStepUniquePrefix(), toggle1M(raw)))
		}
	}

	// Step 6: Bare family name ("claude", "gemini", "gpt").
	if isBareFamily {
		famOffer, foundFam := resolveBareFamilyOffer(bareFam, offers)
		if foundFam {
			return out.Ok(buildVerifiedMatch(famOffer, explicitEffort, MatchStepBareFamily(), FeatureOff()))
		}
		if candidates.state == CatalogStateUnknown() {
			nativeMatch := false
			candidates.nativeFamily.Match(func(nf ModelFamily) {
				if nf == bareFam {
					nativeMatch = true
				}
			}, func() {})
			if nativeMatch {
				return out.Ok(ModelMatch{
					canonical:     opt.None[ModelID](),
					wireModel:     opt.None[ModelID](),
					target:        ModelTargetRuntimeDefault(),
					matchedEffort: explicitEffort,
					step:          MatchStepBareFamily(),
					verification:  VerificationUnverified(),
					tier:          EdgeTierNative(),
					effortWire:    EffortWireCLIFlag(),
					oneMillion:    FeatureOff(),
				})
			}
		}
		return out.Err(modelNotFoundFailure{
			Absence:      fail.NewAbsence(fail.NewCode("launch.model.not_found")),
			query:        query,
			available:    candidates.offers,
			alternatives: candidates.alternatives,
		})
	}

	// Step 7: Declared alias or single default disambiguation among ambiguous hits.
	ambiguous := chooseAmbiguousPool(step2Hits, step3Hits, prefixHits)
	aliasHits := matchDeclaredAlias(raw, offers)
	if len(aliasHits) == 1 {
		return out.Ok(buildVerifiedMatch(aliasHits[0], explicitEffort, MatchStepDisambiguated(), toggle1M(raw)))
	}
	if len(ambiguous) > 1 {
		defOffer, uniqueDef := uniqueDefaultOffer(ambiguous)
		if uniqueDef {
			return out.Ok(buildVerifiedMatch(defOffer, explicitEffort, MatchStepDisambiguated(), toggle1M(raw)))
		}
		// The runtime's own alias names one model there, whichever of the catalog's it is a prefix of here.
		if candidates.policy == ModelPolicyPassthrough() && isRuntimeAlias(raw, candidates.runtimeAliases) {
			return out.Ok(verbatimMatch(raw, explicitEffort, VerificationPassthrough()))
		}
		return out.Err(modelAmbiguousFailure{
			Conflict:     fail.NewConflict(fail.NewCode("launch.model.ambiguous")),
			query:        query,
			candidates:   canonicalIDsOf(ambiguous),
			available:    candidates.offers,
			alternatives: candidates.alternatives,
		})
	}

	// Step 8: Unmatched -> passthrough only when catalog unknown or channel is passthrough; otherwise explicit failure.
	if candidates.state == CatalogStateUnknown() {
		return out.Ok(verbatimMatch(raw, explicitEffort, VerificationUnverified()))
	}
	if candidates.policy == ModelPolicyPassthrough() {
		if familyMismatch(raw, offers) {
			return out.Err(modelNotFoundFailure{
				Absence:      fail.NewAbsence(fail.NewCode("launch.model.not_found")),
				query:        query,
				available:    candidates.offers,
				alternatives: candidates.alternatives,
			})
		}
		return out.Ok(verbatimMatch(raw, explicitEffort, VerificationPassthrough()))
	}
	return out.Err(modelNotFoundFailure{
		Absence:      fail.NewAbsence(fail.NewCode("launch.model.not_found")),
		query:        query,
		available:    candidates.offers,
		alternatives: candidates.alternatives,
	})
}

// verbatimMatch is raw sent as the model ID it is, with no offer behind it: how is why (the catalog is unknown, or
// the channel passes IDs on).
func verbatimMatch(raw string, effort opt.Option[Effort], how Verification) ModelMatch {
	id := ModelID{modelID: raw}
	return ModelMatch{
		canonical:     opt.Some(id),
		wireModel:     opt.Some(id),
		target:        ModelTargetExplicit(),
		matchedEffort: effort,
		step:          MatchStepPassthrough(),
		verification:  how,
		tier:          EdgeTierNative(),
		effortWire:    EffortWireCLIFlag(),
		oneMillion:    toggle1M(raw),
	}
}

// isRuntimeAlias reports whether raw, with or without its [1m] marker and in any case, is one of aliases.
func isRuntimeAlias(raw string, aliases ModelQueryList) bool {
	name := trimModelWindow(strings.TrimSpace(raw))
	for _, alias := range aliases.modelQueryList {
		if strings.EqualFold(name, strings.TrimSpace(alias.modelQuery)) {
			return true
		}
	}
	return false
}

func buildVerifiedMatch(o ModelOffer, effort opt.Option[Effort], step MatchStep, oneM Feature) ModelMatch {
	wire := o.effectiveWireModel()
	if oneM == FeatureOn() && !strings.HasSuffix(strings.ToLower(wire.modelID), oneMillionSuffix) {
		wire = ModelID{modelID: wire.modelID + oneMillionSuffix}
	}
	return ModelMatch{
		canonical:     opt.Some(o.canonical),
		wireModel:     opt.Some(wire),
		target:        ModelTargetExplicit(),
		matchedEffort: effort,
		step:          step,
		verification:  VerificationVerified(),
		tier:          o.tier,
		efforts:       o.efforts,
		effortWire:    o.effortWire,
		effortModels:  o.effortModels,
		oneMillion:    oneM,
	}
}

func toggle1M(raw string) Feature {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(raw)), oneMillionSuffix) {
		return FeatureOn()
	}
	return FeatureOff()
}

func matchStep2Normalized(raw string, offers []ModelOffer) []ModelOffer {
	candidates := routeSuffixes(raw)
	for _, cand := range candidates {
		candBase := trimModelWindow(cand)
		var hits []ModelOffer
		for _, o := range offers {
			offerBase := trimModelWindow(o.canonical.modelID)
			if strings.EqualFold(cand, o.canonical.modelID) || strings.EqualFold(candBase, offerBase) {
				hits = appendUniqueCanonical(hits, o)
			}
		}
		if len(hits) > 0 {
			return hits
		}
	}
	return nil
}

func routeSuffixes(raw string) []string {
	out := []string{raw}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '/' && i+1 < len(raw) {
			out = append(out, raw[i+1:])
		}
	}
	return out
}

func matchStep3Key(raw string, offers []ModelOffer) []ModelOffer {
	key := normalizeKey(raw)
	if key == "" {
		return nil
	}
	var hits []ModelOffer
	for _, o := range offers {
		ck := normalizeKey(o.canonical.modelID)
		if key == ck || key == stripFamilyPrefixKey(ck) {
			hits = appendUniqueCanonical(hits, o)
		}
	}
	return hits
}

func matchBaseForEffort(base string, effort Effort, offers []ModelOffer) []ModelOffer {
	var baseHits []ModelOffer
	for _, o := range offers {
		if o.canonical.modelID == base {
			baseHits = appendUniqueCanonical(baseHits, o)
		}
	}
	if len(baseHits) == 0 {
		baseHits = matchStep2Normalized(base, offers)
	}
	if len(baseHits) == 0 {
		baseHits = matchStep3Key(base, offers)
	}
	if len(baseHits) == 0 {
		return nil
	}
	var supported []ModelOffer
	for _, o := range baseHits {
		if offerSupportsEffort(o, effort) {
			supported = appendUniqueCanonical(supported, o)
		}
	}
	return supported
}

func offerSupportsEffort(o ModelOffer, effort Effort) bool {
	if len(o.efforts.effortList) == 0 {
		return true
	}
	return containsEffort(o.efforts.effortList, effort)
}

func matchStep5Prefix(raw string, offers []ModelOffer) []ModelOffer {
	key := normalizeKey(raw)
	if key == "" {
		return nil
	}
	var hits []ModelOffer
	for _, o := range offers {
		ck := normalizeKey(o.canonical.modelID)
		stripped := stripFamilyPrefixKey(ck)
		if strings.HasPrefix(ck, key) || strings.HasPrefix(stripped, key) {
			hits = appendUniqueCanonical(hits, o)
		}
	}
	return hits
}

func familyMismatch(raw string, offers []ModelOffer) bool {
	if len(offers) == 0 {
		return false
	}
	qf := inferModelFamily(raw)
	if qf.IsNone() {
		return false
	}
	var want ModelFamily
	qf.Match(func(f ModelFamily) { want = f }, func() {})
	for _, o := range offers {
		of := o.effectiveFamily()
		if of.IsNone() {
			return false
		}
		matched := false
		of.Match(func(f ModelFamily) { matched = f == want }, func() {})
		if matched {
			return false
		}
	}
	return true
}

func resolveBareFamilyOffer(family ModelFamily, offers []ModelOffer) (ModelOffer, bool) {
	var first ModelOffer
	foundFirst := false
	for _, o := range offers {
		matches := false
		o.effectiveFamily().Match(func(f ModelFamily) {
			if f == family {
				matches = true
			}
		}, func() {})
		if !matches {
			continue
		}
		if o.isDefault == ModelDefaultYes() {
			return o, true
		}
		if !foundFirst {
			first = o
			foundFirst = true
		}
	}
	return first, foundFirst
}

func matchDeclaredAlias(raw string, offers []ModelOffer) []ModelOffer {
	rawTrim := strings.TrimSpace(raw)
	rawKey := normalizeKey(rawTrim)
	var hits []ModelOffer
	for _, o := range offers {
		for _, alias := range o.aliases.modelQueryList {
			a := strings.TrimSpace(alias.modelQuery)
			if strings.EqualFold(a, rawTrim) || (rawKey != "" && normalizeKey(a) == rawKey) {
				hits = appendUniqueCanonical(hits, o)
				break
			}
		}
	}
	return hits
}

func uniqueDefaultOffer(offers []ModelOffer) (ModelOffer, bool) {
	var found ModelOffer
	count := 0
	for _, o := range offers {
		if o.isDefault == ModelDefaultYes() {
			found = o
			count++
		}
	}
	if count == 1 {
		return found, true
	}
	return ModelOffer{}, false
}

func chooseAmbiguousPool(step2, step3, step5 []ModelOffer) []ModelOffer {
	if len(step2) > 1 {
		return step2
	}
	if len(step3) > 1 {
		return step3
	}
	if len(step5) > 1 {
		return step5
	}
	return nil
}

func appendUniqueCanonical(list []ModelOffer, o ModelOffer) []ModelOffer {
	base := strings.ToLower(trimModelWindow(o.canonical.modelID))
	for _, existing := range list {
		if strings.ToLower(trimModelWindow(existing.canonical.modelID)) == base {
			return list
		}
	}
	return append(list, o)
}

func canonicalIDsOf(offers []ModelOffer) ModelIDList {
	out := make([]ModelID, 0, len(offers))
	for _, o := range offers {
		out = append(out, o.canonical)
	}
	return ModelIDList{modelIDList: out}
}

func capAlternatives(alts ExecAlternativeList) ExecAlternativeList {
	if len(alts.execAlternativeList) <= maxAlternatives {
		return alts
	}
	return ExecAlternativeList{execAlternativeList: slices.Clone(alts.execAlternativeList[:maxAlternatives])}
}
