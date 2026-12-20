package uiplacementsadapt

// Property and model tests for the adapter:
//
//   - fromwire/towire fidelity: a random legal domain Layout (sheets, buckets, entries, bindings, presentation and
//     indents) encodes to wire, decodes back and re-encodes to the identical wire value.
//   - composer algebra: weaveOrder conserves and interleaves; joinComposer merges split status/actions regions;
//     splitComposer partitions a unified bucket back; join -> split -> join preserves every identifier and the
//     authoritative order; mergeComposer conserves identifiers and advances the revision.
//
// This is a white-box test (package uiplacementsadapt) because joinComposer/splitComposer/weaveOrder/mergeComposer and
// restore are unexported. The adapter layer's rules permit internal tests and .Wire reads here.

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/uiplacements"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/settingshape"
	"pgregory.net/rapid"
)

// ---------- catalogs ----------

var (
	arOwnerRef = assistantwire.UIPlacementOwnerRef{Kind: "hub_public", HubScope: "example-hub", ManagerID: "layout-manager"}
	arOwner    = arMustOwner("hub_public", "example-hub", "layout-manager")

	arRegionRaws = []string{"core/actions", "core/navigation", "core/composer.actions"}
	arEntryRaws  = []string{
		"core/action-a", "core/action-b", "core/action-c", "core/action-d",
		"core/status-a", "core/status-b", "core/status-c",
		"core/nav-home", "core/nav-search",
	}
	arScopes = []assistantwire.UIPlacementScope{
		"global", "regular", "compact", "web:regular", "web:compact", "ios:regular", "android:compact",
	}
	arHosts        = []string{"web", "ios", "android"}
	arSlots        = []assistantwire.UIPlacementSlotID{"inline", "bottom", "top", "floating"}
	arEntryVars    = []assistantwire.UIPlacementEntryVariantID{"ring", "bar", "pill", "chip"}
	arVisibilities = []assistantwire.UIPlacementVisibility{"pinned", "more", "hidden"}
	arAnchors      = []assistantwire.UIPlacementIndentAnchor{"disclosure", "dot", "future-anchor-mark"}
	arRegionVars   = []assistantwire.UIPlacementVariantID{"dense", "comfortable", "compact"}
)

func arMustOwner(kind, hub, manager string) uiplacements.Owner {
	owner, failure := outcome.Unpack(uiplacements.ParseOwner(kind, hub, manager))
	if failure != nil {
		panic("bad owner")
	}
	return owner
}

func arMustKey(raw string) uiplacements.Key {
	key, failure := outcome.Unpack(uiplacements.ParseKey(raw))
	if failure != nil {
		panic("bad key " + raw)
	}
	return key
}

func arKeys(raws []string) []uiplacements.Key {
	keys := make([]uiplacements.Key, 0, len(raws))
	for _, raw := range raws {
		keys = append(keys, arMustKey(raw))
	}
	return keys
}

func arPtr[T any](v T) *T { return &v }

func arPreserve[T any](v T) settingshape.Preserving[T] {
	var p settingshape.Preserving[T]
	return p.With(v)
}

func arShuffle[T any](t *rapid.T, items []T) {
	for i := len(items) - 1; i > 0; i-- {
		j := rapid.IntRange(0, i).Draw(t, "shuffle")
		items[i], items[j] = items[j], items[i]
	}
}

// ---------- domain layout generator ----------

func arDrawIndent(t *rapid.T) uiplacements.Indent {
	heading := opt.None[uiplacements.HeadingUnits]()
	row := opt.None[uiplacements.RowUnits]()
	if rapid.Bool().Draw(t, "indentHeading") {
		h, f := outcome.Unpack(uiplacements.ParseHeadingUnits(rapid.IntRange(0, 12).Draw(t, "headingUnits")))
		if f != nil {
			t.Fatal(f)
		}
		heading = opt.Some(h)
	}
	if rapid.Bool().Draw(t, "indentRow") {
		r, f := outcome.Unpack(uiplacements.ParseRowUnits(rapid.IntRange(0, 16).Draw(t, "rowUnits")))
		if f != nil {
			t.Fatal(f)
		}
		row = opt.Some(r)
	}
	anchor := uiplacements.ParseIndentAnchor(string(rapid.SampledFrom(arAnchors).Draw(t, "anchor")))
	return uiplacements.NewIndent(heading, row, anchor)
}

