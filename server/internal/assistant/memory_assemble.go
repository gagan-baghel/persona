package assistant

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memoryapp"
	"github.com/nwverse/persona/server/internal/assistant/memorylab"
	"github.com/nwverse/persona/server/internal/proto"
)

// The memory assembler (#13532, docs/assistant/health.md "Memory by scene"): scope and usage select ledger and extension entries for standing, recall, hand-off and Inbox; memoryEntryUses/memoryExtensionUses classify sources.

// assembleRole is who an assembly is for.
type assembleRole int

const (
	assembleStanding assembleRole = iota + 1
	assembleRecall
	assembleHandOff
	assembleHandOffRules
	assembleInbox
)

// Byte budgets for entry text (#15312): ledger and memory-extension entries spend apart. See docs/assistant/health.md "Budgets" for the standing tiers and the scene rules.
const (
	memoryStandingSpaceMax    = 1536
	memoryStandingPersonalMax = 1536
	// Default standing budget when the extension states none and the owner kept the default choice.
	memoryExtensionStandingDefault = 4096
	// Higher saved choices remain readable during rolling upgrades.
	memoryExtensionStandingCeiling = 4096
	// Ledger pages read newest first; older entries would not fit before newer ones.
	memoryAssemblePages = 10
)

// assembleFor is where entries go.
type assembleFor struct {
	Scene             memoryapp.Scene
	Role              assembleRole
	Space             string
	SpaceKnown        bool
	Topic             []string
	TopicKnown        bool
	Query             string
	ExtensionStanding int
	MemoryCheck       bool
	MemoryPlace       [4]string
	MemoryMain        bool
	MemoryRole        string
	MemoryNow         time.Time
	MemoryLang        string
	MemoryTodoClosed  func(string) bool
	renderStanding    bool
	handoffRules      bool
}

// assembled is what an assembly carries, in the ledger's order, and the ids of the sensitive ones among them.
type assembled struct {
	Entries   []proto.AssistantEntry
	Sensitive []string
	project   string
}

// assembleEntries filters newest first and keeps what fits each source's budget; pure: info classifies each entry.
func assembleEntries(entries []proto.AssistantEntry, f assembleFor, info func(proto.AssistantEntry) infoUse) assembled {
	var out assembled
	spaceLeft, personalLeft, handOffLeft := memoryStandingSpaceMax, memoryStandingPersonalMax, memoryapp.HandoffFactMax
	extStandingLeft, extHandOffLeft := cmp.Or(min(f.ExtensionStanding, memoryExtensionStandingCeiling), memoryExtensionStandingDefault), memoryapp.HandoffFactMax
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		u := info(e)
		ext := strings.HasPrefix(string(e.ID), memoryExtensionIDPrefix)
		if ext {
			e.Scope.Executor = memoryapp.MemoryExecutor(e, f.MemoryCheck, f.MemoryRole)
		}
		if !entryCarried(e, u, f) {
			continue
		}
		if ext && f.MemoryCheck {
			// The tail is appended before sizing; an over-budget entry is skipped whole, never truncated.
			e.Text += memoryapp.ProvenanceTail(e.Where, f.MemoryPlace, f.MemoryMain, f.MemoryLang)
		}
		size := len(e.Text)
		var left *int
		switch {
		case ext && f.Role == assembleStanding && f.renderStanding:
			// Rendered selection charges heading and row IDs in one pass below.
		case ext && (f.Role == assembleStanding || f.Role == assembleHandOffRules):
			left = &extStandingLeft
		case f.Role == assembleStanding && entryScene(u, f) == sceneSourceTrack:
			left = &spaceLeft
		case f.Role == assembleStanding:
			left = &personalLeft
		case f.Role == assembleHandOff && ext:
			left = &extHandOffLeft
		case f.Role == assembleHandOff || f.Role == assembleHandOffRules:
			left = &handOffLeft
		}
		if left != nil {
			if size > *left {
				continue
			}
			*left -= size
		}
		out.Entries = append(out.Entries, e)
		if u.Sensitive() {
			out.Sensitive = append(out.Sensitive, string(e.ID))
		}
	}
	slices.Reverse(out.Entries)
	slices.Reverse(out.Sensitive)
	return out
}

// entryScene is source-track for the same track, elsewhere otherwise; hand-off and Inbox have fixed scenes.
func entryScene(info infoUse, f assembleFor) scene {
	switch f.Role {
	case assembleHandOff, assembleHandOffRules:
		return sceneHandOff
	case assembleInbox:
		return sceneOthers
	}
	if f.SpaceKnown && info.SourceTrack == f.Space {
		return sceneSourceTrack
	}
	return sceneElsewhere
}

