// The Feishu/Lark liaison's stateless rules (#34788, Lane M2 Wave 1): command
// parsing, owner-word interjection classification, mention/seat/roster selection,
// the pairing fingerprint and the chair-summary predicate. They are pure
// functions of neutral values and the Engine interface this package already
// declares, so the stateful liaison (consent state, delivery queue, bot host
// interaction) stays in internal/extmgr while these rules and their white-box
// tests compile in the small neutral port.
//
// The rules deliberately take neutral strings and collabwire values: this
// package never imports botcard, botport or extmgr, and the persisted
// collab.lark JSON shape remains owned by extmgr.
package collabport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/collabwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// OwnerParticipantID is the fixed participant id the owner uses in every collab
// group: the same literal extmgr's liaison and the Messages tab send as.
const OwnerParticipantID collabwire.ParticipantID = "owner"

// ErrLarkTemplate reports that a Feishu-opened template cannot hold a roundtable:
// no chair, no speaking member, or a member list that matches nobody. It is the
// same localized sentinel extmgr previously built as errCollabLarkTemplate.
var ErrLarkTemplate = i18n.Err("hub-collab.lark_template")

// Lark interjection kinds, the stable vocabulary LarkInterjection returns and
// extmgr's bound-topic switch reads.
const (
	LarkKindStop     = "stop"
	LarkKindSummary  = "summary"
	LarkKindAsk      = "ask"
	LarkKindTakeover = "takeover"
)

// Lark chat modes the liaison tells apart. A topic group chat replies inside
// the first message's thread; an ordinary group chat replies in the main stream.
// These are the persisted collab.lark binding mode literals.
const (
	LarkModeTopic = "topic"
	LarkModeChat  = "chat"
)

// LarkPreviewMaxRunes caps a reviewed chair summary's preview text; the preview
// and the approved text share this size limit.
const LarkPreviewMaxRunes = 6000

// LarkInThread reports whether a binding's replies go in its root's thread (a
// topic group chat). An unknown or empty mode is treated as a topic, matching
// the saved default.
func LarkInThread(mode string) bool { return mode != LarkModeChat }

// LarkMatchesDestination reports whether a binding belongs to the chat/root the
// current message came from. Ordinary chats ignore the root; topic chats require
// the exact root. The thread shape must agree with the observed chat mode.
func LarkMatchesDestination(bindingChatID, bindingRootID, bindingMode, chatID, rootID, mode string) bool {
	return bindingChatID == chatID &&
		LarkInThread(bindingMode) == LarkInThread(mode) &&
		(mode == LarkModeChat || bindingRootID == rootID)
}

// LarkOwnsRun reports whether a binding's granted run is the active run id: the
// approved roundtable itself or a follow-up /ask turn. An empty active id is
// never owned.
func LarkOwnsRun(runID, followupID collabwire.GroupRunID, activeRunID collabwire.GroupRunID) bool {
	return activeRunID != "" && (activeRunID == runID || activeRunID == followupID)
}

// LarkChangeValid validates one settings change and resolves the legacy
// enable_requests alias (new clients send enabled; an older hub must reject
// enable_requests alongside enabled instead of reading it as blanket posting
// permission). It returns the resolved enabled pointer (nil when the change does
// not touch enabled) and whether the combination and exactly-one action rule
// are well formed.
func LarkChangeValid(enabled, enableRequests *bool, templateSet bool, approve, reject, revoke, share, discard string) (*bool, bool) {
	resolved := enabled
	if enableRequests != nil {
		if enabled != nil {
			return nil, false
		}
		resolved = enableRequests
	}
	n := 0
	for _, id := range []string{approve, reject, revoke, share, discard} {
		if id != "" {
			n++
		}
	}
	if resolved != nil || templateSet {
		return resolved, n == 0
	}
	return resolved, n == 1
}

// LarkPreviewText builds the review preview line from the chair message's
// sender name and body: the body is trimmed and capped at LarkPreviewMaxRunes
// runes with an ellipsis, then prefixed with the sender name in brackets.
func LarkPreviewText(senderName, text string) string {
	body := strings.TrimSpace(text)
	if r := []rune(body); len(r) > LarkPreviewMaxRunes {
		body = string(r[:LarkPreviewMaxRunes]) + "…"
	}
	return "[" + senderName + "] " + body
}

// Monotone receipt cursor within one authorization. The numeric values are the
// persisted collab.lark binding status literals and must not change; a second
// table always has a fresh ID even when it uses the same group and root.
const (
	LarkReceiptStarted  = 1
	LarkReceiptFeedback = 2
	LarkReceiptFinished = 3
)

