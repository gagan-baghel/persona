package assistant

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxcontext"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/assistant/inboxvisibility"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
	"github.com/nwverse/persona/server/internal/assistant/ownerstyle"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/kb"
)

// Visibility boundary bridge to internal/assistant/inboxvisibility and Inbox-side quarantine/reply checks.
func (s *Service) inboxVisibility() *inboxvisibility.Component {
	return inboxvisibility.New(inboxVisibilityHost{s, s})
}

type inboxVisibilityHost struct {
	platform.Base
	s *Service
}

var _ inboxvisibility.Host = inboxVisibilityHost{}

func (h inboxVisibilityHost) InboxConfigFresh(ctx context.Context) (assistantwire.InboxConfig, error) {
	return h.s.inboxConfigFresh(ctx)
}
func (h inboxVisibilityHost) IsInboxModelCall(ctx context.Context, machine, session, originHint string) bool {
	return h.s.isInboxModelCall(ctx, machine, session, originHint)
}
func (h inboxVisibilityHost) ToolPreflight(name string) bool {
	preflight, ok := h.s.ext.(interface{ InboxVisibilityPreflight(string) bool })
	return ok && preflight.InboxVisibilityPreflight(name)
}

func (h inboxVisibilityHost) ToolSource(name string) (string, bool) {
	resolve, ok := h.s.ext.(interface{ InboxVisibilitySource(string) (string, bool) })
	if !ok {
		return "", false
	}
	return resolve.InboxVisibilitySource(name)
}

// inboxVisibilityMatch evaluates only stored metadata. Explicit ids match groups and direct chats; the direct-chat
// switch fails closed when a Lark item has no verifiable type. Non-Lark sources are untouched unless named explicitly.
func inboxVisibilityMatch(it *InboxItem, cfg *assistantwire.InboxVisibilityConfig) bool {
	if it == nil {
		return false
	}
	var larkFeed string
	var larkGroup bool
	if it.Lark != nil {
		larkFeed, larkGroup = it.Lark.FeedID, it.Lark.IsGroup
	}
	var connTags []connector.Tag
	if it.Connector != nil {
		connTags = it.Connector.Tags
	}
	return inboxview.VisibilityMatch(cfg, it.Source, it.Kind, it.Lark != nil, larkFeed, larkGroup, it.Connector != nil, connTags)
}

func inboxVisibilityExcluded(it *InboxItem, cfg *assistantwire.InboxVisibilityConfig) bool {
	return it != nil && (it.VisibilityExcluded || inboxVisibilityMatch(it, cfg))
}

// inboxVisibilityThingItem gives pre-admission batches the same metadata-only decision as stored items. No body or
// connector call is needed: migrated Lark blocks, generic chat tags/kind and the legacy chat:<feed> thread are enough.
func inboxVisibilityThingItem(source string, t connector.InboxThing) *InboxItem {
	it := &InboxItem{Source: source}
	fillConnectorItem(it, t)
	if t.Extra != nil && t.Extra.HasBlock() {
		setBlocks(it, t.Extra)
	}
	if it.Lark == nil && source == migratedConnectorID {
		if feed, ok := larkChatFeed(t.Thread); ok {
			it.Lark = &InboxLark{FeedID: feed, IsGroup: t.Kind == KindGroup || t.Kind == KindMention}
		}
	}
	return it
}

// inboxVisibilityBatchAllowed runs before pre-admission grouping can call its model, group tool, fallback or append.
// The fresh configuration is returned so candidate events from the same batch can be filtered with the same snapshot.
func (s *Service) inboxVisibilityBatchAllowed(ctx context.Context, source string, t connector.InboxThing) (assistantwire.InboxConfig, bool) {
	cfg, err := s.inboxConfigFresh(ctx)
	if err != nil {
		return assistantwire.InboxConfig{}, false
	}
	if inboxVisibilityExcluded(inboxVisibilityThingItem(source, t), cfg.Visibility) {
		s.quarantineInboxVisibility(ctx, cfg.Visibility)
		return cfg, false
	}
	return cfg, true
}

