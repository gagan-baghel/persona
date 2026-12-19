package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/botport"

	"github.com/nwverse/persona/server/internal/collabport"
	"github.com/nwverse/persona/server/internal/collabwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The single Feishu bot accepts the paired owner's @bot /roundtable requests. Each request
// needs approval from an owner device for the exact destination and seats. Only fixed status
// notices go out automatically. Sharing a chair summary requires a separate review (#24839).
const (
	collabLarkKey = "collab.lark"
	// collabLarkMaxBindings caps the remembered topics; the oldest binding goes first.
	collabLarkMaxBindings = 500
	// Keep the engine listener independent of the network.
	collabLarkQueue = 256
)

// collabLarkState is the saved setting and the topics bound so far.
type collabLarkState struct {
	// Use a distinct persistence key. A rollback must not treat a switch that only
	// accepts requests as permission to post every statement to every destination.
	Enabled         bool                `json:"accept_requests,omitempty"`
	Requests        []collabLarkRequest `json:"requests,omitempty"`
	Seen            []string            `json:"seen,omitempty"`
	TemplateGroupID collabwire.GroupID  `json:"template_group_id,omitempty"`
	Bindings        []collabLarkBinding `json:"bindings,omitempty"`
}

// collabLarkBinding ties Feishu to one collab group. In a topic group chat (Mode collabLarkTopic, or "" as first
// saved) it is one topic: replies go under its first message, in its thread. In an ordinary group chat
// (collabLarkChat) it is the chat itself: its current table is the one RootID opened, every reply quotes that
// message in the chat's main stream, and a new "/roundtable" moves RootID on.
type collabLarkBinding struct {
	FollowupID   collabwire.GroupRunID     `json:"followup_id,omitempty"`
	FollowupDone bool                      `json:"followup_done,omitempty"`
	ID           string                    `json:"id,omitempty"`
	Pair         string                    `json:"pair,omitempty"`
	RunID        collabwire.GroupRunID     `json:"run_id,omitempty"`
	Status       int                       `json:"status,omitempty"`
	Candidate    collabwire.GroupMessageID `json:"candidate,omitempty"`
	Position     int64                     `json:"position,omitempty"`
	Outstanding  int                       `json:"outstanding,omitempty"`
	ChatID       string                    `json:"chat_id"`
	RootID       string                    `json:"root_id"`
	Mode         string                    `json:"mode,omitempty"`
	GroupID      collabwire.GroupID        `json:"group_id"`
	CreatedAt    time.Time                 `json:"created_at"`
}

// The two kinds of group chat the liaison tells apart. The persisted mode
// literals are defined once in collabport.
const (
	collabLarkTopic = collabport.LarkModeTopic
	collabLarkChat  = collabport.LarkModeChat
)

// inThread says the binding's replies go in its root's thread (a topic group chat).
func (b collabLarkBinding) inThread() bool { return collabport.LarkInThread(b.Mode) }

// How long a chat's kind is trusted once read, and once it could not be read.
const (
	collabLarkKindTTL     = time.Hour
	collabLarkKindMissTTL = 5 * time.Minute
)

type collabLarkKind struct {
	mode string
	at   time.Time
	ttl  time.Duration
}

// collabLarkView is the setting as the apps read and write it.
type collabLarkView struct {
	Requests        []collabLarkRequestView `json:"requests"`
	Bindings        []collabLarkBindingView `json:"bindings"`
	Enabled         bool                    `json:"enabled"`
	TemplateGroupID collabwire.GroupID      `json:"template_group_id"`
	Topics          int                     `json:"topics"`
}

// collabLark is the liaison's own state, beside collabHost (its own lock: the engine's listener reads it).
type collabLark struct {
	// Serialize inbound commands and owner decisions. The engine listener only takes mu.
	bindMu sync.Mutex
	mu     sync.Mutex
	known  bool
	state  collabLarkState

	queue chan collabLarkOut
	busy  int // queued and not yet relayed (collabLarkIdle)

	// kinds caches each chat's kind (collabLarkChatMode).
	kinds map[string]collabLarkKind
}

