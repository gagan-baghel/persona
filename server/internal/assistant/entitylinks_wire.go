package assistant

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/entitylinks"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// The entity graph's side of the root package (internal/assistant/entitylinks): the component, whose routes
// service.go's New binds, its Host, and the root's names for what bus.go calls.

// entityLinks is the Service's entity graph: the peer resources and links, their routes, and the links a session start
// asks for (internal/assistant/entitylinks). It holds no state, so each use makes it on the Service, a Service a test
// builds as a literal too.
func (s *Service) entityLinks() *entitylinks.Component {
	return entitylinks.New(entityLinksHost{s, s, s})
}

// entityLinksHost is the entity graph's Host: the Service it forwards to, held in a field (platform_host.go says why).
type entityLinksHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ entitylinks.Host = entityLinksHost{}

func (h entityLinksHost) ExtensionReader(r *http.Request) *http.Request {
	return h.s.extensionReaderRequest(r)
}

// HidesSession is the session and conversation lists' rule (extension_trust.go): an assistant conversation by its own
// categories, another session by the space it works in, a subfolder of a space's directory counting as the space.
func (h entityLinksHost) HidesSession(ctx context.Context, c proto.Session) bool {
	if c.Assistant {
		return h.s.extensionHidesConversation(ctx, c)
	}
	return h.s.extensionHides(ctx, runSpace(c))
}

func (h entityLinksHost) TodoWriter(r *http.Request) bool { return todoWriter(r) }

// errEntityNotFound is the graph's ErrNotFound, under the name bus.go's entities.session_links case reads.
var errEntityNotFound = entitylinks.ErrNotFound

// attachSessionStartLinks keeps the links a session start asked for (entitylinks.Component.AttachStartLinks), as
// bus.go's entities.session_links case calls it.
func (s *Service) attachSessionStartLinks(ctx context.Context, sessRef proto.EntityRef, inputs []proto.EntityLinkInput) ([]proto.EntityLink, error) {
	return s.entityLinks().AttachStartLinks(ctx, sessRef, inputs)
}
