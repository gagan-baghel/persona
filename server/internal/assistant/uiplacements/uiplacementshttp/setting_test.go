package uiplacementshttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const headerTarget = `{"scope":"web:regular","region_id":"core/conversation.header","id":"core/conversation.new-segment"}`
const pinSegment = `{"op":"set_visibility","target":` + headerTarget + `,"visibility":"pinned"}`
const composerTarget = `{"scope":"web:compact","region_id":"core/composer.actions","id":"core/composer.model"}`

func editValue(ops ...string) json.RawMessage {
	return json.RawMessage(`{"operations":[` + strings.Join(ops, ",") + `]}`)
}

func TestLayoutSettingReadEditReset(t *testing.T) {
	ctx := t.Context()
	st := &platformtest.MemStore{}
	owner := w.UIPlacementOwnerRef{Kind: w.UIPlacementOwnerKindHubPublic, HubScope: "test-hub", ManagerID: "layouts"}
	var events []w.UIPlacementInvalidation
	publish := func(ctx context.Context, e w.UIPlacementInvalidation) {
		var row w.UIPlacementLayout
		ok, err := st.Setting(ctx, settingKey(owner), &row)
		if err != nil || !ok || e.Owner != owner || e.Revision != row.Revision {
			t.Fatal("broadcast before commit or wrong owner")
		}
		events = append(events, e)
	}
	store := func() Store { return st }
	s := NewSetting("layouts", func(context.Context) w.Hello { return w.Hello{UIPlacementsOwner: owner} }, store, publish)
	view, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("layout size %d bytes", len(view))
	for _, key := range []string{"web:regular", "ios:compact", "web:compact", "core/conversation.new-segment", "recommended", "effective", "entry_choices", "bottom-bar", "visibilities"} {
		if !strings.Contains(view, key) {
			t.Errorf("missing %s", key)
		}
	}
	if !json.Valid([]byte(view)) || strings.Contains(view, owner.HubScope) {
		t.Fatal("invalid or unscoped output")
	}
	prepare := func(action string, v json.RawMessage) *proposal {
		t.Helper()
		p, err := s.Prepare(ctx, action, v)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	apply := func(p *proposal) {
		t.Helper()
		if p == nil {
			t.Fatal("unexpected no-op")
		}
		if _, err := p.Apply(ctx); err != nil {
			t.Fatal(err)
		}
	}
	patch := editValue(pinSegment, `{"op":"set_slot","target":`+composerTarget+`,"slot":"bottom-bar"}`, `{"op":"set_entry_variant","target":`+composerTarget+`,"variant":"compact"}`,
		`{"op":"move_before","target":`+headerTarget+`,"before_id":"core/conversation.tasks"}`)
	p := prepare("set", patch)
	if p == nil {
		t.Fatal("missing proposal")
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		card := p.Card(l)
		t.Log(card)
		if !strings.Contains(card, "web:regular") || !strings.Contains(card, " → ") || strings.Contains(card, layoutLocale) {
			t.Fatalf("card %s", card)
		}
	}
	if ok, _ := st.Setting(ctx, settingKey(owner), new(json.RawMessage)); ok {
		t.Fatal("preview initialized row")
	}
	st.FailPuts(errors.New("write failed"))
	if _, err := p.Apply(ctx); err == nil || len(events) != 0 {
		t.Fatal("failed save notified clients")
	}
	st.FailPuts(nil)
	apply(p)
	if len(events) != 1 || !slices.Equal(events[0].Scopes, []w.UIPlacementScope{"web:regular", "web:compact"}) {
		t.Fatal(events)
	}
	mux := http.NewServeMux()
	Routes(muxBinder(mux), "layouts", store, publish, UpgradeBaseline)
	read := func() w.UIPlacementState {
		return response[w.UIPlacementState](t, uiPlacementRequest(mux, "GET", presentationPath, owner.HubScope, "full", nil), 200)
	}
	check := func(vis w.UIPlacementVisibility, first w.UIPlacementID) {
		t.Helper()
		got := read()
		b := composerBucket(got.Effective, "web:regular", ConversationHeader)
		e := composerEntry(b, "core/conversation.new-segment")
		if e.Visibility != vis {
			t.Fatalf("wrong visibility %+v", e)
		}
		if b.Entries[0].ID != first {
			t.Fatalf("first entry = %s, want %s", b.Entries[0].ID, first)
		}
	}
	check(pinned, "core/conversation.new-segment")
	model := composerEntry(composerBucket(read().Effective, "web:compact", "core/composer.actions"), "core/composer.model")
	if model.Slot != "bottom-bar" || model.Variant != "compact" {
		t.Fatal(model)
	}
	if prepare("set", patch) != nil {
		t.Fatal("identical batch should be a no-op")
	}
	if _, err := p.Apply(ctx); !errors.Is(err, errLayoutChanged) || len(events) != 1 {
		t.Fatal("stale proposal")
	}
	apply(prepare("reset", json.RawMessage(headerTarget)))
	check(more, ConversationTasks)
	if prepare("reset", json.RawMessage(headerTarget)) != nil {
		t.Fatal("second reset")
	}
	apply(prepare("reset", json.RawMessage(`{"scope":"web:compact","region_id":"core/composer.actions"}`)))
	model = composerEntry(composerBucket(read().Effective, "web:compact", "core/composer.actions"), "core/composer.model")
	if model.Slot != "in-composer" || model.Variant != "full" {
		t.Fatalf("reset defaults: %+v", model)
	}
	apply(prepare("set", patch))
	check(pinned, "core/conversation.new-segment")
	apply(prepare("reset", json.RawMessage(`{"all":true}`)))
	check(more, ConversationTasks)
	if prepare("reset", json.RawMessage(`{"all":true}`)) != nil || len(events) != 5 {
		t.Fatal(events)
	}
}

func TestLayoutSettingRejectsInvalidBatch(t *testing.T) {
	st := &platformtest.MemStore{}
	owner := w.UIPlacementOwnerRef{Kind: w.UIPlacementOwnerKindHubPublic, HubScope: "test-hub", ManagerID: "layouts"}
	s := NewSetting("layouts", func(context.Context) w.Hello { return w.Hello{UIPlacementsOwner: owner} }, func() Store { return st }, func(context.Context, w.UIPlacementInvalidation) { t.Fatal("unexpected broadcast") })
	for _, bad := range []string{
		strings.Replace(pinSegment, "web:regular", "other:regular", 1),
		strings.Replace(pinSegment, "conversation.header", "nonexistent", 1),
		strings.Replace(pinSegment, "new-segment", "unknown", 1),
		strings.Replace(pinSegment, "pinned", "other", 1),
		strings.Replace(pinSegment, "set_visibility", "set_other", 1),
		strings.Replace(pinSegment, `"pinned"`, `"pinned","slot":"x"`, 1),
		`{"op":"set_slot","target":` + composerTarget + `,"slot":"elsewhere"}`,
		`{"op":"set_entry_variant","target":` + composerTarget + `,"variant":"invalid"}`,
		`{"op":"move_before","target":` + headerTarget + `,"before_id":"core/no-such-entry"}`,
		`{"op":"set_visibility","target":{"scope":"web:compact","region_id":"core/navigation.sidebar-header","id":"core/navigation.search-chats"},"visibility":"more"}`,
	} {
		if _, err := s.Prepare(t.Context(), "set", editValue(pinSegment, bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, bad := range []string{`{}`, `{"scope":"web:regular","region_id":"core/unknown"}`, `{"all":true,"id":"bad"}`, `{"all":true,"typo":true}`} {
		if _, err := s.Prepare(t.Context(), "reset", json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if ok, _ := st.Setting(t.Context(), settingKey(owner), new(json.RawMessage)); ok {
		t.Fatal("rejected edits persisted")
	}
	owner.ManagerID = "other"
	if _, err := s.Get(t.Context()); err == nil {
		t.Fatal("wrong manager")
	}
	owner = w.UIPlacementOwnerRef{}
	if _, err := s.Get(t.Context()); err == nil {
		t.Fatal("missing hello")
	}
}

func TestLayoutSettingIndentReadEditUndoReset(t *testing.T) {
	ctx := t.Context()
	st := &platformtest.MemStore{}
	owner := w.UIPlacementOwnerRef{Kind: w.UIPlacementOwnerKindHubPublic, HubScope: "test-hub", ManagerID: "layouts"}
	var events []w.UIPlacementInvalidation
	publish := func(ctx context.Context, e w.UIPlacementInvalidation) {
		var row w.UIPlacementLayout
		ok, err := st.Setting(ctx, settingKey(owner), &row)
		if err != nil || !ok || e.Owner != owner || e.Revision != row.Revision {
			t.Fatal("broadcast before commit or wrong owner")
		}
		events = append(events, e)
	}
	store := func() Store { return st }
	s := NewSetting("layouts", func(context.Context) w.Hello { return w.Hello{UIPlacementsOwner: owner} }, store, publish)

	view, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view, "set_indent") {
		t.Fatalf("missing set_indent format hint: %s", view)
	}
	var payload struct {
		IndentChoices []w.UIPlacementIndentChoices `json:"indent_choices"`
	}
	if err := json.Unmarshal([]byte(view), &payload); err != nil {
		t.Fatalf("invalid view json: %v", err)
	}
	if len(payload.IndentChoices) != 2 {
		t.Fatalf("expected two indent choices, got %+v", payload.IndentChoices)
	}
	for i, scope := range []w.UIPlacementScope{"web:compact", "web:regular"} {
		want := w.UIPlacementIndentChoices{
			Scope: scope, RegionID: indentRegion,
			MaxHeadingUnits: 4, DefaultHeadingUnits: 3,
			MaxRowUnits: 8, DefaultRowUnits: 6,
			Anchors:       []w.UIPlacementIndentAnchor{"disclosure", "dot"},
			DefaultAnchor: "disclosure",
		}
		if payload.IndentChoices[i].Scope != want.Scope ||
			payload.IndentChoices[i].RegionID != want.RegionID ||
			payload.IndentChoices[i].MaxHeadingUnits != want.MaxHeadingUnits ||
			payload.IndentChoices[i].DefaultHeadingUnits != want.DefaultHeadingUnits ||
			payload.IndentChoices[i].MaxRowUnits != want.MaxRowUnits ||
			payload.IndentChoices[i].DefaultRowUnits != want.DefaultRowUnits ||
			!slices.Equal(payload.IndentChoices[i].Anchors, want.Anchors) ||
			payload.IndentChoices[i].DefaultAnchor != want.DefaultAnchor {
			t.Fatalf("unexpected indent choice %d: %+v", i, payload.IndentChoices[i])
		}
	}

	mux := http.NewServeMux()
	Routes(muxBinder(mux), "layouts", store, publish, UpgradeBaseline)
	readIndent := func(scope w.UIPlacementScope) *w.UIPlacementIndent {
		t.Helper()
		state := response[w.UIPlacementState](t, uiPlacementRequest(mux, "GET", presentationPath, owner.HubScope, "full", nil), 200)
		return composerBucket(state.Effective, scope, indentRegion).Indent
	}
	prepare := func(action string, v json.RawMessage) *proposal {
		t.Helper()
		p, err := s.Prepare(ctx, action, v)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	apply := func(p *proposal) {
		t.Helper()
		if p == nil {
			t.Fatal("unexpected no-op")
		}
		if _, err := p.Apply(ctx); err != nil {
			t.Fatal(err)
		}
	}

	setCompact := editValue(`{"op":"set_indent","target":{"scope":"web:compact","region_id":"` + indentRegion + `"},"indent":{"heading_units":0,"row_units":4,"anchor":"dot"}}`)
	p := prepare("set", setCompact)
	if p == nil {
		t.Fatal("missing indent proposal")
	}
	if ok, _ := st.Setting(ctx, settingKey(owner), new(json.RawMessage)); ok {
		t.Fatal("prepare initialized row")
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		card := p.Card(l)
		t.Log(card)
		if !strings.Contains(card, "web:compact") || !strings.Contains(card, " → ") || !strings.Contains(card, "0") || !strings.Contains(card, "4") || !strings.Contains(card, "dot") || strings.Contains(card, layoutLocale) {
			t.Fatalf("unexpected card (%s): %s", l, card)
		}
	}

	before, after, undo := p.Audit()
	if !strings.Contains(string(after), `"heading_units":0`) || !strings.Contains(string(after), `"row_units":4`) || !strings.Contains(string(after), `"anchor":"dot"`) || len(before) == 0 {
		t.Fatalf("unexpected audit diff: before=%s after=%s", before, after)
	}
	apply(p)
	if len(events) != 1 || !slices.Equal(events[0].Scopes, []w.UIPlacementScope{"web:compact"}) {
		t.Fatalf("unexpected events: %+v", events)
	}
	got := readIndent("web:compact")
	if got == nil || got.HeadingUnits == nil || *got.HeadingUnits != 0 || got.RowUnits == nil || *got.RowUnits != 4 || got.Anchor != "dot" {
		t.Fatalf("unexpected persisted indent: %+v", got)
	}
	if prepare("set", setCompact) != nil {
		t.Fatal("identical set_indent should be a no-op")
	}

	restoreProp, err := s.PrepareRestore(ctx, undo)
	if err != nil || restoreProp == nil {
		t.Fatalf("PrepareRestore failed: prop=%v err=%v", restoreProp, err)
	}
	apply(restoreProp)
	if len(events) != 2 || readIndent("web:compact") != nil {
		t.Fatalf("restore failed to clear indent: events=%d indent=%+v", len(events), readIndent("web:compact"))
	}
	if _, err := s.PrepareRestore(ctx, undo); !errors.Is(err, errLayoutChanged) {
		t.Fatalf("replayed restore should fail with errLayoutChanged, got %v", err)
	}

	// Re-apply and clear via region-level reset.
	apply(prepare("set", editValue(`{"op":"set_indent","target":{"scope":"web:regular","region_id":"`+indentRegion+`"},"indent":{"heading_units":2,"anchor":"dot"}}`)))
	regular := readIndent("web:regular")
	if regular == nil || regular.HeadingUnits == nil || *regular.HeadingUnits != 2 || regular.Anchor != "dot" {
		t.Fatalf("unexpected regular indent: %+v", regular)
	}
	resetTarget := json.RawMessage(`{"scope":"web:regular","region_id":"` + indentRegion + `"}`)
	apply(prepare("reset", resetTarget))
	if readIndent("web:regular") != nil {
		t.Fatalf("reset did not clear indent: %+v", readIndent("web:regular"))
	}
	if prepare("reset", resetTarget) != nil {
		t.Fatal("second reset should be a no-op")
	}
}

func TestLayoutSettingRejectsInvalidIndent(t *testing.T) {
	st := &platformtest.MemStore{}
	owner := w.UIPlacementOwnerRef{Kind: w.UIPlacementOwnerKindHubPublic, HubScope: "test-hub", ManagerID: "layouts"}
	s := NewSetting("layouts", func(context.Context) w.Hello { return w.Hello{UIPlacementsOwner: owner} }, func() Store { return st }, func(context.Context, w.UIPlacementInvalidation) { t.Fatal("unexpected broadcast") })

	const target = `{"scope":"web:compact","region_id":"` + indentRegion + `"}`
	for _, bad := range []string{
		`{"op":"set_indent","target":{"scope":"web:compact","region_id":"` + indentRegion + `","id":"core/navigation.conversation-display"},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":{"scope":"web:compact","region_id":"` + indentRegion + `","id":""},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":` + target + `}`,
		`{"op":"set_indent","target":` + target + `,"indent":null}`,
		`{"op":"set_indent","target":` + target + `,"indent":{}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":null}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":-1}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":5}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":13}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"row_units":-1}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"row_units":9}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"row_units":17}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"anchor":"future"}}`,
		`{"op":"set_indent","target":{"scope":"ios:compact","region_id":"` + indentRegion + `"},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":{"scope":"compact","region_id":"` + indentRegion + `"},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":{"scope":"other:regular","region_id":"` + indentRegion + `"},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":{"scope":"web:compact","region_id":"core/conversation.header"},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":{"scope":"web:compact","region_id":"core/nonexistent"},"indent":{"heading_units":0}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":0},"slot":"x"}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":0},"extra":true}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":0,"extra":1}}`,
		`{"op":"set_indent","target":` + target + `,"indent":{"heading_units":0,"row_units":null}}`,
	} {
		if _, err := s.Prepare(t.Context(), "set", editValue(bad)); err == nil {
			t.Errorf("accepted invalid set_indent: %s", bad)
		}
	}
	if ok, _ := st.Setting(t.Context(), settingKey(owner), new(json.RawMessage)); ok {
		t.Fatal("rejected indent edits persisted")
	}
}
