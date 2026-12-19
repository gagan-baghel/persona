package botcard

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Feishu Card 2.0 buttons for a persona-view's reply actions.
//
// A wire Action with a non-empty Reply is an owner quick-reply: in the app it sends that text back into the same
// conversation. Feishu cards cannot run the view runtime, so the compiler draws the reply actions as native buttons
// whose callback value is a bounded, server-authenticated envelope (PVactKind). The reply text is carried in the
// envelope but is HMAC-SHA256 signed with the server secret over the exact conversation target, action id and reply,
// so a client cannot forge an owner instruction for a conversation it was not compiled for. The press path additionally
// requires an exact card-message binding (never the chat's current target), the feature switches, the verified official
// owner-button proof and a durable one-shot claim before any owner-message side effect. Non-reply actions
// (open/push/set/submit/confirm/...) have no safe Feishu mapping in this slice and are omitted rather than faked.

const (
	// PVactKind is the namespaced callback kind. It is also the value of the CardAction discriminator key "a", which
	// botCardAction switches on.
	PVactKind = "pvact"

	pvactKeyKind   = "a"
	pvactKeyAction = "id"
	pvactKeyReply  = "r"
	pvactKeySig    = "s"

	// PVactMaxIDRunes matches wire Action.id's schema maxLength.
	PVactMaxIDRunes = 128
	// PVactMaxReplyRunes matches wire Action.reply's schema maxLength.
	PVactMaxReplyRunes = 2000
	// PVactMaxValueBytes bounds one callback value as JSON, keeping it well inside the card/callback budgets.
	PVactMaxValueBytes = 8192
	// PVactMaxButtons caps the reply buttons one view row carries (phone width and the component budget).
	PVactMaxButtons = 8
	// PVactLabelRunes bounds a button label; Feishu button titles do not wrap.
	PVactLabelRunes = 24

	// PVactClaimSetting is the durable processed-button record (a setting row, like the chat state itself).
	PVactClaimSetting = "bots.feishu.pvact_done"
	// PVactReplyToExt carries the real card message id as the run's reply anchor when the stable client id is the
	// separate idempotent identity. The assistant adapter removes it before the run ext is stored.
	PVactReplyToExt = "pvact_reply_to"
	// pvactClaimMax bounds the record: old claims are pruned by age and then the oldest entries.
	pvactClaimMax = 512
	// pvactClaimTTL keeps a consumed button remembered past any realistic Feishu redelivery/double-click window while
	// still matching the card-binding retention.
	pvactClaimTTL = 30 * 24 * time.Hour
)

// PVactReplyTo resolves a pvact press's answer anchor: the reserved ext carries the real card message, kept separate
// from the stable idempotent client id; it is removed so it never leaks into the run's stored channel ext.
func PVactReplyTo(messageID string, ext map[string]string) string {
	if v := ext[PVactReplyToExt]; v != "" {
		delete(ext, PVactReplyToExt)
		return v
	}
	return messageID
}

// ErrViewActionInvalid marks a callback envelope that fails the shared bounds/shape checks.
var ErrViewActionInvalid = errors.New("invalid view action callback")

// PVactScope is the server signing context for one compiled card: the derived server key and the canonical key of the
// exact conversation the button is compiled for. A nil scope disables pvact buttons (the card is not an owner-DM answer).
// Its fields are unexported: callers build it with NewPVactScope and only forward it; the domain record ratchet does not
// count an exported shape here.
type PVactScope struct {
	key    []byte
	target string
}

// NewPVactScope builds a scope for target t. It returns nil when the key is missing (callers then emit no buttons).
func NewPVactScope(key []byte, t assistantwire.ChatTarget) *PVactScope {
	if len(key) == 0 {
		return nil
	}
	return &PVactScope{key: key, target: PVactTargetKey(t)}
}

// PVactTargetKey is the canonical conversation identity bound into the signature. Compile and press derive it from the
// same ChatTarget shape the card was bound with.
func PVactTargetKey(t assistantwire.ChatTarget) string {
	return strings.Join([]string{t.Kind, t.MachineID, t.SessionID}, "\x00")
}

