package webpublishadapt_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt/integration"
	"github.com/nwverse/persona/server/internal/assistantwire"
	_ "github.com/nwverse/persona/server/internal/modules/all"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestMain(main *testing.M) { integration.RunChild(); os.Exit(main.Run()) }

type blockingDraftHub struct {
	*fakeHubClient
	submitted, release chan struct{}
}

func (h blockingDraftHub) ArtifactsDraftSubmit(ctx context.Context, req assistantwire.ArtifactDraftSubmitParams) (assistantwire.ArtifactDraftSubmitResult, error) {
	close(h.submitted)
	select {
	case <-h.release:
		return h.fakeHubClient.ArtifactsDraftSubmit(ctx, req)
	case <-ctx.Done():
		return assistantwire.ArtifactDraftSubmitResult{}, ctx.Err()
	}
}

type publishingSwitchHost struct {
	*fakeHost
	hub webpublishadapt.HubClient
}

func (h publishingSwitchHost) HubClient() webpublishadapt.HubClient { return h.hub }

func TestPublishingToolArguments(test *testing.T) {
	manager := integration.Manager(test)
	ctx := test.Context()
	hub := newFakeHubClient()
	hub.stateSetRes.Status = assistantwire.ArtifactStateStatusApplied
	hub.stateDelRes.Status = assistantwire.ArtifactStateStatusApplied
	hub.guestRes.Status = assistantwire.ArtifactStateStatusApplied
	port := webpublishadapt.Bind(newFakeHost(hub), func() any { return manager }, nil)
	call := func(args string) assistantwire.WebPublishResult {
		test.Helper()
		text, err := port.Call(ctx, "machine", "chat", assistantwire.ArtifactToolName, json.RawMessage(args))
		integration.Check(test, err)
		var result assistantwire.WebPublishResult
		integration.Check(test, json.Unmarshal([]byte(text), &result))
		return result
	}
	for _, args := range []string{
		`{"html":"<p>site</p>","auto_approve":true}`,
		`{"action":"state_get","target_artifact_id":"art","scope":"mine","key":"flag","confirm_auto":true}`,
		`{"action":"guest_append","target_artifact_id":"art","guest_append":"on"}`,
		`{"action":"guest_append","target_artifact_id":"art"}`,
		`{"action":"list"} {}`,
	} {
		if _, err := port.Call(ctx, "machine", "chat", assistantwire.ArtifactToolName, json.RawMessage(args)); err == nil {
			test.Fatalf("accepted invalid call: %s", args)
		}
	}
	if len(hub.order) != 0 {
		test.Fatalf("invalid requests reached the hub: %v", hub.order)
	}
	call(`{"action":"state_list","target_artifact_id":"art","scope":"mine","prefix":"items/","limit":25,"cursor":"items/a","include_values":true}`)
	if got := hub.lastStList; got.ArtifactID != "art" || got.Prefix != "items/" || got.Limit != 25 || got.Cursor != "items/a" || !got.IncludeValues {
		test.Fatalf("list: %+v", got)
	}
	call(`{"action":"state_set","target_artifact_id":"art","scope":"mine","key":"flag","value":null,"if_match":0}`)
	if got := hub.lastStSet; string(got.Value) != "null" || got.Key != "flag" || got.IfMatch == nil || *got.IfMatch != 0 {
		test.Fatalf("set: %+v", got)
	}
	call(`{"action":"state_delete","target_artifact_id":"art","scope":"mine","key":"flag","if_match":3}`)
	if got := hub.lastStDel; got.IfMatch == nil || *got.IfMatch != 3 {
		test.Fatalf("delete: %+v", got)
	}
	result := call(`{"action":"guest_append","target_artifact_id":"art","enabled":false}`)
	if result.Status != assistantwire.WebPublishOutcomeGuestAppendOff || hub.lastGuest.Enabled || hub.lastGuest.ArtifactID != "art" {
		test.Fatalf("switch off: %+v, %+v", result, hub.lastGuest)
	}
	hub.guestRes.Enabled = true
	result = call(`{"action":"guest_append","target_artifact_id":"art","enabled":true}`)
	if result.Status != assistantwire.WebPublishOutcomeGuestAppendOn || !hub.lastGuest.Enabled {
		test.Fatalf("switch on: %+v, %+v", result, hub.lastGuest)
	}
}

