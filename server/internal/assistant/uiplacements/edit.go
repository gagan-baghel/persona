package uiplacements

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Target selects a region or one entry inside it. The zero Target is no location.
type Target struct {
	location Location
	key      opt.Option[Key]
}

// NewTarget addresses a leaf within one owner, with an entry ID for entry leaves.
func NewTarget(location Location, id opt.Option[Key]) Target {
	location.key.known()
	id.Match(Key.known, func() {})
	return Target{location: location, key: id}
}

func (t Target) entryID() Key {
	var id Key
	t.key.Match(func(value Key) { id = value }, func() {
		defect.Raise("uiplacements.Target", "a region target has no entry ID")
	})
	return id
}

// Leaf names one edit or confirmation. The zero Leaf is unspecified.
type Leaf struct{ leaf string }

// ParseLeaf reads a leaf selector. The decider rejects unsupported leaves.
func ParseLeaf(raw string) Leaf { return Leaf{leaf: raw} }

// Confirmation selects one leaf of the previewed recommendation. The zero Confirmation is no target.
type Confirmation struct {
	target Target
	leaf   Leaf
}

// NewConfirmation pairs the target and confirmed leaf.
func NewConfirmation(target Target, leaf Leaf) Confirmation {
	return Confirmation{target: target, leaf: leaf}
}

// Command is one named edit. The zero Command is nil, an unrecognized operation that rejects the batch.
type Command interface {
	edit(*Layout, Recommendation) Fail
}

type setPresentation struct {
	target Target
	value  EntryPresentation
}

type moveBefore struct {
	target Target
	before Key
}

type setLimit struct {
	target Target
	limit  Limit
}

type setVariant struct {
	target  Target
	variant Label
}

type setIndent struct {
	target Target
	indent Indent
}

type clearOverride struct{ confirmation Confirmation }

type adoption struct {
	revision      Revision
	digest        Digest
	confirmations []Confirmation
}

// NewSetVisibility changes the visibility of an accepted entry.
func NewSetVisibility(target Target, value Visibility) Command {
	return setPresentation{target, EntryPresentation{visibility: opt.Some(value)}}
}

// NewSetSlot changes only an accepted entry's position within its region.
func NewSetSlot(target Target, value Slot) Command {
	return setPresentation{target, EntryPresentation{slot: opt.Some(value)}}
}

// NewSetEntryVariant changes only an accepted entry's presentation variant.
func NewSetEntryVariant(target Target, value EntryVariant) Command {
	return setPresentation{target, EntryPresentation{variant: opt.Some(value)}}
}

// NewMoveBefore moves an accepted entry before an anchor in its region.
func NewMoveBefore(target Target, before Key) Command { return moveBefore{target, before} }

// NewSetLimit changes a region's pinned-entry limit.
func NewSetLimit(target Target, value Limit) Command { return setLimit{target, value} }

// NewSetVariant changes a region's native variant.
func NewSetVariant(target Target, value Label) Command { return setVariant{target, value} }

// NewSetIndent changes only the supplied fields of a region's indentation.
func NewSetIndent(target Target, value Indent) Command { return setIndent{target, value} }

// NewClearOverride removes a recognized leaf from the addressed override layer.
func NewClearOverride(confirmation Confirmation) Command { return clearOverride{confirmation} }

// NewAdoption adopts the selected recommendation leaves under both preview preconditions.
func NewAdoption(revision Revision, digest Digest, confirmed []Confirmation) Command {
	return adoption{revision, digest, slices.Clone(confirmed)}
}

// Batch is an ordered list of edits under one owner and base revision. The zero Batch is unset.
type Batch struct {
	owner    Owner
	revision Revision
	commands []Command
}

// NewBatch binds the commands to the layout the writer saw.
func NewBatch(owner Owner, revision Revision, commands []Command) Batch {
	return Batch{owner, revision, slices.Clone(commands)}
}

