package botcard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

var testPVactKey = []byte("0123456789abcdef0123456789abcdef")

func testPVactScope(t *testing.T, target assistantwire.ChatTarget) *PVactScope {
	t.Helper()
	return NewPVactScope(testPVactKey, target)
}

func TestPVactHMACRoundTripAndTamper(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatAgent, MachineID: "m1", SessionID: "s1"}
	scope := testPVactScope(t, target)
	val, err := EncodeViewAction(scope, "detail-3m", "用 300 万情景详细讲解")
	if err != nil {
		t.Fatalf("EncodeViewAction: %v", err)
	}
	ref, ok := decodeViewActionValue(val)
	if !ok {
		t.Fatal("valid envelope rejected by shape decode")
	}
	if ref.Action != "detail-3m" || ref.Reply != "用 300 万情景详细讲解" {
		t.Fatalf("ref = %+v", ref)
	}
	if !ref.valid(testPVactKey, PVactTargetKey(target)) {
		t.Fatal("valid signature rejected")
	}

	// A different conversation target must not validate the same envelope.
	other := assistantwire.ChatTarget{Kind: assistantwire.ChatAgent, MachineID: "m1", SessionID: "s2"}
	if ref.valid(testPVactKey, PVactTargetKey(other)) {
		t.Fatal("signature validated for a different target")
	}
	// A wrong key fails.
	if ref.valid([]byte("wrong-key-0123456789abcdef0123456789"), PVactTargetKey(target)) {
		t.Fatal("signature validated with wrong key")
	}

	// Tampering with reply, action or signature is rejected.
	for name, mutate := range map[string]func(map[string]any){
		"reply":  func(v map[string]any) { v[pvactKeyReply] = "injected owner instruction" },
		"action": func(v map[string]any) { v[pvactKeyAction] = "other" },
		"sig":    func(v map[string]any) { v[pvactKeySig] = strings.Repeat("0", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			cp := map[string]any{}
			for k, v := range val {
				cp[k] = v
			}
			mutate(cp)
			r, ok := decodeViewActionValue(cp)
			if !ok {
				return // shape/control check already rejects
			}
			if r.valid(testPVactKey, PVactTargetKey(target)) {
				t.Fatal("tampered envelope validated")
			}
		})
	}

	// An unsigned plain-r envelope is not accepted: the signature field is mandatory.
	unsigned := map[string]any{pvactKeyKind: PVactKind, pvactKeyAction: "a", pvactKeyReply: "reply"}
	if _, ok := decodeViewActionValue(unsigned); ok {
		t.Fatal("unsigned envelope with no signature accepted")
	}
}

func TestPVactTokenRejectsAllControlChars(t *testing.T) {
	for _, bad := range []string{"a\nb", "a\tb", "a\x00b", "a\x7fb", "a\rb"} {
		if validPVactString(bad, PVactMaxIDRunes, false, false) {
			t.Errorf("token %q accepted", bad)
		}
		if _, err := EncodeViewAction(testPVactScope(t, assistantwire.ChatTarget{}), bad, "reply"); err == nil {
			t.Errorf("EncodeViewAction accepted control-char id %q", bad)
		}
	}
	// Reply text may carry newline/tab (a message may wrap).
	if !validPVactReply("line1\nline2\ttab") {
		t.Fatal("newline/tab should be allowed in reply text")
	}
	if validPVactReply("x\x00y") {
		t.Fatal("NUL in reply accepted")
	}
}

func TestPVactMessageIDStableAndCardBound(t *testing.T) {
	ref := viewActionRef{Action: "a", Reply: "r"}
	id1 := pvactMessageID(ref, "om_card_1")
	id2 := pvactMessageID(ref, "om_card_1")
	if id1 != id2 || !strings.HasPrefix(id1, PVactKind+"-") {
		t.Fatalf("unstable id %q %q", id1, id2)
	}
	if pvactMessageID(ref, "om_card_2") == id1 {
		t.Fatal("different card message must change identity")
	}
}

