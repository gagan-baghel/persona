package models

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// pinTestHost is the override rig's host with the root's answers PUT …/model needs on a store that keeps no logical conversations:
// the named machine, and no logical conversation.
type pinTestHost struct{ *overrideTestHost }

func (h pinTestHost) ConversationMachine(_ context.Context, _, machine string) string { return machine }
func (h pinTestHost) LogicalExecutionMachine(_ context.Context, machine, _ string) string {
	return machine
}
func (h pinTestHost) LogicalPickConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}
func (h pinTestHost) LogicalUpdatePick(context.Context, string, func(ModelPick, bool) (*ModelPick, bool)) (bool, error) {
	return false, nil
}

func newPinRig(t *testing.T) *overrideRig {
	t.Helper()
	r := newOverrideRig(t)
	r.c.host = pinTestHost{r.h}
	return r
}

func pinRequest(t *testing.T, r *overrideRig, sid string, body any) (int, proto.ModelPick) {
	t.Helper()
	w := r.request(http.MethodPut, "/api/v1/assistant/conversations/"+sid+"/model", "", "full", "en", body)
	var out struct {
		ModelPick proto.ModelPick `json:"model_pick"`
	}
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, out.ModelPick
}

func switchSkipped(result assistantwire.ModelSwitchAllResult, id string, code assistantwire.ModelSwitchSkipCode) bool {
	for _, s := range result.Skipped {
		if s.Kind == assistantwire.ModelSwitchTargetKindConversation && string(s.ID) == id && s.Code == code && s.Reason != "" {
			return true
		}
	}
	return false
}

// A conversation's own model can be pinned: Switch all models with follow_defaults lists it as skipped
// (pinned_conversation) and keeps its pick, the Undo still restores the defaults, and the pin goes with the pick.
// Nothing is pinned until someone pins it.
func TestConversationPinPostgres(t *testing.T) {
	r := newPinRig(t)
	picks := map[string]ModelPick{
		"session-pinned": {MachineID: "server", Launcher: "claude", Model: "claude-mine", At: time.Unix(10, 0).UTC()},
		"session-free":   {MachineID: "server", Launcher: "claude", Model: "claude-other", At: time.Unix(11, 0).UTC()},
	}
	r.put(ModelPicksKey, picks)

	// Default: nothing pinned, so follow_defaults would make both follow, as before.
	if pinned := r.c.PinnedPicks(t.Context(), "", nil, picks); pinned["session-pinned"] || pinned["session-free"] {
		t.Fatalf("pinned before any pin = %v", pinned)
	}
	preview := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
		FollowDefaults: true, DryRun: true, ExpectedRevision: r.catalog().OverridesRevision}))
	if len(preview.Conversations) != 2 {
		t.Fatalf("unpinned preview = %+v", preview)
	}

	// Pin alone: an answer-only device may not, a conversation without a pick has nothing to pin.
	if w := r.request(http.MethodPut, "/api/v1/assistant/conversations/session-pinned/model", "", "answer", "en",
		map[string]any{"pinned": true, "machine_id": "server"}); w.Code != http.StatusForbidden {
		t.Fatalf("answer-only pin = %d %s", w.Code, w.Body)
	}
	if code, _ := pinRequest(t, r, "session-none", map[string]any{"pinned": true, "machine_id": "server"}); code != http.StatusBadRequest {
		t.Fatalf("pin without a pick = %d", code)
	}
	code, got := pinRequest(t, r, "session-pinned", map[string]any{"pinned": true, "machine_id": "server"})
	if code != http.StatusOK || !got.Pinned || got.Launcher != "claude" || got.Model != "claude-mine" {
		t.Fatalf("pin = %d %+v", code, got)
	}
	if pinned := r.c.PinnedPicks(t.Context(), "", nil, picks); !pinned["session-pinned"] || pinned["session-free"] {
		t.Fatalf("pinned after pin = %v", pinned)
	}

	w := r.request(http.MethodGet, assistantwire.ModelConversationPicksPath, r.h.manager, "full", "en", nil)
	requireOverrideStatus(t, w, http.StatusOK, "")
	var listed assistantwire.ModelConversationPicks
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	for _, c := range listed.Conversations {
		if c.Pinned != (c.SessionID == "session-pinned") {
			t.Fatalf("conversation picks = %+v", listed.Conversations)
		}
	}

	// Without follow_defaults no conversation is touched or listed, pinned or not.
	plain := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
		DryRun: true, ExpectedRevision: r.catalog().OverridesRevision}))
	if len(plain.Conversations) != 0 || switchSkipped(plain, "session-pinned", assistantwire.ModelSwitchSkipCodePinnedConversation) {
		t.Fatalf("switch without follow_defaults = %+v", plain)
	}

	preview = r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
		FollowDefaults: true, DryRun: true, ExpectedRevision: r.catalog().OverridesRevision}))
	if len(preview.Conversations) != 1 || preview.Conversations[0].SessionID != "session-free" ||
		!switchSkipped(preview, "session-pinned", assistantwire.ModelSwitchSkipCodePinnedConversation) {
		t.Fatalf("pinned preview = %+v", preview)
	}

	before := r.catalog().OverridesRevision
	result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
		FollowDefaults: true, ExpectedRevision: before}))
	if !result.Applied || len(result.Conversations) != 1 || !switchSkipped(result, "session-pinned", assistantwire.ModelSwitchSkipCodePinnedConversation) {
		t.Fatalf("switch = %+v", result)
	}
	var stored map[string]ModelPick
	if _, err := r.db.Setting(t.Context(), ModelPicksKey, &stored); err != nil || !reflect.DeepEqual(stored, map[string]ModelPick{"session-pinned": picks["session-pinned"]}) {
		t.Fatalf("picks after switch = %+v, %v", stored, err)
	}
	requireOverrideStatus(t, r.restore(result.UndoReceipt), http.StatusOK, "")
	if r.catalog().OverridesRevision == result.Revision {
		t.Fatal("restore left the switched defaults")
	}
	stored = nil
	if _, err := r.db.Setting(t.Context(), ModelPicksKey, &stored); err != nil || stored["session-pinned"] != picks["session-pinned"] {
		t.Fatalf("pinned pick after restore = %+v, %v", stored, err)
	}

	// Unpin alone, then pin again and drop the pick: the pin goes with it.
	if code, got := pinRequest(t, r, "session-pinned", map[string]any{"pinned": false, "machine_id": "server"}); code != http.StatusOK || got.Pinned {
		t.Fatalf("unpin = %d %+v", code, got)
	}
	if code, got := pinRequest(t, r, "session-pinned", map[string]any{"pinned": true, "machine_id": "server"}); code != http.StatusOK || !got.Pinned {
		t.Fatalf("pin again = %d %+v", code, got)
	}
	requireOverrideStatus(t, r.request(http.MethodDelete, "/api/v1/assistant/conversations/session-pinned/model", "", "full", "en", nil), http.StatusOK, "")
	var pins map[string]pickPin
	if _, err := r.db.Setting(t.Context(), ModelPickPinsKey, &pins); err != nil || len(pins) != 0 {
		t.Fatalf("pins after the pick was dropped = %+v, %v", pins, err)
	}
}

