package assistant

import (
	"cmp"
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/proto"
)

// TrackConversation is the open conversation c names in space slug as the caller is shown it, false when it is not.
// The trackapi message routes consume it through their optional message Host.
func (s *Service) TrackConversation(r *http.Request) (proto.Session, bool) {
	ctx := r.Context()
	slug, id := r.PathValue("slug"), r.PathValue("id")
	extension := r.Header.Get(RoleHeader) == roleExtension
	if id == "" {
		return proto.Session{}, false
	}
	if _, ok := s.spaceTrack(ctx, slug); !ok || extension && s.extensionHides(ctx, slug) {
		return proto.Session{}, false
	}
	for _, c := range s.view(ctx, false, slug).Conversations {
		if c.SessionID != id {
			continue
		}
		if c.Archived || c.IsDeleted() || extension && s.extensionHidesConversation(ctx, c) {
			return proto.Session{}, false
		}
		c.MachineID = cmp.Or(c.MachineID, s.settings(ctx).MachineID)
		return c, true
	}
	return proto.Session{}, false
}

// TrackMessageItems reads one page of a space conversation from the machine that owns it.
func (s *Service) TrackMessageItems(ctx context.Context, c proto.Session, limit int) ([]proto.Item, error) {
	var page struct {
		Items []proto.Item `json:"items"`
	}
	if err := s.call(ctx, c.MachineID, DeviceSessionItems,
		map[string]any{"session_id": c.SessionID, "turns": limit, "lazy_images": true}, &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// SendTrackMessage sends the user's message into a space conversation once per client operation id.
func (s *Service) SendTrackMessage(ctx context.Context, c proto.Session, text, op string) error {
	return s.sendHandoffTo(ctx, SessionRef{MachineID: c.MachineID, SessionID: c.SessionID}, text, op)
}

// The track API Host is a named wrapper, so expose the three message ports explicitly for its optional message API.
func (h *trackAPIHost) TrackConversation(r *http.Request) (proto.Session, bool) {
	return h.s.TrackConversation(r)
}

func (h *trackAPIHost) TrackMessageItems(ctx context.Context, c proto.Session, limit int) ([]proto.Item, error) {
	return h.s.TrackMessageItems(ctx, c, limit)
}

func (h *trackAPIHost) SendTrackMessage(ctx context.Context, c proto.Session, text, op string) error {
	return h.s.SendTrackMessage(ctx, c, text, op)
}