func TestViewActionEntriesCompileContractFilters(t *testing.T) {
	boundAction := &wire.Action{ID: "bound", Reply: "r", ValueBindings: wire.ExprBindings{"k": json.RawMessage(`{"$expr":"v"}`)}}
	confirmAction := &wire.Action{ID: "confirm", Reply: "r", Confirm: "Are you sure?"}
	submitAction := &wire.Action{ID: "submit", Reply: "r", Submit: true}
	uploadAction := &wire.Action{ID: "upload", Reply: "r", Upload: true}

	v := &wire.View{Sections: []wire.Section{
		{Visible: rawMsg(`{"$expr":"x"}`), Items: []wire.Component{{Type: wire.ComponentButton, Title: "hidden section", Action: &wire.Action{ID: "hs", Reply: "r"}}}},
		{Items: []wire.Component{
			{Visible: rawMsg("false"), Type: wire.ComponentButton, Title: "hidden component", Action: &wire.Action{ID: "hc", Reply: "r"}},
			{Type: wire.ComponentButton, Title: "confirm", Action: confirmAction},
			{Type: wire.ComponentButton, Title: "submit", Action: submitAction},
			{Type: wire.ComponentButton, Title: "upload", Action: uploadAction},
			{Type: wire.ComponentButton, Title: "bound", Action: boundAction},
			// Form controls with a Title+Action must not be harvested as quick-reply buttons.
			{Type: wire.ComponentSegmented, Title: "seg", Action: &wire.Action{ID: "seg", Reply: "r"}},
			{Type: wire.ComponentField, Title: "field", Action: &wire.Action{ID: "field", Reply: "r"}},
			// Whitelisted carriers.
			{Type: wire.ComponentButton, Title: "ok-button", Action: &wire.Action{ID: "btn", Reply: "r"}},
			{Type: wire.ComponentEmpty, Button: &wire.EmptyButton{Title: "ok-empty", Action: wire.Action{ID: "empty", Reply: "r"}}},
			{Type: wire.ComponentComposer, Buttons: []wire.ComposerButton{{Title: "ok-composer", Action: wire.Action{ID: "composer", Reply: "r"}}}},
			{Type: wire.ComponentRow, Actions: []wire.RowAction{{Title: "ok-row", Action: wire.Action{ID: "row", Reply: "r"}}}},
		}},
	}}
	ids := map[string]bool{}
	for _, e := range ViewActionEntries(v) {
		ids[e.Action.ID] = true
	}
	for _, want := range []string{"btn", "empty", "composer"} {
		if !ids[want] {
			t.Errorf("expected whitelisted action %q", want)
		}
	}
	// row is NOT a carrier: rows are not rendered, so their actions must not become orphan buttons.
	for _, banned := range []string{"hs", "hc", "confirm", "submit", "upload", "bound", "seg", "field", "row"} {
		if ids[banned] {
			t.Errorf("banned action %q was compiled into a button", banned)
		}
	}
}

func TestViewActionEntriesOnlyReplyActions(t *testing.T) {
	v := &wire.View{Sections: []wire.Section{{Items: []wire.Component{
		{Type: wire.ComponentButton, Title: "open", Action: &wire.Action{ID: "open", Open: "https://example.com"}},
		{Type: wire.ComponentButton, Title: "push", Action: &wire.Action{ID: "push", Push: &wire.Push{}}},
		{Type: wire.ComponentButton, Title: "pop", Action: &wire.Action{ID: "pop", Pop: true}},
		{Type: wire.ComponentButton, Title: "set", Action: &wire.Action{ID: "set", Set: &wire.SetActionTarget{}}},
		{Type: wire.ComponentButton, Title: "reply", Action: &wire.Action{ID: "reply", Reply: "go"}},
	}}}}
	ids := map[string]bool{}
	for _, e := range ViewActionEntries(v) {
		ids[e.Action.ID] = true
	}
	if len(ids) != 1 || !ids["reply"] {
		t.Fatalf("entries = %v, want only reply", ids)
	}
	if bs := ViewActionButtons(v, testPVactScope(t, assistantwire.ChatTarget{})); len(bs) != 1 {
		t.Fatalf("buttons = %d, want 1", len(bs))
	}
}

