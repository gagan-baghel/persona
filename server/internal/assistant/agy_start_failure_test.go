//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/startfailure"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyCodedStartRefusalsSurfaceLocalizedCardsWithoutAutoRetry(t *testing.T) {
	s, _ := launcherHealthHubOn(t, newStorelessService)
	cases := []struct {
		code            string
		countsAsRefusal bool
	}{
		{proto.CodeAgyPoolFull, true},
		{proto.CodeAgyUpgrading, true},
		{proto.CodeAgyColdStartTimeout, true},
		// A post-dispatch registration timeout is a launcher/runtime failure (health record and launcher switch),
		// not a pre-run request refusal; it still fails the card without auto-retry via the coded-error rule.
		{proto.CodeAgyStartTimeout, false},
		{proto.CodeAgyIncompatible, false},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			err := fmt.Errorf("session.start: %w", &rpc.Error{
				Code:    tc.code,
				Message: "raw runtime diagnostic",
				Data:    json.RawMessage(`{"delivered":"none","retryable":true}`),
			})
			if autoRetryableStart(err) {
				t.Fatalf("%s must fail fast to the user card rather than silently auto-retrying", tc.code)
			}
			if got := models.StartRefused(err); got != tc.countsAsRefusal {
				t.Fatalf("startRefused(%s) = %v, want %v", tc.code, got, tc.countsAsRefusal)
			}
			code, args := models.CodedStartRefusal(err)
			if code != tc.code {
				t.Fatalf("codedStartRefusal(%s) = %q, want %q", tc.code, code, tc.code)
			}
			gotDefault := s.startFailureText(context.Background(), "workstation", "", err)
			if wantDefault := apierr.Sentence(i18n.Default, tc.code, nil); wantDefault == "" || gotDefault != wantDefault {
				t.Fatalf("%s default startFailureText = %q, want %q", tc.code, gotDefault, wantDefault)
			}
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				text := startfailure.Text(lang, "workstation", proto.Session{
					StartError:     err.Error(),
					StartErrorCode: code,
					StartErrorArgs: args,
				})
				want := apierr.Sentence(lang, tc.code, nil)
				if want == "" || text != want {
					t.Fatalf("%s (%s): startfailure.Text = %q, want %q", tc.code, lang, text, want)
				}
				if strings.Contains(text, "context deadline exceeded") || strings.Contains(text, "raw runtime diagnostic") {
					t.Fatalf("%s (%s): leaked raw transport text in failure card: %q", tc.code, lang, text)
				}
			}
		})
	}
}
