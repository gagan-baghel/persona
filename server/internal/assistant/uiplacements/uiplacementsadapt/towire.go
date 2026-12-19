package uiplacementsadapt

import (
	"github.com/nwverse/persona/server/internal/assistant/uiplacements"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

type layoutWire struct {
	value assistantwire.UIPlacementLayout
}

func (v *layoutWire) VisitLayout(_ uiplacements.Owner, rev uiplacements.Revision, baseline, overrides uiplacements.Sheet) {
	v.value.Revision = assistantwire.UIPlacementRevision(rev.Wire())
	v.value.Baseline = sheetToWire(baseline)
	v.value.Overrides = sheetToWire(overrides)
}

type sheetWire struct {
	buckets []assistantwire.UIPlacementBucket
}

func sheetToWire(sheet uiplacements.Sheet) []assistantwire.UIPlacementBucket {
	v := sheetWire{buckets: []assistantwire.UIPlacementBucket{}}
	sheet.Accept(&v)
	return v.buckets
}

func (v *sheetWire) VisitBucket(bucket uiplacements.Bucket) {
	b := bucketWire{}
	bucket.Accept(&b)
	v.buckets = append(v.buckets, b.value)
}

type bucketWire struct {
	value assistantwire.UIPlacementBucket
}

func (v *bucketWire) VisitLocation(scope uiplacements.Scope, key uiplacements.Key) {
	v.value.Scope = assistantwire.UIPlacementScope(scope.Wire())
	v.value.RegionID = assistantwire.UIPlacementRegionID(key.Wire())
}

func (v *bucketWire) VisitStyle(limit opt.Option[uiplacements.Limit], variant opt.Option[uiplacements.Label]) {
	limit.Match(func(value uiplacements.Limit) { n := value.Wire(); v.value.Limit = &n }, func() {})
	variant.Match(func(value uiplacements.Label) { v.value.Variant = assistantwire.UIPlacementVariantID(value.Wire()) }, func() {})
}

func (visitor *bucketWire) VisitIndent(heading opt.Option[uiplacements.HeadingUnits], row opt.Option[uiplacements.RowUnits], anchor uiplacements.IndentAnchor) {
	indent := &assistantwire.UIPlacementIndent{Anchor: assistantwire.UIPlacementIndentAnchor(anchor.Wire())}
	heading.Match(func(value uiplacements.HeadingUnits) { indent.HeadingUnits = new(value.Wire()) }, func() {})
	row.Match(func(value uiplacements.RowUnits) { indent.RowUnits = new(value.Wire()) }, func() {})
	visitor.value.Indent = indent
}

func (v *bucketWire) VisitEntry(entry uiplacements.Entry) {
	e := entryWire{}
	entry.Accept(&e)
	v.value.Entries = append(v.value.Entries, e.value)
}

func (v *bucketWire) VisitOrder(key uiplacements.Key) {
	v.value.Order = append(v.value.Order, assistantwire.UIPlacementID(key.Wire()))
}

type entryWire struct {
	value assistantwire.UIPlacementEntry
}

func (v *entryWire) VisitEntry(key uiplacements.Key, binding opt.Option[uiplacements.Binding]) {
	v.value.ID = assistantwire.UIPlacementID(key.Wire())
	binding.Match(func(value uiplacements.Binding) {
		b := bindingWire{value: assistantwire.UIPlacementBinding{Hosts: []string{}}}
		value.Accept(&b)
		v.value.Binding = &b.value
	}, func() {})
}

func (v *entryWire) VisitPresentation(visibility opt.Option[uiplacements.Visibility], slot opt.Option[uiplacements.Slot], variant opt.Option[uiplacements.EntryVariant]) {
	visibility.Match(func(value uiplacements.Visibility) {
		v.value.Visibility = assistantwire.UIPlacementVisibility(value.Wire())
	}, func() {})
	slot.Match(func(value uiplacements.Slot) { v.value.Slot = assistantwire.UIPlacementSlotID(value.Wire()) }, func() {})
	variant.Match(func(value uiplacements.EntryVariant) {
		v.value.Variant = assistantwire.UIPlacementEntryVariantID(value.Wire())
	}, func() {})
}

type bindingWire struct {
	value assistantwire.UIPlacementBinding
}

func (v *bindingWire) VisitGroup(group uiplacements.Label) { v.value.Group = group.Wire() }
func (v *bindingWire) VisitHost(host uiplacements.Label) {
	v.value.Hosts = append(v.value.Hosts, host.Wire())
}
