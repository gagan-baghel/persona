package apierr_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestTaskReviewDismissalErrorsLocalized(t *testing.T) {
	for _, lang := range []i18n.Lang{"en", "zh-Hans", "ja"} {
		for _, key := range []string{"assistant-tasks.decision_review_changed", "assistant-tasks.decision_review_fields"} {
			body := apierr.LocalizedBody(409, "", i18n.ErrEnglish(key), lang)
			want := i18n.T(lang, key)
			if got := body["error"]; got != want || want == key {
				t.Fatalf("%s %s: got %v, want %s", lang, key, got, want)
			}
		}
	}
}