// collabLarkChatMode is the chat's kind: a topic group chat (chat_mode "topic" or group_message_type "thread") or an
// ordinary one. It is read from Feishu once an hour per chat. An unknown kind cannot authorize a wider audience,
// and is asked again after a few minutes.
func (h *Manager) collabLarkChatMode(ctx context.Context, api botport.Client, chatID string) string {
	l := &h.collabLark
	now := time.Now()
	l.mu.Lock()
	if k, ok := l.kinds[chatID]; ok && now.Sub(k.at) < k.ttl {
		l.mu.Unlock()
		return k.mode
	}
	l.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	k := collabLarkKind{at: now, ttl: collabLarkKindTTL}
	chatMode, msgType, err := api.ChatKind(cctx, chatID)
	switch {
	case err != nil:
		h.logf("collab: could not verify the kind of Feishu chat %s: %v", chatID, err)
		k.ttl = collabLarkKindMissTTL
	case strings.EqualFold(chatMode, "topic") || strings.EqualFold(msgType, "thread"):
		k.mode = collabLarkTopic
	case strings.EqualFold(chatMode, "group"):
		k.mode = collabLarkChat
	default:
		k.ttl = collabLarkKindMissTTL
	}
	l.mu.Lock()
	if l.kinds == nil {
		l.kinds = map[string]collabLarkKind{}
	}
	if len(l.kinds) > collabLarkMaxBindings {
		clear(l.kinds)
	}
	l.kinds[chatID] = k
	l.mu.Unlock()
	return k.mode
}

type collabLarkOut struct {
	followup collabwire.GroupRunID
	binding  collabLarkBinding
	message  collabwire.GroupMessageID
	status   int
}

var (
	errCollabLarkValue = i18n.Err("hub-collab.lark_value")
	// The template/roster rule's localized sentinel now lives with the pure
	// rule in collabport; this alias keeps the manager's call sites and the
	// error identity (same i18n key) unchanged.
	errCollabLarkTemplate = collabport.ErrLarkTemplate
)

// collabLarkLoad is the saved state, read once.
func (h *Manager) collabLarkLoad(ctx context.Context) (collabLarkState, error) {
	l := &h.collabLark
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.known {
		return l.state, nil
	}
	if h.store != nil {
		var st collabLarkState
		if _, err := h.store.Setting(ctx, collabLarkKey, &st); err != nil {
			return collabLarkState{}, err
		}
		// Old bindings were granted under blanket consent. Preserve the Messages
		// history but never interpret those bindings as a scoped grant.
		st.Bindings = slices.DeleteFunc(st.Bindings, func(b collabLarkBinding) bool { return b.ID == "" || b.Pair == "" || b.RunID == "" })
		l.state = st
	}
	l.known = true
	return l.state, nil
}

// collabLarkSaveLocked saves next and keeps it only once it is saved (called under collabLark.mu).
func (h *Manager) collabLarkSaveLocked(ctx context.Context, next collabLarkState) error {
	if h.store != nil {
		if err := h.store.PutSetting(ctx, collabLarkKey, next); err != nil {
			return err
		}
	}
	h.collabLark.state, h.collabLark.known = next, true
	return nil
}

func (h *Manager) collabLarkRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/settings/collab/lark", h.collabLarkHTTP)
	api.HandleFunc("PUT /api/v1/settings/collab/lark", h.collabLarkHTTP)
}

