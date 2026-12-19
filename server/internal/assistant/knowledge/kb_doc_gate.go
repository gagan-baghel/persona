package knowledge

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// DocSensitive reports whether a document carries sensitive information (explicit flag or a sensitive category).
func DocSensitive(sensitive bool, category string) bool {
	return sensitive || kbwire.IsSensitiveCategory(category)
}

// kbDocHiddenForGrant says whether a document of this sensitivity and category is hidden from an extension with
// grant: never one that is not sensitive; else as the grant says (DocGrant.Hides), always without one.
func kbDocHiddenForGrant(grant DocGrant, sensitive bool, category string) bool {
	if !DocSensitive(sensitive, category) {
		return false
	}
	return grant == nil || grant.Hides(sensitive, category)
}

func (c *Component) kbRPCReaderGrant(ctx context.Context) DocGrant {
	ext := strings.TrimSpace(assistantwire.EntriesReader(ctx))
	if ext == "" {
		return nil
	}
	return c.host.ExtensionGrant(ctx, ext)
}

func kbDocIDFromRel(rel string) (string, bool) {
	p := filepath.ToSlash(rel)
	rest, ok := strings.CutPrefix(p, kb.KindDoc+"/")
	if !ok || strings.Contains(rest, "/") {
		return "", false
	}
	id, ok := strings.CutSuffix(rest, ".json")
	return id, ok && id != ""
}

func DocSkipPath(e *kb.Engine, hide func(sensitive bool, category string) bool) func(rel string) bool {
	return func(rel string) bool {
		id, ok := kbDocIDFromRel(rel)
		if !ok {
			return false
		}
		it, exists := e.Store.Item(kb.KindDoc, id)
		if !exists {
			return false
		}
		return hide(it.Sensitive, it.Category)
	}
}
