package exttest_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestReviewFromSDK(t *testing.T) {
	manifest := []byte(strings.Replace(string(connectorManifest), `"kb.read"`, `"review.run"`, 1))
	for _, grant := range []wire.Permissions{{Hub: []string{"review.run"}}, {HubAPI: true}, {Hub: []string{"models"}}} {
		chat := &exampleChat{}
		host := exttest.StartWith(t, manifest, exttest.Serve(t, chat.program()), func(init *wire.InitializeParams) { init.Granted = grant })
		request := wire.ReviewRunParams{Ticket: "0123456789abcdef0123456789abcdef", Instructions: "Identify risks", MaxOutputTokens: 1024}
		host.Answer("review.run", func(raw json.RawMessage) (any, error) {
			var got wire.ReviewRunParams
			if json.Unmarshal(raw, &got) != nil || got != request {
				t.Errorf("unexpected request: %s", raw)
			}
			return wire.ReviewRunResult{Snapshot: wire.ReviewSnapshot{Kind: wire.ReviewSourceKindPlan, ContentHash: "sha256:" + strings.Repeat("a", 64), Files: []wire.ReviewFileReceipt{}},
				Text: "Check rollback", Provider: "example", Model: "review", Used: 1, Limit: 10, ResetsAt: time.Now().UTC()}, nil
		})
		result, err := chat.hub.RunReview(t.Context(), request)
		if len(grant.Hub) == 1 && grant.Hub[0] == "review.run" {
			if err != nil || result.Text != "Check rollback" || result.Used != 1 || !result.Snapshot.Kind.Valid() {
				t.Fatalf("review: %+v, %v", result, err)
			}
		} else if failure := new(ext.Error); !errors.As(err, &failure) || failure.Code != wire.ErrorCodePermissionDenied {
			t.Fatalf("grant %+v: %+v, %v", grant, result, err)
		}
	}
}
