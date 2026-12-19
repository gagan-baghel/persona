package webpublishadapt_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestWebPublishVisibleWriteObservation(t *testing.T) {
	hub := newFakeHubClient()
	hub.submitRes = assistantwire.ArtifactDraftSubmitResult{
		Status:     assistantwire.ArtifactSubmitAutoUpdated,
		ArtifactID: "art_live_1",
		Revision:   2,
		URL:        "https://pages.example.com/p/live1/",
	}
	hub.unpublishRes = assistantwire.ArtifactUnpublishResult{
		ArtifactID:  "art_live_1",
		Unpublished: true,
	}
	host := newFakeHost(hub)
	p := webpublishadapt.NewPort(host)

	var mu sync.Mutex
	var logs []string
	p.SetObserveLogf(func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	})
	caller := assistantwire.WebPublishCaller{MachineID: "m1", SessionID: "c1"}

	// 1. Real unredacted web_publish HTML with split-tag entity ID triggers anonymous observation log.
	res, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{
		Title:   "Weekly Status",
		Summary: "Service summary",
		HTML:    "<html><body><section><p>Cluster <b>501</b>410382 healthy</p></section></body></html>",
		Note:    "Linked MR !258",
	})
	if err != nil {
		t.Fatalf("publish Execute: %v", err)
	}
	if res.Status != assistantwire.WebPublishOutcomeAutoUpdated {
		t.Fatalf("unexpected publish status: %+v", res)
	}

	// 2. Clean HTML publish emits zero observation logs.
	if _, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{
		Action: assistantwire.WebPublishActionPublish,
		Title:  "Clean Status",
		HTML:   "<html><body><p>Everything looks good.</p></body></html>",
	}); err != nil {
		t.Fatalf("clean publish Execute: %v", err)
	}

	// 3. Non-publish sub-actions (list, unpublish with dirty note) must NOT trigger visible-write observation.
	if _, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{
		Action: assistantwire.WebPublishActionList,
		Note:   "Cluster 501410382",
	}); err != nil {
		t.Fatalf("list Execute: %v", err)
	}
	if _, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{
		Action:           assistantwire.WebPublishActionUnpublish,
		TargetArtifactID: "art_live_1",
		Note:             "Cluster 501410382",
	}); err != nil {
		t.Fatalf("unpublish Execute: %v", err)
	}

	// 4. Declined publish must NOT trigger observation log.
	hub.submitRes = assistantwire.ArtifactDraftSubmitResult{
		Status:        assistantwire.ArtifactSubmitPendingConfirmation,
		DraftID:       "drf_dec_obs",
		Revision:      1,
		ContentSHA256: "sha_dec",
		PreviewURL:    "https://pages.example.com/p/prevdec/",
	}
	host.askFn = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
		p.OnDraftSettled(assistantwire.ArtifactDraftSettledEvent{
			DraftID:       "drf_dec_obs",
			InteractionID: wireids.InteractionID(ix.ID),
			Status:        assistantwire.ArtifactDraftDeclined,
		})
		return proto.Resolution{Cancel: true}, nil
	}
	decRes, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{
		Title: "Declined",
		HTML:  "<html><body><p>Cluster <b>501</b>410382</p></body></html>",
	})
	if err != nil || decRes.Status != assistantwire.WebPublishOutcomeDeclined {
		t.Fatalf("declined publish: res=%+v err=%v", decRes, err)
	}

	mu.Lock()
	gotLogs := append([]string(nil), logs...)
	mu.Unlock()
	if len(gotLogs) != 1 {
		t.Fatalf("expected exactly 1 observation log (successful dirty publish only), got %d:\n%s", len(gotLogs), strings.Join(gotLogs, "\n"))
	}
	if !strings.Contains(gotLogs[0], "surface=web_publish") ||
		!strings.Contains(gotLogs[0], "BARE_LABELED_ENTITY_ID:1") ||
		!strings.Contains(gotLogs[0], "BARE_MR_REF:1") {
		t.Fatalf("unexpected web_publish observation log: %s", gotLogs[0])
	}
	for _, forbidden := range []string{"501410382", "!258", "Weekly Status", "Service summary", "Cluster"} {
		if strings.Contains(gotLogs[0], forbidden) {
			t.Fatalf("web_publish log leaked raw prose/ID %q: %s", forbidden, gotLogs[0])
		}
	}
}
