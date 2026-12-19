package sharedelegation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	HandoffTurnMost = 2000
	HumanWordsMost  = 256
	HumanSendsMost  = 64
	HumanSendsKeep  = 24 * time.Hour
)

// TurnToken binds one verified human turn message to the hub-minted
// share_delegation_turns token and the admitted owner identity.
type TurnToken struct {
	token        string
	issuer       string
	ownerSubject string
}

// NewTurnToken constructs an immutable TurnToken.
func NewTurnToken(token, issuer, ownerSubject string) TurnToken {
	return TurnToken{token: token, issuer: issuer, ownerSubject: ownerSubject}
}

func (t TurnToken) Token() string        { return t.token }
func (t TurnToken) Issuer() string       { return t.issuer }
func (t TurnToken) OwnerSubject() string { return t.ownerSubject }

type bookEntry struct {
	tok TurnToken
	at  time.Time
}

// Book tracks hub-vouched share delegation tokens in memory by (session, client_msg_id).
// Entries are write-once per message ID until explicitly cleared (on markReplyOnly or voidSend).
type Book struct {
	mu sync.Mutex
	m  map[string]map[string]bookEntry
}

func (b *Book) Set(session, id string, tok TurnToken) {
	if session == "" || id == "" || tok.token == "" || tok.issuer == "" || tok.ownerSubject == "" {
		return
	}
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string]map[string]bookEntry{}
	}
	ids := b.m[session]
	if ids == nil {
		for k, other := range b.m {
			fresh := false
			for _, e := range other {
				if now.Sub(e.at) <= HumanSendsKeep {
					fresh = true
					break
				}
			}
			if !fresh {
				delete(b.m, k)
			}
		}
		ids = map[string]bookEntry{}
		b.m[session] = ids
	}
	for k, e := range ids {
		if now.Sub(e.at) > HumanSendsKeep {
			delete(ids, k)
		}
	}
	if _, exists := ids[id]; exists {
		return
	}
	if len(ids) >= HumanSendsMost {
		oldest, oldestAt := "", time.Time{}
		for k, e := range ids {
			if oldest == "" || e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		if oldest != "" {
			delete(ids, oldest)
		}
	}
	ids[id] = bookEntry{tok: tok, at: now}
}

func (b *Book) Clear(session, id string) {
	if session == "" || id == "" {
		return
	}
	b.mu.Lock()
	if ids := b.m[session]; ids != nil {
		delete(ids, id)
		if len(ids) == 0 {
			delete(b.m, session)
		}
	}
	b.mu.Unlock()
}

func (b *Book) Get(session, id string) (TurnToken, bool) {
	if session == "" || id == "" {
		return TurnToken{}, false
	}
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.m[session][id]
	if !ok || now.Sub(e.at) > HumanSendsKeep {
		return TurnToken{}, false
	}
	return e.tok, true
}

// TurnHost provides live conversation provenance checks without coupling this
// application package to the assistant root package.
type TurnHost interface {
	Unattended(ctx context.Context, machine, session string) bool
	UserOpened(ctx context.Context, session string) bool
	FetchLastTurnItems(ctx context.Context, machine, session string) ([]proto.Item, error)
	MatchHumanSend(session, clientMsgID, text string, picture bool, line string) (TurnToken, bool)
	MatchFirstHumanSend(session, text, line string) (TurnToken, bool)
	FirstReplySendID() string
}

// VerifiedTurn is the live-verified turn provenance eligible for Step 1
// pending-claim candidate attribution (never direct ownership).
type VerifiedTurn struct {
	request      devicewire.ShareDelegationRequest
	issuer       string
	ownerSubject string
}

func (v VerifiedTurn) Request() devicewire.ShareDelegationRequest { return v.request }
func (v VerifiedTurn) Issuer() string                             { return v.issuer }
func (v VerifiedTurn) OwnerSubject() string                       { return v.ownerSubject }