func (h *Manager) collabLarkHTTP(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r.Context())
	if p.Role != roleFull || p.Paired || p.Extension != "" {
		writeErr(w, http.StatusForbidden, errCollabFullAccess)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		st, err := h.collabLarkLoad(ctx)
		if err != nil {
			h.logf("collab: reading the Feishu liaison: %v", err)
			writeErrCode(w, http.StatusServiceUnavailable, "collab_unavailable", errCollabUnavailable)
			return
		}
		writeJSON(w, h.collabLarkView(ctx, st))
		return
	}
	// The owner must review the destination and any content from a signed-in device.
	if !byOwnDevice(ctx) {
		writeErrCode(w, http.StatusForbidden, codeMessagingWriteNeedsDevice, errCollabNeedsDevice)
		return
	}
	var in collabLarkChange
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeBodyErr(w, err, errCollabLarkValue)
		return
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF || !in.valid() {
		writeBodyErr(w, err, errCollabLarkValue)
		return
	}
	l := &h.collabLark
	l.bindMu.Lock()
	defer l.bindMu.Unlock()
	cur, err := h.collabLarkLoad(ctx)
	if err != nil {
		h.logf("collab: reading the Feishu liaison: %v", err)
		writeErrCode(w, http.StatusServiceUnavailable, "collab_unavailable", errCollabUnavailable)
		return
	}
	if in.Enabled == nil && in.TemplateGroupID == nil {
		if err := h.collabLarkDecide(ctx, cur, in); err != nil {
			h.logf("collab: Feishu decision: %v", err)
			writeErr(w, http.StatusConflict, errCollabLarkDecision)
			return
		}
		st, _ := h.collabLarkLoad(ctx)
		writeJSON(w, h.collabLarkView(ctx, st))
		return
	}
	next := cur
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if in.TemplateGroupID != nil {
		next.TemplateGroupID = collabwire.GroupID(strings.TrimSpace(string(*in.TemplateGroupID)))
	}
	if next.Enabled {
		// On needs collaboration on and a template that can hold a roundtable: a chair and someone to speak.
		if !h.collabReady(w, r) {
			return
		}
		eng, _, _, err := h.collabEngine(ctx)
		if err != nil {
			h.logf("collab: starting: %v", err)
			writeErrCode(w, http.StatusServiceUnavailable, "collab_unavailable", errCollabUnavailable)
			return
		}
		if _, err := collabport.LarkSeats(ctx, eng, next.TemplateGroupID); err != nil {
			writeErr(w, http.StatusBadRequest, errCollabLarkTemplate)
			return
		}
	}
	l.mu.Lock()
	next.Bindings = l.state.Bindings
	revoking := !next.Enabled || next.TemplateGroupID != cur.TemplateGroupID
	if revoking {
		next.Bindings = nil
		next.Requests = nil
	}
	err = h.collabLarkSaveLocked(ctx, next)
	l.mu.Unlock()
	if err != nil {
		h.logf("collab: saving the Feishu liaison: %v", err)
		writeErrCode(w, http.StatusServiceUnavailable, "collab_unavailable", errCollabUnavailable)
		return
	}
	if revoking {
		if err := h.collabLarkStopGranted(ctx, cur.Bindings); err != nil {
			writeErrCode(w, http.StatusServiceUnavailable, "collab_unavailable", errCollabUnavailable)
			return
		}
	}
	writeJSON(w, h.collabLarkView(ctx, next))
}

// collabLarkWords keeps the botcard-specific mention extraction in the manager:
// the neutral rule (mentioned by the bot's open id, then trim the leading @)
// lives in collabport.
func collabLarkWords(content botcard.Content, mentions []botcard.Mention, botID string) (string, bool) {
	if botID == "" {
		return "", false
	}
	mentioned := mentionsBot(mentions, botID)
	stripped := content.StripLeadingMentions(mentions, func(m botcard.Mention) bool { return m.ID.OpenID == botID })
	return collabport.LarkWords(stripped, mentioned)
}

func (b collabLarkBinding) matchesDestination(chatID, rootID, mode string) bool {
	return collabport.LarkMatchesDestination(b.ChatID, b.RootID, b.Mode, chatID, rootID, mode)
}

// collabLarkBindingFor is the binding of a topic (chatID, rootID) of a topic group chat, or of an ordinary group
// chat (mode collabLarkChat; rootID is not looked at).
func (h *Manager) collabLarkBindingFor(chatID, rootID, mode string) (collabLarkBinding, bool) {
	l := &h.collabLark
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.state.Bindings {
		if b.matchesDestination(chatID, rootID, mode) {
			return b, true
		}
	}
	return collabLarkBinding{}, false
}

// collabLarkHasChat says some binding is in chatID: only then is the owner's @ there more than a new table's command.
func (h *Manager) collabLarkHasChat(chatID string) bool {
	l := &h.collabLark
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.state.Bindings, func(b collabLarkBinding) bool { return b.ChatID == chatID })
}