// inboxVisibilityWithMembersExcludedLocked also treats a survivor as excluded when any hidden merged member is
// excluded. The caller holds inbox.mu; the visited set breaks malformed merge cycles safely.
func inboxVisibilityWithMembersExcludedLocked(b *inboxBook, it *InboxItem, cfg *assistantwire.InboxVisibilityConfig) bool {
	return inboxcontext.ExcludedWithMembers(it, nil, cfg,
		func(cur *InboxItem) *InboxItem {
			if stored := b.items[cur.ID]; stored != nil {
				return stored
			}
			return cur
		},
		func(cur *InboxItem) bool { return inboxVisibilityExcluded(cur, cfg) },
		func(cur *InboxItem) []InboxMergeRef { return cur.MergedFrom },
		func(cur *InboxItem) []InboxMergeRef { return cur.VisibilityContentRefs },
		func(ref InboxMergeRef) (string, string) { return ref.ID, ref.Source },
		func(id string) (*InboxItem, bool) { m := b.items[id]; return m, m != nil },
		func(m, parent *InboxItem) bool { return m.MergedInto == parent.ID })
}

// inboxVisibilityProviderAllowed requires positive provider support before any selected source's content reaches a
// model. The two Lark providers implement the boundary; every other source must declare it through the extension
// manager. This also protects transient dry-run items, which have no stored quarantine marker.
func (s *Service) inboxVisibilityProviderAllowed(cfg *assistantwire.InboxVisibilityConfig, source string) bool {
	if cfg == nil || !cfg.DirectChats && len(cfg.Chats) == 0 || !cfg.AppliesTo(source) {
		return true
	}
	if source == "lark" || source == "larkcli" {
		return true
	}
	provider, ok := s.ext.(interface{ InboxVisibilityProvider(string) bool })
	return ok && provider.InboxVisibilityProvider(source)
}

func inboxVisGate(s *Service) inboxcontext.VisGate {
	loadCfg := func(ctx context.Context) (*assistantwire.InboxVisibilityConfig, error) {
		cfg, err := s.inboxConfigFresh(ctx)
		return cfg.Visibility, err
	}
	return inboxcontext.NewVisGate(s.inboxUp, loadCfg, s.inboxVisibilityProviders,
		func(ctx context.Context, id string, visCfg *assistantwire.InboxVisibilityConfig, allowed map[string]bool) (bool, error) {
			b := &s.inbox
			return inboxcontext.CheckStoredOrLiveItem(b.mu.Lock, b.mu.Unlock,
				func() bool {
					raw := b.items[id]
					return raw != nil && raw.MergedInto != "" && !inboxVisibilityAllowedLocked(b, raw, visCfg, allowed)
				},
				func() (InboxItem, bool) { return b.snapshotShownLocked(id) },
				func() (InboxItem, bool, error) { return s.storedInboxItem(ctx, id) },
				func(it *InboxItem) bool { return inboxVisibilityAllowedLocked(b, it, visCfg, allowed) })
		}, errInboxUnavailable, errNoInboxItem)
}

func inboxItemUp(s *Service, w http.ResponseWriter, r *http.Request) bool {
	return inboxVisGate(s).ItemUp(w, r)
}

func inboxVisibilityAllowedLocked(
	b *inboxBook, it *InboxItem, visCfg *assistantwire.InboxVisibilityConfig, providerAllowed map[string]bool,
) bool {
	if it == nil {
		return false
	}
	if stored := b.items[it.ID]; stored != nil {
		it = stored
	}
	if it.VisibilityExcluded || (providerAllowed != nil && !providerAllowed[it.Source]) {
		return false
	}
	return !inboxVisibilityWithMembersExcludedLocked(b, it, visCfg)
}

func inboxVisibilityWithMembersAllowedLocked(
	b *inboxBook, it *InboxItem, visCfg *assistantwire.InboxVisibilityConfig, providerAllowed map[string]bool,
) bool {
	if !inboxVisibilityAllowedLocked(b, it, visCfg, providerAllowed) {
		return false
	}
	if stored := b.items[it.ID]; stored != nil {
		it = stored
	}
	return inboxcontext.MembersVisible(providerAllowed, it.MergedFrom, it.VisibilityContentRefs,
		func(ref InboxMergeRef) (string, string) { return ref.ID, ref.Source },
		func(id string) bool {
			m := b.items[id]
			return m == nil || inboxVisibilityAllowedLocked(b, m, visCfg, providerAllowed)
		})
}