// PVactScopeFor builds the signing scope for an answer run, returning nil for /read runs and group/topic runs (any
// chat/thread ext): this slice emits pvact buttons for owner-DM answers only.
func PVactScopeFor(key []byte, t assistantwire.ChatTarget, ext map[string]string, read bool) *PVactScope {
	if !ownerDMAnswer(ext, read) {
		return nil
	}
	return NewPVactScope(key, t)
}

func ownerDMAnswer(ext map[string]string, read bool) bool {
	return !read && ext["chat"] == "" && ext["thread"] == ""
}

// viewActionRef is the decoded pvact callback envelope. Action is the wire action id; Reply is the bounded reply text;
// Sig is the server HMAC over (target, action, reply).
type viewActionRef struct {
	Action string
	Reply  string
	Sig    string
}

// EncodeViewAction builds the signed callback value map for one reply action. It rejects ids/replies outside the wire
// bounds or carrying control characters, and the serialized envelope must fit PVactMaxValueBytes.
func EncodeViewAction(scope *PVactScope, actionID, reply string) (map[string]any, error) {
	if scope == nil || len(scope.key) == 0 {
		return nil, ErrViewActionInvalid
	}
	actionID = strings.TrimSpace(actionID)
	if !validPVactString(actionID, PVactMaxIDRunes, false, false) {
		return nil, ErrViewActionInvalid
	}
	if !validPVactReply(reply) {
		return nil, ErrViewActionInvalid
	}
	v := map[string]any{
		pvactKeyKind:   PVactKind,
		pvactKeyAction: actionID,
		pvactKeyReply:  reply,
		pvactKeySig:    pvacMAC(scope.key, scope.target, actionID, reply),
	}
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > PVactMaxValueBytes {
		return nil, ErrViewActionInvalid
	}
	return v, nil
}

// pvacMAC is the domain-separated HMAC-SHA256 of the signed tuple. Target is the exact conversation key, so a valid
// envelope for one conversation cannot be replayed against another.
func pvacMAC(key []byte, target, actionID, reply string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("pvact/v1\n"))
	m.Write([]byte(target))
	m.Write([]byte("\n"))
	m.Write([]byte(actionID))
	m.Write([]byte("\n"))
	m.Write([]byte(reply))
	return hex.EncodeToString(m.Sum(nil))
}

// valid checks the envelope signature against key and the exact bound target.
func (r viewActionRef) valid(key []byte, target string) bool {
	if len(key) == 0 || r.Sig == "" {
		return false
	}
	want := pvacMAC(key, target, r.Action, r.Reply)
	return hmac.Equal([]byte(want), []byte(r.Sig))
}

// decodeViewActionValue validates the raw callback value map's shape and bounds. It does NOT verify the signature; the
// press path verifies it against the exact card-bound target after resolution.
func decodeViewActionValue(v map[string]any) (viewActionRef, bool) {
	if v == nil {
		return viewActionRef{}, false
	}
	if anyString(v[pvactKeyKind]) != PVactKind {
		return viewActionRef{}, false
	}
	ref := viewActionRef{
		Action: strings.TrimSpace(anyString(v[pvactKeyAction])),
		Reply:  anyString(v[pvactKeyReply]),
		Sig:    strings.TrimSpace(anyString(v[pvactKeySig])),
	}
	if !validPVactString(ref.Action, PVactMaxIDRunes, false, false) {
		return viewActionRef{}, false
	}
	if !validPVactReply(ref.Reply) {
		return viewActionRef{}, false
	}
	rawSig, err := hex.DecodeString(ref.Sig)
	if err != nil || len(rawSig) != sha256.Size {
		return viewActionRef{}, false
	}
	return ref, true
}

// decodeViewActionCard decodes the envelope from a CardAction's callback value map.
func decodeViewActionCard(a *CardAction) (viewActionRef, bool) {
	if a == nil {
		return viewActionRef{}, false
	}
	return decodeViewActionValue(a.Action.Value)
}

