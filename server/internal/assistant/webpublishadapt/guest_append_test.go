package webpublishadapt_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/cardpolicy"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The guest-append scope from the assistant's side (#27556).

func (f *fakeHubClient) ArtifactsGuestAppendSet(_ context.Context, p assistantwire.ArtifactGuestAppendSetParams) (assistantwire.ArtifactGuestAppendSetResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.order = append(f.order, "guest_append")
	f.lastGuest = p
	if f.guestErr != nil {
		return assistantwire.ArtifactGuestAppendSetResult{}, f.guestErr
	}
	return f.guestRes, nil
}

var guestLimits = assistantwire.ArtifactGuestAppendLimits{MaxValueBytes: 4096, MaxEntries: 1000, MaxBytes: 1 << 20}

func TestPortGuestAppendSwitch(t *testing.T) {
	caller := assistantwire.WebPublishCaller{MachineID: "m1", SessionID: "c1"}
	req := func(sw assistantwire.WebPublishSwitch) assistantwire.WebPublishRequest {
		return assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionGuestAppend, TargetArtifactID: "art_g", GuestAppend: sw}
	}

	t.Run("turning off applies at once", func(t *testing.T) {
		hub := newFakeHubClient()
		hub.guestRes = assistantwire.ArtifactGuestAppendSetResult{Status: assistantwire.ArtifactStateStatusApplied, ArtifactID: "art_g", Limits: guestLimits}
		host := newFakeHost(hub)
		res, err := webpublishadapt.NewPort(host).Execute(context.Background(), caller, req(assistantwire.WebPublishSwitchOff))
		if err != nil || res.Status != assistantwire.WebPublishOutcomeGuestAppendOff || res.GuestLimits == nil || res.GuestLimits.MaxEntries != 1000 {
			t.Fatalf("off = %+v %v", res, err)
		}
		if hub.lastGuest.Enabled || hub.lastGuest.ArtifactID != "art_g" || !hub.lastGuest.Interactive || len(host.asked) != 0 {
			t.Fatalf("off sent %+v, asked %d", hub.lastGuest, len(host.asked))
		}
	})

	t.Run("turning on waits for the owner's card", func(t *testing.T) {
		hub := newFakeHubClient()
		hub.guestRes = assistantwire.ArtifactGuestAppendSetResult{
			Status: assistantwire.ArtifactStateStatusPendingConfirmation, ArtifactID: "art_g", Enabled: true,
			PendingID: "st_g1", ArtifactTitle: "Guestbook", Limits: guestLimits,
		}
		host := newFakeHost(hub)
		p := webpublishadapt.NewPort(host)
		var card proto.Interaction
		host.askFn = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			card = ix
			p.OnStateSettled(assistantwire.ArtifactStateSettledEvent{
				PendingID: "st_g1", InteractionID: wireids.InteractionID(ix.ID), Status: assistantwire.ArtifactStateSettledApplied,
				ArtifactID: "art_g", Scope: assistantwire.ArtifactStateScopeGuestAppend, Op: assistantwire.ArtifactStateOpEnableGuestAppend,
			})
			return proto.Resolution{Answers: map[string]string{ix.Questions[0].Question: ix.Questions[0].Options[0].Label}}, nil
		}
		res, err := p.Execute(context.Background(), caller, req(assistantwire.WebPublishSwitchOn))
		if err != nil || res.Status != assistantwire.WebPublishOutcomeGuestAppendOn || res.Scope != assistantwire.ArtifactStateScopeGuestAppend {
			t.Fatalf("on = %+v %v", res, err)
		}
		if !card.OutwardWrite || !cardpolicy.DelegateBlockedInteraction(card) || !strings.HasPrefix(card.ID, "artstate_") {
			t.Fatalf("card must be an OutwardWrite, delegate-blocked state card: %+v", card)
		}
		var payload assistantwire.ArtifactStateConfirmCardPayload
		if err := json.Unmarshal(card.ToolInput, &payload); err != nil || payload.Op != assistantwire.ArtifactStateOpEnableGuestAppend ||
			payload.Scope != assistantwire.ArtifactStateScopeGuestAppend || payload.Kind != assistantwire.ArtifactConfirmCardKindStateWrite {
			t.Fatalf("card payload = %+v %v", payload, err)
		}
		q := card.Questions[0]
		if !strings.Contains(q.Question, "Guestbook") || !strings.Contains(q.Question, "4.0 KB") || !strings.Contains(q.Question, "1000") || len(q.Options) != 2 {
			t.Fatalf("card text = %q", q.Question)
		}
		if len(hub.stBindCalls) != 1 || hub.stBindCalls[0].PendingID != "st_g1" || hub.stBindCalls[0].ConfirmLabel != q.Options[0].Label {
			t.Fatalf("bind calls = %+v", hub.stBindCalls)
		}
	})

	t.Run("a declined or unanswered card leaves it off", func(t *testing.T) {
		hub := newFakeHubClient()
		hub.guestRes = assistantwire.ArtifactGuestAppendSetResult{Status: assistantwire.ArtifactStateStatusPendingConfirmation, ArtifactID: "art_g", Enabled: true, PendingID: "st_g2", Limits: guestLimits}
		host := newFakeHost(hub)
		p := webpublishadapt.NewPort(host)
		host.askFn = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
			p.OnStateSettled(assistantwire.ArtifactStateSettledEvent{PendingID: "st_g2", InteractionID: wireids.InteractionID(ix.ID), Status: assistantwire.ArtifactStateSettledDeclined})
			return proto.Resolution{Answers: map[string]string{ix.Questions[0].Question: ix.Questions[0].Options[1].Label}}, nil
		}
		if res, err := p.Execute(context.Background(), caller, req(assistantwire.WebPublishSwitchOn)); err != nil || res.Status != assistantwire.WebPublishOutcomeDeclined {
			t.Fatalf("declined = %+v %v", res, err)
		}
		host.askFn = nil // the card is cancelled: the pending change is cancelled on the hub
		hub.guestRes.PendingID = "st_g3"
		if res, err := p.Execute(context.Background(), caller, req(assistantwire.WebPublishSwitchOn)); err != nil || res.Status != assistantwire.WebPublishOutcomeCancelled {
			t.Fatalf("cancelled = %+v %v", res, err)
		}
		if len(hub.stCancelIDs) != 1 || hub.stCancelIDs[0] != "st_g3" {
			t.Fatalf("cancelled pending ids = %v", hub.stCancelIDs)
		}
	})

	t.Run("input checks", func(t *testing.T) {
		hub := newFakeHubClient()
		host := newFakeHost(hub)
		p := webpublishadapt.NewPort(host)
		if _, err := p.Execute(context.Background(), caller, req(assistantwire.WebPublishSwitchUnset)); err == nil || !strings.Contains(err.Error(), "enabled") {
			t.Fatalf("missing enabled = %v", err)
		}
		if _, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionGuestAppend, GuestAppend: assistantwire.WebPublishSwitchOn}); err == nil {
			t.Fatal("missing target_artifact_id was accepted")
		}
		hub.guestErr = errors.New("boom")
		if _, err := p.Execute(context.Background(), caller, req(assistantwire.WebPublishSwitchOff)); err == nil {
			t.Fatal("hub error was swallowed")
		}
	})
}

