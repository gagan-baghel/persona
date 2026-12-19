package knowledge

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// DocSensitive reports whether an entity carries sensitive information (explicit flag or a sensitive category).
func DocSensitive(sensitive bool, category string) bool {
	return sensitive || kbwire.IsSensitiveCategory(category)
}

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

func hideForGrant(e *kb.Engine, grant DocGrant) func(kind, id string) bool {
	return func(kind, id string) bool { return kbEntityHiddenForGrant(e, grant, kind, id) }
}

func filterDetailForGrant(e *kb.Engine, grant DocGrant, d *kb.Detail) {
	kb.FilterDetail(d, hideForGrant(e, grant))
}

func (c *Component) kbRPCReaderGrant(ctx context.Context) DocGrant {
	ext := strings.TrimSpace(assistantwire.EntriesReader(ctx))
	if ext == "" {
		return nil
	}
	return c.host.ExtensionGrant(ctx, ext)
}

func DocSkipPath(e *kb.Engine, hide func(sensitive bool, category string) bool) func(rel string) bool {
	return func(rel string) bool {
		sens, cat, ok := e.EntitySensitivityFromRel(rel)
		return ok && hide(sens, cat)
	}
}