// botCollabRoundtable handles only the paired owner's explicit command. A new
// table always waits for owner approval, even in a previously approved topic.
func (h *Manager) botCollabRoundtable(api botport.Client, set FeishuBotSettings, ev botcard.MessageEvent) bool {
	msg := ev.Message
	if msg.ChatType != "group" || ev.Sender.SenderType != "user" || set.Owner == nil || ev.Sender.SenderID.OpenID != set.Owner.OpenID ||
		msg.MessageType != "text" && msg.MessageType != "post" || msg.MessageID == "" || msg.ChatID == "" || len(msg.Mentions) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := h.collabLarkLoad(ctx)
	if err != nil {
		h.logf("collab: reading the Feishu liaison: %v", err)
		return false
	}
	if !st.Enabled {
		return false
	}
	content := botcard.ParseContent(msg.MessageType, msg.Content, msg.Mentions)
	if content.Forward {
		return false
	}
	// Cheap first, from the text alone: when this chat has no bound table, anything that
	// cannot open one is not asked about the bot at all.
	if !h.collabLarkHasChat(msg.ChatID) {
		if _, _, ok := collabport.LarkCommand(collabport.LarkTrim(content.StripLeadingMentions(msg.Mentions, nil))); !ok {
			return false
		}
	}
	words, ok := collabLarkWords(content, msg.Mentions, h.botOpenID(api))
	if !ok {
		return false
	}
	topic, names, opening := collabport.LarkCommand(words)
	kind, _, _ := collabport.LarkInterjection(words)
	if !opening && kind == collabport.LarkKindTakeover && strings.HasPrefix(words, "/") {
		return false
	}
	l := &h.collabLark
	l.bindMu.Lock()
	defer l.bindMu.Unlock()
	st, err = h.collabLarkLoad(ctx)
	if err != nil {
		h.logf("collab: reading the Feishu liaison: %v", err)
		return false
	}
	if !st.Enabled || !opening && !h.collabLarkHasChat(msg.ChatID) {
		return false
	}
	if slices.Contains(st.Seen, msg.MessageID) {
		return true
	}
	if on, err := h.collabOn(ctx); err != nil || !on {
		return true
	}
	mode := h.collabLarkChatMode(ctx, api, msg.ChatID)
	if msg.ThreadID != "" {
		mode = collabLarkTopic
	}
	if mode == "" {
		return true
	}
	root := msg.RootID
	if root == "" || mode == collabLarkChat {
		root = msg.MessageID
	}
	binding, bound := h.collabLarkBindingFor(msg.ChatID, root, mode)
	if !opening && !bound {
		return false
	}
	pair := collabLarkPair(set)
	if pair == "" || !opening && binding.Pair != pair || h.collabLarkClient(ctx, pair, msg.ChatID) == nil {
		return true
	}
	eng, _, _, err := h.collabEngine(ctx)
	if err != nil {
		return true
	}
	if opening {
		req, err := newCollabLarkRequest(ctx, eng, st.TemplateGroupID, topic, names)
		if err != nil {
			return true
		}
		req.Pair, req.ChatID, req.RootID, req.Mode = pair, msg.ChatID, root, mode
		st.Requests = append(slices.Clone(st.Requests), req)
		if len(st.Requests) > collabLarkMaxRequests {
			st.Requests = st.Requests[1:]
		}
	} else if mode == collabLarkChat && kind == collabport.LarkKindTakeover {
		if g, err := eng.GetGroup(ctx, binding.GroupID); err != nil || g.ActiveRunID == "" {
			return false
		}
	}
	// Claim before any side effect, including the request itself. The application's
	// normal in-memory event filter does not survive a manager restart.
	l.mu.Lock()
	next := l.state
	next.Seen = append(slices.Clone(next.Seen), msg.MessageID)
	if len(next.Seen) > collabLarkSeen {
		next.Seen = next.Seen[1:]
	}
	next.Requests = st.Requests
	err = h.collabLarkSaveLocked(ctx, next)
	l.mu.Unlock()
	if err != nil || opening {
		return true
	}
	note := func(text string) { h.collabLarkPost(binding, "note:"+msg.MessageID, text) }
	h.collabLarkInterject(ctx, eng, binding, msg.MessageID, words, h.userLang(), note)
	return true
}

