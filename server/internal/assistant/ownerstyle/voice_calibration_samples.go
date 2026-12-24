package ownerstyle

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/larkfamily"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

const (
	voiceCalibrationDefaultMaxSamples = 20
	voiceCalibrationMaxSamplesCap     = 20
	voiceCalibrationMaxBackfillChats  = 8
)

// TargetForIM constructs a normalized Target for an IM conversation channel and target ID.
func TargetForIM(channel, conversationID, account string, isGroup bool) Target {
	t := NormalizeTarget(channel, conversationID)
	if t.Empty() {
		return Target{}
	}
	t.Account = strings.TrimSpace(account)
	t.IsDirect = !isGroup
	if isGroup {
		t.Chat = assistantwire.ToneChatGroup
	} else {
		t.Chat = assistantwire.ToneChatDirect
	}
	return t
}

// PureOwnerSamplesForIM is a convenience wrapper around PureOwnerSamplesForCalibration for IM
// channel/target coordinates.
func (c *Component) PureOwnerSamplesForIM(ctx context.Context, channel, target, account string, isGroup, allowBackfill bool, maxSamples int) ([]string, bool) {
	return c.PureOwnerSamplesForCalibration(ctx, TargetForIM(channel, target, account, isGroup), allowBackfill, maxSamples)
}

// PureOwnerSamplesForCalibration returns up to maxSamples (clamped to 20) pure hand-typed owner
// messages for IM VoiceCalibration within the existing 400ms hot-path budget.
//
// It strictly enforces lookup() privacy/visibility boundaries, self-chat exclusion, chat/person
// sensitivity checks, and sent_as_user dual-channel provenance verification (excluding ALL
// SentAuthoredModel, SentAuthoredModelEdited, and bot-identity rows). When allowBackfill is true
// and fewer than 3 pure samples exist in the target chat, it backfills from recent active chats in
// the same TonePlace/reach bucket while skipping bot, self-chat, excluded, sensitive, disallowed
// direct, and cross-account chats. Any read, crosswalk, ledger, or privacy error fails closed with
// (nil, false).
func (c *Component) PureOwnerSamplesForCalibration(ctx context.Context, target Target, allowBackfill bool, maxSamples int) ([]string, bool) {
	if c == nil || c.host == nil || c.host.Knowledge() == nil || ctx == nil || target.Empty() || target.IsBot || ctx.Err() != nil {
		return nil, false
	}
	if outboundvoice.IsSelfChatIdentifier(target.Conversation) || outboundvoice.IsSelfChatIdentifier(target.KbChat) {
		return nil, false
	}
	if maxSamples <= 0 {
		maxSamples = voiceCalibrationDefaultMaxSamples
	}
	if maxSamples > voiceCalibrationMaxSamplesCap {
		maxSamples = voiceCalibrationMaxSamplesCap
	}

	lookupCtx, cancel := context.WithTimeout(ctx, ownerStyleLookupTimeout)
	defer cancel()

	e, chats, chatTargets, visCfg, ok := c.lookup(lookupCtx, nil, false, target)
	if !ok {
		return nil, false
	}
	for _, ch := range chats {
		if isSelfChatForCalibration(e, ch) ||
			EntitySensitive(e, ch.Tagging, ch.Projects) ||
			ChatDirectPersonSensitive(e, ch) ||
			c.ChatDirectPeopleExcluded(lookupCtx, e, ch, visCfg) {
			return nil, false
		}
	}
	if target.IsDirect && len(chats) == 0 {
		people, okPeople := ResolveDirectPeople(e, target, nil)
		if !okPeople {
			return nil, false
		}
		for _, p := range people {
			if p == nil || p.Status == "self" || EntitySensitive(e, p.Tagging, p.Projects) || c.PersonDMExcluded(lookupCtx, e, p, visCfg) {
				return nil, false
			}
		}
	}

	ledger, okLedger := c.host.Store().(ownerStyleSentStore)
	if !okLedger || ledger == nil {
		return nil, false
	}
	windowDays, ledgerKeepDays, okWindow := c.ownerStyleWindowDays()
	if !okWindow || windowDays <= 0 {
		return nil, false
	}

	var collected []string
	seen := make(map[string]bool, maxSamples)
	appendUnique := func(lines []string) {
		for _, line := range lines {
			if len(collected) >= maxSamples {
				return
			}
			key := outboundvoice.StyleDedupKey(line)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			collected = append(collected, line)
		}
	}

	if len(chats) > 0 {
		maxRunes := maxSamples * ownerStyleMaxSampleRunes
		maxBytes := maxRunes * 4
		primary, _, failClosed := extractPureOwnerStyleSamplesWithBudget(
			lookupCtx, e, ledger, chats, chatTargets, windowDays, ledgerKeepDays,
			target.TargetLang, target.MsgType,
			maxSamples, min(ownerStyleMinSamples, maxSamples), maxRunes, maxBytes,
		)
		if failClosed {
			return nil, false
		}
		appendUnique(primary)
	}

	if allowBackfill && len(collected) < ownerStyleColdStartThreshold && len(collected) < maxSamples {
		if lookupCtx.Err() != nil {
			return nil, false
		}
		backfill, okBackfill := c.backfillPureOwnerSamples(
			lookupCtx, e, ledger, target, chats, visCfg, windowDays, ledgerKeepDays,
			maxSamples-len(collected), seen,
		)
		if !okBackfill {
			return nil, false
		}
		appendUnique(backfill)
	}

	if lookupCtx.Err() != nil || len(collected) == 0 {
		return nil, false
	}
	return collected, true
}