func arDrawBucket(t *rapid.T, scope assistantwire.UIPlacementScope, regionRaw string, keys []uiplacements.Key) uiplacements.Bucket {
	where := uiplacements.NewLocation(uiplacements.ParseScope(string(scope)), arMustKey(regionRaw))
	n := rapid.IntRange(0, len(keys)).Draw(t, "entryCount")
	chosen := slices.Clone(keys[:n])
	arShuffle(t, chosen)

	entries := make([]uiplacements.Entry, 0, n)
	for _, id := range chosen {
		var binding opt.Option[uiplacements.Binding]
		if rapid.Bool().Draw(t, "hasBinding") {
			hosts := make([]uiplacements.Label, 0, len(arHosts))
			for _, host := range arHosts {
				if rapid.Bool().Draw(t, "host-"+host) {
					hosts = append(hosts, uiplacements.ParseLabel(host))
				}
			}
			group := uiplacements.ParseLabel("")
			if rapid.Bool().Draw(t, "hasGroup") {
				group = uiplacements.ParseLabel(rapid.SampledFrom([]string{"primary", "secondary"}).Draw(t, "group"))
			}
			binding = opt.Some(uiplacements.NewBinding(group, hosts))
		}
		vis := opt.None[uiplacements.Visibility]()
		slot := opt.None[uiplacements.Slot]()
		variant := opt.None[uiplacements.EntryVariant]()
		if rapid.Bool().Draw(t, "hasVisibility") {
			raw := rapid.SampledFrom(arVisibilities).Draw(t, "visibility")
			vis = opt.Some(uiplacements.ParseVisibility(string(raw)))
		}
		if rapid.Bool().Draw(t, "hasSlot") {
			raw := rapid.SampledFrom(arSlots).Draw(t, "slot")
			parsed, f := outcome.Unpack(uiplacements.ParseSlot(string(raw)))
			if f != nil {
				t.Fatal(f)
			}
			slot = opt.Some(parsed)
		}
		if rapid.Bool().Draw(t, "hasEntryVariant") {
			raw := rapid.SampledFrom(arEntryVars).Draw(t, "entryVariant")
			parsed, f := outcome.Unpack(uiplacements.ParseEntryVariant(string(raw)))
			if f != nil {
				t.Fatal(f)
			}
			variant = opt.Some(parsed)
		}
		presentation := uiplacements.NewEntryPresentation(vis, slot, variant)
		entries = append(entries, uiplacements.NewEntry(id, binding, presentation))
	}

	var limit opt.Option[uiplacements.Limit]
	if rapid.Bool().Draw(t, "hasLimit") {
		parsed, f := outcome.Unpack(uiplacements.ParseLimit(rapid.IntRange(0, 40).Draw(t, "limit")))
		if f != nil {
			t.Fatal(f)
		}
		limit = opt.Some(parsed)
	}
	var regionVariant opt.Option[uiplacements.Label]
	if rapid.Bool().Draw(t, "hasRegionVariant") {
		regionVariant = opt.Some(uiplacements.ParseLabel(string(rapid.SampledFrom(arRegionVars).Draw(t, "regionVariant"))))
	}
	indent := arDrawIndent(t)
	style := uiplacements.NewStyle(limit, regionVariant, indent)

	orderCount := rapid.IntRange(0, n).Draw(t, "orderCount")
	order := slices.Clone(chosen[:orderCount])
	arShuffle(t, order)

	bucket, failure := outcome.Unpack(uiplacements.RestoreBucket(where, entries, order, style))
	if failure != nil {
		t.Fatalf("RestoreBucket: %v", failure)
	}
	return bucket
}