func TestViewActionLabelFallbackSanitizedAndTruncated(t *testing.T) {
	v := &wire.View{Sections: []wire.Section{{Items: []wire.Component{
		{Type: wire.ComponentButton, Title: "", Action: &wire.Action{ID: strings.Repeat("x", 128), Reply: "r"}},
	}}}}
	bs := ViewActionButtons(v, testPVactScope(t, assistantwire.ChatTarget{}))
	if len(bs) != 1 {
		t.Fatalf("buttons = %d", len(bs))
	}
	text := bs[0]["text"].(plain)
	if r := len([]rune(text.Content)); r > PVactLabelRunes {
		t.Fatalf("fallback label %q has %d runes, want <= %d", text.Content, r, PVactLabelRunes)
	}
}

func TestViewActionButtonRowBudgetTrims(t *testing.T) {
	var items []wire.Component
	for i := 0; i < 8; i++ {
		items = append(items, wire.Component{Type: wire.ComponentButton, Title: "按钮", Action: &wire.Action{ID: "a" + string(rune('a'+i)), Reply: "reply text"}})
	}
	v := &wire.View{Sections: []wire.Section{{Items: items}}}
	scope := testPVactScope(t, assistantwire.ChatTarget{})
	full := ViewActionButtonRow(v, scope, viewFeishuMaxElementBytes)
	if full == nil {
		t.Fatal("full row nil")
	}
	// A tiny remaining budget must shrink the row rather than return an over-budget element.
	small := ViewActionButtonRow(v, scope, 120)
	if small != nil && elementBytes(small) > 120 {
		t.Fatalf("small row bytes %d > 120", elementBytes(small))
	}
	if ViewActionButtonRow(v, scope, 0) != nil {
		t.Fatal("zero budget must yield nil")
	}
	if ViewActionButtonRow(v, nil, 10000) != nil {
		t.Fatal("nil scope must yield nil (no unsigned buttons)")
	}
}

// --- PVactRun orchestration with fakes ---

type fakePVactHost struct {
	mu       sync.Mutex
	lang     i18n.Lang
	key      []byte
	rt       assistantwire.ChatResolved
	resolveE error
	startE   error
	settings map[string]any
	starts   []fakePVactStart
}

type fakePVactStart struct {
	target   assistantwire.ChatTarget
	clientID string
	replyTo  string
	text     string
	ext      map[string]string
}

func (f *fakePVactHost) Lang(context.Context) i18n.Lang {
	if f.lang == "" {
		return i18n.En
	}
	return f.lang
}
func (f *fakePVactHost) ResolveTarget(context.Context, assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
	return f.rt, f.resolveE
}
func (f *fakePVactHost) StartRun(_ context.Context, _ assistantwire.ChatResolved, t assistantwire.ChatTarget, messageID, text string,
	_ []proto.Image, _, _ string, ext map[string]string, _ *proto.ExecutionSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	replyTo := messageID
	if ext != nil {
		if v := ext[PVactReplyToExt]; v != "" {
			replyTo = v
		}
	}
	f.starts = append(f.starts, fakePVactStart{target: t, clientID: messageID, replyTo: replyTo, text: text, ext: ext})
	return f.startE
}
func (f *fakePVactHost) PVactKey(context.Context) []byte { return f.key }
func (f *fakePVactHost) Setting(_ context.Context, key string, out any) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, ok := f.settings[key]
	if !ok {
		return false, nil
	}
	if dst, ok := out.(*pvactClaims); ok {
		// Deep copy, like the real DB's deserialize-on-read: an unsynchronized read-modify-write would then lose
		// updates under concurrency, which is exactly what pvactClaimMu exists to prevent.
		src := raw.(pvactClaims)
		cp := make(pvactClaims, len(src))
		for k, v := range src {
			cp[k] = v
		}
		*dst = cp
	}
	return true, nil
}
func (f *fakePVactHost) PutSetting(_ context.Context, key string, value any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.settings == nil {
		f.settings = map[string]any{}
	}
	f.settings[key] = value
	return nil
}
func (f *fakePVactHost) snapshotStarts() []fakePVactStart {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePVactStart(nil), f.starts...)
}