func (c *Component) backfillPureOwnerSamples(
	ctx context.Context,
	e *kb.Engine,
	ledger ownerStyleSentStore,
	target Target,
	primaryChats []*kb.Chat,
	visCfg *assistantwire.InboxVisibilityConfig,
	windowDays, ledgerKeepDays int,
	remaining int,
	alreadySeen map[string]bool,
) ([]string, bool) {
	if remaining <= 0 || e == nil || e.Store == nil {
		return nil, true
	}
	wantPlace := TonePlace(target)
	wantKind := calibrationBackfillChatKind(wantPlace, primaryChats)
	if wantKind == "" {
		return nil, true
	}
	// Multi-account isolation (Invariant I6): kb.Chat carries no account ownership field for IM
	// chats, so never forge target.Account onto unverified peer chats when an account scope is set.
	acct := strings.TrimSpace(target.Account)
	acctPrefix := ""
	if acct != "" {
		if wantKind != "mail" {
			return nil, true
		}
		acctPrefix = strings.ToLower(acct) + "-"
	}

	visited := make(map[string]bool, len(primaryChats)+voiceCalibrationMaxBackfillChats)
	for _, ch := range primaryChats {
		if ch != nil && ch.ID != "" {
			visited[ch.ID] = true
		}
	}

	cutoff := time.Now().AddDate(0, 0, -windowDays).Add(-ownerStyleLedgerPad)
	var candidates []*kb.Chat
	for _, id := range e.Store.IDs(kb.KindChat) {
		if ctx.Err() != nil {
			return nil, false
		}
		if visited[id] || !chatIDMayMatchChannel(id, wantPlace.Channel) {
			continue
		}
		ch, exists, err := e.Store.ChatStrict(id)
		if err != nil {
			return nil, false
		}
		if !exists || ch == nil || ch.Kind == "bot" || ch.Kind != wantKind ||
			outboundvoice.IsSelfChatLabel(ch.Name) ||
			outboundvoice.IsSelfChatIdentifier(ch.SourceID) ||
			outboundvoice.IsSelfChatIdentifier(ch.ID) {
			continue
		}
		if !ch.LastAt.IsZero() && ch.LastAt.Before(cutoff) {
			continue
		}
		if acctPrefix != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ch.SourceID)), acctPrefix) {
			continue
		}
		candTarget := calibrationTargetFromChat(ch, acct)
		candPlace := TonePlace(candTarget)
		if candPlace.Audience != wantPlace.Audience || candPlace.Signals.Reach != wantPlace.Signals.Reach {
			continue
		}
		if wantPlace.Channel != "" && candPlace.Channel != wantPlace.Channel {
			continue
		}
		candidates = append(candidates, ch)
	}
	if len(candidates) == 0 {
		return nil, true
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].LastAt.Equal(candidates[j].LastAt) {
			return candidates[i].LastAt.After(candidates[j].LastAt)
		}
		return candidates[i].ID < candidates[j].ID
	})
	if len(candidates) > voiceCalibrationMaxBackfillChats {
		candidates = candidates[:voiceCalibrationMaxBackfillChats]
	}

	var out []string
	localSeen := make(map[string]bool, remaining)
	for _, cand := range candidates {
		if len(out) >= remaining {
			break
		}
		if ctx.Err() != nil {
			return nil, false
		}
		if visited[cand.ID] {
			continue
		}
		candTarget := calibrationTargetFromChat(cand, acct)
		candTarget.TargetLang = target.TargetLang
		candTarget.MsgType = target.MsgType
		candChats, okPeers := ResolveChats(e, candTarget)
		if !okPeers {
			return nil, false
		}
		if len(candChats) == 0 {
			candChats = []*kb.Chat{cand}
		}
		skip := false
		for _, pc := range candChats {
			if pc == nil {
				skip = true
				continue
			}
			visited[pc.ID] = true
			if pc.Kind == "bot" || pc.Kind != wantKind ||
				(acctPrefix != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(pc.SourceID)), acctPrefix)) ||
				isSelfChatForCalibration(e, pc) ||
				EntitySensitive(e, pc.Tagging, pc.Projects) ||
				ChatDirectPersonSensitive(e, pc) ||
				c.ChatDirectPeopleExcluded(ctx, e, pc, visCfg) {
				skip = true
			}
		}
		if skip {
			continue
		}
		candTargets := TargetIDs(candTarget, candChats)
		if c.VisibilityExcluded(ctx, candTarget, candChats, candTargets, visCfg) {
			continue
		}
		need := remaining - len(out)
		maxRunes := need * ownerStyleMaxSampleRunes
		maxBytes := maxRunes * 4
		lines, _, failClosed := extractPureOwnerStyleSamplesWithBudget(
			ctx, e, ledger, candChats, candTargets, windowDays, ledgerKeepDays,
			target.TargetLang, target.MsgType,
			need, min(ownerStyleMinSamples, need), maxRunes, maxBytes,
		)
		if failClosed {
			return nil, false
		}
		for _, line := range lines {
			if len(out) >= remaining {
				break
			}
			key := outboundvoice.StyleDedupKey(line)
			if key == "" || alreadySeen[key] || localSeen[key] {
				continue
			}
			localSeen[key] = true
			out = append(out, line)
		}
	}
	return out, true
}