// LarkClassifyReceiptEvent maps one collab event to the receipt kind the liaison
// should queue. ok is false for events that never produce a receipt. A message
// appended carries its message id (the latest chair candidate); phase and
// terminal events carry a status cursor instead.
func LarkClassifyReceiptEvent(kind collabwire.CollabEventKind, detail string, messageID collabwire.GroupMessageID) (
	status int, message collabwire.GroupMessageID, ok bool,
) {
	switch kind {
	case collabwire.CollabEventKindPhaseChanged:
		switch detail {
		case string(collabwire.RoundtablePhaseConfirmed):
			return LarkReceiptStarted, "", true
		case string(collabwire.RoundtablePhaseFeedbackWindow):
			return LarkReceiptFeedback, "", true
		default:
			return 0, "", false
		}
	case collabwire.CollabEventKindMessageAppended:
		if messageID == "" {
			return 0, "", false
		}
		return 0, messageID, true
	case collabwire.CollabEventKindOwnerTakeover, collabwire.CollabEventKindRunStopped:
		return LarkReceiptFinished, "", true
	default:
		return 0, "", false
	}
}

// LarkFinishNoticeKey maps a finished run's status and stop reason to the
// localized notice key the liaison posts. followup marks a /ask follow-up answer
// rather than the roundtable's own closing receipt. "" means no notice.
func LarkFinishNoticeKey(status collabwire.GroupRunStatus, reason collabwire.RunStopReason, followup bool) string {
	switch status {
	case collabwire.GroupRunStatusConverged:
		if followup {
			return "hub-collab.lark_answered"
		}
		return "hub-collab.lark_finished"
	case collabwire.GroupRunStatusWaitingDecision:
		return "hub-collab.lark_decision_needed"
	case collabwire.GroupRunStatusPaused:
		return "hub-collab.lark_paused"
	case collabwire.GroupRunStatusStopped:
		switch reason {
		case collabwire.RunStopReasonDispatchDenied:
			return "hub-collab.lark_denied"
		case collabwire.RunStopReasonDispatchFailed, collabwire.RunStopReasonDispatchInterrupted:
			return "hub-collab.lark_failed"
		default:
			return "hub-collab.lark_stopped"
		}
	default:
		return ""
	}
}

// LarkReconcileReceiptStatus is the receipt cursor a recovered binding should
// catch up to for a run read from the engine: running in the feedback window is
// the feedback cursor, plain running is started, every other status is finished.
// Queued runs are handled by the caller (a crash before confirmation must end
// the run) and never reach this mapping.
func LarkReconcileReceiptStatus(status collabwire.GroupRunStatus, phase collabwire.RoundtablePhase) int {
	if status == collabwire.GroupRunStatusRunning {
		if phase == collabwire.RoundtablePhaseFeedbackWindow {
			return LarkReceiptFeedback
		}
		return LarkReceiptStarted
	}
	return LarkReceiptFinished
}

// LarkDigest is the stable hex SHA-256 fingerprint of a JSON value. It returns ""
// when the value cannot be marshaled; callers treat an empty digest as invalid.
func LarkDigest(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// LarkPair fingerprints the paired owner identity the liaison grants. The
// enabled/app/owner checks and the bot-settings shape stay in extmgr; this is
// the neutral hash over exactly the four values the old rule hashed. An owner
// who unpairs and pairs again must approve anew, even with the same bot.
func LarkPair(enabled bool, appID, domain, ownerOpenID string, pairedAt time.Time) string {
	if !enabled || appID == "" || ownerOpenID == "" {
		return ""
	}
	return LarkDigest([]string{appID, domain, ownerOpenID, pairedAt.UTC().Format(time.RFC3339Nano)})
}

// LarkTrim normalizes the owner's command text: surrounding space removed and a
// leading full-width slash read as the ASCII command slash.
func LarkTrim(text string) string {
	text = strings.TrimSpace(text)
	if after, found := strings.CutPrefix(text, "／"); found { // i18n-ignore: the full-width slash
		return "/" + after
	}
	return text
}

// LarkWords decides whether the text left after the host adapter stripped the
// bot's own leading @ is the owner addressing the bot. mentioned is the host's
// structured mention test for the bot's open id (it is false for an empty id).
// The botcard-specific mention parsing stays in extmgr because this port cannot
// import botcard.
func LarkWords(strippedText string, mentioned bool) (string, bool) {
	if !mentioned {
		return "", false
	}
	return LarkTrim(strippedText), true
}

// LarkCommand reads the owner's words as "/roundtable <topic>" (or "/圆桌"), with
// an optional member list at the end: "成员：Fable、Carbon" or
// "members: Fable, Carbon". ok is false for anything else; names is nil when no
// list was given (the whole template sits).
func LarkCommand(text string) (topic string, names []string, ok bool) {
	rest, found := strings.CutPrefix(text, "/")
	if !found {
		return "", nil, false
	}
	for _, word := range []string{"roundtable", "圆桌"} { // i18n-ignore: the command's own names
		if len(rest) < len(word) || !strings.EqualFold(rest[:len(word)], word) {
			continue
		}
		tail := rest[len(word):]
		if tail != "" && !unicode.IsSpace([]rune(tail)[0]) {
			return "", nil, false // "/roundtables" is not the command
		}
		topic, names = splitLarkMembers(strings.TrimSpace(tail))
		topic = strings.TrimSpace(topic)
		if topic == "" {
			return "", nil, false
		}
		return cutLarkBytes(topic, 500), names, true
	}
	return "", nil, false
}

// larkMemberLabels mark where a roundtable command's member list starts.
var larkMemberLabels = []string{"成员：", "成员:", "members:", "members："} // i18n-ignore: the command's own words

// splitLarkMembers cuts the member list off the end of a topic.
func splitLarkMembers(s string) (topic string, names []string) {
	lower := strings.ToLower(s)
	at, label := -1, ""
	for _, l := range larkMemberLabels {
		if i := strings.LastIndex(lower, strings.ToLower(l)); i > at {
			at, label = i, l
		}
	}
	if at < 0 {
		return s, nil
	}
	list := s[at+len(label):]
	names = strings.FieldsFunc(list, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",，、;；", r) // i18n-ignore: list separators
	})
	if names == nil {
		names = []string{}
	}
	return s[:at], names
}