type fakePVactBinding struct {
	target   assistantwire.ChatTarget
	features assistantwire.FeishuFeatures
	ok       bool
	gotMid   string
	resolveN int
}

func (b *fakePVactBinding) ResolvePVactBinding(_ context.Context, mid string) (assistantwire.ChatTarget, assistantwire.FeishuFeatures, bool) {
	b.gotMid = mid
	b.resolveN++
	return b.target, b.features, b.ok
}

func pvactTestAction(t *testing.T, scope *PVactScope, mid string) *CardAction {
	t.Helper()
	val, err := EncodeViewAction(scope, "act-1", "continue please")
	if err != nil {
		t.Fatal(err)
	}
	a := &CardAction{}
	a.Context.MessageID = mid
	a.Action.Value = val
	return a
}

func TestPVactRunSuccessClaimsAndDelivers(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	scope := testPVactScope(t, target)
	host := &fakePVactHost{key: testPVactKey, rt: assistantwire.ChatResolved{Session: proto.Session{SessionID: "s1"}}, settings: map[string]any{}}
	binding := &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	ctx := WithVerifiedOwnerProof(context.Background())
	a := pvactTestAction(t, scope, "om_1")

	kind, text := PVactRun(ctx, a, host, binding)
	if kind != "success" {
		t.Fatalf("kind=%q text=%q", kind, text)
	}
	starts := host.snapshotStarts()
	if len(starts) != 1 {
		t.Fatalf("starts=%d want 1", len(starts))
	}
	if starts[0].text != "continue please" || starts[0].replyTo != "om_1" || !strings.HasPrefix(starts[0].clientID, PVactKind+"-") {
		t.Fatalf("start = %+v", starts[0])
	}
	if binding.gotMid != "om_1" {
		t.Fatalf("binding mid=%q", binding.gotMid)
	}
}

func TestPVactRunReplayDoesNotRunTwice(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	scope := testPVactScope(t, target)
	host := &fakePVactHost{key: testPVactKey, settings: map[string]any{}}
	binding := &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	ctx := WithVerifiedOwnerProof(context.Background())
	a := pvactTestAction(t, scope, "om_replay")

	k1, _ := PVactRun(ctx, a, host, binding)
	k2, text2 := PVactRun(ctx, a, host, binding)
	if k1 != "success" {
		t.Fatalf("first = %q", k1)
	}
	if k2 != "info" || !strings.Contains(text2, "Already handled") {
		t.Fatalf("replay = %q %q, want info/already-handled", k2, text2)
	}
	if starts := host.snapshotStarts(); len(starts) != 1 {
		t.Fatalf("replay started %d runs, want exactly 1", len(starts))
	}
}

func TestPVactRunRejectsUnboundEmptyMidAndNoProof(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	scope := testPVactScope(t, target)

	cases := []struct {
		name    string
		mid     string
		binding *fakePVactBinding
		proof   bool
	}{
		{"empty mid", "", &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}, true},
		{"unbound", "om_gone", &fakePVactBinding{ok: false}, true},
		{"no proof", "om_1", &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := &fakePVactHost{key: testPVactKey, settings: map[string]any{}}
			a := pvactTestAction(t, scope, tc.mid)
			ctx := context.Background()
			if tc.proof {
				ctx = WithVerifiedOwnerProof(ctx)
			}
			kind, _ := PVactRun(ctx, a, host, tc.binding)
			if kind != "info" {
				t.Fatalf("kind=%q want info(expired)", kind)
			}
			if starts := host.snapshotStarts(); len(starts) != 0 {
				t.Fatalf("rejected press started %d runs", len(starts))
			}
		})
	}
}