// validPVactString checks an id/key: empty allowed only when allowEmpty, bounded rune length, valid UTF-8 and no
// control characters at all (it is used in logs and idempotency keys).
func validPVactString(s string, maxRunes int, allowEmpty, allowLineBreaks bool) bool {
	if s == "" {
		return allowEmpty
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxRunes {
		return false
	}
	for _, r := range s {
		if r == 0x7f || (r < 0x20 && !(allowLineBreaks && (r == '\n' || r == '\t'))) {
			return false
		}
	}
	return true
}

// validPVactReply checks the reply text the callback carries: non-empty, wire-bounded, valid UTF-8 and free of
// control characters other than newline/tab (a reply is a message that may wrap).
func validPVactReply(s string) bool {
	return strings.TrimSpace(s) != "" && validPVactString(s, PVactMaxReplyRunes, false, true)
}

// viewActionEntry is one reply action with the label its button should show.
type viewActionEntry struct {
	Label  string
	Action *wire.Action
}

// actionPVactEligible applies the wire action contract filters: confirmation-gated, submit/upload and
// expression-bound actions have no safe one-click Feishu mapping in this slice.
func actionPVactEligible(a *wire.Action) bool {
	return a != nil && strings.TrimSpace(a.Confirm) == "" && !a.Submit && !a.Upload && len(a.ValueBindings) == 0
}

// ViewActionEntries collects the reply actions a root view declares across its sections and items, in document
// order, de-duplicated by action id. Only statically visible sections/components and the explicit button carriers
// (button/empty/composer) are accepted; form controls (segmented/field/...) and bound or gated actions are omitted.
// Unrendered carriers (rows) are not collected, so an action never appears detached from its own context.
func ViewActionEntries(v *wire.View) []viewActionEntry {
	if v == nil {
		return nil
	}
	var out []viewActionEntry
	seen := map[string]bool{}
	add := func(label string, a *wire.Action) {
		if a == nil || !actionPVactEligible(a) || strings.TrimSpace(a.Reply) == "" || strings.TrimSpace(a.ID) == "" {
			return
		}
		id := strings.TrimSpace(a.ID)
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, viewActionEntry{Label: label, Action: a})
	}
	for _, sec := range v.Sections {
		if !staticVisible(sec.Visible) {
			continue
		}
		for i := range sec.Items {
			e := &sec.Items[i]
			if !componentStatic(e) {
				continue
			}
			switch e.Type {
			case wire.ComponentButton:
				if e.Action != nil {
					add(viewButtonLabel(e.Title, e.Label, e.Text), e.Action)
				}
			case wire.ComponentEmpty:
				if e.Button != nil {
					add(e.Button.Title, &e.Button.Action)
				}
			case wire.ComponentComposer:
				for k := range e.Buttons {
					b := &e.Buttons[k]
					add(b.Title, &b.Action)
				}
				// wire.ComponentRow is deliberately NOT a carrier: the Feishu compiler does not render rows, so
				// extracting row.Actions would detach the action from its row context into an orphan button.
			}
		}
	}
	return out
}

func viewButtonLabel(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ViewActionButtons compiles the view's reply actions into Card 2.0 callback buttons signed with scope. A nil scope
// yields no buttons. Buttons whose envelope cannot fit the bounds are skipped.
func ViewActionButtons(v *wire.View, scope *PVactScope) []Button {
	if scope == nil {
		return nil
	}
	entries := ViewActionEntries(v)
	if len(entries) == 0 {
		return nil
	}
	bs := make([]Button, 0, min(PVactMaxButtons, len(entries)))
	for _, en := range entries {
		if len(bs) >= PVactMaxButtons {
			break
		}
		val, err := EncodeViewAction(scope, en.Action.ID, en.Action.Reply)
		if err != nil {
			continue // reply too long or otherwise outside the callback contract: the prose fallback remains
		}
		label := sanitizeViewActionLabel(cmp.Or(strings.TrimSpace(en.Label), en.Action.ID))
		bs = append(bs, Btn(label, Default, val))
	}
	return bs
}

// sanitizeViewActionLabel turns a model/view label into a safe plain-text button caption: one line, no control
// characters, bounded runes. Button text is plain_text, so markup is not interpreted; this still keeps it tidy.
func sanitizeViewActionLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == 0x7f || (r < 0x20 && r != '\n' && r != '\t') {
			return -1
		}
		return r
	}, s)
	s = oneLine(s)
	return clipRunes(s, PVactLabelRunes)
}