// VerifyTurn checks that the current turn of (convMachine, convSession) is a
// user-opened, non-unattended turn whose non-tool-result user messages are all
// hub-vouched inputs from a single enrolled owner. Any external item, scheduled
// prompt, mixed owner, or TOCTOU unattended transition fails closed.
func VerifyTurn(ctx context.Context, host TurnHost, convMachine, convSession string) (VerifiedTurn, bool) {
	if host == nil || convMachine == "" || convSession == "" {
		return VerifiedTurn{}, false
	}
	if host.Unattended(ctx, convMachine, convSession) {
		return VerifiedTurn{}, false
	}
	if !host.UserOpened(ctx, convSession) {
		return VerifiedTurn{}, false
	}
	items, err := host.FetchLastTurnItems(ctx, convMachine, convSession)
	if err != nil || len(items) == 0 || len(items) >= HandoffTurnMost {
		return VerifiedTurn{}, false
	}
	first := items[0]
	if first.Role != "user" || (first.Kind != proto.KindText && first.Kind != proto.KindImage) || first.Queued {
		return VerifiedTurn{}, false
	}
	var picked TurnToken
	var pickedID string
	matched := false
	for idx, it := range items {
		if it.Role != "user" || it.Kind == proto.KindToolResult || it.ToolUseID != "" {
			continue
		}
		if isExternalTurnItem(it) {
			return VerifiedTurn{}, false
		}
		line := HandoffLine(it.ID)
		var tok TurnToken
		var id string
		var ok bool
		switch it.Kind {
		case proto.KindImage:
			if it.ClientMsgID == "" {
				return VerifiedTurn{}, false
			}
			tok, ok = host.MatchHumanSend(convSession, it.ClientMsgID, "", true, line)
			id = it.ClientMsgID
		case proto.KindText:
			if it.ClientMsgID != "" {
				tok, ok = host.MatchHumanSend(convSession, it.ClientMsgID, it.Text, false, line)
				id = it.ClientMsgID
			} else if idx == 0 {
				tok, ok = host.MatchFirstHumanSend(convSession, it.Text, line)
				id = host.FirstReplySendID()
			}
		default:
			return VerifiedTurn{}, false
		}
		if !ok || tok.token == "" || tok.issuer == "" || tok.ownerSubject == "" || id == "" {
			return VerifiedTurn{}, false
		}
		if matched && (tok.issuer != picked.issuer || tok.ownerSubject != picked.ownerSubject) {
			return VerifiedTurn{}, false
		}
		if !matched {
			picked, pickedID, matched = tok, id, true
		}
	}
	if !matched {
		return VerifiedTurn{}, false
	}
	if host.Unattended(ctx, convMachine, convSession) {
		return VerifiedTurn{}, false
	}
	return VerifiedTurn{
		request: devicewire.ShareDelegationRequest{
			Kind:                devicewire.ShareDelegationTurnCandidate,
			Token:               picked.token,
			ConversationMachine: wireids.MachineID(convMachine),
			ConversationSession: wireids.SessionID(convSession),
			ClientMsgID:         wireids.ClientMsgID(pickedID),
		},
		issuer:       picked.issuer,
		ownerSubject: picked.ownerSubject,
	}, true
}

func isExternalTurnItem(it proto.Item) bool {
	if it.Source != nil || it.Injected != nil || it.From != "" || it.Task != nil || it.Wake {
		return true
	}
	if prompts.ItemSource(it) != nil {
		return true
	}
	if it.Kind == proto.KindText && it.Text != "" {
		if prompts.ItemSource(proto.Item{Role: "user", Kind: proto.KindText, Text: it.Text}) != nil {
			return true
		}
	}
	return false
}

// IsHumanTurn verifies every non-tool-result user message in items via match.
func IsHumanTurn(items []proto.Item, match func(id, words string, picture bool, line string) bool) bool {
	if len(items) == 0 || len(items) >= HandoffTurnMost {
		return false
	}
	first := items[0]
	if first.Role != "user" || (first.Kind != proto.KindText && first.Kind != proto.KindImage) || first.Queued {
		return false
	}
	for _, it := range items {
		if it.Role != "user" || it.Kind == proto.KindToolResult || it.ToolUseID != "" {
			continue
		}
		if isExternalTurnItem(it) {
			return false
		}
		words := it.Text
		if it.Kind == proto.KindImage {
			words = ""
		}
		if !match(it.ClientMsgID, words, it.Kind == proto.KindImage, HandoffLine(it.ID)) {
			return false
		}
	}
	return true
}

// WithoutContext strips context blocks and view errors for human-send matching.
func WithoutContext(text string) string {
	return transcript.ViewErrorsRe.ReplaceAllString(compat.StripContextBlocks(text, "", false), "")
}