func arDrawSheet(t *rapid.T, keys []uiplacements.Key, used map[string]bool) uiplacements.Sheet {
	count := rapid.IntRange(0, 4).Draw(t, "bucketCount")
	buckets := make([]uiplacements.Bucket, 0, count)
	for i := 0; i < count; i++ {
		scope := rapid.SampledFrom(arScopes).Draw(t, "scope")
		region := rapid.SampledFrom(arRegionRaws).Draw(t, "region")
		locationKey := string(scope) + "|" + region
		if used[locationKey] {
			continue
		}
		used[locationKey] = true
		buckets = append(buckets, arDrawBucket(t, scope, region, keys))
	}
	sheet, failure := outcome.Unpack(uiplacements.RestoreSheet(buckets))
	if failure != nil {
		t.Fatalf("RestoreSheet: %v", failure)
	}
	return sheet
}

func arEncode(t *rapid.T, layout uiplacements.Layout) assistantwire.UIPlacementLayout {
	t.Helper()
	wire := layoutWire{value: assistantwire.UIPlacementLayout{Owner: arOwnerRef}}
	layout.Accept(&wire)
	return wire.value
}

// TestRapidWireLayoutRoundTripFidelity encodes random legal layouts, decodes them and re-encodes; the two wire
// snapshots must be identical. This covers Layout/Sheet/Bucket/Entry/Indent including explicit zero steps and stored
// anchor marks.
func TestRapidWireLayoutRoundTripFidelity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		keys := arKeys(arEntryRaws)
		revision := mustRPRevisionAdapt(rapid.StringMatching(`[a-z0-9-]{1,14}`).Draw(t, "revision"))
		baseline := arDrawSheet(t, keys, map[string]bool{})
		overrides := arDrawSheet(t, keys, map[string]bool{})
		layout := uiplacements.NewLayout(arOwner, revision, baseline, overrides)

		first := arEncode(t, layout)
		restored, err := restore(first)
		if err != nil {
			t.Fatalf("restore failed: %v", err)
		}
		second := arEncode(t, restored)
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("wire round trip changed:\nfirst =%#v\nsecond=%#v", first, second)
		}

		// The revision and owner survive as the same wire values.
		if second.Revision != first.Revision || second.Owner != first.Owner {
			t.Fatalf("owner/revision did not survive: %+v vs %+v", first, second)
		}
	})
}

func mustRPRevisionAdapt(raw string) uiplacements.Revision {
	v, f := outcome.Unpack(uiplacements.ParseRevision(raw))
	if f != nil {
		panic("bad revision")
	}
	return v
}

// ---------- weaveOrder ----------

func arIDs(values ...string) []assistantwire.UIPlacementID {
	ids := make([]assistantwire.UIPlacementID, 0, len(values))
	for _, v := range values {
		ids = append(ids, assistantwire.UIPlacementID(v))
	}
	return ids
}