func inboxVisibleOnlyLocked(b *inboxBook, ctx context.Context) map[string]bool {
	return inboxcontext.VisibleIDSet(ctx, b.items, func(it *InboxItem, visCfg *assistantwire.InboxVisibilityConfig, allowed map[string]bool) bool {
		return inboxVisibilityAllowedLocked(b, it, visCfg, allowed)
	})
}

func inboxChatTagOf(it *InboxItem) (string, string, bool) {
	if it == nil {
		return "", "", false
	}
	var tags []connector.Tag
	if it.Connector != nil {
		tags = it.Connector.Tags
	}
	var feed string
	hasLark := it.Lark != nil && it.Doc == nil && it.Moment == nil
	if hasLark {
		feed = it.Lark.FeedID
	}
	return inboxcontext.ChatTagOf(it.Source, tags, it.Connector != nil, feed, hasLark)
}

func inboxVisibleGroupChatsLocked(b *inboxBook, visCfg *assistantwire.InboxVisibilityConfig) func(string, string) bool {
	if visCfg == nil || !visCfg.DirectChats {
		return nil
	}
	return inboxcontext.VisibleGroupChats(b.items, inboxChatTagOf, func(it *InboxItem) bool { return inboxVisibilityMatch(it, visCfg) })
}

func inboxRuleVisibleLocked(b *inboxBook, source, tag, value string, visCfg *assistantwire.InboxVisibilityConfig, allowed map[string]bool) bool {
	return inboxcontext.ExtensionRuleVisible(source, tag, value, visCfg, allowed, inboxVisibleGroupChatsLocked(b, visCfg))
}

func inboxExtRuleAllowsLocked(b *inboxBook, it *InboxItem) bool {
	return b.extRuleVis.Allows(func(cfg *assistantwire.InboxVisibilityConfig, allowed map[string]bool) bool {
		return inboxVisibilityWithMembersAllowedLocked(b, it, cfg, allowed)
	})
}

func syncExtRuleVis(ctx context.Context, s *Service) {
	b := &s.inbox
	b.mu.Lock()
	hasExt := slices.ContainsFunc(b.mutes, func(m InboxMute) bool { return m.CreatedByExtension != "" }) ||
		slices.ContainsFunc(b.policies, func(p InboxPolicy) bool { return p.CreatedByExtension != "" })
	b.mu.Unlock()
	if snap, ok := inboxcontext.ResolveRuleVis(ctx, hasExt, func(c context.Context) (*assistantwire.InboxVisibilityConfig, error) {
		cfg, err := s.inboxConfigFresh(c)
		return cfg.Visibility, err
	}, s.inboxVisibilityProviders); ok {
		b.mu.Lock()
		b.extRuleVis = snap
		b.mu.Unlock()
	}
}

func inboxExtensionName(s *Service, id string, l i18n.Lang) string {
	if named, ok := s.ext.(interface {
		ExtensionDisplayName(string, i18n.Lang) string
	}); id != "" && ok {
		return named.ExtensionDisplayName(id, l)
	}
	return ""
}

// inboxVisibilityModelAllowed authorizes one item immediately before any model prompt is built from its content.
// The display cache is not an authorization input. Existing items are quarantined in the same pass; callers handling
// a not-yet-admitted item persist the excluded verdict themselves. A configuration error never permits a model read.
func (s *Service) inboxVisibilityModelAllowed(ctx context.Context, it *InboxItem) (bool, error) {
	cfg, err := s.inboxConfigFresh(ctx)
	if err != nil || it == nil {
		return it == nil && err == nil, err
	}
	s.inbox.mu.Lock()
	if stored := s.inbox.items[it.ID]; stored != nil {
		it = stored
	}
	source, allowed := it.Source, inboxVisibilityAllowedLocked(&s.inbox, it, cfg.Visibility, nil)
	s.inbox.mu.Unlock()
	if !s.inboxVisibilityProviderAllowed(cfg.Visibility, source) || !allowed {
		s.quarantineInboxVisibility(ctx, cfg.Visibility)
		return false, nil
	}
	return true, nil
}

