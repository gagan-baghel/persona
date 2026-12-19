package sessionreview

import "context"

// The independent session review's test hooks (#7891): what only the root's integration tests take of it, because
// those tests still run it through the whole Service (the fleet's fake hub, the cards, the HTTP routes). Each goes when
// the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root package").
// The component's own code keeps its unexported names; a hook production code could name by accident can never be
// deleted.

// The book's setting, the prefix of a review's id, the send answer, the delivery mark and the two states a card's
// answer leaves, as the root's tests name them.
const (
	BookSettingKey       = sessionReviewSetting
	ReviewIDPrefix       = sessionReviewIDPrefix
	ReviewAnswerSend     = sessionReviewAnswerSend
	ReviewDeliverySent   = sessionReviewDeliverySent
	ReviewStateSent      = sessionReviewSent
	ReviewStateDismissed = sessionReviewDismissed
)

// ErrBookConflict is what a write that lost to another manager's returns.
var ErrBookConflict = errSessionReviewConflict

// BookDocument is the book as the store keeps it.
type BookDocument = sessionReviewDocument

// ForgetLoadedForTest forgets what the book read, as a restart does: the next read loads it from the store again.
func (s *Component) ForgetLoadedForTest() {
	b := &s.sessionReviews
	b.mu.Lock()
	b.loaded = false
	b.mu.Unlock()
}

// TakingCountForTest is how many runs a turn end is finishing now.
func (s *Component) TakingCountForTest() int {
	b := &s.sessionReviews
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.taking)
}

// AddForTest writes review e into the book, as a start does.
func (s *Component) AddForTest(ctx context.Context, e Review) error {
	return s.changeSessionReviews(ctx, func(doc *sessionReviewDocument) error {
		doc.Reviews = append(doc.Reviews, e)
		return nil
	})
}

// FailForTest ends running review run as failed for why.
func (s *Component) FailForTest(ctx context.Context, run Review, why string) {
	s.failSessionReview(ctx, run, why)
}

// FinishForTest ends running review run with the reviewer's reply.
func (s *Component) FinishForTest(ctx context.Context, run Review, reply string) {
	s.finishSessionReview(ctx, run, reply)
}

// FinishAnswerForTest records the owner's answer action to pending review e's card.
func (s *Component) FinishAnswerForTest(ctx context.Context, e Review, action string) error {
	return s.finishSessionReviewAnswer(ctx, e, action)
}

// ByIDForTest is review id among reviews.
func ByIDForTest(reviews []Review, id string) (Review, bool) {
	return sessionReviewByID(reviews, id)
}

// RunningOnForTest is the review running on machine's session sid among reviews.
func RunningOnForTest(reviews []Review, machine, sid string) (Review, bool) {
	return sessionReviewRunningOn(reviews, machine, sid)
}