// isSelfChatForCalibration fails closed on self-chats (saved messages / file helper / note-to-self
// or chats whose participants resolve solely to owner-self / ignored records) so private notes can
// never leak into external IM voice calibration exemplars.
func isSelfChatForCalibration(e *kb.Engine, ch *kb.Chat) bool {
	if ch == nil || e == nil || e.Store == nil {
		return true
	}
	if outboundvoice.IsSelfChatLabel(ch.Name) ||
		outboundvoice.IsSelfChatIdentifier(ch.SourceID) ||
		outboundvoice.IsSelfChatIdentifier(ch.ID) {
		return true
	}
	switch ch.Kind {
	case "dm":
		if len(ch.People) == 0 {
			return true
		}
		external := 0
		for _, pid := range ch.People {
			p, ok, err := e.Store.PersonStrict(pid)
			if err != nil {
				return true
			}
			if !ok || p == nil || p.Status == "self" || p.Status == "ignored" {
				continue
			}
			external++
		}
		return external == 0
	case "group":
		if len(ch.People) == 0 {
			return false
		}
		resolved := 0
		nonSelf := 0
		for _, pid := range ch.People {
			p, ok, err := e.Store.PersonStrict(pid)
			if err != nil {
				return true
			}
			if !ok || p == nil {
				continue
			}
			resolved++
			if p.Status != "self" {
				nonSelf++
			}
		}
		return resolved > 0 && nonSelf == 0
	default:
		return false
	}
}

func chatIDMayMatchChannel(chatID string, wantChannel assistantwire.ToneChannel) bool {
	want := strings.ToLower(strings.TrimSpace(string(wantChannel)))
	if want == "" {
		return true
	}
	prefix, _, ok := strings.Cut(strings.ToLower(chatID), "-")
	if !ok || prefix == "" {
		return true
	}
	if larkfamily.IsSource(want) {
		return larkfamily.IsSource(prefix)
	}
	return prefix == want
}

func calibrationBackfillChatKind(place assistantwire.TonePlace, primaryChats []*kb.Chat) string {
	for _, ch := range primaryChats {
		if ch != nil && (ch.Kind == "dm" || ch.Kind == "group" || ch.Kind == "mail") {
			return ch.Kind
		}
	}
	if place.Signals.Chat == assistantwire.ToneChatMail {
		return "mail"
	}
	if place.Audience == assistantwire.ToneAudienceContact {
		return "dm"
	}
	if place.Audience == assistantwire.ToneAudienceGroup {
		return "group"
	}
	return ""
}

func calibrationTargetFromChat(ch *kb.Chat, account string) Target {
	isDirect := ch.Kind == "dm" || ch.Kind == "mail"
	shape := assistantwire.ToneChatGroup
	switch ch.Kind {
	case "dm":
		shape = assistantwire.ToneChatDirect
	case "mail":
		shape = assistantwire.ToneChatMail
	}
	return Target{
		Source:       knowledge.ChatConnector(ch),
		Conversation: ch.SourceID,
		KbChat:       ch.ID,
		IsDirect:     isDirect,
		Chat:         shape,
		Account:      strings.TrimSpace(account),
	}
}