var larkAskRe = lazyre.New(`^让\s*(\S+?)\s*再看一下[\s,，。.:：]*(.*)$`) // i18n-ignore: the command's own words

// LarkInterjection reads the owner's words in a bound topic: stop the run, have
// the chair sum up, hand the next turn to a member (name, with what to add), or
// else take over with them as the owner's own message.
func LarkInterjection(text string) (kind, name, extra string) {
	t := strings.TrimSpace(text)
	switch strings.ToLower(strings.TrimRight(t, "。.!！")) { // i18n-ignore: trailing punctuation the owner may type
	case "/stop", "停", "停止", "/停": // i18n-ignore: the command's own words
		return LarkKindStop, "", ""
	case "/summary", "总结", "/总结": // i18n-ignore: the command's own words
		return LarkKindSummary, "", ""
	}
	if rest, ok := strings.CutPrefix(t, "/ask"); ok && (rest == "" || unicode.IsSpace([]rune(rest)[0])) {
		f := strings.Fields(rest)
		if len(f) > 0 {
			return LarkKindAsk, f[0], strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), f[0]))
		}
	}
	if m := larkAskRe.FindStringSubmatch(t); m != nil {
		return LarkKindAsk, m[1], strings.TrimSpace(m[2])
	}
	return LarkKindTakeover, "", t
}

// LarkFind is the member named name (its display name or id, any case), from
// list. The fixed owner and human members are never selectable.
func LarkFind(list []collabwire.GroupMember, name string) (collabwire.GroupMember, bool) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	for _, m := range list {
		if m.ParticipantID == OwnerParticipantID || m.Kind == collabwire.ParticipantKindHuman {
			continue
		}
		if strings.EqualFold(m.DisplayName, name) || strings.EqualFold(string(m.ParticipantID), name) {
			return m, true
		}
	}
	return collabwire.GroupMember{}, false
}

// LarkRoster fingerprints the seats a grant pins. Endpoint identity and join
// time differ between the template and the private group created from it, so the
// group id and join timestamp are cleared before hashing.
func LarkRoster(seats []collabwire.GroupMember) string {
	roster := slices.Clone(seats)
	for i := range roster {
		roster[i].GroupID = ""
		roster[i].JoinedAt = time.Time{}
	}
	return LarkDigest(roster)
}

// LarkSelectedSeats keeps the chair and the members in the ordered participant
// list: exactly the seats an approved request selects from the template.
func LarkSelectedSeats(chair collabwire.ParticipantID, order []collabwire.ParticipantID, seats []collabwire.GroupMember) []collabwire.GroupMember {
	return slices.DeleteFunc(slices.Clone(seats), func(m collabwire.GroupMember) bool {
		return m.ParticipantID != chair && !slices.Contains(order, m.ParticipantID)
	})
}