func TestReviewSharesRejectsRestartBetweenPlanAndRender(t *testing.T) {
	manager := integration.Manager(t)
	restarted := false
	port := webpublishadapt.Bind(newFakeHost(newFakeHubClient()), func() any { return manager }, func(_ context.Context, _, _ string, _, out any) error {
		integration.Admin(t, manager, "POST", "/api/v1/extensions/"+webpublishadapt.ID+"/-/restart", "{}", 200)
		integration.Ready(t, manager)
		restarted = true
		out.(*assistantwire.ReviewsListResult).Reviews = []assistantwire.ReviewShareSummary{{ID: "review-1"}}
		return nil
	})
	text, err := port.Call(t.Context(), "local", "chat", "review_shares_list", json.RawMessage(`{}`))
	if !restarted || err == nil || text != "" {
		t.Fatalf("review crossed a runtime restart: restarted=%t, text=%q, err=%v", restarted, text, err)
	}
}

func TestHotWebPublishingSettlesStateAndGuestAppend(test *testing.T) {
	manager := integration.Manager(test)
	for _, change := range []struct {
		op    assistantwire.ArtifactStateOp
		scope assistantwire.ArtifactStateScope
		args  string
		want  assistantwire.WebPublishOutcomeStatus
	}{
		{assistantwire.ArtifactStateOpSet, assistantwire.ArtifactStateScopePublicRead,
			`{"action":"state_set","scope":"public-read","target_artifact_id":"page","key":"flag","value":null,"if_match":0}`, assistantwire.WebPublishOutcomeStateWritten},
		{assistantwire.ArtifactStateOpEnableGuestAppend, assistantwire.ArtifactStateScopeGuestAppend,
			`{"action":"guest_append","target_artifact_id":"page","enabled":true}`, assistantwire.WebPublishOutcomeGuestAppendOn},
	} {
		test.Run(string(change.op), func(test *testing.T) {
			ctx := test.Context()
			hub := newFakeHubClient()
			hub.stateSetRes = assistantwire.ArtifactStateSetResult{
				Status: assistantwire.ArtifactStateStatusPendingConfirmation, PendingID: "pending", ArtifactID: "page", Scope: change.scope, Key: "flag",
			}
			hub.guestRes = assistantwire.ArtifactGuestAppendSetResult{
				Status: assistantwire.ArtifactStateStatusPendingConfirmation, PendingID: "pending", ArtifactID: "page", Enabled: true,
			}
			host := newFakeHost(hub)
			port := webpublishadapt.Bind(host, func() any { return manager }, nil)
			host.askFn = func(ctx context.Context, card proto.Interaction) (proto.Resolution, error) {
				integration.Check(test, manager.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: webpublishadapt.ID, State: "disabled"}, "test"))
				event, err := json.Marshal(assistantwire.ArtifactStateSettledEvent{
					PendingID: "pending", InteractionID: wireids.InteractionID(card.ID), Status: assistantwire.ArtifactStateSettledApplied,
					ArtifactID: "page", Scope: change.scope, Op: change.op,
				})
				integration.Check(test, err)
				if !card.OutwardWrite || len(port.Tools(ctx)) != 0 || !port.OnHubEvent(assistantwire.EventArtifactStateSettled, event) {
					test.Fatal("the disabled installation must still settle the admitted owner card")
				}
				return proto.Resolution{Dismiss: true}, nil
			}
			text, err := port.Call(ctx, "machine", "chat", assistantwire.ArtifactToolName, json.RawMessage(change.args))
			integration.Check(test, err)
			var result assistantwire.WebPublishResult
			integration.Check(test, json.Unmarshal([]byte(text), &result))
			if result.Status != change.want || len(hub.stBindCalls) != 1 {
				test.Fatalf("unexpected settlement: %s", text)
			}
			integration.Check(test, manager.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: webpublishadapt.ID, State: "enabled"}, "test"))
			integration.Ready(test, manager)
		})
	}
}

