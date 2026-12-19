// Package webfonts serves the default manager's shared web font choices (#14476): GET and PUT
// /api/v1/settings/web-fonts, a sans and a mono choice kept as two settings, so that a write of one does not overwrite
// the other.
//
//persona:layer application
package webfonts

import (
	"context"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const webSansKey = "web.fonts.sans"
const webMonoKey = "web.fonts.mono"

// Store is what the routes need of the manager's store: its settings.
type Store interface {
	Setting(context.Context, string, any) (bool, error)
	PutSetting(context.Context, string, any) error
}

type webFontChoice struct {
	Preset string `json:"preset"`
	Family string `json:"family,omitempty"`
}

type webFonts struct {
	Sans webFontChoice `json:"sans"`
	Mono webFontChoice `json:"mono"`
}

var webFontPreset = lazyre.New(`^[a-z][a-zA-Z0-9]{0,31}$`)

// normalize accepts future preset identifiers and a single CSS-quoted family for Custom.
func (c *webFontChoice) normalize() bool {
	if !webFontPreset.MatchString(c.Preset) {
		return false
	}
	if c.Preset != "custom" {
		return c.Family == ""
	}
	var valid bool
	c.Family, valid = assistantwire.NormalizeWebFontFamily(c.Family)
	return valid
}

// readWebFonts uses separate settings so updates to the two font choices do not overwrite one another.
func readWebFonts(ctx context.Context, st Store) (webFonts, error) {
	out := webFonts{Sans: webFontChoice{Preset: "default"}, Mono: webFontChoice{Preset: "default"}}
	if st == nil {
		return out, errors.New("web font settings need a database")
	}
	if _, err := st.Setting(ctx, webSansKey, &out.Sans); err != nil {
		return out, err
	}
	_, err := st.Setting(ctx, webMonoKey, &out.Mono)
	return out, err
}

// Routes binds GET and PUT /api/v1/settings/web-fonts; store is the manager's store, nil without a database.
func Routes(bind func(string, http.HandlerFunc), store func() Store) {
	read := func(w http.ResponseWriter, r *http.Request) {
		out, err := readWebFonts(r.Context(), store())
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		apierr.WriteJSON(w, out)
	}
	bind("GET /api/v1/settings/web-fonts", read)
	bind("PUT /api/v1/settings/web-fonts", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("only full access may change web font settings"))
			return
		}
		var in struct {
			Sans *webFontChoice `json:"sans"`
			Mono *webFontChoice `json:"mono"`
		}
		err := reqbody.Decode(w, r, &in, 4<<10)
		if err != nil || (in.Sans == nil) == (in.Mono == nil) {
			reqbody.WriteErr(w, err, errors.New("send one font choice: sans or mono"))
			return
		}
		key, choice := webSansKey, in.Sans
		if choice == nil {
			key, choice = webMonoKey, in.Mono
		}
		if !choice.normalize() {
			apierr.Write(w, http.StatusBadRequest, errors.New("invalid web font choice"))
			return
		}
		st := store()
		if st == nil {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("web font settings need a database"))
			return
		}
		if err := st.PutSetting(r.Context(), key, *choice); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		read(w, r)
	})
}