func TestPortGuestAppendStateActions(t *testing.T) {
	caller := assistantwire.WebPublishCaller{MachineID: "m1", SessionID: "c1"}
	hub := newFakeHubClient()
	host := newFakeHost(hub)
	p := webpublishadapt.NewPort(host)
	scope := assistantwire.ArtifactStateScopeGuestAppend

	// The assistant never writes an entry.
	if _, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionStateSet, TargetArtifactID: "art_g", Scope: scope, Key: "k", Value: assistantwire.ArtifactStateValue(`1`)}); err == nil || !strings.Contains(err.Error(), "state_delete") {
		t.Fatalf("state_set on guest-append = %v", err)
	}
	if len(hub.order) != 0 {
		t.Fatalf("state_set on guest-append reached the hub: %v", hub.order)
	}

	// It lists, reads and deletes them directly; entries are untrusted page data.
	hub.stateListRes = assistantwire.ArtifactStateListResult{ArtifactID: "art_g", Scope: scope, Items: []assistantwire.ArtifactStateItem{{Key: "c/1", Scope: scope, UpdatedBy: "guest"}}}
	res, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionStateList, TargetArtifactID: "art_g", Scope: scope, Prefix: "c/", IncludeValues: true})
	if err != nil || res.DataTrust != assistantwire.ArtifactStateDataTrust || len(res.StateItems) != 1 || hub.lastStList.Scope != scope || hub.lastStList.Prefix != "c/" {
		t.Fatalf("state_list = %+v %v", res, err)
	}
	hub.stateGetRes = assistantwire.ArtifactStateGetResult{ArtifactID: "art_g", Scope: scope, Found: true, Item: &assistantwire.ArtifactStateItem{Key: "c/1", Scope: scope}}
	if res, err = p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionStateGet, TargetArtifactID: "art_g", Scope: scope, Key: "c/1"}); err != nil || res.Status != assistantwire.WebPublishOutcomeStateRead {
		t.Fatalf("state_get = %+v %v", res, err)
	}
	hub.stateDelRes = assistantwire.ArtifactStateDeleteResult{Status: assistantwire.ArtifactStateStatusApplied, ArtifactID: "art_g", Scope: scope, Deleted: true}
	if res, err = p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionStateDelete, TargetArtifactID: "art_g", Scope: scope, Key: "c/1"}); err != nil || res.Status != assistantwire.WebPublishOutcomeStateDeleted || len(host.asked) != 0 {
		t.Fatalf("state_delete = %+v %v (asked %d)", res, err, len(host.asked))
	}
	if _, err := p.Execute(context.Background(), caller, assistantwire.WebPublishRequest{Action: assistantwire.WebPublishActionStateGet, TargetArtifactID: "art_g", Scope: "guest", Key: "k"}); err == nil || !strings.Contains(err.Error(), "guest-append") {
		t.Fatalf("unknown scope = %v", err)
	}
}