func TestRapidWeaveOrderConservesAndInterleaves(t *testing.T) {
	// Exact minimal contracts, including the no-position default.
	if got := weaveOrder(arIDs("a1", "a2"), arIDs("s1"), nil); !slices.Equal(got, arIDs("s1", "a1", "a2")) {
		t.Fatalf("no-position weave = %v", got)
	}
	if got := weaveOrder(arIDs("a1", "a2", "a3"), arIDs("s1", "s2"), []int{1, 2}); !slices.Equal(got, arIDs("a1", "s1", "s2", "a2", "a3")) {
		t.Fatalf("positioned weave = %v", got)
	}

	rapid.Check(t, func(t *rapid.T) {
		na := rapid.IntRange(0, 8).Draw(t, "actionsN")
		ns := rapid.IntRange(0, 6).Draw(t, "statusN")
		actions := arIDsFromPool(t, "act", na)
		status := arIDsFromPool(t, "sta", ns)
		positions := make([]int, ns)
		for i := range positions {
			positions[i] = rapid.IntRange(0, na+ns).Draw(t, "position")
		}

		got := weaveOrder(actions, status, positions)
		wantLen := na + ns
		if len(got) != wantLen {
			t.Fatalf("weave length %d, want %d", len(got), wantLen)
		}
		if !arSameMultiset(got, append(slices.Clone(actions), status...)) {
			t.Fatalf("weave lost/duplicated ids: %v", got)
		}
		// Relative order within each group is preserved.
		if !arSubsequence(got, actions) {
			t.Fatalf("actions relative order broken: got %v actions %v", got, actions)
		}
		if !arSubsequence(got, status) {
			t.Fatalf("status relative order broken: got %v status %v", got, status)
		}

		// Empty positions is exactly status-then-actions.
		if plain := weaveOrder(actions, status, nil); !slices.Equal(plain, append(slices.Clone(status), actions...)) {
			t.Fatalf("nil positions must concat status then actions: %v", plain)
		}
	})
}

const arIDPool = 64

// arIDsFromPool mints n distinct IDs for one ordered group. Uniqueness is required by the layout model (an ID
// appears once per region), so the generator permutes a numbered pool rather than drawing independent numbers that
// could collide.
func arIDsFromPool(t *rapid.T, prefix string, n int) []assistantwire.UIPlacementID {
	if n > arIDPool {
		t.Fatalf("id pool %d smaller than requested %d", arIDPool, n)
	}
	pool := make([]int, arIDPool)
	for i := range pool {
		pool[i] = i
	}
	perm := rapid.Permutation(pool).Draw(t, "idPerm")
	ids := make([]assistantwire.UIPlacementID, n)
	for i := 0; i < n; i++ {
		ids[i] = assistantwire.UIPlacementID(prefix + "-" + strconv.Itoa(perm[i]))
	}
	return ids
}

func arSameMultiset(a, b []assistantwire.UIPlacementID) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[assistantwire.UIPlacementID]int{}
	for _, id := range a {
		counts[id]++
	}
	for _, id := range b {
		counts[id]--
	}
	for _, n := range counts {
		if n != 0 {
			return false
		}
	}
	return true
}

func arSubsequence(haystack, needle []assistantwire.UIPlacementID) bool {
	at := 0
	for _, id := range haystack {
		if at < len(needle) && id == needle[at] {
			at++
		}
	}
	return at == len(needle)
}

// ---------- composer join / split round trip ----------

type arComposerWorld struct {
	scopes    []assistantwire.UIPlacementScope
	statusIDs map[assistantwire.UIPlacementID]bool
	splitWire []assistantwire.UIPlacementBucket
	stored    []settingshape.Preserving[storedBucket]
	joined    []assistantwire.UIPlacementBucket
}

