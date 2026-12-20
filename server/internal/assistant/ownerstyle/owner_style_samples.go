package ownerstyle

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/larkfamily"
	"github.com/nwverse/persona/server/internal/assistant/outboundscan"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	ownerStyleTargetSamples      = 8
	ownerStyleMinSamples         = 5
	ownerStyleColdStartThreshold = 3
	ownerStyleFirstBatchDays     = 7
	ownerStyleMaxDays            = 30
	ownerStyleDefaultLedgerDays  = 90
	ownerStyleMaxMessages        = 2000
	ownerStyleMaxScanBytes       = 2 << 20
	MinSampleRunes               = 2
	ownerStyleMaxSampleRunes     = 240
	ownerStyleMaxTotalRunes      = 1600
	ownerStyleMaxTotalBytes      = 4096
	ownerStyleSentSlack          = 2 * time.Minute
	ownerStyleLedgerPad          = 15 * time.Hour
	ClippedMinRune               = 500
)

var (
	// ownerStyleLookupTimeout bounds local KB + sent_as_user ledger reads on
	// interactive hot paths (draftReply, inbox.agent, outbound/adapt-tone).
	ownerStyleLookupTimeout = 400 * time.Millisecond
)

type ownerStyleSentStore interface {
	SentAsUsersForArchive(ctx context.Context, connector string, since, until time.Time) ([]db.SentAsUser, error)
}

// Target is a lock-free snapshot of an inbox item's conversation identity.
type Target struct {
	Source       string              `json:"-"`
	Conversation string              `json:"-"`
	KbChat       string              `json:"-"`
	ItemID       string              `json:"-"`
	TodoID       string              `json:"-"`
	ContactID    string              `json:"-"` // trusted peer contact ID for DM/mail only (empty for groups/bots)
	IsDirect     bool                `json:"-"` // true when the conversation is explicitly a DM, bot, or mail exchange
	IsBot        bool                `json:"-"` // true for bot items: keeps DirectChats fail-closed while blocking Person fallback
	TargetLang   proto.VoiceLintLang `json:"-"` // optional inferred target language ("zh" | "en") for language-partitioned retrieval
	MsgType      string              `json:"-"` // optional outbound brief msg_type for stable sample preference ordering
	// Surface is where the draft is written, for the tone card bound there (tone.go): "" is the Inbox draft (and the
	// AI twin); the tone adaptation sets its own.
	Surface assistantwire.ToneSurface `json:"-"`
	// Chat is the shape of the item's chat (direct, group, topic, mail; "" unknown) and Account the owner's own
	// address on a mail item's account: what the tone setting is derived from.
	Chat    assistantwire.ToneChatShape `json:"-"`
	Account string                      `json:"-"`
}

func (t Target) Empty() bool {
	return t.KbChat == "" && (t.Source == "" || t.Conversation == "")
}

// Guidance carries pure human-typed owner style samples and, strictly when fewer
// than ownerStyleColdStartThreshold (3) samples exist, a cold-start KB entity communication_style.
// Card is the tone card bound where the draft goes, rendered inside its guardrail for the system prompt (tone.go):
// alone when it is bound to the conversation or contact, else only where there is no communication style. Tone is that
// card's id and version, which a draft written with it carries to the sent-as-user ledger; none when Card is "".
type Guidance struct {
	Samples []string
	Profile string
	Card    string
	Tone    proto.ToneCardRef
}

func (g Guidance) Empty() bool {
	return len(g.Samples) == 0 && g.Profile == "" && g.Card == ""
}

type ownerStyleDayRef struct {
	chat *kb.Chat
	day  string
}

type ownerStyleDayGroup struct {
	day  string
	refs []ownerStyleDayRef
}

type ownerStyleCandidate struct {
	text string
	key  string
	chat string
	at   time.Time
	line int
}

// ownerStyleSamples extracts 5-8 recent pure human-typed messages sent by the owner
// in the target conversation, strictly excluding bot messages, other participants,
// and any Agent/Persona-sent messages recorded in sent_as_user.
//
// It fails closed on privacy/visibility boundaries and fails open (returning nil)
// whenever KB history or the sent_as_user ledger is unavailable, errors, or times out.
func (c *Component) ownerStyleSamples(ctx context.Context, source, conversationID string) []string {
	return c.ownerStyleGuidance(ctx, source, conversationID).Samples
}

// ownerStyleGuidance resolves pure human-typed owner style samples and falls back to the
// matching KB chat/contact communication_style when fewer than 3 pure human samples exist.
func (c *Component) ownerStyleGuidance(ctx context.Context, source, conversationID string) Guidance {
	target := NormalizeTarget(source, conversationID)
	if target.Empty() {
		return Guidance{}
	}
	return c.GuidanceForTarget(ctx, target, nil, false)
}

// GuidanceWithVisibility uses an already-loaded fresh visibility config from the caller.
func (c *Component) GuidanceWithVisibility(ctx context.Context, target Target, visCfg *assistantwire.InboxVisibilityConfig) Guidance {
	if target.Empty() {
		return Guidance{}
	}
	return c.GuidanceForTarget(ctx, target, visCfg, true)
}

func NormalizeTarget(source, conversationID string) Target {
	src := strings.TrimSpace(source)
	conv := strings.TrimSpace(conversationID)
	if src == "" || conv == "" {
		return Target{}
	}
	if src == "larkcli" {
		if t := outboundvoice.MessageTarget(conv); t != "" {
			conv = t
		}
	}
	if src == "lark" || src == "larkcli" {
		if feed, ok := outboundvoice.LarkChatFeed(conv); ok {
			conv = feed
		}
	}
	return Target{Source: src, Conversation: conv}
}

func (s *Component) GuidanceForTarget(ctx context.Context, target Target, callerVis *assistantwire.InboxVisibilityConfig, hasCallerVis bool) Guidance {
	if s == nil || target.Empty() || target.IsBot || ctx.Err() != nil {
		return Guidance{}
	}
	// The owner's card for this conversation or person is read before the lookup budget starts, so it never spends it;
	// it is used only once the privacy checks below pass.
	personal := s.toneCard(ctx, TonePlace(target), true)
	lookupCtx, cancel := context.WithTimeout(ctx, ownerStyleLookupTimeout)
	defer cancel()
	e, chats, chatTargets, visCfg, ok := s.lookup(lookupCtx, callerVis, hasCallerVis, target)
	if !ok {
		return Guidance{}
	}
	samples := func() ([]string, *int, bool) { return s.ownerLines(lookupCtx, e, target, chats, chatTargets) }
	profile := func() (string, bool) {
		return s.resolveOwnerStyleColdStartProfile(lookupCtx, e, target, chats, visCfg)
	}
	return s.styleChain(lookupCtx, target, personal, samples, profile)
}

