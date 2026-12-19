package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/infotag"
	"github.com/nwverse/persona/server/internal/assistant/infotagcap"
	"github.com/nwverse/persona/server/internal/assistant/infotagwait"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// The information tagging's side of the root package (internal/assistant/infotag): the component and its Host, the
// root's own normalization of categories, and the root's names for what service.go, start.go, track_kinds.go,
// memory_assemble_entry.go, the extensions' trust and the exit tagging call.

// infoTagOf is the Service's information tagging (internal/assistant/infotag). It holds no state (the answers and the
// waits stay the Service's fields, which the Host hands over), so each use makes it on the Service, a Service a test
// builds as a literal too; it is a function rather than a Service method, so the move adds no method.
func infoTagOf(s *Service) *infotag.Component { return infotag.New(infoTagHost{s, s, s}) }

// infoTagHost is the tagging's Host: the Service it forwards to, held in a field (platform_host.go says why).
type infoTagHost struct {
	platform.Base
	platform.SessionLookup
	s *Service
}

var _ infotag.Host = infoTagHost{}

func (h infoTagHost) Answers() *infotagcap.Cache { return &h.s.infoTags }

// Categories are the track registry's list and its version (track_registry.go).
func (h infoTagHost) Categories() ([]string, int) { return infoCategories, infoCategoriesVersion }

func (h infoTagHost) ConversationSpace(ctx context.Context, sid string) (string, bool) {
	return h.s.conversationSpace(ctx, sid)
}

func (h infoTagHost) Models() *models.Component { return h.s.models() }

func (h infoTagHost) TrackFloor(ctx context.Context, space string) ([]string, bool) {
	return h.s.trackFloor(ctx, space)
}

// TrackFocus is the two values of the registered track's entry (trackEntryOf) the tagging reads.
func (h infoTagHost) TrackFocus(ctx context.Context, space string) ([]string, []string, bool) {
	e, ok := h.s.trackEntryOf(ctx, space)
	return e.DefaultCategories, e.Config.TagFocus, ok
}

func (h infoTagHost) Waiting() *infotagwait.Book { return &h.s.infoTagWaiting }

// normalCategories are cats as the manager keeps them: known ones only, each once, in order. ok is false when one was
// not a known category (it is left out). The tagging normalizes the same way, on the list its Host hands over.
func normalCategories(cats []string) (out []string, ok bool) {
	return infotagcap.Normalize(cats, infoCategories)
}

// infoCategoryStore keeps the categories (infotag.CategoryStore), under the name memory_assemble_entry.go reads.
type infoCategoryStore = infotag.CategoryStore

// infoCategoryStoreTimeout bounds reading or writing one object's categories (infotag.StoreTimeout), under the name
// memory_assemble_entry.go reads.
const infoCategoryStoreTimeout = infotag.StoreTimeout

// infoTagTurnSettled tags the turn of conversation machine/sid that just ended (infotag.Component.TurnSettled), as
// service.go's turnEnded calls it.
func (s *Service) infoTagTurnSettled(ctx context.Context, machine, sid string) {
	infoTagOf(s).TurnSettled(ctx, machine, sid)
}

// categoryStateIn is the categories of conversation sid in space (infotag.Component.CategoryStateIn), as
// extensionHidesConversation and putConversationCategories read them.
func (s *Service) categoryStateIn(ctx context.Context, sid, space string, known bool) (cats []string, tagged, ok bool) {
	return infoTagOf(s).CategoryStateIn(ctx, sid, space, known)
}

// infoTagFocus is the categories the tagging leans toward in space (infotag.Component.Focus), as exitUseTagged
// reads them.
func (s *Service) infoTagFocus(ctx context.Context, space string) []string {
	return infoTagOf(s).Focus(ctx, space)
}
