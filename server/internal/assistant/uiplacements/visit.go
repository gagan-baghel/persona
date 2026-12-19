package uiplacements

import (
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// LayoutVisitor receives the four parts of a canonical layout.
type LayoutVisitor interface {
	VisitLayout(Owner, Revision, Sheet, Sheet)
}

// Accept visits the layout.
func (l Layout) Accept(v LayoutVisitor) {
	l.known()
	v.VisitLayout(l.owner, l.revision, l.baseline, l.overrides)
}

// SheetVisitor receives buckets in their stored order.
type SheetVisitor interface{ VisitBucket(Bucket) }

// Accept visits every bucket.
func (s Sheet) Accept(v SheetVisitor) {
	for _, bucket := range s.sheet {
		v.VisitBucket(bucket)
	}
}

// BucketVisitor receives the address, style and ordered records of one bucket.
type BucketVisitor interface {
	VisitLocation(Scope, Key)
	VisitStyle(opt.Option[Limit], opt.Option[Label])
	VisitIndent(opt.Option[HeadingUnits], opt.Option[RowUnits], IndentAnchor)
	VisitEntry(Entry)
	VisitOrder(Key)
}

// Accept visits the bucket's parts.
func (b Bucket) Accept(v BucketVisitor) {
	b.location.key.known()
	v.VisitLocation(b.location.scope, b.location.key)
	v.VisitStyle(b.style.limit, b.style.variant)
	if indent := b.style.indent; indent != (Indent{}) {
		v.VisitIndent(indent.heading, indent.row, indent.anchor)
	}
	for _, entry := range b.entries {
		v.VisitEntry(entry)
	}
	for _, id := range b.order {
		v.VisitOrder(id)
	}
}

// EntryVisitor receives one entry and its supplied leaves.
type EntryVisitor interface {
	VisitEntry(Key, opt.Option[Binding])
	VisitPresentation(opt.Option[Visibility], opt.Option[Slot], opt.Option[EntryVariant])
}

// Accept visits the entry.
func (e Entry) Accept(v EntryVisitor) {
	e.key.known()
	v.VisitEntry(e.key, e.binding)
	v.VisitPresentation(e.presentation.visibility, e.presentation.slot, e.presentation.variant)
}

// BindingVisitor receives the accepted group and its host applicability.
type BindingVisitor interface {
	VisitGroup(Label)
	VisitHost(Label)
}

// Accept visits the binding.
func (b Binding) Accept(v BindingVisitor) {
	v.VisitGroup(b.group)
	for _, host := range b.hosts {
		v.VisitHost(host)
	}
}

func bindingOf(value opt.Option[Binding]) Binding {
	var binding Binding
	value.Match(func(v Binding) { binding = v }, func() {})
	return binding
}

func labelOf(value opt.Option[Label]) Label {
	var label Label
	value.Match(func(v Label) { label = v }, func() {})
	return label
}

func visibilityOf(value opt.Option[Visibility]) Visibility {
	var status Visibility
	value.Match(func(v Visibility) { status = v }, func() {})
	return status
}