// OwnerDays is how many distinct days of the last 30 the owner wrote by hand in the chat targets name (one chat, as
// each source it may be kept under names it), counted over every chat they resolve to as the chain counts them for a
// draft (a lower bound: lines Persona sent as the owner are not theirs), behind the same privacy checks for each target
// and the same lookup budget; nil when it cannot be read (no such chat in the knowledge base, a bot chat, one the
// visibility rules keep from AI handling, a failed read). The tone cards read it for a public mention's chat.
func (s *Component) OwnerDays(ctx context.Context, targets ...Target) *int {
	if s == nil || len(targets) == 0 || ctx.Err() != nil {
		return nil
	}
	for _, target := range targets {
		if target.Empty() || target.IsBot {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ownerStyleLookupTimeout)
	defer cancel()
	e, chats, chatTargets, _, ok := s.lookup(ctx, nil, false, targets...)
	if !ok {
		return nil
	}
	if _, days, failClosed := s.ownerLines(ctx, e, targets[0], chats, chatTargets); !failClosed {
		return days
	}
	return nil
}

// ChatDays is OwnerDays for chat as each of sources names it, a chat of the shape its channel said: a direct chat
// counts as one for the visibility rules (DirectChats). A channel's chat may be kept under the channel's own id and
// under its family's (a Lark-family channel's under lark, which ResolveChats widens to Lark's connectors and the chats
// the crosswalk pairs), so the tone cards give both.
func (s *Component) ChatDays(ctx context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int {
	var targets []Target
	for _, src := range sources {
		if !slices.ContainsFunc(targets, func(t Target) bool { return t.Source == src }) {
			targets = append(targets, Target{Source: src, Conversation: chat, Chat: shape, IsDirect: shape == assistantwire.ToneChatDirect})
		}
	}
	return s.OwnerDays(ctx, targets...)
}

// lookup is the knowledge base, the chats targets name (one conversation, as each source it may be kept under names
// it) with their ids, and the visibility rules (callerVis when the caller has them, else the Inbox's), false when a
// read failed or the privacy checks refuse a target over all those chats: a bot chat, or one the rules keep from AI
// handling. Unknown rules fail closed.
func (s *Component) lookup(ctx context.Context, callerVis *assistantwire.InboxVisibilityConfig, hasCallerVis bool, targets ...Target) (*kb.Engine, []*kb.Chat, map[string]bool, *assistantwire.InboxVisibilityConfig, bool) {
	e, err := s.host.Knowledge().Get(ctx)
	if err != nil || e == nil || e.Store == nil {
		return nil, nil, nil, nil, false
	}
	visCfg := callerVis
	if !hasCallerVis {
		cfg, cfgErr := s.host.InboxConfigFresh(ctx)
		if cfgErr != nil {
			// Authorization boundary: unknown visibility policy must fail closed.
			return nil, nil, nil, nil, false
		}
		visCfg = cfg.Visibility
	}
	var chats []*kb.Chat
	for _, target := range targets {
		found, okChats := ResolveChats(e, target)
		if !okChats {
			// Corrupted/symlink crosswalk fails closed so hidden excluded aliases cannot be missed.
			return nil, nil, nil, nil, false
		}
		for _, c := range found {
			if !slices.ContainsFunc(chats, func(have *kb.Chat) bool { return have.ID == c.ID }) {
				chats = append(chats, c)
			}
		}
	}
	sort.Slice(chats, func(i, j int) bool { return chats[i].ID < chats[j].ID })
	for _, c := range chats {
		if c != nil && c.Kind == "bot" {
			return nil, nil, nil, nil, false
		}
	}
	chatTargets := map[string]bool{}
	for _, target := range targets {
		maps.Copy(chatTargets, TargetIDs(target, chats))
	}
	for _, target := range targets {
		if s.VisibilityExcluded(ctx, target, chats, chatTargets, visCfg) {
			return nil, nil, nil, nil, false
		}
	}
	return e, chats, chatTargets, visCfg, true
}

// ownerLines are the owner's recent hand-typed lines in chats, the distinct days they were written on (nil when they
// were not read) and whether a lookup failed, which fails closed.
func (s *Component) ownerLines(ctx context.Context, e *kb.Engine, target Target, chats []*kb.Chat, chatTargets map[string]bool) ([]string, *int, bool) {
	// Anti-self-pollution requires provenance verification against sent_as_user.
	// When archive provenance configuration (manager.json / sent_ledger_days) is invalid or
	// ledger/archive reads fail, fail closed completely rather than misclassifying a warm
	// conversation as cold start.
	if len(chats) > 0 {
		if ledger, ok := s.host.Store().(ownerStyleSentStore); ok && ledger != nil {
			windowDays, ledgerKeepDays, okWindow := s.ownerStyleWindowDays()
			if !okWindow || windowDays <= 0 {
				return nil, nil, true
			}
			return extractPureOwnerStyleSamples(ctx, e, ledger, chats, chatTargets, windowDays, ledgerKeepDays, target.TargetLang, target.MsgType)
		}
	}
	return nil, nil, false
}

// styleChain is the owner style chain once the privacy checks passed (tone.go lists its positions): personal is the card
// bound to this conversation or person (toneCard with personal set, none when its Card is ""), samples reads the owner's recent lines (with the distinct days they were written on, nil when they were not read, and whether a
// lookup failed, which fails closed), profile the knowledge base's communication style (blocked: a privacy rule
// refused it, which also refuses the card and the skeleton).
func (c *Component) styleChain(ctx context.Context, target Target, personal Guidance, samples func() ([]string, *int, bool), profile func() (string, bool)) Guidance {
	place := TonePlace(target)
	if personal.Card != "" {
		return personal
	}
	lines, ownerDays, failClosed := samples()
	if failClosed {
		return Guidance{}
	}
	if len(lines) >= ownerStyleColdStartThreshold {
		return Guidance{Samples: lines}
	}
	if ctx.Err() != nil {
		return Guidance{Samples: lines}
	}
	g := Guidance{Samples: lines}
	var blocked bool
	if g.Profile, blocked = profile(); blocked || g.Profile != "" {
		return g
	}
	place.Signals.OwnerDays = ownerDays
	if card := c.toneCard(ctx, place, false); card.Card != "" {
		g.Card, g.Tone = card.Card, card.Tone
	} else if target.TargetLang == proto.VoiceLintLangEn {
		g.Profile = outboundvoice.ENTechnicalSyncSkeleton(target.MsgType)
	}
	return g
}

// ownerStyleWindowDays bounds style-sample lookback to at most ownerStyleMaxDays (30)
// and strictly inside the configured sent_ledger_days retention window (with a 1-day
// margin so pruned ledger rows can never cause Agent-sent messages to slip through).
// A malformed manager.json fails closed.
func (c *Component) ownerStyleWindowDays() (windowDays, ledgerKeepDays int, ok bool) {
	windowDays = ownerStyleMaxDays
	ledgerKeepDays = ownerStyleDefaultLedgerDays
	if c != nil && c.host.RepositoryConfig() != "" {
		raw, err := managerconf.ReadFile(c.host.RepositoryConfig())
		if err != nil {
			return 0, 0, false
		}
		if raw != nil {
			var cfg struct {
				SentLedgerDays int `json:"sent_ledger_days"`
			}
			if json.Unmarshal(raw, &cfg) != nil {
				return 0, 0, false
			}
			switch {
			case cfg.SentLedgerDays < 0:
				// Negative disables pruning; keep only the 30-day lookback cap.
				ledgerKeepDays = 0
			case cfg.SentLedgerDays > 0:
				ledgerKeepDays = cfg.SentLedgerDays
				safe := cfg.SentLedgerDays - 1
				if safe <= 0 {
					return 0, 0, false
				}
				if safe < windowDays {
					windowDays = safe
				}
			}
		}
	}
	if ledgerKeepDays > 0 && ledgerKeepDays-1 < windowDays {
		windowDays = ledgerKeepDays - 1
	}
	if windowDays <= 0 {
		return 0, 0, false
	}
	return windowDays, ledgerKeepDays, true
}

// IsLarkFamilySource says whether s is one of Lark's connector ids (larkfamily, shared with the knowledge base's
// sent marks).
func IsLarkFamilySource(s string) bool { return larkfamily.IsSource(s) }

func ownerStyleLarkConnectors() []string { return larkfamily.Connectors() }

func ResolveChats(e *kb.Engine, target Target) ([]*kb.Chat, bool) {
	seen := map[string]bool{}
	var out []*kb.Chat
	addChat := func(id string) bool {
		if id == "" || seen[id] {
			return true
		}
		c, ok, err := e.Store.ChatStrict(id)
		if err != nil {
			return false
		}
		if !ok || c == nil {
			return true
		}
		seen[id] = true
		out = append(out, c)
		return true
	}

	if target.KbChat != "" {
		if !addChat(target.KbChat) {
			return nil, false
		}
	}
	if target.Source != "" && target.Conversation != "" {
		if IsLarkFamilySource(target.Source) {
			for _, src := range ownerStyleLarkConnectors() {
				c, ok, err := e.Store.ChatStrict(kb.ChatID(src, target.Conversation))
				if err != nil {
					return nil, false
				}
				if ok && c != nil && c.SourceID == target.Conversation && !seen[c.ID] {
					seen[c.ID] = true
					out = append(out, c)
				}
			}
		} else {
			c, ok, err := e.Store.ChatStrict(kb.ChatID(target.Source, target.Conversation))
			if err != nil {
				return nil, false
			}
			if ok && c != nil && c.SourceID == target.Conversation && !seen[c.ID] {
				seen[c.ID] = true
				out = append(out, c)
			}
			if target.Source == "mail" {
				lowerConv := strings.ToLower(target.Conversation)
				if lowerConv != target.Conversation {
					mc, okM, errM := e.Store.ChatStrict(kb.ChatID("mail", lowerConv))
					if errM != nil {
						return nil, false
					}
					if okM && mc != nil && strings.EqualFold(mc.SourceID, target.Conversation) && !seen[mc.ID] {
						seen[mc.ID] = true
						out = append(out, mc)
					}
				}
			}
		}

		// Generic connector ArchiveSources fallback (matches inbox_kb_chat.go without leaking other chats).
		if len(out) == 0 {
			suffix := kb.SafeID("-" + target.Conversation)
			for _, id := range e.Store.IDs(kb.KindChat) {
				if !strings.HasSuffix(id, suffix) || seen[id] {
					continue
				}
				c, ok, err := e.Store.ChatStrict(id)
				if err != nil {
					return nil, false
				}
				if !ok || c == nil || c.SourceID != target.Conversation {
					continue
				}
				if knowledge.ChatConnector(c) == target.Source || (IsLarkFamilySource(target.Source) && IsLarkFamilySource(knowledge.ChatConnector(c))) {
					seen[c.ID] = true
					out = append(out, c)
				}
			}
		}
	}

	// Follow bidirectional .crosswalk.json links for Lark gateway <-> larksync pairs.
	// Any crosswalk or peer-chat read/parse/symlink error fails closed so hidden alias links cannot be missed.
	for i := 0; i < len(out); i++ {
		c := out[i]
		if !IsLarkFamilySource(c.Source) && !IsLarkFamilySource(c.Connector) {
			continue
		}
		peers, err := e.Store.CrosswalkPeers(c.ID)
		if err != nil {
			return nil, false
		}
		for _, peerID := range peers {
			if seen[peerID] {
				continue
			}
			peer, ok, err := e.Store.ChatStrict(peerID)
			if err != nil {
				return nil, false
			}
			if !ok || peer == nil || peer.ID != peerID {
				continue
			}
			if !IsLarkFamilySource(peer.Source) && !IsLarkFamilySource(peer.Connector) {
				continue
			}
			seen[peerID] = true
			out = append(out, peer)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, true
}

func TargetIDs(target Target, chats []*kb.Chat) map[string]bool {
	ids := map[string]bool{}
	if target.Conversation != "" {
		ids[target.Conversation] = true
		if target.Source == "mail" {
			ids[strings.ToLower(target.Conversation)] = true
		}
	}
	for _, c := range chats {
		if c.SourceID != "" {
			ids[c.SourceID] = true
			if c.Source == "mail" || knowledge.ChatConnector(c) == "mail" {
				ids[strings.ToLower(c.SourceID)] = true
			}
		}
		if c.ID != "" {
			ids[c.ID] = true
		}
	}
	return ids
}

func VisibilityApplies(cfg *assistantwire.InboxVisibilityConfig, source string, chats []*kb.Chat) bool {
	if cfg == nil || (!cfg.DirectChats && len(cfg.Chats) == 0) {
		return false
	}
	checkSource := func(src string) bool {
		if src == "" {
			return false
		}
		if cfg.AppliesTo(src) {
			return true
		}
		if IsLarkFamilySource(src) {
			return cfg.AppliesTo("lark") || cfg.AppliesTo("larkcli") || cfg.AppliesTo("larksync")
		}
		return false
	}
	if checkSource(source) {
		return true
	}
	for _, c := range chats {
		if checkSource(c.Source) || checkSource(c.Connector) {
			return true
		}
	}
	return false
}

// VisibilityExcluded fails closed when any alias of the target conversation
// is excluded by visCfg (explicit chat list, direct-chats switch, or missing generic
// provider support), quarantined via persisted InboxItem.VisibilityExcluded (including
// merged survivors/members), active in a "Just me" turn, or linked to a Todo/agent in
// an isolated/redacting space.
func (s *Component) VisibilityExcluded(ctx context.Context, target Target, chats []*kb.Chat, targetIDs map[string]bool, visCfg *assistantwire.InboxVisibilityConfig) bool {
	if VisibilityApplies(visCfg, target.Source, chats) {
		checkProvider := func(src string) bool {
			src = strings.TrimSpace(src)
			if src == "" || IsLarkFamilySource(src) || !visCfg.AppliesTo(src) {
				return true
			}
			return s.host.VisibilityProviderAllowed(visCfg, src)
		}
		if !checkProvider(target.Source) {
			return true
		}
		isMail := strings.TrimSpace(target.Source) == "mail"
		for _, c := range chats {
			if !checkProvider(c.Source) || !checkProvider(c.Connector) {
				return true
			}
			if c.Source == "mail" || knowledge.ChatConnector(c) == "mail" {
				isMail = true
			}
		}
		var lowerTargetIDs map[string]bool
		if isMail {
			lowerTargetIDs = make(map[string]bool, len(targetIDs))
			for id := range targetIDs {
				lowerTargetIDs[strings.ToLower(id)] = true
			}
		}
		for _, excluded := range visCfg.Chats {
			ex := strings.TrimSpace(excluded)
			if ex == "" {
				continue
			}
			if targetIDs[ex] || (isMail && lowerTargetIDs[strings.ToLower(ex)]) {
				return true
			}
			if target.ContactID != "" && (ex == target.ContactID || (isMail && strings.EqualFold(ex, target.ContactID))) {
				return true
			}
			if stripped := outboundvoice.MessageTarget(ex); stripped != "" && (targetIDs[stripped] || stripped == target.ContactID) {
				return true
			}
			if feed, ok := outboundvoice.LarkChatFeed(ex); ok && targetIDs[feed] {
				return true
			}
		}
		if visCfg.DirectChats {
			// Require at least one resolved chat and every resolved chat to be verifiably a group
			// (fail closed on dm/bot/mail/unknown or unarchived conversations).
			if target.IsDirect || len(chats) == 0 {
				return true
			}
			for _, c := range chats {
				if c.Kind != "group" {
					return true
				}
			}
		}
	}

	// Also honor persisted per-item quarantine markers (VisibilityExcluded / MergedInto /
	// MergedFrom / VisibilityContentRefs), "Just me" sessions, and linked redacted-space
	// Todos/agents even if visCfg is nil or narrowed later.
	return s.host.ConversationVisibilityExcluded(ctx, target, chats, targetIDs, visCfg)
}

// extractPureOwnerStyleSamples also counts the distinct days the owner typed a line on in the window, a lower bound
// (the scan stops once it has enough samples or reaches its bounds): the tone setting's owner_days (tone.go); nil
// when it could not tell.
func extractPureOwnerStyleSamples(ctx context.Context, e *kb.Engine, ledger ownerStyleSentStore, chats []*kb.Chat, chatTargets map[string]bool, windowDays, ledgerKeepDays int, targetLang proto.VoiceLintLang, msgType string) ([]string, *int, bool) {
	nowUTC := time.Now().UTC()
	minDay := nowUTC.AddDate(0, 0, -windowDays).Format("2006-01-02")
	maxDay := nowUTC.AddDate(0, 0, 2).Format("2006-01-02")
	var pruneCutoff time.Time
	if ledgerKeepDays > 0 {
		pruneCutoff = nowUTC.AddDate(0, 0, -ledgerKeepDays).Add(ownerStyleSentSlack)
	}

	// Group by calendar day BEFORE truncating to windowDays / ownerStyleMaxDays and
	// before batch splitting so crosswalked peers sharing a day are never split across
	// batch boundaries or crowded out by double-counting.
	byDay := map[string][]ownerStyleDayRef{}
	for _, c := range chats {
		days := e.Store.Days(c.ID)
		for _, d := range days {
			if _, err := time.Parse("2006-01-02", d); err != nil {
				continue
			}
			if d < minDay || d > maxDay {
				continue
			}
			byDay[d] = append(byDay[d], ownerStyleDayRef{chat: c, day: d})
		}
	}
	if len(byDay) == 0 {
		return nil, new(int), false
	}
	groups := make([]ownerStyleDayGroup, 0, len(byDay))
	for d, refs := range byDay {
		sort.Slice(refs, func(i, j int) bool { return refs[i].chat.ID < refs[j].chat.ID })
		groups = append(groups, ownerStyleDayGroup{day: d, refs: refs})
	}
	// Newest calendar day first.
	sort.Slice(groups, func(i, j int) bool { return groups[i].day > groups[j].day })
	if len(groups) > ownerStyleMaxDays {
		groups = groups[:ownerStyleMaxDays]
	}

	connectors := ownerStyleLedgerConnectors(chats)
	if len(connectors) == 0 {
		return nil, nil, false
	}

	var collected []ownerStyleCandidate
	seenKeys := map[string]bool{}
	ownerDays := map[string]bool{}
	totalRunes := 0
	totalBytes := 0
	inspected := 0
	scannedBytes := 0
	budgetFull := false

	batches := splitOwnerStyleDayBatches(groups, ownerStyleFirstBatchDays)
	for _, batch := range batches {
		if budgetFull || len(collected) >= ownerStyleTargetSamples || inspected >= ownerStyleMaxMessages || scannedBytes >= ownerStyleMaxScanBytes {
			break
		}
		if ctx.Err() != nil {
			return nil, nil, true
		}
		rows, ok := fetchOwnerStyleLedgerBatch(ctx, ledger, connectors, batch)
		if !ok {
			// Ledger query failed or timed out: fail closed (omit both archive samples and
			// cold-start fallback) so warm conversations never misclassify as cold start.
			return nil, nil, true
		}
		for _, dayGroup := range batch {
			if budgetFull || len(collected) >= ownerStyleTargetSamples || inspected >= ownerStyleMaxMessages || scannedBytes >= ownerStyleMaxScanBytes {
				break
			}
			if ctx.Err() != nil {
				return nil, nil, true
			}

			var dayCandidates []ownerStyleCandidate
			daySeen := map[string]bool{}
			for _, ref := range dayGroup.refs {
				if inspected >= ownerStyleMaxMessages || scannedBytes >= ownerStyleMaxScanBytes {
					break
				}
				if ctx.Err() != nil {
					return nil, nil, true
				}
				// Pre-check file sizes without reading into memory so oversized day logs or
				// receipts cannot bypass ownerStyleMaxScanBytes or the 400ms hot-path budget.
				dayBytes, receiptsBytes, statErr := e.Store.DayFileSizes(ref.chat.ID, ref.day)
				if statErr != nil {
					return nil, nil, true
				}
				remScan := int64(ownerStyleMaxScanBytes - scannedBytes)
				if dayBytes > remScan || receiptsBytes > remScan {
					continue
				}

				msgs, _, _, identity, err := e.DayWithIdentity(ref.chat.ID, ref.day)
				if err != nil {
					if errors.Is(err, kb.ErrNotFound) {
						continue
					}
					return nil, nil, true
				}
				zone := identity.Zone
				if zone == nil {
					zone = time.UTC
				}
				chat := identity.Chat
				if chat == nil {
					chat = ref.chat
				}

				// Scan newest -> oldest within the day file.
				for i := len(msgs) - 1; i >= 0; i-- {
					if inspected >= ownerStyleMaxMessages || scannedBytes >= ownerStyleMaxScanBytes {
						break
					}
					// Fast path when only one chat exists for this day: stop scanning once we have
					// enough unique candidates (daySeen prevents repeated messages from breaking early).
					if len(dayGroup.refs) == 1 && (budgetFull || len(collected)+len(dayCandidates) >= ownerStyleTargetSamples) {
						break
					}
					inspected++
					m := msgs[i]
					scannedBytes += len(m.Text)
					if m.SentBy != "" {
						continue
					}
					at, sender, body, ok := parseOwnerStyleDayMessage(m.Text, ref.day, zone)
					if !ok {
						continue
					}
					id, known := identity.Messages[m.N]
					mine := sender == "我" // i18n-ignore: the archive's canonical owner label
					if known {
						mine = id.Mine && !id.Ambiguous
					}
					if !mine {
						continue
					}
					if id.At.IsZero() && ownerStyleRepeatedMinute(at, zone) {
						continue
					}
					ts := at
					if !id.At.IsZero() {
						ts = id.At
					}
					// Guard against timezone edge cases where a local calendar day still straddles
					// the UTC sent_as_user prune boundary.
					if !pruneCutoff.IsZero() && ts.Before(pruneCutoff) {
						continue
					}
					if ownerStyleMatchedByLedger(chat, chatTargets, id, at, body, rows) {
						continue
					}
					ownerDays[ref.day] = true

					cleaned, ok := cleanOwnerStyleSample(body)
					if !ok || !outboundvoice.SampleMatchesTargetLang("", cleaned, targetLang) {
						continue
					}
					dedupKey := outboundvoice.StyleDedupKey(cleaned)
					if dedupKey == "" || seenKeys[dedupKey] || daySeen[dedupKey] {
						continue
					}
					if len(dayGroup.refs) == 1 {
						daySeen[dedupKey] = true
					}
					dayCandidates = append(dayCandidates, ownerStyleCandidate{
						text: cleaned,
						key:  dedupKey,
						chat: chat.ID,
						at:   ts,
						line: m.N,
					})
				}
			}

			if len(dayGroup.refs) > 1 && len(dayCandidates) > 1 {
				// Sort newest -> oldest across crosswalked chats for the same day.
				sort.SliceStable(dayCandidates, func(i, j int) bool {
					if !dayCandidates[i].at.Equal(dayCandidates[j].at) {
						return dayCandidates[i].at.After(dayCandidates[j].at)
					}
					if dayCandidates[i].chat != dayCandidates[j].chat {
						return dayCandidates[i].chat < dayCandidates[j].chat
					}
					return dayCandidates[i].line > dayCandidates[j].line
				})
			}

			for _, cand := range dayCandidates {
				if budgetFull || len(collected) >= ownerStyleTargetSamples {
					break
				}
				if seenKeys[cand.key] {
					continue
				}
				cleaned := cand.text
				dedupKey := cand.key
				sampleRunes := utf8.RuneCountInString(cleaned)
				sampleBytes := len(cleaned)
				if totalRunes+sampleRunes > ownerStyleMaxTotalRunes || totalBytes+sampleBytes > ownerStyleMaxTotalBytes {
					if len(collected) >= ownerStyleMinSamples {
						budgetFull = true
						break
					}
					remRunes := ownerStyleMaxTotalRunes - totalRunes
					remBytes := ownerStyleMaxTotalBytes - totalBytes
					if remRunes < 40 || remBytes < 60 {
						continue
					}
					cleaned = clipOwnerStyleBudget(cleaned, remRunes, remBytes)
					sampleRunes = utf8.RuneCountInString(cleaned)
					sampleBytes = len(cleaned)
					if sampleRunes < MinSampleRunes || !ContainsLetter(cleaned) {
						continue
					}
					dedupKey = outboundvoice.StyleDedupKey(cleaned)
					if dedupKey == "" || seenKeys[dedupKey] {
						continue
					}
				}

				seenKeys[dedupKey] = true
				totalRunes += sampleRunes
				totalBytes += sampleBytes
				cand.text = cleaned
				cand.key = dedupKey
				collected = append(collected, cand)
			}
		}
	}

	days := len(ownerDays)
	if len(collected) == 0 {
		return nil, &days, false
	}
	// Present samples in chronological order (oldest -> newest).
	sort.SliceStable(collected, func(i, j int) bool {
		if !collected[i].at.Equal(collected[j].at) {
			return collected[i].at.Before(collected[j].at)
		}
		if collected[i].chat != collected[j].chat {
			return collected[i].chat < collected[j].chat
		}
		return collected[i].line < collected[j].line
	})
	out := make([]string, len(collected))
	for i, c := range collected {
		out[i] = c.text
	}
	if msgType != "" {
		out = outboundvoice.RankStyleSamplesForMsgType(out, msgType)
	}
	return out, &days, false
}

func splitOwnerStyleDayBatches(groups []ownerStyleDayGroup, firstSize int) [][]ownerStyleDayGroup {
	if len(groups) <= firstSize {
		return [][]ownerStyleDayGroup{groups}
	}
	return [][]ownerStyleDayGroup{groups[:firstSize], groups[firstSize:]}
}

func ownerStyleLedgerConnectors(chats []*kb.Chat) []string {
	seen := map[string]bool{}
	var out []string
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, chat := range chats {
		conn := knowledge.ChatConnector(chat)
		if IsLarkFamilySource(conn) || IsLarkFamilySource(chat.Source) {
			for _, lc := range ownerStyleLarkConnectors() {
				add(lc)
			}
			continue
		}
		add(conn)
	}
	sort.Strings(out)
	return out
}

func fetchOwnerStyleLedgerBatch(ctx context.Context, ledger ownerStyleSentStore, connectors []string, batch []ownerStyleDayGroup) ([]db.SentAsUser, bool) {
	if len(batch) == 0 {
		return nil, true
	}
	// batch is sorted newest day first, oldest day last.
	newestDay, err1 := time.Parse("2006-01-02", batch[0].day)
	oldestDay, err2 := time.Parse("2006-01-02", batch[len(batch)-1].day)
	if err1 != nil || err2 != nil {
		return nil, false
	}
	since := oldestDay.UTC().Add(-ownerStyleLedgerPad)
	until := newestDay.UTC().Add(24*time.Hour + ownerStyleLedgerPad)

	var all []db.SentAsUser
	for _, conn := range connectors {
		rows, err := ledger.SentAsUsersForArchive(ctx, conn, since, until)
		if err != nil {
			return nil, false
		}
		all = append(all, rows...)
	}
	return all, true
}

// ConversationSends returns the structured sent_as_user ledger rows matched to target's resolved KB chats
// in [since-slack, now+slack), along with the ledger-retention style floor and safety policy mirroring
// ownerStyleWindowDays. ok is false when the KB, chats, crosswalk, or ledger could not be read in time;
// a store without a ledger returns (nil, true, zero, true).
func (c *Component) ConversationSends(ctx context.Context, target Target, since, now time.Time) (sends []connectorwire.SentAsUser, ok bool, styleFloor time.Time, styleSafe bool) {
	if c == nil || target.Empty() {
		return nil, true, time.Time{}, true
	}
	ledger, has := c.host.Store().(ownerStyleSentStore)
	if !has || ledger == nil {
		return nil, true, time.Time{}, true
	}
	_, ledgerKeepDays, okWindow := c.ownerStyleWindowDays()
	styleSafe = okWindow
	if okWindow && ledgerKeepDays > 0 {
		refNow := now
		if refNow.IsZero() {
			refNow = time.Now()
		}
		styleFloor = refNow.UTC().AddDate(0, 0, -(ledgerKeepDays - 1))
	}
	lookupCtx, cancel := context.WithTimeout(ctx, ownerStyleLookupTimeout)
	defer cancel()
	e, err := c.host.Knowledge().Get(lookupCtx)
	if err != nil || e == nil || e.Store == nil {
		return nil, false, time.Time{}, false
	}
	chats, okChats := ResolveChats(e, target)
	if !okChats {
		return nil, false, time.Time{}, false
	}
	querySince := since
	if !querySince.IsZero() {
		querySince = querySince.Add(-ownerStyleSentSlack)
	}
	queryUntil := now.Add(ownerStyleSentSlack)
	chatTargets := TargetIDs(target, chats)
	for _, conn := range ownerStyleLedgerConnectors(chats) {
		rows, err := ledger.SentAsUsersForArchive(lookupCtx, conn, querySince, queryUntil)
		if err != nil {
			return nil, false, time.Time{}, false
		}
		for _, row := range rows {
			for _, chat := range chats {
				if ownerStyleRowMatchesTarget(chat, row, chatTargets) {
					sends = append(sends, row)
					break
				}
			}
		}
	}
	return sends, true, styleFloor, styleSafe
}

func parseOwnerStyleDayMessage(text, day string, zone *time.Location) (time.Time, string, string, bool) {
	return outboundvoice.ParseArchiveDayMessage(text, day, zone)
}

func ownerStyleSentRef(row db.SentAsUser) string {
	ref := strings.TrimSpace(row.MessageRef)
	if ref == "" {
		return ""
	}
	if row.Connector == "github" {
		switch row.Action {
		case "github_comment":
			return "c" + ref
		case "github_review":
			return "r" + ref
		default:
			return ""
		}
	}
	return ref
}

func ownerStyleRowTargets(row db.SentAsUser) []string {
	if len(row.Target) == 0 {
		return nil
	}
	var target map[string]json.RawMessage
	if json.Unmarshal(row.Target, &target) != nil {
		return nil
	}
	var accountID string
	_ = json.Unmarshal(target["account_id"], &accountID)
	accountID = strings.TrimSpace(accountID)

	var out []string
	addTarget := func(value string, emailField bool) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		out = append(out, value)
		if emailField {
			lower := strings.ToLower(value)
			if lower != value {
				out = append(out, lower)
			}
			if accountID != "" {
				out = append(out, strings.ToLower(accountID)+"-"+lower)
			}
		}
		if chat := larkfamily.Chat(value); chat != "" {
			out = append(out, chat)
		}
	}
	for _, key := range []string{"chat", "thread", "channel", "conversation", "recipient", "to", "cc", "bcc", "ref"} {
		raw, ok := target[key]
		if !ok || len(raw) == 0 {
			continue
		}
		emailField := key == "to" || key == "cc" || key == "bcc" || key == "recipient"
		var single string
		if json.Unmarshal(raw, &single) == nil {
			addTarget(single, emailField)
			continue
		}
		if emailField {
			var list []string
			if json.Unmarshal(raw, &list) == nil {
				for _, item := range list {
					addTarget(item, true)
				}
			}
		}
	}
	return out
}

func ownerStyleMailMeta(row db.SentAsUser) (accountID, subject string) {
	if len(row.Target) == 0 {
		return "", ""
	}
	var target struct {
		AccountID string `json:"account_id"`
		Subject   string `json:"subject"`
	}
	if json.Unmarshal(row.Target, &target) != nil {
		return "", ""
	}
	return strings.TrimSpace(target.AccountID), strings.TrimSpace(target.Subject)
}

func ownerStyleStripMailSubjectPrefix(body string) string {
	// The Mail program formats archived mail lines as "【<subject>】<body>".
	if !strings.HasPrefix(body, "【") { // i18n-ignore: KB mail archive subject wrapper
		return ""
	}
	_, rest, ok := strings.Cut(body[len("【"):], "】") // i18n-ignore: KB mail archive subject wrapper
	if !ok {
		return ""
	}
	return strings.TrimSpace(rest)
}

func ownerStyleRowMatchesTarget(chat *kb.Chat, row db.SentAsUser, chatTargets map[string]bool) bool {
	targets := ownerStyleRowTargets(row)
	for _, v := range targets {
		if chatTargets[v] {
			return true
		}
	}
	if chat != nil && (chat.Source == "mail" || knowledge.ChatConnector(chat) == "mail") && row.Connector == "mail" {
		lowerSourceID := strings.ToLower(chat.SourceID)
		acct, _ := ownerStyleMailMeta(row)
		// Owner-sent mails are archived by the Mail program under "<account_id>-<owner_email>"
		// (Sent/self session), while sent_as_user records target.account_id + recipient emails.
		// Match any row for the same mail account (or legacy row without account_id); Pass 2
		// still requires timestamp proximity and exact/truncated subject+body agreement.
		if acct != "" {
			return strings.HasPrefix(lowerSourceID, strings.ToLower(acct)+"-")
		}
		if len(targets) == 0 {
			return true
		}
		for _, v := range targets {
			if strings.Contains(v, "@") {
				return true
			}
		}
	}
	return false
}

func ownerStyleSameRefNamespace(chatConn, rowConn, archiveRef, rowRef string) bool {
	// Mail KB archives record IMAP UIDs while sent_as_user records RFC 5322 Message-IDs;
	// their ID namespaces are disjoint, so a ref mismatch must never skip Pass 2 text matching.
	if chatConn == "mail" || rowConn == "mail" {
		return false
	}
	if IsLarkFamilySource(chatConn) && IsLarkFamilySource(rowConn) {
		// Within Lark, only treat two non-empty refs as the same ID namespace when both are
		// open-platform om_* IDs or both are non-om_ gateway IDs.
		return larkfamily.SameRefSpace(archiveRef, rowRef)
	}
	return chatConn == rowConn
}

func isLarkOpenPlatformID(id string) bool { return larkfamily.IsOpenPlatformID(id) }

func ownerStyleCrossLarkFormatMismatch(chat *kb.Chat, row db.SentAsUser) bool {
	chatIsOpen := isLarkOpenPlatformID(chat.SourceID)
	targets := ownerStyleRowTargets(row)
	if len(targets) == 0 {
		return true
	}
	sawAny := false
	for _, t := range targets {
		norm := t
		if chat := larkfamily.Chat(norm); chat != "" {
			norm = chat
		}
		if norm == "" {
			continue
		}
		sawAny = true
		if isLarkOpenPlatformID(norm) == chatIsOpen {
			// Same ID namespace, so a non-matching ID points to a different chat.
			return false
		}
	}
	return sawAny
}

func ownerStyleMatchKey(s string) string { return outboundvoice.StyleMatchKey(s) }

func ownerStyleTrimEllipsis(s string) (string, bool) { return outboundvoice.TrimStyleEllipsis(s) }

func ownerStyleMailTextMatches(body, bodyKey, rowText, rowKey, subject string) bool {
	bodyTrim, bodyClipped := ownerStyleTrimEllipsis(body)
	bodyTrimKey := ownerStyleMatchKey(bodyTrim)
	rowTrim, rowHasEllipsis := ownerStyleTrimEllipsis(rowText)
	rowTrimKey := ownerStyleMatchKey(rowTrim)
	rowClipped := rowHasEllipsis || utf8.RuneCountInString(rowText) >= ClippedMinRune

	matchPair := func(archFull, archTrim, ledFull, ledTrim string) bool {
		if archFull == "" || ledFull == "" {
			return false
		}
		if archFull == ledFull {
			return true
		}
		if bodyClipped && archTrim != "" && strings.HasPrefix(ledFull, archTrim) {
			return true
		}
		if rowClipped && ledTrim != "" {
			if strings.HasPrefix(archFull, ledTrim) {
				return true
			}
			if bodyClipped && archTrim != "" && (strings.HasPrefix(archTrim, ledTrim) || strings.HasPrefix(ledTrim, archTrim)) {
				return true
			}
		}
		return false
	}

	if subject != "" {
		// Construct the exact archive wrapper directly so subjects containing "】" match cleanly.
		subjPrefix := "【" + subject + "】" // i18n-ignore: KB mail archive subject wrapper
		withSubjFull := ownerStyleMatchKey(subjPrefix + rowText)
		withSubjTrim := ownerStyleMatchKey(subjPrefix + rowTrim)
		if matchPair(bodyKey, bodyTrimKey, withSubjFull, withSubjTrim) {
			return true
		}
	}

	// Fallback when subject is absent or modified (e.g. reply prefix): compare body after "【...】".
	if withoutSubj := ownerStyleStripMailSubjectPrefix(body); withoutSubj != "" {
		archNoSubjFull := ownerStyleMatchKey(withoutSubj)
		archNoSubjTrim, _ := ownerStyleTrimEllipsis(withoutSubj)
		if matchPair(archNoSubjFull, ownerStyleMatchKey(archNoSubjTrim), rowKey, rowTrimKey) {
			return true
		}
	}
	return matchPair(bodyKey, bodyTrimKey, rowKey, rowTrimKey)
}

func ownerStyleMatchedByLedger(chat *kb.Chat, chatTargets map[string]bool, id kb.MessageIdentity, minute time.Time, body string, rows []db.SentAsUser) bool {
	if len(rows) == 0 {
		return false
	}
	chatConn := knowledge.ChatConnector(chat)
	chatLark := IsLarkFamilySource(chatConn) || IsLarkFamilySource(chat.Source)
	chatMail := chatConn == "mail" || chat.Source == "mail"

	// Pass 1: exact message_ref / message_id match (preferred first).
	if id.Ref != "" {
		for _, row := range rows {
			if outboundvoice.IsOwnerAuthoredHumanSend(row) {
				continue
			}
			ref := ownerStyleSentRef(row)
			if ref == "" || ref != id.Ref {
				continue
			}
			rowLark := IsLarkFamilySource(row.Connector)
			switch {
			case chatLark && rowLark:
				return true
			case chatConn == "github" && row.Connector == "github" && chat.Source == "github":
				return true
			case row.Connector == chatConn && ownerStyleRowMatchesTarget(chat, row, chatTargets):
				return true
			}
		}
	}

	// Pass 2: kbsent-compatible text + timestamp fallback (catches rows recorded before
	// message_ref capture, legacy archives without receipts, mail UID vs Message-ID mismatch,
	// and cross-connector larkcli -> lark gateway sends).
	bodyKey := ownerStyleMatchKey(body)
	strippedBodyKey := ownerStyleMatchKey(stripOwnerStyleAttachments(body))
	if bodyKey == "" && strippedBodyKey == "" {
		return false
	}

	var winStart, winEnd time.Time
	if !id.At.IsZero() {
		winStart = id.At.Add(-ownerStyleSentSlack)
		winEnd = id.At.Add(ownerStyleSentSlack)
	} else {
		winStart = minute.Add(-ownerStyleSentSlack)
		winEnd = minute.Add(time.Minute + ownerStyleSentSlack)
	}

	for _, row := range rows {
		if outboundvoice.IsBotIdentitySend(row) || outboundvoice.IsOwnerAuthoredHumanSend(row) {
			continue
		}
		if row.At.Before(winStart) || row.At.After(winEnd) {
			continue
		}
		rowLark := IsLarkFamilySource(row.Connector)
		if chatLark && rowLark {
			// Match if target matches OR if one side uses open-platform oc_ IDs and the other
			// uses gateway feed IDs without a crosswalk entry yet.
			if !ownerStyleRowMatchesTarget(chat, row, chatTargets) && !ownerStyleCrossLarkFormatMismatch(chat, row) {
				continue
			}
		} else {
			if row.Connector != chatConn || !ownerStyleRowMatchesTarget(chat, row, chatTargets) {
				continue
			}
		}

		// If both archive and ledger carry non-empty IDs from the same ID namespace
		// and they did not match in Pass 1, this ledger row is a distinct message.
		rowRef := ownerStyleSentRef(row)
		if id.Ref != "" && rowRef != "" && ownerStyleSameRefNamespace(chatConn, row.Connector, id.Ref, rowRef) {
			continue
		}

		rowKey := ownerStyleMatchKey(row.Text)
		if rowKey == "" {
			continue
		}
		if chatMail {
			_, subj := ownerStyleMailMeta(row)
			if ownerStyleMailTextMatches(body, bodyKey, row.Text, rowKey, subj) {
				return true
			}
			continue
		}
		if rowKey == bodyKey || (strippedBodyKey != "" && rowKey == strippedBodyKey) {
			return true
		}
		// Handle long messages clipped by sent_as_user at connector.SentTextMost.
		rowTrim, rowHasEllipsis := ownerStyleTrimEllipsis(row.Text)
		if rowHasEllipsis || utf8.RuneCountInString(row.Text) >= ClippedMinRune {
			rowPrefix := ownerStyleMatchKey(rowTrim)
			if rowPrefix != "" &&
				(strings.HasPrefix(bodyKey, rowPrefix) || (strippedBodyKey != "" && strings.HasPrefix(strippedBodyKey, rowPrefix))) {
				return true
			}
		}
	}
	return false
}

func ownerStyleRepeatedMinute(at time.Time, zone *time.Location) bool {
	return outboundvoice.RepeatedLocalMinute(at, zone)
}

func stripOwnerStyleAttachments(s string) string { return outboundvoice.StripStyleAttachments(s) }

func cleanOwnerStyleSample(raw string) (string, bool) {
	return outboundvoice.CleanStyleSample(raw, kb.PrivateProfileLine, outboundscan.HasSignal, func(s string) bool {
		blocks, nonFenced := SplitToneFencedBlocks(s)
		if StartsWithToneFence(s) && len(blocks) == 0 {
			return false
		}
		if len(blocks) == 0 {
			return true
		}
		prose := strings.TrimSpace(strings.Join(nonFenced, " "))
		return utf8.RuneCountInString(prose) >= 10 && ContainsLetter(prose)
	})
}

func clipOwnerStyleBudget(s string, maxRunes, maxBytes int) string {
	return outboundvoice.ClipStyleBudget(s, maxRunes, maxBytes)
}

// NewTag generates a per-request random nonce XML-like delimiter tag
// ("owner-style-samples-<16hex>") guaranteed not to appear inside samples or extra texts.
func NewTag(samples []string, extra ...string) string {
	combined := make([]string, 0, len(samples)+len(extra))
	combined = append(combined, samples...)
	combined = append(combined, extra...)
	return newIsolatedStyleNonceTag("owner-style-samples-", nil, combined)
}

// NewProfileTag generates a per-request random nonce XML-like delimiter tag
// ("owner-style-profile-<16hex>") distinct from avoidTag and absent from samples and profile.
func NewProfileTag(avoidTag string, samples []string, profile string) string {
	combined := make([]string, 0, len(samples)+2)
	combined = append(combined, avoidTag, profile)
	combined = append(combined, samples...)
	return newIsolatedStyleNonceTag("owner-style-profile-", []string{avoidTag}, combined)
}

// newOutboundToneStyleTag generates a per-request random nonce XML-like delimiter tag
// ("style_samples_<16hex>") distinct from draftTag and absent from draft, samples, and extra texts.
func newOutboundToneStyleTag(draftTag, draft string, samples []string, extra ...string) string {
	combined := make([]string, 0, len(samples)+len(extra)+2)
	combined = append(combined, draftTag, draft)
	combined = append(combined, samples...)
	combined = append(combined, extra...)
	return newIsolatedStyleNonceTag("style_samples_", []string{draftTag}, combined)
}

// newOutboundToneStyleProfileTag generates a per-request random nonce XML-like delimiter tag
// ("style_profile_<16hex>") distinct from draftTag and styleSamplesTag and absent from all payloads.
func newOutboundToneStyleProfileTag(draftTag, styleSamplesTag, draft string, samples []string, profile string, extra ...string) string {
	combined := make([]string, 0, len(samples)+len(extra)+4)
	combined = append(combined, draftTag, styleSamplesTag, draft, profile)
	combined = append(combined, samples...)
	combined = append(combined, extra...)
	return newIsolatedStyleNonceTag("style_profile_", []string{draftTag, styleSamplesTag}, combined)
}

func newIsolatedStyleNonceTag(prefix string, avoid []string, texts []string) string {
	return outboundvoice.NewIsolatedStyleNonceTag(prefix, avoid, texts)
}

// ---- Wave E-2: KB entity communication_style cold-start resolution & privacy guards ----

var kbExtraSensitiveTags = []string{
	"private", "sensitive", "confidential", "secret", "medical",
	"健康", "私密", "隐私", "医疗", "体检", "财务", "法律", "情感", // i18n-ignore: KB tag sensitivity classification
}

func kbTaggingSensitive(t kb.Tagging) bool {
	for _, cat := range t.SensitiveCategories {
		if kbwire.IsSensitiveCategory(strings.TrimSpace(cat)) {
			return true
		}
	}
	for _, raw := range t.Tags {
		tag := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
		if tag == "" {
			continue
		}
		if kbwire.IsSensitiveCategory(tag) {
			return true
		}
		for _, s := range kbExtraSensitiveTags {
			if strings.EqualFold(tag, s) {
				return true
			}
		}
	}
	return false
}

func PersonConnector(p *kb.Person) string {
	if p == nil {
		return ""
	}
	if c := strings.TrimSpace(p.Connector); c != "" {
		return c
	}
	return strings.TrimSpace(p.Source)
}

// PersonSiblingsStrict returns p plus any Lark-family sibling Person records sharing
// the same SourceID across ownerStyleLarkConnectors. Fails closed on any non-ErrNotExist read error.
func PersonSiblingsStrict(e *kb.Engine, p *kb.Person) ([]*kb.Person, bool) {
	if p == nil {
		return nil, false
	}
	out := []*kb.Person{p}
	if p.SourceID == "" || (!IsLarkFamilySource(p.Source) && !IsLarkFamilySource(PersonConnector(p))) {
		return out, true
	}
	if e == nil || e.Store == nil {
		return nil, false
	}
	seen := map[string]bool{p.ID: true}
	for _, src := range ownerStyleLarkConnectors() {
		sibID := kb.PersonID(src, p.SourceID)
		if sibID == "" || seen[sibID] {
			continue
		}
		sib, ok, err := e.Store.PersonStrict(sibID)
		if err != nil {
			return nil, false
		}
		if ok && sib != nil && sib.SourceID == p.SourceID {
			seen[sib.ID] = true
			out = append(out, sib)
		}
	}
	return out, true
}

// EntitySensitive reports whether a KB chat or person (or any of its linked projects
// or linked sensitive/health items) carries sensitive/private/health classification.
// Fails closed whenever a referenced project or item cannot be read cleanly.
func EntitySensitive(e *kb.Engine, t kb.Tagging, projects []string) bool {
	if kbTaggingSensitive(t) {
		return true
	}
	if len(projects) == 0 {
		return false
	}
	if e == nil || e.Store == nil {
		return true
	}
	for _, slug := range projects {
		pr, ok, err := e.Store.ProjectStrict(slug)
		if err != nil {
			return true
		}
		if !ok || pr == nil {
			continue
		}
		if kbTaggingSensitive(pr.Tagging) {
			return true
		}
		for _, ref := range pr.Items {
			kind, id, hasSlash := strings.Cut(ref, "/")
			if !hasSlash || kind == "" || id == "" {
				continue
			}
			it, exists, itemErr := e.Store.ItemStrict(kind, id)
			if itemErr != nil {
				return true
			}
			if exists && it != nil {
				if it.Sensitive || kbwire.IsSensitiveCategory(it.Category) || kbTaggingSensitive(it.Tagging) {
					return true
				}
			}
		}
	}
	return false
}

// ChatDirectPersonSensitive reports whether a non-group chat links to any sensitive/health person
// (including Lark-family sibling Person records). Fails closed on any non-ErrNotExist store error.
func ChatDirectPersonSensitive(e *kb.Engine, c *kb.Chat) bool {
	if c == nil || c.Kind == "group" || len(c.People) == 0 {
		return false
	}
	if e == nil || e.Store == nil {
		return true
	}
	for _, pid := range c.People {
		p, ok, err := e.Store.PersonStrict(pid)
		if err != nil {
			return true
		}
		if !ok || p == nil || p.Status == "ignored" || p.Status == "self" {
			continue
		}
		siblings, okSib := PersonSiblingsStrict(e, p)
		if !okSib {
			return true
		}
		for _, sp := range siblings {
			if EntitySensitive(e, sp.Tagging, sp.Projects) {
				return true
			}
		}
	}
	return false
}

// ChatDirectPeopleExcluded enforces contactID-level visibility, quarantine, and sibling-person
// DM exclusion on every external participant of a non-group KB chat. Fails closed on store errors.
func (s *Component) ChatDirectPeopleExcluded(ctx context.Context, e *kb.Engine, c *kb.Chat, visCfg *assistantwire.InboxVisibilityConfig) bool {
	if c == nil || c.Kind == "group" || len(c.People) == 0 {
		return false
	}
	if e == nil || e.Store == nil {
		return true
	}
	for _, pid := range c.People {
		p, ok, err := e.Store.PersonStrict(pid)
		if err != nil {
			return true
		}
		if !ok || p == nil || p.Status == "ignored" || p.Status == "self" {
			continue
		}
		pt := Target{
			Source:       knowledge.ChatConnector(c),
			Conversation: c.SourceID,
			KbChat:       c.ID,
			ContactID:    p.SourceID,
			IsDirect:     true,
		}
		if s.VisibilityExcluded(ctx, pt, []*kb.Chat{c}, TargetIDs(pt, []*kb.Chat{c}), visCfg) {
			return true
		}
		if s.PersonDMExcluded(ctx, e, p, visCfg) {
			return true
		}
	}
	return false
}

// ProfileContentSafe validates that a sanitized communication_style string
// carries usable text and no private profile markers or outbound PII/credential signals.
func ProfileContentSafe(raw string) (string, bool) {
	s := kb.SanitizeCommunicationStyle(raw)
	if utf8.RuneCountInString(s) < MinSampleRunes || !ContainsLetter(s) {
		return "", false
	}
	if kb.PrivateProfileLine(s) {
		return "", false
	}
	if outboundscan.HasSignal(outboundvoice.NormalizeStylePrivacyText(s)) {
		return "", false
	}
	return s, true
}

func isPrimaryOwnerStyleChat(c *kb.Chat, target Target) bool {
	if c == nil {
		return false
	}
	if target.KbChat != "" && c.ID == target.KbChat {
		return true
	}
	if target.Source != "" && target.Conversation != "" {
		if c.ID == kb.ChatID(target.Source, target.Conversation) {
			return true
		}
		if target.Source == "mail" && c.ID == kb.ChatID("mail", strings.ToLower(target.Conversation)) {
			return true
		}
	}
	return false
}

// resolveOwnerStyleColdStartProfile finds an exact, unambiguous KB chat or contact
// communication_style for cold-start fallback (< 3 pure human samples).
// Callers must have already enforced VisibilityExcluded for target/chats.
func (s *Component) resolveOwnerStyleColdStartProfile(
	ctx context.Context,
	e *kb.Engine,
	target Target,
	chats []*kb.Chat,
	visCfg *assistantwire.InboxVisibilityConfig,
) (string, bool) {
	if e == nil || e.Store == nil {
		return "", true
	}
	// If any resolved chat alias (or linked peer in a non-group chat) is sensitive/private/health
	// or fails direct-peer visibility/quarantine checks, fail closed for the whole conversation.
	for _, c := range chats {
		if EntitySensitive(e, c.Tagging, c.Projects) ||
			ChatDirectPersonSensitive(e, c) ||
			s.ChatDirectPeopleExcluded(ctx, e, c, visCfg) {
			return "", true
		}
	}

	// Priority 1: exact target chat / group entity communication_style (primary chat first, then crosswalk peers).
	orderedChats := make([]*kb.Chat, 0, len(chats))
	for _, c := range chats {
		if isPrimaryOwnerStyleChat(c, target) {
			orderedChats = append(orderedChats, c)
		}
	}
	for _, c := range chats {
		if !isPrimaryOwnerStyleChat(c, target) {
			orderedChats = append(orderedChats, c)
		}
	}
	for _, c := range orderedChats {
		if strings.TrimSpace(c.CommunicationStyle) == "" {
			continue
		}
		style, ok := ProfileContentSafe(c.CommunicationStyle)
		if !ok {
			// Fail closed if the chat's style note triggered privacy/PII screening.
			return "", true
		}
		if !outboundvoice.ProfileMatchesTargetLang(style, target.TargetLang) {
			continue
		}
		return style, false
	}

	// Priority 2: exact contact (Person) entity communication_style — STRICTLY direct/mail conversations only.
	// Never apply an individual contact's 1:1 style profile to a group, bot, or ambiguous conversation.
	if target.IsBot {
		return "", true
	}
	if len(chats) > 0 {
		for _, c := range chats {
			if c.Kind != "dm" && c.Kind != "mail" {
				return "", false
			}
		}
	} else {
		directContact := (target.IsDirect && target.ContactID != "") ||
			(IsLarkFamilySource(target.Source) && strings.HasPrefix(target.Conversation, "ou_")) ||
			(target.Source == "mail" && strings.Contains(target.Conversation, "@"))
		if !directContact {
			return "", false
		}
	}

	people, ok := ResolveDirectPeople(e, target, chats)
	if !ok {
		return "", true
	}
	if len(people) == 0 {
		return "", false
	}

	// Validate every matched person record against sensitivity and DM/mail visibility exclusion
	// (preventing bypass via user ID when the contact's DM chat is excluded or quarantined).
	for _, p := range people {
		if EntitySensitive(e, p.Tagging, p.Projects) {
			return "", true
		}
		if s.PersonDMExcluded(ctx, e, p, visCfg) {
			return "", true
		}
	}

	// Prefer an exact contactID match first, then target's primary source, then deterministic sorted ID.
	sort.SliceStable(people, func(i, j int) bool {
		if target.ContactID != "" {
			mi := ownerStylePersonMatchesContactID(people[i], target.Source, target.ContactID)
			mj := ownerStylePersonMatchesContactID(people[j], target.Source, target.ContactID)
			if mi != mj {
				return mi
			}
		}
		pi := PersonConnector(people[i]) == target.Source || people[i].Source == target.Source
		pj := PersonConnector(people[j]) == target.Source || people[j].Source == target.Source
		if pi != pj {
			return pi
		}
		return people[i].ID < people[j].ID
	})
	for _, p := range people {
		if strings.TrimSpace(p.CommunicationStyle) == "" {
			continue
		}
		style, ok := ProfileContentSafe(p.CommunicationStyle)
		if !ok {
			return "", true
		}
		if !outboundvoice.ProfileMatchesTargetLang(style, target.TargetLang) {
			continue
		}
		return style, false
	}
	return "", false
}

func ownerStylePersonMatchesContactID(p *kb.Person, source, contactID string) bool {
	if p == nil || contactID == "" || p.SourceID == "" {
		return false
	}
	pConn := PersonConnector(p)
	if source == "mail" || p.Source == "mail" || pConn == "mail" {
		return (p.Source == "mail" || pConn == "mail") && strings.EqualFold(p.SourceID, contactID)
	}
	if IsLarkFamilySource(source) {
		return (IsLarkFamilySource(p.Source) || IsLarkFamilySource(pConn)) && p.SourceID == contactID
	}
	return (p.Source == source || pConn == source) && p.SourceID == contactID
}

// DirectPeopleConsistent ensures all resolved direct-chat Person records agree
// within every ID namespace (and channel family), failing closed on cross-crosswalk conflicts.
func DirectPeopleConsistent(people []*kb.Person) bool {
	seenByNS := map[string]string{}
	family := ""
	for _, p := range people {
		if p == nil || p.SourceID == "" {
			return false
		}
		pConn := PersonConnector(p)
		var ns, norm, fam string
		switch {
		case p.Source == "mail" || pConn == "mail":
			fam = "mail"
			ns = "mail"
			norm = strings.ToLower(p.SourceID)
		case IsLarkFamilySource(p.Source) || IsLarkFamilySource(pConn):
			fam = "lark"
			if isLarkOpenPlatformID(p.SourceID) {
				ns = "lark:open"
			} else {
				ns = "lark:gw"
			}
			norm = p.SourceID
		default:
			fam = pConn
			if fam == "" {
				fam = p.Source
			}
			ns = fam
			norm = p.SourceID
		}
		if fam == "" {
			return false
		}
		if family == "" {
			family = fam
		} else if family != fam {
			return false
		}
		if prev, ok := seenByNS[ns]; ok && prev != norm {
			return false
		}
		seenByNS[ns] = norm
	}
	return true
}

// ResolveDirectPeople returns unambiguous external kb.Person entities for a direct/mail
// conversation. Returns (_, false) when any store read fails, any chat contains multiple external
// participants without a trusted contactID to disambiguate, or crosswalked peers name conflicting
// contacts in the same ID namespace.
func ResolveDirectPeople(e *kb.Engine, target Target, chats []*kb.Chat) ([]*kb.Person, bool) {
	seen := map[string]bool{}
	var out []*kb.Person
	add := func(p *kb.Person) {
		if p == nil || p.Status == "ignored" || p.Status == "self" || seen[p.ID] {
			return
		}
		seen[p.ID] = true
		out = append(out, p)
	}

	if len(chats) > 0 {
		for _, c := range chats {
			var chatPeople []*kb.Person
			for _, pid := range c.People {
				p, ok, err := e.Store.PersonStrict(pid)
				if err != nil {
					return nil, false
				}
				if !ok || p == nil || p.Status == "ignored" || p.Status == "self" {
					continue
				}
				chatPeople = append(chatPeople, p)
			}
			if len(chatPeople) > 1 {
				if target.ContactID == "" {
					// Ambiguous multi-person chat without an explicit contact ID: fail closed.
					return nil, false
				}
				var narrowed []*kb.Person
				for _, p := range chatPeople {
					if ownerStylePersonMatchesContactID(p, target.Source, target.ContactID) {
						narrowed = append(narrowed, p)
					}
				}
				if len(narrowed) != 1 {
					return nil, false
				}
				add(narrowed[0])
				continue
			}
			if len(chatPeople) == 1 {
				p := chatPeople[0]
				if target.ContactID != "" && !ownerStylePersonMatchesContactID(p, target.Source, target.ContactID) {
					// Disjoint Lark ID namespaces (gateway numeric ID vs open-platform ou_*)
					// on a verified 1:1 crosswalk peer are allowed as a secondary match,
					// whereas empty SourceID or any same-namespace ID disagreement fails closed.
					if p.SourceID != "" && IsLarkFamilySource(target.Source) &&
						(IsLarkFamilySource(p.Source) || IsLarkFamilySource(PersonConnector(p))) &&
						isLarkOpenPlatformID(p.SourceID) != isLarkOpenPlatformID(target.ContactID) {
						add(p)
						continue
					}
					return nil, false
				}
				add(p)
			}
		}
		if len(out) > 0 {
			if !DirectPeopleConsistent(out) {
				return nil, false
			}
			return out, true
		}
	}

	// Direct canonical PersonID lookup when no chat-linked person exists yet (true cold start).
	contactID := target.ContactID
	if contactID == "" {
		if IsLarkFamilySource(target.Source) && strings.HasPrefix(target.Conversation, "ou_") {
			contactID = target.Conversation
		} else if target.Source == "mail" && strings.Contains(target.Conversation, "@") {
			contactID = target.Conversation
		}
	}
	if contactID == "" || target.Source == "" {
		return nil, true
	}

	lookup := func(src, rawID string) bool {
		p, ok, err := e.Store.PersonStrict(kb.PersonID(src, rawID))
		if err != nil {
			return false
		}
		if !ok || p == nil || p.Status == "ignored" || p.Status == "self" {
			return true
		}
		if ownerStylePersonMatchesContactID(p, target.Source, contactID) {
			add(p)
		}
		return true
	}
	if IsLarkFamilySource(target.Source) {
		for _, src := range ownerStyleLarkConnectors() {
			if !lookup(src, contactID) {
				return nil, false
			}
		}
	} else if target.Source == "mail" {
		lower := strings.ToLower(contactID)
		if !lookup("mail", lower) {
			return nil, false
		}
		if lower != contactID && !lookup("mail", contactID) {
			return nil, false
		}
	} else {
		if !lookup(target.Source, contactID) {
			return nil, false
		}
	}
	if len(out) > 0 && !DirectPeopleConsistent(out) {
		return nil, false
	}
	return out, true
}

// PersonDMExcluded checks whether person p (or any Lark-family sibling Person record
// sharing the same SourceID) is sensitive, matched by an excluded/quarantined direct inbox item,
// or linked to any non-group chat that is sensitive, visibility-excluded, quarantined, in a
// "Just me" turn, or linked to an isolated/redacting space. Fails closed on store/crosswalk errors.
func (s *Component) PersonDMExcluded(ctx context.Context, e *kb.Engine, p *kb.Person, visCfg *assistantwire.InboxVisibilityConfig) bool {
	if p == nil || e == nil || e.Store == nil {
		return true
	}
	siblings, okSib := PersonSiblingsStrict(e, p)
	if !okSib {
		return true
	}
	for _, sp := range siblings {
		if EntitySensitive(e, sp.Tagging, sp.Projects) {
			return true
		}
		pt := Target{
			Source:       PersonConnector(sp),
			Conversation: sp.SourceID,
			ContactID:    sp.SourceID,
			IsDirect:     true,
		}
		if s.VisibilityExcluded(ctx, pt, nil, TargetIDs(pt, nil), visCfg) {
			return true
		}
		for _, cid := range sp.Chats {
			c, ok, err := e.Store.ChatStrict(cid)
			if err != nil {
				return true
			}
			if !ok || c == nil {
				continue
			}
			// Treat every non-group chat (dm, mail, bot, empty/unknown kind) fail-closed.
			if c.Kind == "group" {
				continue
			}
			if EntitySensitive(e, c.Tagging, c.Projects) || ChatDirectPersonSensitive(e, c) {
				return true
			}
			ct := Target{
				Source:       knowledge.ChatConnector(c),
				Conversation: c.SourceID,
				KbChat:       c.ID,
				ContactID:    sp.SourceID,
				IsDirect:     true,
			}
			peerChats, okPeers := ResolveChats(e, ct)
			if !okPeers {
				return true
			}
			if len(peerChats) == 0 {
				peerChats = []*kb.Chat{c}
			}
			for _, pc := range peerChats {
				if EntitySensitive(e, pc.Tagging, pc.Projects) || ChatDirectPersonSensitive(e, pc) {
					return true
				}
			}
			if s.VisibilityExcluded(ctx, ct, peerChats, TargetIDs(ct, peerChats), visCfg) {
				return true
			}
		}
	}
	return false
}
