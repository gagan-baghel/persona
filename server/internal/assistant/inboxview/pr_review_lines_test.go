package inboxview

import "testing"

func TestCommentedReviewFailureReportsAreActionable(t *testing.T) {
	for _, body := range []string{
		"CI failed",
		"All CI checks are failing.",
		"Tests: ❌ failed",
		"Build is red!",
		"Lint: failure",
		"Coverage failed",
		"Coverage report: failure",
		"Verification completed.\nCI failed",
		"Automated independent semantic review found no blocking defects.\nLocal checks completed:\n- `CI failed`",
	} {
		if CommentedReviewLooksInformational(body) {
			t.Errorf("failure report was treated as informational: %q", body)
		}
	}
	for _, body := range []string{"CI passed", "All tests are green", "Coverage: 98.5%", "LGTM"} {
		if !CommentedReviewLooksInformational(body) {
			t.Errorf("routine status was treated as actionable: %q", body)
		}
	}
}

func TestReviewNoWakeReMatchesOptOut(t *testing.T) {
	if !ReviewNoWakeRe.MatchString("Please rerun. <!-- \n\t PeRsOnA : NO-WAKE \t-->") {
		t.Fatal("expected a case/whitespace-tolerant no-wake marker to match")
	}
	if ReviewNoWakeRe.MatchString("please keep watching") {
		t.Fatal("ordinary text must not match the no-wake marker")
	}
}