// quarantineInboxVisibility makes the source boundary retroactive without deleting content or sent-attempt audit.
// The persistent marker also closes old suggestions and direct confirmation calls, including if a source later
// redelivers the same stored item. A matched item's unfinished handling returns to the owner in the same pass.
func (s *Service) quarantineInboxVisibility(ctx context.Context, cfg *assistantwire.InboxVisibilityConfig) {
	b := &s.inbox
	b.mu.Lock()
	var writes []*inboxWrite
	now := time.Now()
	for _, it := range b.items {
		if !inboxVisibilityWithMembersExcludedLocked(b, it, cfg) {
			continue
		}
		active, pending := inboxAgentReleaseState(it)
		if it.VisibilityExcluded && !active && !pending {
			continue
		}
		w := beginWrite(it)
		it.VisibilityExcluded = true
		if active {
			b.setHandling(it, HandlingDone, "", now)
			b.chainAdd(it, InboxChainEntry{Kind: ChainConcluded, At: now.UTC(), Text: i18n.T(b.userLang(), "assistant-inbox_agent.never")})
		}
		if a := it.Agent; a != nil {
			a.Pending, a.Wake, a.Back, a.RetryAfter = nil, false, "", nil
			a.DeferredAt, a.WakeSlot = nil, false
			// Detach a live handling session as well as releasing its queue state. Its later tool calls can no longer
			// find this item, while the origin-based outbound policy remains fail closed.
			a.MachineID, a.SessionID = "", ""
			if it.Handling != nil {
				it.Handling.MachineID, it.Handling.SessionID = "", ""
			}
		}
		b.settle(w)
		writes = append(writes, w)
	}
	b.mu.Unlock()
	s.saveWrites(ctx, writes, "the chat visibility quarantine")
}

func outboundChannelFamily(channel string) string {
	return inboxcontext.OutboundChannelFamily(channel)
}

// lookupInboxReplyPreview returns a bounded single-line preview for replyTo in
// target from open, non-excluded inbox items matching channel's family,
// enforcing visCfg fail-closed and breaking ties deterministically by
// UpdatedAt descending, then ID ascending.
func (s *Service) lookupInboxReplyPreview(channel, target, replyTo string, visCfg *assistantwire.InboxVisibilityConfig) string {
	if target == "" || replyTo == "" {
		return ""
	}
	wantFamily := outboundChannelFamily(channel)
	b := &s.inbox
	b.mu.Lock()
	defer b.mu.Unlock()
	var (
		bestPreview string
		bestAt      time.Time
		bestID      string
		found       bool
	)
	for _, it := range b.items {
		if it == nil || !it.open() {
			continue
		}
		if outboundChannelFamily(it.Source) != wantFamily {
			continue
		}
		if inboxVisibilityWithMembersExcludedLocked(b, it, visCfg) {
			continue
		}
		sameTarget := false
		if it.Lark != nil && strings.TrimSpace(it.Lark.FeedID) == target {
			sameTarget = true
		} else if it.Connector != nil && messageTarget(it.Connector.Thread) == target {
			sameTarget = true
		}
		if !sameTarget {
			continue
		}
		sameMsg := strings.TrimSpace(it.Last) == replyTo || (it.Lark != nil && strings.TrimSpace(it.Lark.ReplyTo) == replyTo)
		if !sameMsg {
			continue
		}
		preview := outboundtext.SanitizeDisplay(it.Summary, outboundtext.MaxReplyPreviewRunes)
		if preview == "" {
			if ctxLines := strings.Split(strings.TrimSpace(it.Context), "\n"); len(ctxLines) > 0 {
				preview = outboundtext.SanitizeDisplay(ctxLines[len(ctxLines)-1], outboundtext.MaxReplyPreviewRunes)
			}
		}
		if preview == "" {
			continue
		}
		if !found || it.UpdatedAt.After(bestAt) || (it.UpdatedAt.Equal(bestAt) && it.ID < bestID) {
			bestPreview, bestAt, bestID, found = preview, it.UpdatedAt, it.ID, true
		}
	}
	return bestPreview
}