// arDrawSplitWorld builds random per-scope split composerActions/composerStatus buckets.
func arDrawSplitWorld(t *rapid.T) *arComposerWorld {
	scopes := []assistantwire.UIPlacementScope{"global", "regular", "web:regular", "web:compact", "ios:regular"}
	statusSet := map[assistantwire.UIPlacementID]bool{}
	var splitWire []assistantwire.UIPlacementBucket
	var stored []settingshape.Preserving[storedBucket]

	for _, scope := range scopes {
		hasActions := rapid.Bool().Draw(t, "hasActions-"+string(scope))
		hasStatus := rapid.Bool().Draw(t, "hasStatus-"+string(scope))
		if !hasActions && !hasStatus {
			continue
		}
		if hasActions {
			n := rapid.IntRange(1, 5).Draw(t, "actionsN")
			entries, order := arDrawGroup(t, "act", n)
			bucket := assistantwire.UIPlacementBucket{Scope: scope, RegionID: composerActions, Entries: entries, Order: order}
			arMaybeStyle(t, &bucket)
			splitWire = append(splitWire, bucket)
			stored = append(stored, arPreserve(arStoredFromWire(bucket)))
		}
		if hasStatus {
			n := rapid.IntRange(0, 4).Draw(t, "statusN")
			entries, order := arDrawGroup(t, "sta", n)
			for _, e := range entries {
				statusSet[e.ID] = true
			}
			for _, id := range order {
				statusSet[id] = true
			}
			bucket := assistantwire.UIPlacementBucket{Scope: scope, RegionID: composerStatus, Entries: entries, Order: order}
			splitWire = append(splitWire, bucket)
			stored = append(stored, arPreserve(arStoredFromWire(bucket)))
		}
	}
	if len(splitWire) == 0 {
		// Ensure a non-empty world for the property.
		entries, order := arDrawGroup(t, "act", 2)
		bucket := assistantwire.UIPlacementBucket{Scope: "global", RegionID: composerActions, Entries: entries, Order: order}
		splitWire = append(splitWire, bucket)
		stored = append(stored, arPreserve(arStoredFromWire(bucket)))
	}

	joined := joinComposer(splitWire, stored)
	return &arComposerWorld{scopes: scopes, statusIDs: statusSet, splitWire: splitWire, stored: stored, joined: joined}
}

func arDrawGroup(t *rapid.T, prefix string, n int) ([]assistantwire.UIPlacementEntry, []assistantwire.UIPlacementID) {
	ids := arIDsFromPool(t, "core/"+prefix, n)
	entries := make([]assistantwire.UIPlacementEntry, n)
	for i, id := range ids {
		entry := assistantwire.UIPlacementEntry{ID: id}
		if rapid.Bool().Draw(t, "entryBinding") {
			entry.Binding = &assistantwire.UIPlacementBinding{Group: "g", Hosts: []string{"web"}}
		}
		if rapid.Bool().Draw(t, "entryVis") {
			entry.Visibility = rapid.SampledFrom(arVisibilities).Draw(t, "vis")
		}
		entries[i] = entry
	}
	order := slices.Clone(ids)
	arShuffle(t, order)
	return entries, order
}

func arMaybeStyle(t *rapid.T, bucket *assistantwire.UIPlacementBucket) {
	if rapid.Bool().Draw(t, "styleLimit") {
		bucket.Limit = arPtr(rapid.IntRange(0, 12).Draw(t, "limit"))
	}
	if rapid.Bool().Draw(t, "styleVariant") {
		bucket.Variant = rapid.SampledFrom(arRegionVars).Draw(t, "variant")
	}
	if rapid.Bool().Draw(t, "styleIndent") {
		bucket.Indent = &assistantwire.UIPlacementIndent{
			HeadingUnits: arPtr(rapid.IntRange(0, 12).Draw(t, "h")),
			RowUnits:     arPtr(rapid.IntRange(0, 16).Draw(t, "r")),
			Anchor:       rapid.SampledFrom(arAnchors).Draw(t, "anchor"),
		}
	}
}

func arStoredFromWire(bucket assistantwire.UIPlacementBucket) storedBucket {
	out := storedBucket{Scope: bucket.Scope, RegionID: bucket.RegionID, Order: bucket.Order, Limit: bucket.Limit, Variant: bucket.Variant}
	if bucket.Indent != nil {
		var indent settingshape.Preserving[assistantwire.UIPlacementIndent]
		indent = indent.With(*bucket.Indent)
		out.Indent = &indent
	}
	for _, entry := range bucket.Entries {
		storedEntry := storedEntry{ID: entry.ID, Visibility: entry.Visibility, Slot: entry.Slot, Variant: entry.Variant}
		if entry.Binding != nil {
			var binding settingshape.Preserving[assistantwire.UIPlacementBinding]
			binding = binding.With(*entry.Binding)
			storedEntry.Binding = &binding
		}
		out.Entries = append(out.Entries, arPreserve(storedEntry))
	}
	return out
}