// collabLarkInterject acts on the owner's words in a bound topic (#24839): stop, summary, ask, or a takeover.
func (h *Manager) collabLarkInterject(ctx context.Context, eng collabport.Engine, binding collabLarkBinding, messageID, words string,
	lang i18n.Lang, note func(string)) {
	group := binding.GroupID
	g, err := eng.GetGroup(ctx, group)
	if err != nil {
		h.logf("collab: the group of a Feishu topic: %v", err)
		note(i18n.T(lang, "hub-collab.unavailable"))
		return
	}
	// A web-only run in this group's history never belongs to this grant.
	if g.ActiveRunID != "" && !binding.owns(g.ActiveRunID) {
		return
	}
	reason := i18n.T(lang, "hub-collab.lark_from_feishu")
	kind, name, extra := collabport.LarkInterjection(words)
	switch kind {
	case collabport.LarkKindStop:
		if g.ActiveRunID == "" {
			note(i18n.T(lang, "hub-collab.lark_nothing_running"))
			return
		}
		if _, _, err := eng.EndRun(ctx, group, g.ActiveRunID, collabOwnerID, reason); err != nil {
			h.logf("collab: stopping %s from Feishu: %v", g.ActiveRunID, err)
			note(i18n.T(lang, "hub-collab.unavailable"))
			return
		}
		// EndRun emits the terminal receipt.
	case collabport.LarkKindSummary:
		// Only the approved run's feedback window can issue a chair turn.
		// A request during another turn must not cancel it or bypass approval.
		run, err := eng.GetRun(ctx, binding.RunID)
		if err != nil || run.GroupID != group || g.ActiveRunID != binding.RunID || run.Status != collabwire.GroupRunStatusRunning {
			note(i18n.T(lang, "hub-collab.lark_nothing_running"))
			return
		}
		if run.RoundtablePhase != collabwire.RoundtablePhaseFeedbackWindow || run.ActiveTurn != nil {
			note(i18n.T(lang, "hub-collab.lark_summary_failed"))
			return
		}
		h.collab.mu.Lock()
		x := h.collab.executor
		h.collab.mu.Unlock()
		if x == nil {
			note(i18n.T(lang, "hub-collab.unavailable"))
			return
		}
		note(i18n.T(lang, "hub-collab.lark_summary_asked"))
		x.Summarize(group, run.ID, i18n.T(lang, "hub-collab.lark_language_name"), func(err error) {
			if err == nil {
				return
			}
			h.collabLarkPost(binding, "summary-failed:"+messageID, i18n.T(lang, "hub-collab.lark_summary_failed"))
		})
	case collabport.LarkKindAsk:
		members, err := eng.ListMembers(ctx, group)
		if err != nil {
			note(i18n.T(lang, "hub-collab.unavailable"))
			return
		}
		m, ok := collabport.LarkFind(members, name)
		run, err := eng.GetRun(ctx, binding.RunID)
		if !ok || err != nil || !collabport.LarkMemberCanBeAsked(run.Policy.ChairID, run.Policy.ParticipantOrder, m) {
			note(i18n.T(lang, "hub-collab.lark_unknown_members"))
			return
		}
		if g.ActiveRunID != "" {
			// A running roundtable keeps its order; the owner's explicit @ takes the next turn instead of it.
			if _, _, err := eng.PauseRun(ctx, group, g.ActiveRunID, collabOwnerID, reason); err != nil {
				h.logf("collab: taking over %s for an ask: %v", group, err)
				note(i18n.T(lang, "hub-collab.unavailable"))
				return
			}
		}
		if extra == "" {
			extra = i18n.T(lang, "hub-collab.lark_ask_default")
		}
		res, err := eng.PostDirectedMessage(ctx, binding.RunID, collabwire.PostMessageRequest{GroupID: group, SenderID: collabOwnerID,
			Text: "@" + string(m.ParticipantID) + " " + extra, Mentions: []collabwire.ParticipantID{m.ParticipantID},
			ClientID: wireids.ClientMsgID("lark:" + messageID)})
		if err != nil || res.Run == nil {
			h.logf("collab: asking %s from Feishu: %v", m.ParticipantID, err)
			note(i18n.T(lang, "hub-collab.unavailable"))
			return
		}
		if !h.collabLarkUpdate(ctx, binding, func(b *collabLarkBinding) bool {
			b.FollowupID, b.FollowupDone = res.Run.ID, false
			return true
		}) {
			_, _, _ = eng.EndRun(context.WithoutCancel(ctx), group, res.Run.ID, collabOwnerID, "")
			return
		}
		note(i18n.T(lang, "hub-collab.lark_asked"))
		// A fast answer can precede the save above.
		h.collabLarkEvent(collabwire.CollabEvent{Kind: collabwire.CollabEventKindRunStopped, GroupID: group, RunID: res.Run.ID})
	default:
		if strings.TrimSpace(extra) == "" {
			return // the bare @ of the bot says nothing
		}
		// The owner's words take over: the epoch goes up (whoever is speaking stops, a late answer wakes nobody) and
		// they are kept in the group as the owner's message.
		if g.ActiveRunID != "" {
			if _, _, err := eng.PauseRun(ctx, group, g.ActiveRunID, collabOwnerID, reason); err != nil {
				h.logf("collab: taking over %s from Feishu: %v", group, err)
				note(i18n.T(lang, "hub-collab.unavailable"))
				return
			}
		}
		if _, err := eng.PostDirectedMessage(ctx, binding.RunID, collabwire.PostMessageRequest{GroupID: group, SenderID: collabOwnerID,
			Text: cutUTF8(extra, 8000), ClientID: wireids.ClientMsgID("lark:" + messageID)}); err != nil {
			h.logf("collab: the owner's words from Feishu: %v", err)
			note(i18n.T(lang, "hub-collab.unavailable"))
			return
		}
		note(i18n.T(lang, "hub-collab.lark_taken_over"))
	}
}