func unambiguousConnectorSender(tags []connector.Tag) string {
	return inboxcontext.UnambiguousConnectorSender(tags)
}

// ownerStyleTargetLocked captures the conversation coordinates for an inbox item
// while the caller holds b.mu (takes b.srcMu inside kbChatOf, never disk or DB).
func (b *inboxBook) ownerStyleTargetLocked(it *InboxItem) ownerstyle.Target {
	if it == nil {
		return ownerstyle.Target{}
	}
	kbChat := b.kbChatOf(it)
	itemID := strings.TrimSpace(it.ID)
	todoID := ""
	if it.Agent != nil {
		todoID = strings.TrimSpace(it.Agent.TodoID)
	}
	switch {
	case it.Lark != nil && strings.TrimSpace(it.Lark.FeedID) != "":
		src := strings.TrimSpace(it.Source)
		if src == "" {
			src = "lark"
		}
		target := ownerstyle.Target{Source: src, Conversation: strings.TrimSpace(it.Lark.FeedID), KbChat: kbChat, ItemID: itemID, TodoID: todoID, Chat: ownerstyle.ChatShape(!it.Lark.IsGroup, it.Lark.IsGroup, it.Lark.IsTopic)}
		if it.Kind == KindBot {
			target.IsDirect = true
			target.IsBot = true
		} else if !it.Lark.IsGroup {
			target.IsDirect = true
			target.ContactID = strings.TrimSpace(it.Lark.SenderID)
		}
		return target
	case it.Mail != nil && strings.TrimSpace(it.Mail.AccountID) != "" && strings.TrimSpace(it.Mail.From.Email) != "":
		email := strings.ToLower(strings.TrimSpace(it.Mail.From.Email))
		conv := strings.TrimSpace(it.Mail.AccountID) + "-" + email
		return ownerstyle.Target{Source: "mail", Conversation: conv, KbChat: kbChat, ItemID: itemID, TodoID: todoID, ContactID: email, IsDirect: true, Chat: assistantwire.ToneChatMail, Account: it.AccountName}
	case it.Connector != nil:
		src := strings.TrimSpace(it.Source)
		conv := ""
		if src == "larkcli" {
			conv = messageTarget(it.Connector.Thread)
		} else if src == migratedConnectorID {
			if feed, ok := larkChatFeed(it.Connector.Thread); ok {
				conv = feed
			}
		}
		if conv == "" {
			for _, tag := range it.Connector.Tags {
				if tag.Key == connector.TagChat && strings.TrimSpace(tag.Value) != "" {
					conv = strings.TrimSpace(tag.Value)
					break
				}
			}
		}
		if conv == "" {
			conv = strings.TrimSpace(it.Connector.Thread)
		}
		target := ownerstyle.Target{Source: src, Conversation: conv, KbChat: kbChat, ItemID: itemID, TodoID: todoID, Chat: ownerstyle.ChatShape(it.Kind == KindDM, it.Kind == KindGroup || it.Kind == KindMention, false)}
		if it.Kind == KindBot {
			target.IsDirect = true
			target.IsBot = true
		} else if it.Kind == KindDM {
			target.IsDirect = true
			target.ContactID = unambiguousConnectorSender(it.Connector.Tags)
		}
		return target
	default:
		return ownerstyle.Target{KbChat: kbChat, ItemID: itemID, TodoID: todoID}
	}
}

type ownerStyleSessionRef struct {
	machine string
	session string
}

