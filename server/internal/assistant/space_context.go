package assistant

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/livesnapshot"
	"github.com/nwverse/persona/server/internal/assistant/spaceanchor"
	"github.com/nwverse/persona/server/internal/assistant/spaceprofile/spaceprofileadapt"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Space conversations query other resources on demand, keeping the main snapshot out of each turn.
const (
	spaceContextMax    = 600
	spaceOwnerMax      = 40
	spaceLookupTimeout = 2 * time.Second
)

// contextSpace prefers the recorded space, then the session and its directory. For older nodes
// without a directory, ambiguous in-flight starts suppress the main snapshot. Unknown sessions
// also omit the main-only notification list.
func (s *Service) contextSpace(ctx context.Context, p ContextParams, background bool) (track string, suppressMain, known bool) {
	id := p.SessionID
	sup, _ := s.activeSupervisor(ctx, id)
	if background || s.isMain(ctx, id) || sup.IsDirection() {
		return "", false, true
	}
	if id != "" {
		if space, ok := s.notedSpaces(ctx, []string{id})[id]; ok {
			return space, false, true
		}
		if sup.IsSpace() {
			return sup.Space, false, true
		}
	}
	machine := cmp.Or(p.MachineID, s.settings(ctx).MachineID)
	if id != "" && machine != "" {
		lctx, cancel := context.WithTimeout(ctx, spaceLookupTimeout)
		defer cancel()
		if c, ok := s.session(lctx, machine, id); ok {
			return runSpace(c), false, true
		}
	}
	if cwd := strings.TrimSpace(p.Cwd); cwd != "" {
		return runSpace(proto.Session{Cwd: cwd}), false, true
	}
	if machine != "" {
		if space, known, ambiguous := s.startingSpace(machine, id); known {
			return space, false, true
		} else if ambiguous {
			return "", true, false
		}
	}
	return "", false, false
}

func (s *Service) spaceProfile(ctx context.Context, slug string) spaceprofileadapt.Record {
	e, _ := s.trackEntryOf(ctx, slug)
	e.Slug = slug
	var seat string
	if slug != "" {
		if lead, ok := s.supervisors(ctx).SpaceSupervisorOf(ctx, slug); ok {
			seat = lead.ID
		}
	}
	return spaceprofileadapt.FromConfig(slug, e.DirName, e.Config, seat)
}

// Unknown tracks still get an isolated context named by slug.
func (s *Service) spaceContext(ctx context.Context, slug, sessionID string) string {
	profile := s.spaceProfile(ctx, slug)
	if profile.ContextMode == "none" {
		return ""
	}
	title := slug
	health := false
	if e, ok := s.trackEntryOf(ctx, slug); ok {
		title, health = cmp.Or(e.Title, slug), e.Title == "" && slug == SpaceHealth
	}
	hello := s.hello(ctx)
	c := prompts.SpaceContext{Now: time.Now().In(s.location(ctx)), Health: health, Language: answerLanguage(hello.Locale),
		Title: textfmt.Cut(oneLine(title), trackTitleMax), Owner: textfmt.Cut(oneLine(hello.Owner), spaceOwnerMax)}
	c.Zone = c.Now.Location().String()
	var name string
	c.Role, c.SpaceSupervisorID, name = s.supervisors(ctx).SpaceContextRole(ctx, slug, sessionID)
	if c.SpaceSupervisorID != "" {
		titles, _ := s.conversationTitles()
		c.SpaceSupervisorTitle = textfmt.Cut(cmp.Or(oneLine(titles[c.SpaceSupervisorID].title), oneLine(name)), spaceOwnerMax)
	}
	s.live.mu.Lock()
	snap, at := s.live.snap, s.live.at
	s.live.mu.Unlock()
	if time.Since(at) > snapshotStale {
		snap = nil
	}
	return livesnapshot.Space(c, slug, sessionID, profile.ContextMode, profile.Projects, snap, spaceContextMax)
}

// anchorSpaces is the registry snapshot for anchor injection and its cross-space privacy checks. Archived tracks
// stay in the list because their deny-main-read bindings still constrain a shared project.
func (s *Service) anchorSpaces(ctx context.Context) []spaceanchor.Space {
	var out []spaceanchor.Space
	for _, e := range s.tracks(ctx) {
		p := spaceprofileadapt.FromConfig(e.Slug, e.DirName, e.Config, "")
		out = append(out, spaceanchor.Space{Slug: e.Slug, Title: cmp.Or(e.Title, e.Slug), Projects: p.Projects, RawProjects: e.Config.Projects,
			ContextMode: p.ContextMode, Archived: e.Archived, Builtin: e.Builtin, DenyMainRead: e.policy().DenyMainRead})
	}
	return out
}

func (s *Service) anchorEngines() spaceanchor.EngineSource {
	if s.knowledge == nil {
		return nil
	}
	return s.knowledge
}

func (s *Service) anchorContext(ctx context.Context, slug string) string {
	return spaceanchor.Context(ctx, spaceanchor.ContextRequest{Slug: slug, ContextSpace: slug,
		Spaces: s.anchorSpaces(ctx), Store: s.store(), Engines: s.anchorEngines(),
		TodoSpace: s.anchorTodoSpace, Logf: s.logf})
}

// anchorTodoSpace resolves the todo's conversation identities through the same conversation-space registry the
// rest of the assistant uses. Code-workspace Todo.Spaces are deliberately not discussion-space evidence. Missing
// identities, unknown conversations and any disagreement between ConversationID, Origin and Supervisor fail closed.
func (s *Service) anchorTodoSpace(ctx context.Context, id string) (string, bool) {
	t, ok, err := s.todo(ctx, id)
	if err != nil || !ok {
		return "", false
	}
	var ids []string
	for _, conversation := range []string{t.ConversationID, t.Origin} {
		if conversation != "" {
			ids = append(ids, conversation)
		}
	}
	if t.Supervision != nil && t.Supervision.Supervisor != "" {
		ids = append(ids, t.Supervision.Supervisor)
	}
	if len(ids) == 0 {
		return "", true
	}
	told := s.conversationSpaces(ctx, ids)
	rows := make([]spaceanchor.ConversationSpace, 0, len(ids))
	for _, conversation := range ids {
		row := told[conversation]
		rows = append(rows, spaceanchor.NewConversationSpace(row.space, row.known))
	}
	return spaceanchor.ResolveTodoSpace(rows)
}