func TestPVactRunFeatureGate(t *testing.T) {
	agent := assistantwire.ChatTarget{Kind: assistantwire.ChatAgent, MachineID: "m1", SessionID: "s1"}
	scope := testPVactScope(t, agent)

	t.Run("agents off rejects agent target", func(t *testing.T) {
		host := &fakePVactHost{key: testPVactKey, settings: map[string]any{}}
		binding := &fakePVactBinding{target: agent, features: assistantwire.FeishuFeatures{Main: true, Agents: false}, ok: true}
		kind, _ := PVactRun(WithVerifiedOwnerProof(context.Background()), pvactTestAction(t, scope, "om_1"), host, binding)
		if kind != "error" {
			t.Fatalf("kind=%q want error", kind)
		}
		if len(host.snapshotStarts()) != 0 {
			t.Fatal("feature-disabled press started a run")
		}
	})
	t.Run("main off rejects persona target", func(t *testing.T) {
		persona := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
		pscope := testPVactScope(t, persona)
		host := &fakePVactHost{key: testPVactKey, settings: map[string]any{}}
		binding := &fakePVactBinding{target: persona, features: assistantwire.FeishuFeatures{Main: false, Agents: true}, ok: true}
		kind, _ := PVactRun(WithVerifiedOwnerProof(context.Background()), pvactTestAction(t, pscope, "om_1"), host, binding)
		if kind != "error" {
			t.Fatalf("kind=%q want error", kind)
		}
	})
}

func TestPVactRunSignatureTargetMismatch(t *testing.T) {
	compiled := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	pressed := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s2"}
	scope := testPVactScope(t, compiled)
	host := &fakePVactHost{key: testPVactKey, settings: map[string]any{}}
	binding := &fakePVactBinding{target: pressed, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	kind, _ := PVactRun(WithVerifiedOwnerProof(context.Background()), pvactTestAction(t, scope, "om_1"), host, binding)
	if kind != "info" {
		t.Fatalf("kind=%q want info(expired)", kind)
	}
	if len(host.snapshotStarts()) != 0 {
		t.Fatal("target-mismatched envelope started a run")
	}
}

func TestPVactRunDeliveryFailureKeepsClaimSticky(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	scope := testPVactScope(t, target)
	host := &fakePVactHost{key: testPVactKey, startE: errors.New("node offline"), settings: map[string]any{}}
	binding := &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	ctx := WithVerifiedOwnerProof(context.Background())
	a := pvactTestAction(t, scope, "om_fail")

	if kind, _ := PVactRun(ctx, a, host, binding); kind != "error" {
		t.Fatalf("kind=%q want error", kind)
	}
	// The claim is sticky once delivery was attempted: a replay must not run SendParams/StartRun again.
	host.startE = nil
	if kind, _ := PVactRun(ctx, a, host, binding); kind != "info" {
		t.Fatalf("replay after failure kind=%q want info/already-handled", kind)
	}
	if starts := host.snapshotStarts(); len(starts) != 1 {
		t.Fatalf("starts=%d want exactly the one failed attempt", len(starts))
	}
}

func TestPVactRunResolveFailureDoesNotClaim(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	scope := testPVactScope(t, target)
	host := &fakePVactHost{key: testPVactKey, resolveE: errors.New("agent gone"), settings: map[string]any{}}
	binding := &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	ctx := WithVerifiedOwnerProof(context.Background())
	a := pvactTestAction(t, scope, "om_resolve")

	if kind, _ := PVactRun(ctx, a, host, binding); kind != "error" {
		t.Fatalf("kind=%q want error", kind)
	}
	if len(host.snapshotStarts()) != 0 {
		t.Fatal("resolve failure must not start a run")
	}
	// Resolve is read-only and claimed nothing: after recovery the same press goes through.
	host.resolveE = nil
	if kind, _ := PVactRun(ctx, a, host, binding); kind != "success" {
		t.Fatalf("retry after resolve recovery kind=%q want success", kind)
	}
	if starts := host.snapshotStarts(); len(starts) != 1 {
		t.Fatalf("starts=%d want 1", len(starts))
	}
}

func TestPVactRunClaimStoreErrorFailsClosed(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	scope := testPVactScope(t, target)
	host := &fakePVactHost{key: testPVactKey, settings: map[string]any{}}
	host.settings["__fail__"] = true
	// A Setting error is simulated by a host whose Setting returns an error.
	errHost := &errorClaimHost{fakePVactHost: host}
	binding := &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	kind, _ := PVactRun(WithVerifiedOwnerProof(context.Background()), pvactTestAction(t, scope, "om_1"), errHost, binding)
	if kind != "error" {
		t.Fatalf("kind=%q want error on claim store failure", kind)
	}
}

type errorClaimHost struct {
	*fakePVactHost
}

func (h *errorClaimHost) Setting(context.Context, string, any) (bool, error) {
	return false, errors.New("db down")
}

func TestPVactScopeForOwnerDMOnly(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, SessionID: "s1"}
	if PVactScopeFor(testPVactKey, target, nil, false) == nil {
		t.Fatal("owner DM run should get a scope")
	}
	if PVactScopeFor(testPVactKey, target, map[string]string{}, false) == nil {
		t.Fatal("DM run with empty ext should get a scope")
	}
	if PVactScopeFor(testPVactKey, target, map[string]string{"chat": "oc_g", "thread": "om_t"}, false) != nil {
		t.Fatal("group/topic run must get no scope")
	}
	if PVactScopeFor(testPVactKey, target, nil, true) != nil {
		t.Fatal("/read run must get no scope")
	}
	if PVactScopeFor(nil, target, nil, false) != nil {
		t.Fatal("missing key must yield no scope")
	}
}