// inboxConversationVisibilityExcluded reports whether any stored inbox item for
// the conversation (or any item in its bidirectional MergedInto/MergedFrom/
// VisibilityContentRefs connected component) is quarantined by VisibilityExcluded,
// excluded by visCfg, active in a "Just me" private turn, or linked to a session/Todo/
// agent in an isolated/redacting space. Fails closed if inbox, noted-space, or todo
// state cannot be read.
func (s *Service) inboxConversationVisibilityExcluded(ctx context.Context, target ownerstyle.Target, chats []*kb.Chat, targetIDs map[string]bool, visCfg *assistantwire.InboxVisibilityConfig) bool {
	if err := s.inboxReady(ctx); err != nil {
		// Fail closed on cold-start or DB read error so persisted quarantine markers are never bypassed.
		return true
	}
	todoIDs := map[string]bool{}
	if tid := strings.TrimSpace(target.TodoID); tid != "" {
		todoIDs[tid] = true
	}
	sessions := map[ownerStyleSessionRef]bool{}

	b := &s.inbox
	b.mu.Lock()
	wantFamily := outboundChannelFamily(target.Source)
	if ownerstyle.IsLarkFamilySource(target.Source) {
		wantFamily = "lark"
	}
	var seeds []*InboxItem
	if target.ItemID != "" {
		if it := b.items[target.ItemID]; it != nil {
			seeds = append(seeds, it)
		}
	}
	for _, it := range b.items {
		if it == nil {
			continue
		}
		if !ownerStyleItemMatchesConversation(it, wantFamily, chats, targetIDs, target.ContactID) {
			continue
		}
		seeds = append(seeds, it)
	}

	// Traverse the entire bidirectional merge connected component (MergedInto, MergedFrom,
	// VisibilityContentRefs) so hidden members/survivors cannot mask quarantine, "Just me"
	// sessions, or isolated-space Todos.
	visited := map[string]bool{}
	excluded := false
	for _, seed := range seeds {
		if collectOwnerStyleComponentLocked(b, seed, chats, visCfg, visited, todoIDs, sessions) {
			excluded = true
			break
		}
	}
	b.mu.Unlock()
	if excluded {
		return true
	}

	for ref := range sessions {
		if s.ownerStyleSessionBlocked(ctx, ref.machine, ref.session) {
			return true
		}
	}
	for todoID := range todoIDs {
		t, ok, err := s.todo(ctx, todoID)
		if err != nil {
			// Unknown todo space policy fails closed.
			return true
		}
		if ok && s.ownerStyleTodoBlocked(ctx, t) {
			return true
		}
	}
	return false
}

// collectOwnerStyleComponentLocked walks the full bidirectional merge component
// starting at seed under b.mu, returning true immediately if any node is excluded.
func collectOwnerStyleComponentLocked(
	b *inboxBook,
	seed *InboxItem,
	chats []*kb.Chat,
	visCfg *assistantwire.InboxVisibilityConfig,
	visited map[string]bool,
	todoIDs map[string]bool,
	sessions map[ownerStyleSessionRef]bool,
) bool {
	if seed == nil {
		return false
	}
	queue := []*InboxItem{seed}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == nil || visited[cur.ID] {
			continue
		}
		visited[cur.ID] = true
		if inboxVisibilityWithMembersExcludedLocked(b, cur, visCfg) {
			return true
		}
		if ownerstyle.VisibilityApplies(visCfg, cur.Source, chats) && visCfg.DirectChats {
			if (cur.Lark != nil && !cur.Lark.IsGroup) || cur.Kind == KindDM || cur.Kind == KindBot {
				return true
			}
		}
		if cur.Agent != nil {
			if tid := strings.TrimSpace(cur.Agent.TodoID); tid != "" {
				todoIDs[tid] = true
			}
			if sid := strings.TrimSpace(cur.Agent.SessionID); sid != "" {
				sessions[ownerStyleSessionRef{machine: strings.TrimSpace(cur.Agent.MachineID), session: sid}] = true
			}
		}
		if cur.Handling != nil {
			if sid := strings.TrimSpace(cur.Handling.SessionID); sid != "" {
				sessions[ownerStyleSessionRef{machine: strings.TrimSpace(cur.Handling.MachineID), session: sid}] = true
			}
		}
		if cur.MergedInto != "" {
			if parent := b.items[cur.MergedInto]; parent != nil && !visited[parent.ID] {
				queue = append(queue, parent)
			}
		}
		for _, ref := range cur.MergedFrom {
			if member := b.items[ref.ID]; member != nil && !visited[member.ID] {
				queue = append(queue, member)
			}
		}
		for _, ref := range cur.VisibilityContentRefs {
			if member := b.items[ref.ID]; member != nil && !visited[member.ID] {
				queue = append(queue, member)
			}
		}
	}
	return false
}