// ViewActionButtonRow returns the button row element (a column_set) for the reply actions, or nil when there are none
// or no signing scope. It trims the row to maxBytes (the caller passes the card's remaining byte budget) so a card with
// long content never drops the whole row at the fit check.
func ViewActionButtonRow(v *wire.View, scope *PVactScope, maxBytes int) map[string]any {
	if scope == nil || maxBytes <= 0 {
		return nil
	}
	bs := ViewActionButtons(v, scope)
	if len(bs) == 0 {
		return nil
	}
	for n := len(bs); n > 0; n-- {
		row := buttonRow(bs[:n])
		if elementBytes(row) <= maxBytes {
			return row
		}
	}
	return nil
}

// PVactInFlightKey is the short-lived dedup key for one card message's action button: concurrent presses and Feishu
// redeliveries of the same card+button collapse to one delivery while the first is in flight. It reads exactly the same
// Action.Value source the envelope decoder uses (never form values).
func PVactInFlightKey(a *CardAction) string {
	if a == nil {
		return ""
	}
	mid := strings.TrimSpace(a.Context.MessageID)
	aid := strings.TrimSpace(anyString(a.Action.Value[pvactKeyAction]))
	if mid == "" || aid == "" {
		return ""
	}
	return PVactKind + ":" + mid + ":" + aid
}

// pvactMessageID is the stable owner-message identity for a press: the same card+action+reply maps to the same
// client message id across redeliveries, so the node deduplicates the owner message. A changed reply (e.g. an updated
// card) yields a new identity.
func pvactMessageID(ref viewActionRef, cardMessageID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(cardMessageID) + "\x00" + ref.Action + "\x00" + ref.Reply))
	return PVactKind + "-" + hex.EncodeToString(sum[:16])
}

// PVactHost is the subset of the lark Host the secure press delivery needs. The lark module passes its core Host, which
// already implements it; botcard stays free of the module.
type PVactHost interface {
	Lang(ctx context.Context) i18n.Lang
	ResolveTarget(ctx context.Context, t assistantwire.ChatTarget) (assistantwire.ChatResolved, error)
	// StartRun injects the reply as the owner's message. messageID is the stable per-button idempotent identity; the
	// PVactReplyToExt ext carries the real card message the answer threads under.
	StartRun(ctx context.Context, rt assistantwire.ChatResolved, t assistantwire.ChatTarget, messageID, text string,
		images []proto.Image, probe, reaction string, ext map[string]string, start *proto.ExecutionSpec) error
	// PVactKey returns the derived HMAC key for pvact envelopes (the server secret).
	PVactKey(ctx context.Context) []byte
	// Setting/PutSetting persist the durable one-shot claim record.
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, value any) error
}

// PVactBinding is the lark chat-state side: the exact target a card message was bound to and the current feature
// switches. ResolvePVactBinding returns ok=false when the card message has no exact binding; callers must never fall
// back to the chat's current target.
type PVactBinding interface {
	ResolvePVactBinding(ctx context.Context, cardMessageID string) (target assistantwire.ChatTarget, features assistantwire.FeishuFeatures, ok bool)
}