// HandoffLine returns the transcript line key before the last "#".
func HandoffLine(id string) string {
	if i := strings.LastIndexByte(id, '#'); i >= 0 {
		return id[:i]
	}
	return id
}

// HumanWords joins text's whitespace-separated words with single spaces, cut to
// at most most bytes on a rune boundary.
func HumanWords(text string, most int) string {
	w := strings.Join(strings.Fields(text), " ")
	if len(w) <= most {
		return w
	}
	cut := most
	for cut > 0 && !utf8.RuneStart(w[cut]) {
		cut--
	}
	return w[:cut]
}

// HandoffStarts formats the launcher clause of a secret hand-off card summary.
func HandoffStarts(l i18n.Lang, kind proto.HandoffLauncherKind, shown string) string {
	switch kind {
	case proto.HandoffLauncherScript:
		return i18n.T(l, "assistant-secret_handoff.starts_script", i18n.Args{"path": shown})
	case proto.HandoffLauncherFunction:
		return i18n.T(l, "assistant-secret_handoff.starts_function", i18n.Args{"name": shown})
	case proto.HandoffLauncherAlias:
		return i18n.T(l, "assistant-secret_handoff.starts_alias", i18n.Args{"name": shown})
	case proto.HandoffLauncherShell:
		return i18n.T(l, "assistant-secret_handoff.starts_shell", i18n.Args{"name": shown})
	}
	return ""
}

// HandoffSummary formats the one-line summary of a secret hand-off card.
func HandoffSummary(l i18n.Lang, count int, agent, machine string) string {
	if strings.TrimSpace(agent) == "" {
		return i18n.T(l, "assistant-secret_handoff.summary_unnamed", i18n.Args{"count": count, "machine": machine})
	}
	return i18n.T(l, "assistant-secret_handoff.summary", i18n.Args{"count": count, "agent": agent, "machine": machine})
}

// HandoffWaitText rounds a hand-off card wait duration for model feedback.
func HandoffWaitText(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	r := d.Round(time.Second)
	if r >= time.Minute && r%time.Minute == 0 {
		return strings.TrimSuffix(r.String(), "0s")
	}
	return r.String()
}

// HandoffExpiredMessage builds the model-facing message for an expired hand-off card.
func HandoffExpiredMessage(waited time.Duration, pushErr error, held bool, reason string, devices *int, pushed bool) string {
	head := fmt.Sprintf("The hand-off card expired unanswered after %s.", HandoffWaitText(waited))
	const pending = "; the card stayed pending in the app until it expired."
	switch {
	case !pushed:
		return head + " The user did not respond on iPhone or the web before it expired."
	case pushErr != nil:
		return head + " Its push notification could not be delivered" + pending
	case held && reason != "":
		return head + fmt.Sprintf(" Its push notification was held back (%s)", reason) + pending
	case held:
		return head + " Its push notification was held back" + pending
	case devices != nil && *devices == 0 && reason == "no_device":
		return head + " No device could receive its push notification, so the user was not alerted while the app was closed."
	case devices != nil && *devices == 0 && reason == "filtered":
		return head + " The user's notification settings filtered out its push notification, so the user was not alerted while the app was closed."
	case devices != nil && *devices == 0:
		return head + " No device took its push notification, so the user may not have been alerted while the app was closed."
	}
	return head + " The user did not respond on iPhone or the web before it expired."
}

// TurnBinder binds a one-time conversation start proof to a hub turn token.
type TurnBinder interface {
	BindShareTurn(context.Context, assistantwire.ShareBindTurnParams) (assistantwire.ShareBindTurnResult, error)
}

// BindConversationTurn consumes a one-time start proof from ctx via binder and
// records the returned turn token in book under firstID.
func BindConversationTurn(ctx context.Context, binder TurnBinder, book *Book, machine, session, firstID string) {
	proof := assistantwire.ShareTurnStartProofOf(ctx)
	if proof == "" || binder == nil || book == nil || machine == "" || session == "" || firstID == "" {
		return
	}
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	res, err := binder.BindShareTurn(bctx, assistantwire.ShareBindTurnParams{
		Proof:               proof,
		ConversationMachine: wireids.MachineID(machine),
		ConversationSession: wireids.SessionID(session),
		ClientMsgID:         wireids.ClientMsgID(firstID),
	})
	if err == nil && res.Bound && res.Token != "" && res.Caller.OwnerSubject != "" {
		book.Set(session, firstID, NewTurnToken(res.Token, res.Caller.Issuer, res.Caller.OwnerSubject))
	}
}