// LarkSeats are the template's members that sit at a roundtable opened from
// Feishu (the owner is added by the hub): an error unless one of them is the
// chair and another speaks.
func LarkSeats(ctx context.Context, eng Engine, template collabwire.GroupID) ([]collabwire.GroupMember, error) {
	if template == "" {
		return nil, ErrLarkTemplate
	}
	members, err := eng.ListMembers(ctx, template)
	if err != nil {
		return nil, err
	}
	var seats []collabwire.GroupMember
	chair, speakers := false, 0
	for _, m := range members {
		if m.ParticipantID == OwnerParticipantID || m.Kind == collabwire.ParticipantKindHuman {
			continue
		}
		if !CanSpeakAtRoundtable(m) {
			continue
		}
		seats = append(seats, m)
		switch m.Role {
		case collabwire.GroupMemberRoleChair:
			if chair {
				return nil, ErrLarkTemplate
			}
			chair = true
		case collabwire.GroupMemberRoleObserver:
		default:
			speakers++
		}
	}
	if !chair || speakers == 0 {
		return nil, ErrLarkTemplate
	}
	return seats, nil
}

// BuildLarkRequestPlan derives the chair, speaking order, display names and
// pinned roster for one command from the template's seats and the optional
// member names. A name that matches nobody, or a plan with no speaker, is
// ErrLarkTemplate. names == nil means the whole template sits; a non-nil empty
// list selects only the chair.
func BuildLarkRequestPlan(seats []collabwire.GroupMember, names []string) (
	chair collabwire.ParticipantID, order []collabwire.ParticipantID, members []string, roster string, err error,
) {
	add := func(m collabwire.GroupMember) {
		if m.Role != collabwire.GroupMemberRoleChair && m.Role != collabwire.GroupMemberRoleObserver && !slices.Contains(order, m.ParticipantID) {
			order = append(order, m.ParticipantID)
			members = append(members, m.DisplayName)
		}
	}
	for _, m := range seats {
		if m.Role == collabwire.GroupMemberRoleChair {
			chair = m.ParticipantID
			members = append(members, m.DisplayName)
		} else if names == nil {
			add(m)
		}
	}
	for _, name := range names {
		m, ok := LarkFind(seats, name)
		if !ok {
			return chair, order, members, "", ErrLarkTemplate
		}
		add(m)
	}
	roster = LarkRoster(LarkSelectedSeats(chair, order, seats))
	if len(order) == 0 || roster == "" {
		return chair, order, members, "", ErrLarkTemplate
	}
	return chair, order, members, roster, nil
}

// LarkChair reports whether m is the latest chair-summary message this grant is
// allowed to review: the right kind, group and run, sent by the run's chair, and
// not the owner's or a human's, nor a returned-after-takeover message.
func LarkChair(ctx context.Context, eng Engine, groupID collabwire.GroupID, runID collabwire.GroupRunID, m collabwire.GroupMessage) bool {
	if m.Kind != collabwire.GroupMessageKindChairSummary || m.GroupID != groupID || m.RunID != runID ||
		m.SenderID == OwnerParticipantID || m.SenderKind == collabwire.ParticipantKindHuman || m.ReturnedAfterTakeover {
		return false
	}
	run, err := eng.GetRun(ctx, runID)
	return err == nil && run.GroupID == groupID && run.Policy.ChairID == m.SenderID
}

// LarkMemberCanBeAsked reports whether the resolved member is the run's chair
// or one of its ordered participants: the only members an owner /ask may hand
// the next turn to.
func LarkMemberCanBeAsked(chairID collabwire.ParticipantID, order []collabwire.ParticipantID, member collabwire.GroupMember) bool {
	return member.ParticipantID == chairID || slices.Contains(order, member.ParticipantID)
}

// LarkAddMemberRequests projects the owner plus the selected template seats into
// the member rows CreateGroupWithMembers stores. The owner is always added as a
// human owner on a device endpoint; the hub adds the owner itself because the
// Feishu command can never be the owner's own Agent.
func LarkAddMemberRequests(ownerID collabwire.ParticipantID, ownerName string, seats []collabwire.GroupMember) []collabwire.AddMemberRequest {
	members := make([]collabwire.AddMemberRequest, 0, len(seats)+1)
	members = append(members, collabwire.AddMemberRequest{ParticipantID: ownerID, DisplayName: ownerName,
		Kind: collabwire.ParticipantKindHuman, Role: collabwire.GroupMemberRoleOwner,
		Binding: collabwire.ParticipantBinding{EndpointKind: collabwire.BindingEndpointKindHumanDevice}})
	for _, m := range seats {
		members = append(members, collabwire.AddMemberRequest{ParticipantID: m.ParticipantID, DisplayName: m.DisplayName,
			Avatar: m.Avatar, Kind: m.Kind, Role: m.Role, Binding: m.Binding})
	}
	return members
}

// cutLarkBytes is s cut to at most n bytes without splitting a character, the
// same boundary rule extmgr's cutUTF8 uses for command topics.
func cutLarkBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