// A conversation pinned from its model panel and only later made a direction lead keeps its mark in the pin book,
// but while it leads only its direction pin counts, as everywhere it is shown: Switch all models with follow_defaults
// does not skip it as pinned_conversation. Once it no longer leads, the mark pins it again.
func TestPinBookMarkOfAPromotedLeadDoesNotSkipIt(t *testing.T) {
	r := newPinRig(t)
	picks := map[string]ModelPick{"session-1": {MachineID: "server", Launcher: "claude", Model: "claude-mine", At: time.Unix(10, 0).UTC()}}
	r.put(ModelPicksKey, picks)
	preview := func() assistantwire.ModelSwitchAllResult {
		t.Helper()
		return r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
			FollowDefaults: true, DryRun: true, ExpectedRevision: r.catalog().OverridesRevision}))
	}
	follows := func(result assistantwire.ModelSwitchAllResult) bool {
		return len(result.Conversations) == 1 && result.Conversations[0].SessionID == "session-1"
	}

	if code, got := pinRequest(t, r, "session-1", map[string]any{"pinned": true, "machine_id": "server"}); code != http.StatusOK || !got.Pinned {
		t.Fatalf("pin = %d %+v", code, got)
	}
	// Not a lead: the mark skips it.
	if got := preview(); follows(got) || !switchSkipped(got, "session-1", assistantwire.ModelSwitchSkipCodePinnedConversation) {
		t.Fatalf("pinned conversation preview = %+v", got)
	}

	// Made a lead without a direction pin: shown unpinned, and the switch agrees.
	r.h.leads = map[string]bool{"session-1": true}
	if r.c.ConversationPinned(t.Context(), "server", "session-1") {
		t.Fatal("a promoted lead without a direction pin is shown pinned")
	}
	if marked, ok := r.c.PinnedConversations(t.Context()); !ok || len(marked) != 0 {
		t.Fatalf("pinned conversations with the lead = %v, %v", marked, ok)
	}
	if got := preview(); !follows(got) || switchSkipped(got, "session-1", assistantwire.ModelSwitchSkipCodePinnedConversation) {
		t.Fatalf("promoted lead preview = %+v", got)
	}
	var pins map[string]pickPin
	if _, err := r.db.Setting(t.Context(), ModelPickPinsKey, &pins); err != nil || pins["session-1"].MachineID != "server" {
		t.Fatalf("the mark should stay in the book while it leads: %+v, %v", pins, err)
	}

	// No longer a lead: the mark pins it again.
	r.h.leads = map[string]bool{}
	if !r.c.ConversationPinned(t.Context(), "server", "session-1") {
		t.Fatal("the mark no longer pins the former lead")
	}
	if got := preview(); follows(got) || !switchSkipped(got, "session-1", assistantwire.ModelSwitchSkipCodePinnedConversation) {
		t.Fatalf("former lead preview = %+v", got)
	}
}

