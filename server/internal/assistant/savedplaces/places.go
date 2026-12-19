package savedplaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Saved places (docs/apple/phone-tools.md "Saved places", #1598): the places the user names (home, the office) with their
// coordinates. The user sets them in Settings › Assistant › Saved Places; the assistant reads them (list_places) for
// reminders by place and for routes and directions to or from them (#6386), and adds one (save_place) only after the user
// confirmed it in a conversation. Reminders and routes take their coordinates from here, not from the assistant's memory,
// so the user can see and correct them.

// placesKey is where the places are kept, in the order they were added.
const placesKey = "assistant.places"

// The limits of a place. The radius is the reminder's circle (phone_reminders_create's radius_meters, PlaceTrigger on
// iOS): 150 m by default, 100–2000 m, since fixes indoors are often 50–100 m off.
const (
	placeRadiusDefault = 150
	placeRadiusMin     = 100
	placeRadiusMax     = 2000
	placeNameMax       = 40
	placeAddressMax    = 200
	placesMax          = 50
)

// place is one of the user's saved places.
type place struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Address      string    `json:"address,omitempty"`
	Latitude     float64   `json:"latitude"`
	Longitude    float64   `json:"longitude"`
	RadiusMeters int       `json:"radius_meters"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// placeInput is a place as the app and save_place send it: the coordinates must be there, the radius may not.
type placeInput struct {
	Name         string   `json:"name"`
	Address      string   `json:"address"`
	Latitude     *float64 `json:"latitude"`
	Longitude    *float64 `json:"longitude"`
	RadiusMeters int      `json:"radius_meters"`
}

// Book serializes the changes: each reads the list, changes it and writes it back. The assistant keeps one for as long
// as it runs and hands it to New.
type Book struct {
	mu sync.Mutex
}

var (
	errPlacesStore      = i18n.Err("assistant-places.err_store")
	errPlaceReadOnly    = i18n.Err("assistant-places.err_read_only")
	errPlaceNotFound    = i18n.Err("assistant-places.err_not_found")
	errPlaceCoordinates = i18n.Err("assistant-places.err_coordinates")
	errPlaceName        = i18n.Err("assistant-places.err_name", i18n.Args{"max": placeNameMax})
	errPlaceAddress     = i18n.Err("assistant-places.err_address", i18n.Args{"max": placeAddressMax})
	errPlacesFull       = i18n.Err("assistant-places.err_too_many", i18n.Args{"max": placesMax})
)

// placeNameTaken is the error for a name another place has.
func placeNameTaken(name string) error {
	return i18n.Err("assistant-places.err_name_taken", i18n.Args{"name": name})
}

// placeText: s has no control characters (a name or an address is shown on one line).
func placeText(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// place checks in and makes it a place (no id or times yet): the name and address trimmed, the coordinates on Earth,
// the radius defaulted and clamped.
func (in placeInput) place() (place, error) {
	name, address := strings.TrimSpace(in.Name), strings.TrimSpace(in.Address)
	if name == "" || utf8.RuneCountInString(name) > placeNameMax || !placeText(name) {
		return place{}, errPlaceName
	}
	if utf8.RuneCountInString(address) > placeAddressMax || !placeText(address) {
		return place{}, errPlaceAddress
	}
	if in.Latitude == nil || in.Longitude == nil {
		return place{}, errPlaceCoordinates
	}
	lat, lon := *in.Latitude, *in.Longitude
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return place{}, errPlaceCoordinates
	}
	radius := in.RadiusMeters
	switch {
	case radius <= 0:
		radius = placeRadiusDefault
	case radius < placeRadiusMin:
		radius = placeRadiusMin
	case radius > placeRadiusMax:
		radius = placeRadiusMax
	}
	return place{Name: name, Address: address, Latitude: lat, Longitude: lon, RadiusMeters: radius}, nil
}

// sameName: two place names are the same place's (case and surrounding space aside).
func sameName(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

// places are the saved places, in the order they were added.
func (c *Component) places(ctx context.Context) ([]place, error) {
	st := c.host.Store()
	if st == nil {
		return nil, errPlacesStore
	}
	var places []place
	if _, err := st.Setting(ctx, placesKey, &places); err != nil {
		return nil, err
	}
	return places, nil
}

// changePlaces runs change on the saved places and keeps what it returns; one change at a time.
func (c *Component) changePlaces(ctx context.Context, change func([]place) ([]place, error)) error {
	c.book.mu.Lock()
	defer c.book.mu.Unlock()
	places, err := c.places(ctx)
	if err != nil {
		return err
	}
	next, err := change(slices.Clone(places))
	if err != nil {
		return err
	}
	return c.host.Store().PutSetting(ctx, placesKey, next)
}

// addPlace adds p; a place of the same name is an error.
func (c *Component) addPlace(ctx context.Context, p place) (place, error) {
	err := c.changePlaces(ctx, func(places []place) ([]place, error) {
		if slices.ContainsFunc(places, func(x place) bool { return sameName(x.Name, p.Name) }) {
			return nil, placeNameTaken(p.Name)
		}
		if len(places) >= placesMax {
			return nil, errPlacesFull
		}
		now := time.Now().UTC()
		p.ID, p.CreatedAt, p.UpdatedAt = fmt.Sprintf("pl%d", now.UnixNano()), now, now
		return append(places, p), nil
	})
	return p, err
}

// updatePlace changes place id to p's name, address, coordinates and radius; a name another place has is an error.
func (c *Component) updatePlace(ctx context.Context, id string, p place) (place, error) {
	err := c.changePlaces(ctx, func(places []place) ([]place, error) {
		i := slices.IndexFunc(places, func(x place) bool { return x.ID == id })
		if i < 0 {
			return nil, errPlaceNotFound
		}
		if slices.ContainsFunc(places, func(x place) bool { return x.ID != id && sameName(x.Name, p.Name) }) {
			return nil, placeNameTaken(p.Name)
		}
		p.ID, p.CreatedAt, p.UpdatedAt = id, places[i].CreatedAt, time.Now().UTC()
		places[i] = p
		return places, nil
	})
	return p, err
}

// savePlace adds p, or changes the place of the same name (save_place): it says whether it added one.
func (c *Component) savePlace(ctx context.Context, p place) (place, bool, error) {
	added := false
	err := c.changePlaces(ctx, func(places []place) ([]place, error) {
		now := time.Now().UTC()
		if i := slices.IndexFunc(places, func(x place) bool { return sameName(x.Name, p.Name) }); i >= 0 {
			p.ID, p.CreatedAt, p.UpdatedAt = places[i].ID, places[i].CreatedAt, now
			places[i] = p
			return places, nil
		}
		if len(places) >= placesMax {
			return nil, errPlacesFull
		}
		p.ID, p.CreatedAt, p.UpdatedAt, added = fmt.Sprintf("pl%d", now.UnixNano()), now, now, true
		return append(places, p), nil
	})
	return p, added, err
}

// deletePlace removes place id; one that is not there is not an error (deleting twice is fine).
func (c *Component) deletePlace(ctx context.Context, id string) error {
	return c.changePlaces(ctx, func(places []place) ([]place, error) {
		return slices.DeleteFunc(places, func(x place) bool { return x.ID == id }), nil
	})
}

// writePlaceError answers a failed read or change of the places with its status.
func writePlaceError(w http.ResponseWriter, err error) {
	var msg *i18n.Message
	switch {
	case errors.Is(err, errPlacesStore):
		apierr.Write(w, http.StatusServiceUnavailable, err)
	case errors.Is(err, errPlaceNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.As(err, &msg) && msg.Key == "assistant-places.err_name_taken":
		apierr.Write(w, http.StatusConflict, err)
	case errors.As(err, &msg):
		apierr.Write(w, http.StatusBadRequest, err)
	default:
		apierr.Write(w, http.StatusInternalServerError, err)
	}
}

// Routes serves the saved places' routes: the list for every device, and the add, change and delete for a full one.
func (c *Component) Routes() {
	c.host.Handle("GET /api/v1/assistant/places", func(w http.ResponseWriter, r *http.Request) {
		places, err := c.places(r.Context())
		if err != nil {
			writePlaceError(w, err)
			return
		}
		if places == nil {
			places = []place{}
		}
		apierr.WriteJSON(w, map[string]any{"places": places})
	})
	// readPlace is the place in the request's body; false when it answered an error.
	readPlace := func(w http.ResponseWriter, r *http.Request) (place, bool) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errPlaceReadOnly)
			return place{}, false
		}
		var in placeInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return place{}, false
		}
		p, err := in.place()
		if err != nil {
			writePlaceError(w, err)
			return place{}, false
		}
		return p, true
	}
	c.host.Handle("POST /api/v1/assistant/places", func(w http.ResponseWriter, r *http.Request) {
		p, ok := readPlace(w, r)
		if !ok {
			return
		}
		p, err := c.addPlace(r.Context(), p)
		if err != nil {
			writePlaceError(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"place": p})
	})
	c.host.Handle("PUT /api/v1/assistant/places/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := readPlace(w, r)
		if !ok {
			return
		}
		p, err := c.updatePlace(r.Context(), r.PathValue("id"), p)
		if err != nil {
			writePlaceError(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"place": p})
	})
	c.host.Handle("DELETE /api/v1/assistant/places/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errPlaceReadOnly)
			return
		}
		if err := c.deletePlace(r.Context(), r.PathValue("id")); err != nil {
			writePlaceError(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"ok": true})
	})
}

// ListTool answers list_places: the saved places as JSON, or a line saying there are none.
func (c *Component) ListTool(ctx context.Context) (string, error) {
	places, err := c.places(ctx)
	if err != nil {
		return "", err
	}
	if len(places) == 0 {
		return "No saved places yet. The user can add them in Settings › Assistant › Saved Places; " +
			"or find the place with the user and save it with save_place once they confirmed it.", nil
	}
	type listed struct {
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		Address      string  `json:"address,omitempty"`
		Latitude     float64 `json:"latitude"`
		Longitude    float64 `json:"longitude"`
		RadiusMeters int     `json:"radius_meters"`
	}
	out := make([]listed, len(places))
	for i, p := range places {
		out[i] = listed{p.ID, p.Name, p.Address, p.Latitude, p.Longitude, p.RadiusMeters}
	}
	b, err := json.Marshal(map[string]any{"places": out})
	return string(b), err
}

// SaveTool answers save_place: it adds the place, or changes the saved place of the same name.
func (c *Component) SaveTool(ctx context.Context, args json.RawMessage) (string, error) {
	var in placeInput
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("arguments: %w", err)
	}
	p, err := in.place()
	if err != nil {
		return "", errors.New(placeErrorText(err))
	}
	p, added, err := c.savePlace(ctx, p)
	if err != nil {
		return "", errors.New(placeErrorText(err))
	}
	verb := "Changed"
	if added {
		verb = "Saved"
	}
	return fmt.Sprintf("%s the place %q (%.6f, %.6f, radius %d m). The user sees it in Settings › Assistant › Saved Places.",
		verb, p.Name, p.Latitude, p.Longitude, p.RadiusMeters), nil
}

// placeErrorText is err in English, for the model.
func placeErrorText(err error) string {
	var msg *i18n.Message
	if errors.As(err, &msg) {
		return msg.Text(i18n.En)
	}
	return err.Error()
}