// ownerStyleSessionBlocked reports whether session sid is in an active "Just me"
// private turn or belongs to an isolated/redacting track (failing closed on store errors).
func (s *Service) ownerStyleSessionBlocked(ctx context.Context, hintMachine, sid string) bool {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return false
	}
	hintMachine = strings.TrimSpace(hintMachine)
	if s.sessionSpacePolicyBlocked(ctx, hintMachine, sid) {
		return true
	}
	cfg := s.settings(ctx)
	seenMachine := map[string]bool{}
	checkJustMe := func(m string) bool {
		m = s.canonical(strings.TrimSpace(m))
		if m == "" || seenMachine[m] {
			return false
		}
		seenMachine[m] = true
		return s.justMeNow(m, sid)
	}
	if checkJustMe(hintMachine) || checkJustMe(cfg.MachineID) || checkJustMe(cfg.mainRouteMachine()) || checkJustMe(s.conversationMachine(ctx, sid, "")) {
		return true
	}
	for _, d := range s.devices(ctx) {
		if checkJustMe(d.ID) {
			return true
		}
	}
	noted, err := s.readNotedSpaces(ctx, []string{sid})
	if err != nil {
		return true
	}
	if sp := noted[sid]; sp != "" {
		if pol := s.trackPolicy(ctx, sp); pol.ConfirmOutbound || pol.Redact {
			return true
		}
	}
	return false
}

// ownerStyleTodoBlocked mirrors visual_evidence.go:askPolicyBlocked across the Todo's
// own spaces, origin, supervisor, and all bound agents (including Cwd-derived spaces,
// "Just me" turns, and noted conversation spaces; store errors fail closed).
func (s *Service) ownerStyleTodoBlocked(ctx context.Context, t Todo) bool {
	hintMachine := lastAgent(t).MachineID
	if s.todoPolicyBlocked(ctx, hintMachine, t) {
		return true
	}
	if t.Origin != "" && s.ownerStyleSessionBlocked(ctx, hintMachine, t.Origin) {
		return true
	}
	if t.Supervision != nil && t.Supervision.Supervisor != "" && s.ownerStyleSessionBlocked(ctx, hintMachine, t.Supervision.Supervisor) {
		return true
	}
	for _, ag := range t.Agents {
		if ag.MachineID != "" && ag.SessionID != "" && s.justMeNow(ag.MachineID, ag.SessionID) {
			return true
		}
		if ag.Cwd != "" {
			if sp := identity.SpaceAt(ag.Cwd); sp != "" {
				if pol := s.trackPolicy(ctx, sp); pol.ConfirmOutbound || pol.Redact {
					return true
				}
			}
		}
		if ag.SessionID != "" && s.ownerStyleSessionBlocked(ctx, ag.MachineID, ag.SessionID) {
			return true
		}
	}
	return false
}

func ownerStyleItemMatchesConversation(it *InboxItem, wantFamily string, chats []*kb.Chat, targetIDs map[string]bool, contactID string) bool {
	itemFamily := outboundChannelFamily(it.Source)
	if ownerstyle.IsLarkFamilySource(it.Source) {
		itemFamily = "lark"
	}
	if wantFamily != "" && itemFamily != "" && itemFamily != wantFamily {
		return false
	}
	contactID = strings.TrimSpace(contactID)
	matchesDirectID := func(id string, foldCase bool) bool {
		id = strings.TrimSpace(id)
		if id == "" {
			return false
		}
		if foldCase {
			low := strings.ToLower(id)
			if targetIDs[low] || targetIDs[id] {
				return true
			}
			return contactID != "" && strings.EqualFold(contactID, id)
		}
		return targetIDs[id] || (contactID != "" && contactID == id)
	}
	if it.Lark != nil {
		if targetIDs[strings.TrimSpace(it.Lark.FeedID)] {
			return true
		}
		// Match unarchived direct Lark items by SenderID so bare ou_* cold-start and
		// snapshot_entity_memory checks cannot bypass DM quarantine, Just me, or health Todos.
		if !it.Lark.IsGroup && it.Kind != KindBot && matchesDirectID(it.Lark.SenderID, false) {
			return true
		}
	}
	if it.Mail != nil {
		email := strings.ToLower(strings.TrimSpace(it.Mail.From.Email))
		if email != "" {
			if it.Mail.AccountID != "" {
				mailID := strings.TrimSpace(it.Mail.AccountID) + "-" + email
				if targetIDs[mailID] {
					return true
				}
			}
			// Match bare normalized sender email for unarchived mail cold-start and person lookups.
			if matchesDirectID(email, true) {
				return true
			}
		}
	}
	if it.Connector != nil {
		if t := messageTarget(it.Connector.Thread); t != "" && targetIDs[t] {
			return true
		}
		if feed, ok := larkChatFeed(it.Connector.Thread); ok && targetIDs[feed] {
			return true
		}
		if targetIDs[strings.TrimSpace(it.Connector.Thread)] {
			return true
		}
		for _, tag := range it.Connector.Tags {
			if tag.Key == connector.TagChat && targetIDs[strings.TrimSpace(tag.Value)] {
				return true
			}
		}
		if it.Kind == KindDM {
			if sender := unambiguousConnectorSender(it.Connector.Tags); sender != "" && matchesDirectID(sender, itemFamily == "mail") {
				return true
			}
		}
	}
	for _, c := range chats {
		if it.Connector != nil && it.Connector.Thread != "" && it.Connector.Thread == c.SourceID && it.Source == knowledge.ChatConnector(c) {
			return true
		}
	}
	return false
}