// entryCarried: entry e, of info, goes where f says, by usage's rule for its scene.
func entryCarried(e proto.AssistantEntry, info infoUse, f assembleFor) bool {
	if !f.Scene.Applicable(e, f.Role == assembleStanding, f.MemoryCheck, f.MemoryPlace, f.MemoryMain, f.MemoryRole, f.MemoryNow, f.MemoryTodoClosed) {
		return false
	}
	switch usage(info, entryScene(info, f), extensionGrant{}) {
	case usageAllow:
		// Its own track's, or a general entry the Inbox's helper may use: there only when the message bears on it.
		return f.Role != assembleInbox || memoryapp.EntryRelevant(e, f.Query)
	case usageRelevant:
		return f.Role == assembleRecall || f.Role == assembleHandOffRules ||
			(f.Role == assembleStanding && (e.Scope.Personal || strings.HasPrefix(string(e.ID), memoryExtensionIDPrefix) && (f.Scene.HasDomain() || e.Where != nil && e.Where.Mode == proto.AssistantEntryApplicabilityLimited))) ||
			(f.Role == assembleHandOff && memoryapp.EntryRelevant(e, f.Query))
	case usageMinimal: // sensitive, elsewhere: recalled when on topic, never standing
		return f.Role == assembleRecall && memoryapp.OnTopic(info.Categories, info.Known, f.TopicKnown, f.Topic)
	case usageConfirm: // sensitive, handed out (after the owner confirmed a plan on its topic) or sent to others (never)
		return (f.Role == assembleHandOff || f.Role == assembleHandOffRules) && memoryapp.OnTopic(info.Categories, info.Known, f.TopicKnown, f.Topic)
	}
	return false
}

// memoryEntriesFor reads up to memoryAssemblePages newest active pages, oldest first; none without a ledger.
func (s *Service) memoryEntriesFor(ctx context.Context, p proto.AssistantEntriesParams, personal bool) ([]proto.AssistantEntry, error) {
	src := s.memoryEntrySrc()
	if src == nil {
		return nil, nil
	}
	p.Status, p.Limit, p.After = "active", 200, ""
	var out []proto.AssistantEntry
	var err error
	for range memoryAssemblePages {
		var res proto.AssistantEntriesResult
		if res, err = src.NewestAssistantEntries(ctx, p, personal); err != nil {
			break
		}
		out = append(out, res.Entries...)
		if !res.HasMore || res.After == "" {
			break
		}
		p.After = res.After
	}
	slices.Reverse(out)
	return out, err
}

// assembleMemory reads the selected ledger and extension entries (standing-only for that scene) and assembles them.
func (s *Service) assembleMemory(ctx context.Context, f assembleFor, p proto.AssistantEntriesParams, personal bool) (assembled, error) {
	entries, err := s.memoryEntriesFor(ctx, p, personal)
	ext := s.memoryExtensionEntries(ctx, personal)
	if f.Role == assembleStanding {
		ext = ext.standingOnly()
	}
	f.ExtensionStanding = ext.standingBudget(s.memoryExtensionStandingBytes(ctx))
	all, info := s.memorySources(ctx, entries, ext, f)
	if len(all) == 0 {
		return assembled{}, err
	}
	return assembleEntries(all, f, info), err
}

// assembleForConversation fills the conversation's track and category topic.
func (s *Service) assembleForConversation(ctx context.Context, sid string, r assembleRole) assembleFor {
	space, known := s.conversationSpace(ctx, sid)
	current, query := memoryapp.Turn(ctx)
	if current != "" {
		space, known = current, true
	}
	u := s.conversationUse(ctx, sid)
	f := assembleFor{Role: r, Query: query, Space: space, SpaceKnown: known, Topic: u.Categories, TopicKnown: u.Known}
	s.checkMemoryApplicability(ctx, &f, sid, "", "", space)
	return f
}

// memoryApplicabilityOn reports assistant.memory_applicability; unset or unreadable is off.
func (s *Service) memoryApplicabilityOn(ctx context.Context) bool {
	v, ok := s.settingsLastGood(ctx)
	return ok && v.MemoryApplicability != nil && *v.MemoryApplicability
}

func (s *Service) memoryHandoffStandingOn(ctx context.Context) bool {
	v, _ := s.settingsLastGood(ctx)
	return v.MemoryHandoffStanding != nil && *v.MemoryHandoffStanding
}

