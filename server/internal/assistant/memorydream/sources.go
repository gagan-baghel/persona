package memorydream

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/deeplink"
)

// FilterSources projects saved links through the original conversation's current visibility
// and returns the canonical conversation IDs per run for the final deletion check.
func FilterSources(status *assistantwire.MemoryDreamStatus, manager string,
	visible func(assistantwire.MemoryDreamKind, string, string) bool, visibleMessage func(string, string, string) bool,
) [][]string {
	type origin struct {
		kind             assistantwire.MemoryDreamKind
		machine, session string
	}
	checked := make(map[origin]bool)
	references := make([][]string, len(status.History))
	for i := range status.History {
		run := &status.History[i]
		if run.Change == nil || len(run.Change.Sources) == 0 {
			continue
		}
		run.Change.Sources = slices.DeleteFunc(slices.Clone(run.Change.Sources), func(source assistantwire.MemoryDreamSource) bool {
			machine, session, item, ok := sourceConversation(source, manager)
			if !ok {
				return true
			}
			references[i] = append(references[i], session)
			key := origin{run.Kind, machine, session}
			allowed, found := checked[key]
			if !found {
				allowed = visible(run.Kind, machine, session)
				checked[key] = allowed
			}
			return !allowed || item != "" && !visibleMessage(machine, session, item)
		})
	}
	if len(status.History) > 0 {
		status.Last = &status.History[0]
	}
	return references
}

// ProtectDeletedSources removes text derived from a deleted conversation and any links to it.
// Versions can combine several sources, so the full change text must be withheld.
func ProtectDeletedSources(status *assistantwire.MemoryDreamStatus, manager string, references [][]string,
	deleted func(string) (bool, error),
) error {
	checked := make(map[string]bool)
	for i, sessions := range references {
		if len(sessions) == 0 {
			continue
		}
		change := status.History[i].Change
		for _, session := range sessions {
			removed, found := checked[session]
			if !found {
				var err error
				removed, err = deleted(session)
				if err != nil {
					return err
				}
				checked[session] = removed
			}
			change.SourceDeleted = change.SourceDeleted || removed
		}
		if change.SourceDeleted {
			change.Before, change.After, change.Summary = "", "", ""
			change.Sources = slices.DeleteFunc(change.Sources, func(source assistantwire.MemoryDreamSource) bool {
				_, session, _, ok := sourceConversation(source, manager)
				return !ok || checked[session]
			})
		}
	}
	return nil
}

func sourceConversation(source assistantwire.MemoryDreamSource, manager string) (machine, session, item string, ok bool) {
	u, err := url.Parse(source.Href)
	if err != nil {
		return "", "", "", false
	}
	session, ok = strings.CutPrefix(u.Path, "/persona/")
	if !ok || session == "" || session == "." || session == ".." || strings.Contains(session, "/") {
		return "", "", "", false
	}
	q := u.Query()
	machine, item = q.Get("machine"), q.Get("at")
	if machine == "" || (item == "" && source.Kind != assistantwire.MemoryDreamSourceKindConversation) ||
		(item != "" && source.Kind != assistantwire.MemoryDreamSourceKindMessage) {
		return "", "", "", false
	}
	// Compare the entire path to the canonical builder, including the manager
	// query and anchor. An unrecognized target or extra query cannot be reused.
	return machine, session, item, source.Href == deeplink.At(deeplink.ConversationOf(session, machine, manager), item)
}
