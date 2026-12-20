package mcpdiscovery

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

type registrations interface {
	ConversationRegistrations(context.Context, string) ([]db.SpaceConversation, error)
}

// RegisteredTrack matches an authenticated logical caller against its hub snapshot
// and one exact durable registration. The store also matches prefixes and merges
// spaces by session across machines. An ambiguous registration cannot grant a watch.
func RegisteredTrack(ctx context.Context, store registrations, manager, machine, session string, row proto.Session, effective string) string {
	if machine == "" || session == "" || row.MachineID != machine || row.SessionID != session || !row.Assistant ||
		row.Archived || row.IsDeleted() || row.LogicalPlaceholder || row.PaneID != "" ||
		(row.Manager != "" && row.Manager != manager) || !identity.IsAssistantDirOf(row.Cwd, manager) {
		return ""
	}
	slug := identity.SpaceOf(row.Cwd)
	if !identity.ValidTrackSlug(slug) || (row.Space != "" && row.Space != slug) || effective != slug {
		return ""
	}
	rows, err := store.ConversationRegistrations(ctx, session)
	if err != nil || len(rows) != 1 || rows[0].MachineID != machine || rows[0].SessionID != session ||
		rows[0].Space != slug || rows[0].Archived || rows[0].Deleted {
		return ""
	}
	return slug
}