// Decide validates and applies a batch entirely in memory. The caller supplies a fresh revision and persists the result
// inside the same transaction in which it read the current layout.
func Decide(current Layout, recommendation Recommendation, batch Batch, fresh Revision) (out outcome.Of[Layout, Fail]) {
	current.known()
	recommendation.known()
	if batch.owner != current.owner {
		return out.Err(denied("owner_mismatch"))
	}
	if batch.revision != current.revision {
		return out.Err(reread("revision_conflict"))
	}
	if len(batch.commands) == 0 {
		return out.Err(bad("operations"))
	}
	next := current
	for _, command := range batch.commands {
		if command == nil {
			return out.Err(denied("unknown_operation"))
		}
		if failure := command.edit(&next, recommendation); failure != nil {
			return out.Err(failure)
		}
	}
	if fresh == (Revision{}) || fresh == current.revision {
		defect.Raise("uiplacements.Decide", "a successful batch needs a fresh revision")
	}
	next.revision = fresh
	return out.Ok(next)
}

func (t Target) active(r Recommendation) Bucket {
	return combine(t.location, r.baseline.layers(t.location))
}

func (t Target) knownRegion(r Recommendation) bool {
	return t.location.scope.editable() && r.baseline.defines(t.location)
}

func (scope Scope) allowsHost(host Label) bool {
	separator := strings.IndexByte(scope.scope, ':')
	return host != (Label{}) && (separator < 0 || host.label == scope.scope[:separator])
}

func (scope Scope) allowsBinding(binding opt.Option[Binding]) bool {
	return slices.ContainsFunc(bindingOf(binding).hosts, scope.allowsHost)
}

func (scope Scope) accepted(id Key, present, active Bucket) bool {
	available := bindingOf(active.entry(id).binding).hosts
	return slices.ContainsFunc(bindingOf(present.entry(id).binding).hosts, func(host Label) bool {
		return scope.allowsHost(host) && slices.Contains(available, host)
	})
}

func (t Target) accepted(layout Layout, rec Recommendation) bool {
	return !t.key.IsNone() && t.location.scope.accepted(t.entryID(), layout.effective(t.location), t.active(rec))
}

func (c setPresentation) edit(l *Layout, r Recommendation) Fail {
	t := c.target
	if !t.accepted(*l, r) || !r.choicesFor(t).allows(c.value) {
		if !c.value.slot.IsNone() {
			return bad("slot")
		}
		if !c.value.variant.IsNone() {
			return bad("entryVariant")
		}
		return bad("visibility")
	}
	bucket := l.overrides.at(t.location)
	entry := bucket.entry(t.entryID())
	entry.presentation = entry.presentation.overlay(c.value)
	l.overrides = withBucket(l.overrides, withEntry(bucket, entry))
	return nil
}

func (c moveBefore) edit(l *Layout, r Recommendation) Fail {
	t := c.target
	if !t.knownRegion(r) || t.key.IsNone() || c.before == t.entryID() {
		return bad("order")
	}
	present, active := l.effective(t.location), t.active(r)
	scope := t.location.scope
	if !scope.accepted(t.entryID(), present, active) {
		return bad("order")
	}
	if c.before == (Key{}) || !scope.accepted(c.before, present, active) {
		return reread("anchor_unavailable")
	}
	bucket := l.overrides.at(t.location)
	bucket.order = move(entryOrder(present), t.entryID(), c.before, false)
	l.overrides = withBucket(l.overrides, bucket)
	return nil
}

func (c setLimit) edit(l *Layout, r Recommendation) Fail {
	if !c.target.knownRegion(r) || !c.target.key.IsNone() {
		return bad("limit")
	}
	bucket := l.overrides.at(c.target.location)
	bucket.style.limit = opt.Some(c.limit)
	l.overrides = withBucket(l.overrides, bucket)
	return nil
}

