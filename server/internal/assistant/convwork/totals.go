package convwork

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Count is one bucket's number of units. The zero Count is zero, a real count; only Add moves it to the next value.
type Count struct{ count int }

// Wire is the number for the wire adapter. It returns the field itself, as the domain rules require of a Wire method.
func (c Count) Wire() int { return c.count }

// next is c plus one.
func (c Count) next() Count { return Count{count: c.count + 1} }

// Totals is the conversation's four counts. The zero Totals is a valid summary with no child work.
type Totals struct {
	running    Count
	needsYou   Count
	failed     Count
	doneRecent Count
}

// Add returns the totals with one unit in b's bucket. The zero Bucket is a defect.
func (t Totals) Add(b Bucket) Totals {
	switch b.bucket {
	case bucketRunning:
		t.running = t.running.next()
	case bucketNeedsYou:
		t.needsYou = t.needsYou.next()
	case bucketFailed:
		t.failed = t.failed.next()
	case bucketDoneRecent:
		t.doneRecent = t.doneRecent.next()
	default:
		defect.Raise("convwork.Totals.Add", "the zero Bucket")
	}
	return t
}

// TotalsVisitor receives each count through its own typed value.
type TotalsVisitor interface {
	VisitRunning(Count)
	VisitNeedsYou(Count)
	VisitFailed(Count)
	VisitDoneRecent(Count)
}

// Accept tells v all four counts.
func (t Totals) Accept(v TotalsVisitor) {
	v.VisitRunning(t.running)
	v.VisitNeedsYou(t.needsYou)
	v.VisitFailed(t.failed)
	v.VisitDoneRecent(t.doneRecent)
}
