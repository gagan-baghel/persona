package knowledge

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// DocSensitive reports whether an entity carries sensitive information (explicit flag or a sensitive category).
var DocSensitive = kb.DocSensitive

// kbDocHiddenForGrant says whether an entity of this sensitivity and category is hidden from an extension with
// grant: never one that is not sensitive; else as the grant says (DocGrant.Hides), always without one.
func kbDocHiddenForGrant(grant DocGrant, sensitive bool, category string) bool {
	if !DocSensitive(sensitive, category) {
		return false
	}
	return grant == nil || grant.Hides(sensitive, category)
}

func kbEntityHiddenForGrant(e *kb.Engine, grant DocGrant, kind, id string) bool {
	sens, cat, ok := e.EntitySensitivity(kind, id)
	return ok && kbDocHiddenForGrant(grant, sens, cat)
}

type grantHider struct {
	e     *kb.Engine
	grant DocGrant
	memo  kb.VisibilityMemo
}

func (h *grantHider) entryHidden(sensitive bool, category string) bool {
	return kbDocHiddenForGrant(h.grant, sensitive, category)
}
func (h *grantHider) hidden(kind, id string) bool {
	return h.memo.Hidden(kind, id, func() bool { return kbEntityHiddenForGrant(h.e, h.grant, kind, id) })
}
func hideForGrant(e *kb.Engine, grant DocGrant) func(kind, id string) bool {
	return (&grantHider{e: e, grant: grant}).hidden
}

func (c *Component) kbRPCReaderGrant(ctx context.Context) DocGrant {
	ext := strings.TrimSpace(assistantwire.EntriesReader(ctx))
	if ext == "" {
		return nil
	}
	return c.host.ExtensionGrant(ctx, ext)
}