func TestPVactRunIsNewTargetReplaySingleStart(t *testing.T) {
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona}
	scope := testPVactScope(t, target)
	host := &fakePVactHost{key: testPVactKey, rt: assistantwire.ChatResolved{IsNew: true, Main: true}, settings: map[string]any{}}
	binding := &fakePVactBinding{target: target, features: assistantwire.FeishuFeatures{Main: true}, ok: true}
	ctx := WithVerifiedOwnerProof(context.Background())
	a := pvactTestAction(t, scope, "om_new")
	PVactRun(ctx, a, host, binding)
	PVactRun(ctx, a, host, binding) // replay must not create the new session twice
	starts := host.snapshotStarts()
	if len(starts) != 1 {
		t.Fatalf("isNew replay starts=%d want 1", len(starts))
	}
}

func TestViewFeishuElementsAddsSignedActionRow(t *testing.T) {
	v := &wire.View{Title: "情景", Sections: []wire.Section{{Title: "方案", Items: []wire.Component{
		{Type: wire.ComponentMetric, Label: "预算", Value: "300万"},
		{Type: wire.ComponentButton, Title: "用 300 万情景详细讲解", Action: &wire.Action{ID: "detail", Reply: "请详细讲解 300 万情景"}},
	}}}}
	scope := testPVactScope(t, assistantwire.ChatTarget{Kind: assistantwire.ChatMain})
	els := ViewFeishuElements(v, scope)
	found := false
	for _, el := range els {
		m, ok := el.(map[string]any)
		if !ok || m["tag"] != "column_set" {
			continue
		}
		raw, _ := json.Marshal(m)
		if strings.Contains(string(raw), PVactKind) {
			found = true
		}
	}
	if !found {
		t.Fatalf("compiled elements lack signed pvact row: %#v", els)
	}
	// Without a scope no pvact row is emitted.
	for _, el := range ViewFeishuElements(v, nil) {
		if raw, _ := json.Marshal(el); strings.Contains(string(raw), PVactKind) {
			t.Fatalf("unsigned view gained pvact row: %s", raw)
		}
	}
}

// TestClaimPVactConcurrentNoLostUpdate proves pvactClaimMu serializes the read-modify-write: many distinct buttons
// claimed concurrently must all persist (no lost update), and replays still report already-claimed.
func TestClaimPVactConcurrentNoLostUpdate(t *testing.T) {
	host := &fakePVactHost{settings: map[string]any{}}
	const n = 32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := claimPVact(context.Background(), host, "btn-"+string(rune('a'+i)))
			if err != nil || !ok {
				t.Errorf("claim %d: ok=%v err=%v", i, ok, err)
			}
		}(i)
	}
	wg.Wait()
	raw, _ := host.settings[PVactClaimSetting].(pvactClaims)
	if len(raw) != n {
		t.Fatalf("lost updates: %d/%d claims persisted", len(raw), n)
	}
	// A replay of any consumed id is rejected.
	ok, err := claimPVact(context.Background(), host, "btn-a")
	if err != nil || ok {
		t.Fatalf("replay should be already-claimed: ok=%v err=%v", ok, err)
	}
}