// Reuse the existing group's history only when its endpoints still match the
// template approved by the owner. A replaced template or pairing starts fresh.
func (h *Manager) collabLarkGroup(ctx context.Context, eng collabport.Engine, template collabwire.GroupID, req collabLarkRequest) (collabwire.GroupID, bool, error) {
	if b, ok := h.collabLarkBindingFor(req.ChatID, req.RootID, req.Mode); ok {
		// A topic with an active table stays reserved even when the requested
		// roster changes. Only ordinary chats can replace their own active run.
		g, err := eng.GetGroup(ctx, b.GroupID)
		if err != nil && !errors.Is(err, collabport.ErrNotFound) {
			return "", false, err
		}
		if g.ActiveRunID != "" && (req.Mode != collabLarkChat || !b.owns(g.ActiveRunID)) {
			return "", false, collabport.ErrInvalidTransition
		}
		if members, err := collabport.LarkSeats(ctx, eng, b.GroupID); err == nil && b.Pair == req.Pair && collabport.LarkRoster(members) == req.Roster {
			if g.ActiveRunID != "" {
				if _, _, err := eng.EndRun(ctx, b.GroupID, g.ActiveRunID, collabOwnerID, i18n.T(h.userLang(), "hub-collab.lark_from_feishu")); err != nil {
					return "", false, err
				}
			}
			return b.GroupID, false, nil
		}
	}
	seats, err := collabport.LarkSeats(ctx, eng, template)
	if err != nil {
		if errors.Is(err, collabport.ErrNotFound) {
			err = errCollabLarkTemplate
		}
		return "", false, err
	}
	tpl, err := eng.GetGroup(ctx, template)
	if err != nil {
		return "", false, err
	}
	seats = collabport.LarkSelectedSeats(req.Chair, req.Order, seats)
	members := collabport.LarkAddMemberRequests(collabOwnerID, h.collabOwnerName(), seats)
	if collabport.LarkRoster(seats) != req.Roster {
		return "", false, errCollabLarkTemplate
	}
	name := cutUTF8("Feishu · "+req.Topic, 120)
	if collabwire.CheckGroupFields(name, req.Topic) != nil {
		name = cutUTF8(tpl.Name, 120)
	}
	tpl.DefaultPolicy.ParticipantOrder = req.Order
	tpl.DefaultPolicy.ChairID = req.Chair
	g, _, err := eng.CreateGroupWithMembers(ctx, collabwire.CreateGroupRequest{Name: name, Topic: req.Topic, Visibility: collabwire.GroupVisibilityPrivate, DefaultPolicy: tpl.DefaultPolicy}, members)
	return g.ID, true, err
}