// A direction lead pins through its direction pin: pinning writes the pick as the pin, the pin list names every lead,
// and unpinning removes it.
func TestConversationPinOfALeadIsItsDirectionPin(t *testing.T) {
	r := newPinRig(t)
	r.h.leads = map[string]bool{"lead-1": true}
	r.put(ModelPicksKey, map[string]ModelPick{"lead-1": {MachineID: "server", Launcher: "claude", Model: "claude-lead", Effort: "high", At: time.Unix(10, 0).UTC()}})
	pick, _ := r.c.ModelPicksSet()

	if code, got := pinRequest(t, r, "lead-1", map[string]any{"pinned": true, "machine_id": "server"}); code != http.StatusOK || !got.Pinned {
		t.Fatalf("pin a lead = %d %+v", code, got)
	}
	pin, ok := r.c.DirectionModelPin(t.Context(), "lead-1")
	if !ok || pin.Provider != "launcher.claude" || pin.Model != "claude-lead" || pin.Effort != "high" {
		t.Fatalf("direction pin = %+v, %v", pin, ok)
	}
	if pinned := r.c.PinnedPicks(t.Context(), "", []string{"lead-1"}, pick); !pinned["lead-1"] {
		t.Fatalf("lead not shown pinned: %v", pinned)
	}
	list, err := r.c.directionPinList(t.Context())
	if err != nil || len(list.Leads) != 1 || list.Leads[0].DirectionID != "lead-1" || !list.Leads[0].Pinned || list.Leads[0].Title == "" {
		t.Fatalf("direction pins list = %+v, %v", list, err)
	}
	var marks map[string]pickPin
	if _, err := r.db.Setting(t.Context(), ModelPickPinsKey, &marks); err != nil || len(marks) != 0 {
		t.Fatalf("a lead went into the pin book: %+v, %v", marks, err)
	}

	result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
		FollowDefaults: true, DryRun: true, ExpectedRevision: r.catalog().OverridesRevision}))
	if !switchSkipped(result, "lead-1", assistantwire.ModelSwitchSkipCodePinnedDirection) || len(result.Conversations) != 0 {
		t.Fatalf("switch with a pinned lead = %+v", result)
	}

	if code, got := pinRequest(t, r, "lead-1", map[string]any{"pinned": false, "machine_id": "server"}); code != http.StatusOK || got.Pinned {
		t.Fatalf("unpin a lead = %d %+v", code, got)
	}
	if _, ok := r.c.DirectionModelPin(t.Context(), "lead-1"); ok {
		t.Fatal("direction pin survived unpinning")
	}
}

// A direction pin set through the direction-pins route for another model stays when the lead's pick is dropped; one
// that is the dropped pick goes with it.
func TestDroppingALeadsPickKeepsAnotherPin(t *testing.T) {
	r := newPinRig(t)
	r.h.leads = map[string]bool{"lead-1": true}
	other := assistantwire.ModelDirectionPin{DirectionID: "lead-1", Provider: "launcher.claude", Model: "claude-pinned"}
	if _, err := r.c.writeDirectionPin(t.Context(), "lead-1", &other); err != nil {
		t.Fatal(err)
	}
	r.put(ModelPicksKey, map[string]ModelPick{"lead-1": {MachineID: "server", Launcher: "claude", Model: "claude-lead", At: time.Unix(10, 0).UTC()}})
	requireOverrideStatus(t, r.request(http.MethodDelete, "/api/v1/assistant/conversations/lead-1/model", "", "full", "en", nil), http.StatusOK, "")
	if pin, ok := r.c.DirectionModelPin(t.Context(), "lead-1"); !ok || pin.Model != "claude-pinned" {
		t.Fatalf("another model's pin = %+v, %v", pin, ok)
	}
}