func TestHotWebPublishingSettlesTheOriginalCall(t *testing.T) {
	manager := integration.Manager(t)
	for _, early := range []bool{true, false} {
		timing := "registered waiter"
		if early {
			timing = "early settlement"
		}
		t.Run(timing, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			const published = "https://pages.example.com/shared/"
			hub := blockingDraftHub{newFakeHubClient(), make(chan struct{}), make(chan struct{})}
			hub.submitRes = assistantwire.ArtifactDraftSubmitResult{
				DraftID: "draft_fixture", Revision: 1, Status: assistantwire.ArtifactSubmitPendingConfirmation,
				PreviewURL: "https://pages.example.com/preview/", FileCount: 1,
			}
			host := newFakeHost(hub.fakeHubClient)
			card, dismissEarly := make(chan proto.Interaction, 1), make(chan struct{})
			host.askFn = func(ctx context.Context, ix proto.Interaction) (proto.Resolution, error) {
				card <- ix
				select {
				case <-dismissEarly:
				case <-host.dismissedCh:
				case <-ctx.Done():
					return proto.Resolution{}, ctx.Err()
				}
				return proto.Resolution{Dismiss: true}, nil
			}
			port := webpublishadapt.Bind(publishingSwitchHost{host, hub}, func() any { return manager }, nil)
			set := func(state assistantwire.ModuleSwitchState) {
				t.Helper()
				integration.Check(t, manager.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: webpublishadapt.ID, State: state}, "test"))
				if state == "enabled" {
					integration.Ready(t, manager)
				}
				if got := len(port.Tools(ctx)); state == "enabled" && got != 3 || state == "disabled" && got != 0 {
					t.Fatalf("%s: %d tools", state, got)
				}
			}
			type toolReply struct {
				result string
				err    error
			}
			reply := make(chan toolReply, 1)
			go func() {
				res, err := port.Call(ctx, "mac-1", "conv-1", assistantwire.ArtifactToolName, json.RawMessage(`{"title":"Example","html":"<p>Example</p>"}`))
				reply <- toolReply{res, err}
			}()
			select {
			case <-hub.submitted:
			case res := <-reply:
				t.Fatalf("publish ended before the draft: %+v", res)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			waitCard := func() proto.Interaction {
				t.Helper()
				select {
				case ix := <-card:
					return ix
				case <-ctx.Done():
					t.Fatal("the publishing call did not reach confirmation")
					return proto.Interaction{}
				}
			}
			ev := assistantwire.ArtifactDraftSettledEvent{
				DraftID: "draft_fixture", ArtifactID: "page_fixture", Status: assistantwire.ArtifactDraftPublished, URL: published, Version: 1,
			}
			if !early {
				close(hub.release)
				ev.InteractionID = wireids.InteractionID(waitCard().ID)
			}
			set("disabled")
			raw, err := json.Marshal(ev)
			if err != nil || !port.OnHubEvent(assistantwire.EventArtifactDraftSettled, raw) {
				t.Fatalf("hub settlement did not reach the port: %v", err)
			}
			if early {
				set("enabled")
				close(hub.release)
				waitCard()
				close(dismissEarly)
			}
			select {
			case res := <-reply:
				var out assistantwire.WebPublishResult
				if res.err != nil || json.Unmarshal([]byte(res.result), &out) != nil ||
					out.Status != assistantwire.WebPublishOutcomePublished || out.URL != published {
					t.Fatalf("original publish = %+v", res)
				}
			case <-ctx.Done():
				t.Fatal("the original publishing waiter did not finish")
			}
			set("enabled")
		})
	}
}

func TestPublishingCallerBoundary(t *testing.T) {
	manager := integration.Manager(t)
	for _, tc := range []struct {
		name   string
		mutate func(*fakeHost)
		want   string
	}{
		{"unknown", func(h *fakeHost) { h.sessionMissing = true }, "not recognized"},
		{"guest", func(h *fakeHost) { h.guest = true }, "guest sessions"},
		{"external", func(h *fakeHost) { h.outward = true }, "outward conversations"},
		{"extension", func(h *fakeHost) {
			h.assistantSession = false
			h.externalAgents = map[string]bool{"machine/chat": true}
		}, "extension- or scoped-token-initiated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := newFakeHubClient()
			host := newFakeHost(hub)
			tc.mutate(host)
			port := webpublishadapt.Bind(host, func() any { return manager }, nil)
			for _, args := range []string{
				`{"html":"<p>Example</p>","title":"Example"}`,
				`{"action":"list"}`,
				`{"action":"guest_append","target_artifact_id":"art","enabled":true}`,
				`{"action":"state_set","target_artifact_id":"art","scope":"mine","key":"key","value":1}`,
			} {
				_, err := port.Call(t.Context(), "machine", "chat", assistantwire.ArtifactToolName, json.RawMessage(args))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("expected caller refusal for %s, got %v", args, err)
				}
			}
			if len(hub.order) != 0 || len(host.asked) != 0 {
				t.Errorf("unverified caller reached hub or confirmation: %v, %d cards", hub.order, len(host.asked))
			}
		})
	}
}