func arBucketByRegion(buckets []assistantwire.UIPlacementBucket, scope assistantwire.UIPlacementScope, region string) (assistantwire.UIPlacementBucket, bool) {
	for _, b := range buckets {
		if b.Scope == scope && b.RegionID == assistantwire.UIPlacementRegionID(region) {
			return b, true
		}
	}
	return assistantwire.UIPlacementBucket{}, false
}

func arEntryIDs(bucket assistantwire.UIPlacementBucket) []assistantwire.UIPlacementID {
	ids := make([]assistantwire.UIPlacementID, 0, len(bucket.Entries))
	for _, e := range bucket.Entries {
		ids = append(ids, e.ID)
	}
	return ids
}

// TestRapidJoinComposerConservesAndMerges verifies join merges status into actions without loss and removes the
// standalone status regions.
func TestRapidJoinComposerConservesAndMerges(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		world := arDrawSplitWorld(t)
		if len(world.joined) == 0 {
			t.Fatal("join produced no buckets")
		}
		for _, b := range world.joined {
			if b.RegionID == composerStatus {
				t.Fatalf("join left a standalone status bucket: %+v", b)
			}
		}
		// Every input entry/order id survives in the joined sheet exactly once in multiset terms.
		var inputIDs, joinedIDs []assistantwire.UIPlacementID
		for _, b := range world.splitWire {
			inputIDs = append(inputIDs, arEntryIDs(b)...)
			inputIDs = append(inputIDs, b.Order...)
		}
		for _, b := range world.joined {
			joinedIDs = append(joinedIDs, arEntryIDs(b)...)
			joinedIDs = append(joinedIDs, b.Order...)
		}
		if !arSameMultiset(inputIDs, joinedIDs) {
			t.Fatalf("join id multiset changed\ninput=%v\njoined=%v", inputIDs, joinedIDs)
		}
	})
}

// TestRapidJoinSplitJoinPreservesOrder is the round-trip equivalence: a unified interleaved order survives
// splitComposer -> joinComposer with no loss, displacement or reordering.
func TestRapidJoinSplitJoinPreservesOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		na := rapid.IntRange(1, 6).Draw(t, "actionsN")
		ns := rapid.IntRange(0, 5).Draw(t, "statusN")
		actions := arIDsFromPool(t, "act", na)
		status := arIDsFromPool(t, "sta", ns)
		statusSet := map[assistantwire.UIPlacementID]bool{}
		for _, id := range status {
			statusSet[id] = true
		}

		// A random merge of the two ordered groups is a valid interleaving preserving each group's order.
		order := make([]assistantwire.UIPlacementID, 0, na+ns)
		ai, si := 0, 0
		for ai < na || si < ns {
			if si >= ns || (ai < na && rapid.Bool().Draw(t, "takeAction")) {
				order = append(order, actions[ai])
				ai++
			} else {
				order = append(order, status[si])
				si++
			}
		}
		entries := make([]assistantwire.UIPlacementEntry, 0, na+ns)
		for _, id := range slices.Concat(status, actions) {
			entries = append(entries, assistantwire.UIPlacementEntry{ID: id})
		}
		scope := assistantwire.UIPlacementScope("web:regular")
		unified := []assistantwire.UIPlacementBucket{{
			Scope: scope, RegionID: composerActions, Entries: entries, Order: order,
		}}

		split := splitComposer(nil, unified, statusSet)
		if len(split) == 0 {
			t.Fatal("split produced no stored buckets")
		}
		rejoined := joinComposer(bucketValues(split), split)
		got, ok := arBucketByRegion(rejoined, scope, composerActions)
		if !ok {
			t.Fatalf("rejoined actions bucket missing: %+v", rejoined)
		}
		if !slices.Equal(got.Order, order) {
			t.Fatalf("round trip reordered:\nwant %v\ngot  %v", order, got.Order)
		}
		// Every id remains exactly once in the rejoined entries.
		if !arSameMultiset(arEntryIDs(got), slices.Concat(actions, status)) {
			t.Fatalf("round trip lost entries: %v", arEntryIDs(got))
		}
	})
}