// ownerStyleHasBotInboxItem reports whether any InboxItem matching the target conversation
// or contact is classified as KindBot. Fails closed if the inbox store cannot be loaded.
func (s *Service) ownerStyleHasBotInboxItem(ctx context.Context, target ownerstyle.Target, chats []*kb.Chat, targetIDs map[string]bool) bool {
	if err := s.inboxReady(ctx); err != nil {
		return true
	}
	wantFamily := outboundChannelFamily(target.Source)
	if ownerstyle.IsLarkFamilySource(target.Source) {
		wantFamily = "lark"
	}
	b := &s.inbox
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, it := range b.items {
		if it == nil || it.Kind != KindBot {
			continue
		}
		if ownerStyleItemMatchesConversation(it, wantFamily, chats, targetIDs, target.ContactID) {
			return true
		}
		if wantFamily == "lark" && it.Lark != nil && !it.Lark.IsGroup {
			if sender := strings.TrimSpace(it.Lark.SenderID); sender != "" && (targetIDs[sender] || (target.ContactID != "" && sender == target.ContactID)) {
				return true
			}
		}
		if it.Connector != nil {
			itemFamily := outboundChannelFamily(it.Source)
			if ownerstyle.IsLarkFamilySource(it.Source) {
				itemFamily = "lark"
			}
			if wantFamily == "" || itemFamily == wantFamily {
				if sender := unambiguousConnectorSender(it.Connector.Tags); sender != "" && (targetIDs[sender] || (target.ContactID != "" && sender == target.ContactID)) {
					return true
				}
			}
		}
	}
	return false
}

// ownerStyleInboxItemIDExcluded reports whether a specific inbox item (e.g. an OriginInbox
// session's Ref) or any member of its merge component is visibility-excluded or linked to a
// blocked session/todo. Fails closed if the inbox store cannot be loaded.
func (s *Service) ownerStyleInboxItemIDExcluded(ctx context.Context, itemID string, visCfg *assistantwire.InboxVisibilityConfig) bool {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return false
	}
	if err := s.inboxReady(ctx); err != nil {
		return true
	}
	todoIDs := map[string]bool{}
	sessions := map[ownerStyleSessionRef]bool{}
	visited := map[string]bool{}
	b := &s.inbox
	b.mu.Lock()
	seed := b.items[itemID]
	excluded := seed != nil && collectOwnerStyleComponentLocked(b, seed, nil, visCfg, visited, todoIDs, sessions)
	b.mu.Unlock()
	if excluded {
		return true
	}
	for ref := range sessions {
		if s.ownerStyleSessionBlocked(ctx, ref.machine, ref.session) {
			return true
		}
	}
	for todoID := range todoIDs {
		t, ok, err := s.todo(ctx, todoID)
		if err != nil {
			return true
		}
		if ok && s.ownerStyleTodoBlocked(ctx, t) {
			return true
		}
	}
	return false
}
