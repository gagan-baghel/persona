package trackdispatch

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/devicelist"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
)

// Kind is the registry's validated contribution, shared by the track routes and
// the permissions computed from the same snapshot. Only declarative kinds have
// an extension owner, and a missing owner never grants access.
type Kind struct {
	slug, title, owner, disabled string
	config                       assistantwire.TrackKindConfig
	revision                     int64
	builtin, extension           bool
}

func (k Kind) Slug() string                          { return k.slug }
func (k Kind) Title() string                         { return k.title }
func (k Kind) Config() assistantwire.TrackKindConfig { return k.config }
func (k Kind) Builtin() bool                         { return k.builtin }
func (k Kind) Extension() bool                       { return k.extension }
func (k Kind) Revision() int64                       { return k.revision }
func (k Kind) Disabled() string                      { return k.disabled }
func (k Kind) OwnedBy(ext string) bool               { return k.extension && k.owner != "" && k.owner == ext }

// Kinds retains the precedence of built-ins, enabled extension kinds and
// user-defined kinds. Disabled rows stay visible in settings.
type Kinds []Kind

func (kinds Kinds) Find(slug string) (Kind, bool) {
	for _, k := range kinds {
		if k.slug == slug {
			return k, true
		}
	}
	return Kind{}, false
}

func BuiltinKinds(order []string, configs map[string]assistantwire.TrackKindConfig) Kinds {
	out := make(Kinds, 0, len(order))
	for _, slug := range order {
		out = append(out, Kind{slug: slug, config: configs[slug], builtin: true, revision: 1})
	}
	return out
}

type extensionKinds interface {
	DomainTrackKindsJSON(context.Context) (json.RawMessage, error)
}

func (kinds Kinds) WithExtensions(ctx context.Context, ext extensionKinds, builtins []string, normalize func(assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error), logf func(string, ...any)) (Kinds, bool) {
	if ext == nil {
		return kinds, true
	}
	raw, err := ext.DomainTrackKindsJSON(ctx)
	if err != nil {
		logf("track kinds: extensions: %v", err)
		return kinds, false
	}
	complete := devicelist.ParseExtensionTrackKinds(raw, builtins, identity.ValidTrackSlug, logf, func(id, title, owner string, rawCfg assistantwire.TrackKindConfig) {
		cfg, err := normalize(rawCfg)
		k := Kind{slug: id, title: title, config: cfg, extension: true, owner: owner, revision: 1}
		if err != nil {
			k.disabled = "invalid"
			logf("track kinds: extension kind %q: %v", id, err)
		}
		kinds = append(kinds, k)
	})
	return kinds, complete
}

func (kinds Kinds) WithRows(rows []db.TrackKind, builtins []string, parse func([]byte) (assistantwire.TrackKindConfig, error), newer error, logf func(string, ...any)) Kinds {
	for _, row := range rows {
		if row.Builtin || slices.Contains(builtins, row.Slug) {
			continue
		}
		cfg, err := parse(row.Config)
		k := Kind{slug: row.Slug, title: row.Title, revision: row.Revision, config: cfg}
		switch {
		case errors.Is(err, newer):
			k.disabled = "schema"
		case err != nil:
			logf("track kinds: %q is not valid here: %v", row.Slug, err)
			k.disabled = "invalid"
		}
		kinds = append(kinds, k)
	}
	return kinds
}

// ValidDir limits a registered track to a clean relative state directory.
func ValidDir(dir string) bool {
	return dir != "" && !path.IsAbs(dir) && path.Clean(dir) == dir && dir != "." && !strings.HasPrefix(dir, "../") &&
		!strings.Contains(dir, "/../") && !strings.Contains(dir, `\`)
}