// ClassifyMachineLauncher classifies a computer-listed Claude launcher for secret hand-off cards.
func ClassifyMachineLauncher(l proto.Launcher) (proto.HandoffLauncherKind, string, bool) {
	shown := l.Name
	switch {
	case l.Source == "path":
		if l.Path != "" {
			shown = l.Path
		}
		return proto.HandoffLauncherScript, shown, true
	case l.Source != "" && l.Source != "zshrc":
		return "", "", false
	case l.ShellKind == proto.LauncherShellFunction:
		return proto.HandoffLauncherFunction, shown, true
	case l.ShellKind == proto.LauncherShellAlias:
		return proto.HandoffLauncherAlias, shown, true
	default:
		return proto.HandoffLauncherShell, shown, true
	}
}

// ValidateSecretValue returns the failure code for a resolved secret env value, or "" if valid.
func ValidateSecretValue(val string) string {
	switch {
	case len(val) < proto.SecretEnvValueLeast:
		return "too_short"
	case len(val) > proto.SecretEnvValueMost:
		return "too_long"
	case !utf8.ValidString(val) || strings.ContainsRune(val, 0):
		return "not_text"
	default:
		return ""
	}
}

// CheckSecretEnvArg refuses agent_start arguments whose secret_env is not a string map.
func CheckSecretEnvArg(args json.RawMessage) error {
	var a struct {
		SecretEnv json.RawMessage `json:"secret_env"`
	}
	if json.Unmarshal(args, &a) != nil || len(a.SecretEnv) == 0 || string(a.SecretEnv) == "null" {
		return nil
	}
	var env map[string]string
	if err := json.Unmarshal(a.SecretEnv, &env); err != nil {
		return errors.New("secret_env must be an object of variable names to references (strings)")
	}
	return nil
}

// WithoutSecretEnv strips secret_env from agent_start JSON arguments before showing them on a card.
func WithoutSecretEnv(args json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return args
	}
	if _, ok := m["secret_env"]; !ok {
		return args
	}
	delete(m, "secret_env")
	out, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return out
}

// HandoffWords returns non-empty parts from parts.
func HandoffWords(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParseSecretEnvVars validates secret_env names and references and returns parallel sorted slices.
func ParseSecretEnvVars(env map[string]string, hasScheme func(string) bool) ([]string, []string, error) {
	if len(env) == 0 || len(env) > proto.SecretEnvMost {
		return nil, nil, fmt.Errorf("secret_env takes 1 to %d variables", proto.SecretEnvMost)
	}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	slices.Sort(names)
	refs := make([]string, 0, len(names))
	for _, name := range names {
		if why := compat.SecretEnvNameProblem(name); why != "" {
			return nil, nil, fmt.Errorf("secret_env %q: %s", name, why)
		}
		ref := strings.TrimSpace(env[name])
		if !hasScheme(ref) {
			return nil, nil, fmt.Errorf("secret_env %s: the value must be a reference such as op://vault/item/field, never a secret itself", name)
		}
		refs = append(refs, ref)
	}
	return names, refs, nil
}

// FormatHandoffGranted formats the post-approval secret_env summary line.
func FormatHandoffGranted(resultsJSON []byte, approvedBy string) string {
	by := "approved on the user's device"
	if approvedBy == "rule" {
		by = "by the user's Always rule"
	}
	return fmt.Sprintf(" Its environment has the secrets for this run only (%s); never print or log them. secret_env: %s", by, resultsJSON)
}

// HandoffUnapprovedAnswer formats the declined/expired agent_start answer when a
// secret hand-off card was not approved by a hub-vouched device.
func HandoffUnapprovedAnswer(names []string, expired, approves bool, waited time.Duration, pushErr error, held bool, reason string, devices *int, pushed bool) string {
	status, why := "declined", "The user declined handing over the secrets."
	switch {
	case expired:
		status, why = "expired", HandoffExpiredMessage(waited, pushErr, held, reason, devices, pushed)
	case approves:
		why = "The hand-off was not approved on iPhone or the web."
	}
	type item struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	out := make([]item, len(names))
	for i, n := range names {
		out[i] = item{Name: n, Status: status}
	}
	b, _ := json.Marshal(out)
	return why + " No agent was started. secret_env: " + string(b)
}