func (c setVariant) edit(l *Layout, r Recommendation) Fail {
	if !c.target.knownRegion(r) || !c.target.key.IsNone() ||
		c.variant == (Label{}) || !r.allowsVariant(c.target.location, c.variant) {
		return bad("variant")
	}
	bucket := l.overrides.at(c.target.location)
	bucket.style.variant = opt.Some(c.variant)
	l.overrides = withBucket(l.overrides, bucket)
	return nil
}

func (command setIndent) edit(layout *Layout, rec Recommendation) Fail {
	target := command.target
	choice, offered := rec.choices.indents[target.location]
	if !offered || !target.key.IsNone() || !target.knownRegion(rec) || !choice.allows(command.indent) {
		return bad("indent")
	}
	bucket := layout.overrides.at(target.location)
	bucket.style.indent = bucket.style.indent.overlay(command.indent)
	layout.overrides = withBucket(layout.overrides, bucket)
	return nil
}

func (c clearOverride) edit(l *Layout, r Recommendation) Fail {
	confirmation := c.confirmation
	if confirmation.leaf.leaf == "binding" || !confirmation.valid(*l, r) {
		return bad("override")
	}
	return clearLeaf(l, r, confirmation)
}

func (c Confirmation) valid(layout Layout, r Recommendation) bool {
	t := c.target
	if !t.knownRegion(r) {
		return false
	}
	switch c.leaf.leaf {
	case "binding", "order":
		return !t.key.IsNone() && !t.active(r).entry(t.entryID()).binding.IsNone()
	case "visibility":
		return t.accepted(layout, r)
	case "slot":
		return t.accepted(layout, r) && len(r.choicesFor(t).slots) != 0
	case "entry_variant":
		return t.accepted(layout, r) && len(r.choicesFor(t).variants) != 0
	case "limit", "variant":
		return t.key.IsNone()
	case "indent":
		_, offered := r.choices.indents[t.location]
		return t.key.IsNone() && offered
	}
	return false
}

func (leaf Leaf) copyPresentation(from, to EntryPresentation) EntryPresentation {
	switch leaf.leaf {
	case "visibility":
		to.visibility = from.visibility
	case "slot":
		to.slot = from.slot
	case "entry_variant":
		to.variant = from.variant
	}
	return to
}

func clearLeaf(l *Layout, r Recommendation, c Confirmation) Fail {
	bucket := l.overrides.at(c.target.location)
	switch c.leaf.leaf {
	case "visibility", "slot", "entry_variant":
		entry := bucket.entry(c.target.entryID())
		selected := c.leaf.copyPresentation(entry.presentation, EntryPresentation{})
		if selected == (EntryPresentation{}) {
			return nil
		}
		choices := r.choicesFor(c.target)
		if c.leaf.leaf == "visibility" {
			if !visibilityOf(selected.visibility).editable() {
				return bad("visibility")
			}
		} else if !choices.allows(selected) {
			return bad("override")
		}
		entry.presentation = c.leaf.copyPresentation(EntryPresentation{}, entry.presentation)
		if !choices.target.key.IsNone() && entry.binding.IsNone() && entry.presentation == (EntryPresentation{}) {
			bucket.entries = slices.DeleteFunc(slices.Clone(bucket.entries), func(old Entry) bool { return old.key == entry.key })
		} else {
			bucket = withEntry(bucket, entry)
		}
	case "order":
		id := c.target.entryID()
		if !slices.Contains(bucket.order, id) {
			return nil
		}
		bucket.order = slices.DeleteFunc(slices.Clone(bucket.order), func(key Key) bool { return key == id })
	case "limit":
		if bucket.style.limit.IsNone() {
			return nil
		}
		bucket.style.limit = opt.None[Limit]()
	case "indent":
		if bucket.style.indent == (Indent{}) {
			return nil
		}
		bucket.style.indent = Indent{}
	case "variant":
		if bucket.style.variant.IsNone() {
			return nil
		}
		if !r.allowsVariant(c.target.location, labelOf(bucket.style.variant)) {
			return bad("variant")
		}
		bucket.style.variant = opt.None[Label]()
	}
	l.overrides = withBucket(l.overrides, bucket)
	return nil
}