// TestRapidSplitPartitionsStatusAndActions checks the split membership rule directly.
func TestRapidSplitPartitionsStatusAndActions(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		world := arDrawSplitWorld(t)
		// Re-derive a unified joined sheet and split it back against the status set.
		split := splitComposer(world.stored, world.joined, world.statusIDs)
		var splitIDs []assistantwire.UIPlacementID
		for _, item := range split {
			b := item.Value()
			for _, e := range b.Entries {
				splitIDs = append(splitIDs, e.Value().ID)
			}
			splitIDs = append(splitIDs, b.Order...)
		}
		var joinedIDs []assistantwire.UIPlacementID
		for _, b := range world.joined {
			joinedIDs = append(joinedIDs, arEntryIDs(b)...)
			joinedIDs = append(joinedIDs, b.Order...)
		}
		if !arSameMultiset(joinedIDs, splitIDs) {
			t.Fatalf("split lost ids\njoined=%v\nsplit=%v", joinedIDs, splitIDs)
		}
		// Status ids must land in composerStatus buckets, action ids in composerActions buckets.
		for _, item := range split {
			b := item.Value()
			for _, e := range b.Entries {
				id := e.Value().ID
				if b.RegionID == composerStatus && !world.statusIDs[id] {
					t.Fatalf("non-status id %v placed in status bucket", id)
				}
				if b.RegionID == composerActions && world.statusIDs[id] {
					t.Fatalf("status id %v placed in actions bucket", id)
				}
			}
		}
	})
}

// TestRapidMergeComposerConservesAndAdvancesRevision exercises mergeComposer on random unified layouts.
func TestRapidMergeComposerConservesAndAdvancesRevision(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		world := arDrawSplitWorld(t)
		row := storedLayout{
			Owner:     arPreserve(arOwnerRef),
			Revision:  "old-revision",
			Baseline:  world.stored,
			Overrides: nil,
		}
		nextRevision := assistantwire.UIPlacementRevision(rapid.StringMatching(`[a-z0-9-]{1,12}`).Draw(t, "revision"))
		layout := assistantwire.UIPlacementLayout{
			Owner: arOwnerRef, Revision: nextRevision,
			Baseline: world.joined, Overrides: []assistantwire.UIPlacementBucket{},
		}
		merged := row.mergeComposer(layout)
		if merged.Revision != nextRevision {
			t.Fatalf("revision = %v, want %v", merged.Revision, nextRevision)
		}

		var beforeEntries, afterEntries []assistantwire.UIPlacementID
		for _, b := range layout.Baseline {
			beforeEntries = append(beforeEntries, arEntryIDs(b)...)
		}
		for _, item := range merged.Baseline {
			b := item.Value()
			for _, e := range b.Entries {
				afterEntries = append(afterEntries, e.Value().ID)
			}
		}
		if !arSameMultiset(beforeEntries, afterEntries) {
			t.Fatalf("mergeComposer changed entry multiset\nbefore=%v\nafter=%v", beforeEntries, afterEntries)
		}
		// The merged row must encode and join back to every unified entry exactly once.
		wire := merged.wire()
		rejoined := joinComposer(wire.Baseline, merged.Baseline)
		var reEntries []assistantwire.UIPlacementID
		for _, b := range rejoined {
			reEntries = append(reEntries, arEntryIDs(b)...)
		}
		if !arSameMultiset(reEntries, beforeEntries) {
			t.Fatalf("merged row did not rejoin to the same entries\nwant=%v\ngot=%v", beforeEntries, reEntries)
		}
	})
}