// PVactRun executes one decoded, authenticated pvact press through the same owner-message path a normal inbound Feishu
// message uses. It returns the toast kind and localized text. All security gates run before the durable claim and any
// SendParams/run side effect.
func PVactRun(ctx context.Context, a *CardAction, host PVactHost, binding PVactBinding) (kind, text string) {
	l := i18n.ZhHans
	if host != nil {
		l = host.Lang(ctx)
	}
	expired := func() (string, string) {
		return "info", i18n.T(l, "assistant-feishu_cards.card_expired")
	}
	if host == nil || binding == nil || a == nil {
		return expired()
	}
	cardMessageID := strings.TrimSpace(a.Context.MessageID)
	if cardMessageID == "" {
		return expired() // no message id: never synthesize a ReplyTo
	}
	ref, ok := decodeViewActionCard(a)
	if !ok {
		return expired()
	}
	// Owner proof first (cheap, no RPC): reject unauthenticated callbacks before resolving anything, so a forged
	// group/foreign press cannot trigger a feishu.status RPC or a stray card_expired note in some chat.
	if !VerifiedOwnerProofFromContext(ctx) {
		return expired()
	}
	// Exact binding only: an unbound/evicted card must not route to b.st.Current.
	target, features, bound := binding.ResolvePVactBinding(ctx, cardMessageID)
	if !bound {
		return expired()
	}
	// The same Main/Agents gate every other owner action uses; a failed feature read fails closed (zero switches).
	if err := BotAllowed(l, features.Main, features.Agents, target.Agent()); err != nil {
		return "error", err.Error()
	}
	key := host.PVactKey(ctx)
	if !ref.valid(key, PVactTargetKey(target)) {
		return expired()
	}
	clientID := pvactMessageID(ref, cardMessageID)
	// Resolve is read-only: a failure here burns nothing and the owner may press again.
	rt, err := host.ResolveTarget(ctx, target)
	if err != nil {
		return "error", i18n.T(l, "assistant-feishu_cards.press_not_sent", i18n.Args{"error": clipViewActionError(err)})
	}
	// Durable one-shot claim immediately before the side-effectful delivery (SendParams/approval detach/run start).
	// Once taken it stays: even a failed StartRun must not let a replay re-run those side effects (the stable client id
	// and the hub send guard cover the uncertain delivery). Duplicates get already_handled.
	claimed, err := claimPVact(ctx, host, clientID)
	if err != nil {
		return "error", i18n.T(l, "assistant-feishu_cards.press_not_sent", i18n.Args{"error": clipViewActionError(err)})
	}
	if !claimed {
		return "info", i18n.T(l, "assistant-feishu_cards.already_handled")
	}
	if err := host.StartRun(ctx, rt, target, clientID, ref.Reply, nil, "", "",
		map[string]string{PVactReplyToExt: cardMessageID}, nil); err != nil {
		return "error", i18n.T(l, "assistant-feishu_cards.press_not_sent", i18n.Args{"error": clipViewActionError(err)})
	}
	return "success", i18n.T(l, "assistant-feishu_cards.view_action_sent")
}

// pvactClaims is the durable processed-button record: stable client identity -> claim time (unix seconds).
type pvactClaims map[string]int64

// pvactClaimMu serializes the claim read-modify-write in this process: two different buttons pressed concurrently
// (same card A/B or two cards) run on independent goroutines, and an unsynchronized Setting→PutSetting would let the
// later writer's stale map drop the earlier button's claim, silently defeating the one-shot guarantee on redelivery.
var pvactClaimMu sync.Mutex

// claimPVact records id as consumed. It returns false when id was already claimed (a replay). A storage error is
// returned so the caller fails closed instead of double-sending.
func claimPVact(ctx context.Context, host PVactHost, id string) (bool, error) {
	pvactClaimMu.Lock()
	defer pvactClaimMu.Unlock()
	var claims pvactClaims
	ok, err := host.Setting(ctx, PVactClaimSetting, &claims)
	if err != nil {
		return false, err
	}
	if !ok || claims == nil {
		claims = pvactClaims{}
	}
	now := time.Now().Unix()
	for k, at := range claims {
		if now-at > int64(pvactClaimTTL.Seconds()) {
			delete(claims, k)
		}
	}
	if _, done := claims[id]; done {
		return false, nil
	}
	claims[id] = now
	for len(claims) > pvactClaimMax {
		var oldest string
		var oldestAt int64
		for k, at := range claims {
			if oldest == "" || at < oldestAt {
				oldest, oldestAt = k, at
			}
		}
		delete(claims, oldest)
	}
	if err := host.PutSetting(ctx, PVactClaimSetting, claims); err != nil {
		return false, err
	}
	return true, nil
}

func clipViewActionError(err error) string {
	if err == nil {
		return ""
	}
	return clipRunes(oneLine(err.Error()), 160)
}
