package spaceanchor

import (
	"context"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/spaceanchor/anchorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kb/kbrel"
)

// EngineSource opens the KB engine. *knowledge.Component implements it without this package importing the
// assistant knowledge component.
type EngineSource interface {
	Get(context.Context) (*kb.Engine, error)
}

type ContextRequest = anchorwire.ContextRequest

// Context returns the independent <discussion-anchor> block, a one-line repair notice for a dirty active row, or ""
// for every non-space, unknown, ambiguous, none-mode, archived, mismatched or unbound case.
func Context(ctx context.Context, req ContextRequest) string {
	current, ok := findSpace(req.Spaces, req.Slug)
	if req.Slug == "" || !ok || current.Archived || current.Builtin || req.ContextSpace != req.Slug || current.ContextMode == "none" {
		return ""
	}
	var repo Repository
	if req.Store != nil {
		repo, _ = req.Store.(Repository)
	}
	knowledge, _ := req.Knowledge.(Knowledge)
	if knowledge.projects == nil && knowledge.memory == nil {
		if opener, ok := req.Engines.(EngineSource); ok && opener != nil {
			if eng, err := opener.Get(ctx); err == nil && eng != nil {
				knowledge = NewKnowledge(eng.Store, eng)
			}
		}
	}
	opt := deriveOptions(req.Slug, current, req.Spaces, req.TodoSpace)
	if repo == nil {
		// Without the store there cannot be a user card, but an ephemeral derivation is still safe when the root
		// supplied all KB and privacy inputs.
		return deriveContext(ctx, req, repo, knowledge, opt)
	}
	active, ok, err := Active(ctx, repo, req.Slug, current.Projects)
	if err != nil {
		if errors.Is(err, ErrDirty) {
			return RenderNotice()
		}
		if req.Logf != nil {
			req.Logf("spaceanchor: read active %q: %v", req.Slug, err)
		}
		return ""
	}
	if !ok {
		return deriveContext(ctx, req, repo, knowledge, opt)
	}
	if active.SpaceSlug != req.Slug {
		return ""
	}
	opt.Projects, opt.Title = current.Projects, current.Title
	FillRelations(ctx, knowledge, opt, &active)
	others := otherTitles(ctx, repo, req.Slug, active.ID)
	if out, fits := Render(active, others); fits {
		return out
	}
	return RenderNotice()
}

func deriveContext(ctx context.Context, req ContextRequest, repo Repository, knowledge Knowledge, opt DeriveOptions) string {
	card, ok := Derive(ctx, knowledge, opt)
	if !ok {
		return ""
	}
	var others []string
	if repo != nil {
		others = otherTitles(ctx, repo, req.Slug, "")
	}
	out, fits := Render(card, others)
	if !fits {
		return ""
	}
	return out
}

func deriveOptions(slug string, current Space, spaces []Space,
	todoSpace func(context.Context, string) (string, bool)) DeriveOptions {
	return DeriveOptions{
		SpaceSlug: slug, Title: current.Title, Projects: current.Projects, TodoSpace: todoSpace,
		Caller: kbrel.Caller{Space: slug, Known: true, SpaceDenyMainRead: func(target string) bool {
			sp, ok := findSpace(spaces, target)
			return !ok || sp.DenyMainRead
		}},
		DeniedElsewhere: func(_ context.Context, project string) bool {
			for _, sp := range spaces {
				bindings := sp.RawProjects
				if bindings == nil {
					bindings = sp.Projects
				}
				if sp.Slug != slug && sp.DenyMainRead && slices.Contains(bindings, project) {
					return true
				}
			}
			return false
		},
		CurrentDenyMainRead: current.DenyMainRead,
	}
}

// ConversationSpace is one conversation's resolved discussion space. Known=false covers missing, unknown and
// ambiguous resolutions. Its fields are unexported so the application package adds no exported-field record.
type ConversationSpace struct {
	space string
	known bool
}

// NewConversationSpace bundles one resolved conversation space for ResolveTodoSpace.
func NewConversationSpace(space string, known bool) ConversationSpace {
	return ConversationSpace{space: space, known: known}
}

// ResolveTodoSpace agrees the spaces of a todo's ConversationID, Origin and Supervisor. No identities means an
// unscoped/main todo; any unknown identity or disagreement, including "" versus a named space, fails closed.
func ResolveTodoSpace(rows []ConversationSpace) (string, bool) {
	if len(rows) == 0 {
		return "", true
	}
	first := rows[0]
	if !first.known {
		return "", false
	}
	for _, row := range rows[1:] {
		if !row.known || row.space != first.space {
			return "", false
		}
	}
	return first.space, true
}

func findSpace(spaces []Space, slug string) (Space, bool) {
	for _, sp := range spaces {
		if sp.Slug == slug {
			return sp, true
		}
	}
	return Space{}, false
}

func otherTitles(ctx context.Context, repo Repository, spaceSlug, excludeID string) []string {
	if repo == nil {
		return nil
	}
	cards, _, err := List(ctx, repo, spaceSlug)
	if err != nil {
		return nil
	}
	titles := make([]string, 0, MaxOtherTitles)
	for _, c := range cards {
		if c.ID == excludeID || c.Active || c.Title == "" {
			continue
		}
		titles = append(titles, c.Title)
		if len(titles) == MaxOtherTitles {
			break
		}
	}
	return titles
}
