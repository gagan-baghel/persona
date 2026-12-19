package convwork

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Bucket is the one total a unit of conversation work enters. The zero Bucket is no bucket; only its constructors
// make one, and Add raises a defect on it.
type Bucket struct{ bucket uint8 }

const (
	bucketRunning uint8 = iota + 1
	bucketNeedsYou
	bucketFailed
	bucketDoneRecent
)

// BucketRunning is work currently running or starting.
func BucketRunning() Bucket { return Bucket{bucket: bucketRunning} }

// BucketNeedsYou is work stopped on something only the owner can answer or approve.
func BucketNeedsYou() Bucket { return Bucket{bucket: bucketNeedsYou} }

// BucketFailed is work that failed and has not been retried or dismissed.
func BucketFailed() Bucket { return Bucket{bucket: bucketFailed} }

// BucketDoneRecent is work that finished within the last 24 hours.
func BucketDoneRecent() Bucket { return Bucket{bucket: bucketDoneRecent} }

// BucketVisitor is told which bucket a unit enters.
type BucketVisitor interface {
	VisitRunning()
	VisitNeedsYou()
	VisitFailed()
	VisitDoneRecent()
}

// Accept tells v which bucket b is; the zero Bucket is a defect.
func (b Bucket) Accept(v BucketVisitor) {
	switch b.bucket {
	case bucketRunning:
		v.VisitRunning()
	case bucketNeedsYou:
		v.VisitNeedsYou()
	case bucketFailed:
		v.VisitFailed()
	case bucketDoneRecent:
		v.VisitDoneRecent()
	default:
		defect.Raise("convwork.Bucket.Accept", "the zero Bucket")
	}
}