// checkMemoryApplicability fills place/role/time facts and returns off; space is an optional read value, project overrides for a task.
func (s *Service) checkMemoryApplicability(ctx context.Context, f *assembleFor, session, role, project string, space ...string) {
	check := s.memoryApplicabilityOn(ctx)
	physical := session
	if session != "" {
		session = s.logicalSessionRoot(ctx, session)
	}
	if role == "" {
		switch {
		case s.isMain(ctx, session):
			role = "main"
		case s.supervisionRoleOf(ctx, session).IsLeader():
			role = "leader"
		case s.isBackgroundSession(ctx, session):
			role = "background"
		}
	}
	sp := ""
	if len(space) > 0 {
		sp = space[0]
	} else if session != "" {
		sp, _ = s.conversationSpace(ctx, session)
	}
	if session != physical && session != "" && sp == "" {
		sp, _ = s.conversationSpace(ctx, session)
	}
	if project == "" && role == "leader" && session != "" && sp == "" {
		project, _ = s.leaderBoundProject(ctx, session)
	}
	p := s.spaceProfile(ctx, sp)
	if project != "" {
		p.Projects = []string{project}
	} else if len(p.Projects) > 0 {
		project = p.Projects[0]
	}
	f.Scene = memoryapp.NewScene(sp, p.Domain, p.Projects, p.Assembly).WithQuery(f.Query)
	f.MemoryCheck, f.MemoryMain, f.MemoryRole = check, role == "main", role
	f.MemoryPlace = memoryapp.CurrentPlace(memoryapp.SystemPersona, sp, project, session)
	f.MemoryLang = answerLanguage(s.hello(ctx).Locale)
	if !check {
		return
	}
	f.MemoryNow = time.Now().In(s.location(ctx))
	f.MemoryTodoClosed = func(ref string) bool {
		if ref == "" {
			return false
		}
		st, ok := s.store().(todoStore)
		if !ok {
			return false
		}
		row, err := st.GetTodo(ctx, ref)
		return err == nil && row != nil && row.DoneAt != nil
	}
}

// journalMemory records one section's extension ids; off/no-DB/no-entry is a no-op and errors never change memory.
func (s *Service) journalMemory(ctx context.Context, session, role, scene string, entries []proto.AssistantEntry, extra ...string) {
	if len(entries) == 0 {
		return
	}
	taskID := ""
	if len(extra) > 1 {
		taskID = extra[1]
	}
	deliveries := memorylab.RecordTaskInjections(os.Getenv, taskID, scene, entries, time.Now().UTC())
	if !s.memoryApplicabilityOn(ctx) {
		return
	}
	var f assembleFor
	p := ""
	if len(extra) > 0 {
		p = extra[0]
	}
	if session == "" && taskID != "" {
		if st, ok := s.store().(todoStore); ok {
			if row, err := st.GetTodo(ctx, taskID); err == nil && row != nil {
				session = row.Origin
			}
		}
	}
	s.checkMemoryApplicability(ctx, &f, session, role, p)
	st, ok := s.store().(memoryapp.DeliveryStore)
	if !ok {
		return
	}
	err := memoryapp.RecordDeliveries(ctx, st, proto.AssistantMemoryDelivery{
		DeliveredAt: time.Now().UTC(), ConversationID: proto.AssistantMemoryConversationID(session), Actor: proto.AssistantMemoryRole(f.MemoryRole), Scene: scene,
		Space: f.MemoryPlace[memoryapp.PlaceSpace], Project: f.MemoryPlace[memoryapp.PlaceProject],
	}, deliveries)
	if err != nil {
		s.logf("memory: delivery journal: %v", err)
	}
}

// standingMemory is the ledger's standing-channel selection for sid (assistant/any executor).
func (s *Service) standingMemory(ctx context.Context, sid string) (assembled, error) {
	f := s.assembleForConversation(ctx, sid, assembleStanding)
	return s.assembleMemory(ctx, f, proto.AssistantEntriesParams{Scope: &proto.AssistantEntryScopeFilter{Executor: "assistant"}}, true)
}

// recallMemory is entries, read on request in conversation sid (decisions_query), as a recall takes them.
func (s *Service) recallMemory(ctx context.Context, sid string, entries []proto.AssistantEntry) assembled {
	if len(entries) == 0 {
		return assembled{Entries: entries}
	}
	return assembleEntries(entries, s.assembleForConversation(ctx, sid, assembleRecall), s.memoryEntryUses(ctx, entries))
}

// inboxMemory is the ledger's general, message-relevant Inbox selection, never sensitive entries.
func (s *Service) inboxMemory(ctx context.Context, text string) (assembled, error) {
	f := assembleFor{Role: assembleInbox, Query: text}
	s.checkMemoryApplicability(ctx, &f, "", "background", "")
	return s.assembleMemory(ctx, f, proto.AssistantEntriesParams{Scope: &proto.AssistantEntryScopeFilter{Executor: "assistant"}}, true)
}
