package assistant

import (
	"cmp"
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
)

// Card rules, rule 2's choice A+B: a task a conversation handed out that nothing works on does not count toward the
// owner's badge, and once a day the main conversation is given the list to assign (reportCardLedger), split into
// ownerless tasks nothing will pick up and tasks held by a supervisor or direction.

const unattendedListed = autonomy.UnattendedListed

func (s *Service) unattendedHandedOut() []Todo {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	carried := map[string]bool{}
	for _, t := range s.todos.todos {
		if t.DoneAt == nil && t.PartOf != "" {
			carried[t.PartOf] = true
		}
	}
	var out []Todo
	for _, t := range s.todos.todos {
		if t.DoneAt != nil || t.Origin == "" || t.StartError != "" || t.Quiet || t.isConcern() || t.SomedayUntil != nil ||
			carried[t.ID] || slices.ContainsFunc(t.Agents, TodoAgent.active) {
			continue
		}
		row := Todo{ID: t.ID, Title: t.Title, Origin: t.Origin, DirectionID: t.DirectionID, CreatedAt: t.CreatedAt}
		if sup := supervisorOf(*t); sup != "" {
			row.Supervision = &Supervision{Supervisor: sup}
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b Todo) int { return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID)) })
	return out
}

// todoHeld reports whether something will pick open to-do t up: a supervisor follows it, or a current direction or
// the main conversation counts it as its own by the rule autopull pulls with.
func todoHeld(t Todo, cfg Settings) bool {
	if supervisorOf(t) != "" {
		return true
	}
	if cfg.Main != "" && todoMatchesSupervisorDirection(t, cfg.Main, "", cfg.Leaders) {
		return true
	}
	return slices.ContainsFunc(cfg.Leaders, func(id string) bool {
		return id != "" && todoMatchesSupervisorDirection(t, id, "", cfg.Leaders)
	})
}

func (s *Service) unattendedBySupervisor(ctx context.Context, list []Todo) ([]Todo, []Todo) {
	cfg := s.settings(ctx)
	seats, _ := s.supervisors(ctx).Spaces(ctx)
	spaces := map[string]string{}
	for _, seat := range seats {
		spaces[seat.ID] = seat.Space
	}
	for i, t := range list {
		id := cmp.Or(supervisorOf(t), t.Origin)
		if slug := spaces[id]; slug != "" {
			if s.privateSupervisor(ctx, slug) {
				list[i].Title = s.privateSpaceName(ctx)
			} else {
				list[i].Title = "[scope=space space_slug=" + slug + "] " + t.Title
			}
			if t.Supervision == nil {
				list[i].Supervision = &Supervision{Supervisor: id}
			}
		}
	}
	return unattendedOwnerless(list, cfg)
}

func unattendedOwnerless(list []Todo, cfg Settings) (ownerless, queued []Todo) {
	for _, t := range list {
		if todoHeld(t, cfg) {
			queued = append(queued, t)
		} else {
			ownerless = append(ownerless, t)
		}
	}
	return ownerless, queued
}

func unattendedReport(ownerless, queued []Todo) string {
	toItems := func(list []Todo) []autonomy.UnattendedItem {
		out := make([]autonomy.UnattendedItem, len(list))
		for i, t := range list {
			out[i] = autonomy.NewUnattendedItem(t.ID, t.Title, t.Origin)
		}
		return out
	}
	return autonomy.FormatUnattendedReport(toItems(ownerless), toItems(queued))
}