func (c adoption) edit(l *Layout, r Recommendation) Fail {
	if c.revision != l.revision {
		return reread("revision_conflict")
	}
	if c.digest != r.digest {
		return reread("recommendation_conflict")
	}
	if len(c.confirmations) == 0 {
		return bad("confirmation")
	}
	for _, confirmation := range c.confirmations {
		if !confirmation.valid(*l, r) {
			return bad("confirmation")
		}
		if failure := adoptLeaf(l, r, confirmation); failure != nil {
			return failure
		}
	}
	return nil
}

func adoptLeaf(l *Layout, r Recommendation, c Confirmation) Fail {
	t := c.target
	recommended := t.active(r)
	if !t.key.IsNone() && !t.location.scope.allowsBinding(recommended.entry(t.entryID()).binding) {
		return bad("confirmation")
	}
	bucket := l.baseline.at(t.location)
	before := combine(t.location, l.baseline.layers(t.location))
	switch c.leaf.leaf {
	case "binding":
		id := t.entryID()
		entry := bucket.entry(id)
		source := recommended.entry(id)
		entry.binding = source.binding
		if before.entry(id).presentation.visibility.IsNone() {
			if !source.presentation.visibility.IsNone() && !r.choicesFor(t).allowsVisibility(visibilityOf(source.presentation.visibility)) {
				return bad("visibility")
			}
			entry.presentation.visibility = source.presentation.visibility
		}
		bucket = withEntry(bucket, entry)
	case "visibility", "slot", "entry_variant":
		id := t.entryID()
		selected := c.leaf.copyPresentation(recommended.entry(id).presentation, EntryPresentation{})
		if !r.choicesFor(t).allows(selected) {
			return bad("confirmation")
		}
		entry := bucket.entry(id)
		entry.presentation = entry.presentation.overlay(selected)
		bucket = withEntry(bucket, entry)
	case "order":
		id := t.entryID()
		if !t.location.scope.accepted(id, before, recommended) {
			return bad("order")
		}
		bucket.order = recommendedOrder(before, recommended, id)
	case "limit":
		if recommended.style.limit.IsNone() {
			return bad("limit")
		}
		bucket.style.limit = recommended.style.limit
	case "indent":
		choice := r.choices.indents[t.location]
		bucket.style.indent = choice.defaults.overlay(recommended.style.indent)
		if !choice.allows(bucket.style.indent) {
			return bad("indent")
		}
	case "variant":
		if recommended.style.variant.IsNone() {
			return bad("variant")
		}
		bucket.style.variant = recommended.style.variant
	}
	if c.leaf.leaf != "binding" {
		if failure := clearLeaf(l, r, c); failure != nil {
			return failure
		}
	}
	l.baseline = withBucket(l.baseline, bucket)
	return nil
}

func entryOrder(bucket Bucket) []Key {
	ids := make([]Key, 0, len(bucket.entries))
	for _, entry := range bucket.entries {
		ids = append(ids, entry.key)
	}
	return ids
}

func recommendedOrder(before, recommended Bucket, id Key) []Key {
	ids := entryOrder(before)
	at := slices.IndexFunc(recommended.entries, func(entry Entry) bool { return entry.key == id })
	for _, entry := range recommended.entries[at+1:] {
		if slices.Contains(ids, entry.key) {
			return move(ids, id, entry.key, false)
		}
	}
	for i := at - 1; i >= 0; i-- {
		anchor := recommended.entries[i].key
		if slices.Contains(ids, anchor) {
			return move(ids, id, anchor, true)
		}
	}
	return ids
}

// Move exactly one ID. All other IDs keep their relative order.
func move(ids []Key, id, anchor Key, after bool) []Key {
	from := slices.Index(ids, id)
	ids = slices.Delete(ids, from, from+1)
	to := slices.Index(ids, anchor)
	if after {
		to++
	}
	return slices.Insert(ids, to, id)
}
