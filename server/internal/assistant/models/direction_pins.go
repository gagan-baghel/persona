package models

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	jsonv2 "encoding/json/v2"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Direction pins: a direction lead can pin the model it runs and the Agents it starts. A pin lives in its own settings
// key, empty until someone sets one, so nothing changes without it. With a pin:
//   - an Agent the lead starts, or a plan task of its direction, that names no launcher, model, runtime or channel starts
//     on the pinned launcher, model and effort (ResolveLaunch, LaunchResolveReq.DirectionID), ahead of the space's
//     dispatch defaults, the agent.new default and a balanced pool;
//   - the lead's own message with no model picked runs on the pin, when the pin is the same kind of agent the lead
//     already runs (another kind keeps its own agent: there is no handoff here);
//   - Switch all models lists the lead as skipped (pinned_direction) and leaves it alone.
// Deleting the pin returns the direction to the defaults.

// DirectionPinsKey is the settings key of the direction pins, a map from the lead's session id.
const DirectionPinsKey = "assistant.direction_model_pins"

// DirectionPinBodyMax bounds PUT /api/v1/model-config/direction-pins/{direction}.
const DirectionPinBodyMax = 1024

// DirectionLeadHost says whether a conversation is a direction lead (Service.isLeader). A host without it has no
// direction leads, so no pin can be set or applied.
type DirectionLeadHost interface {
	IsDirectionLead(ctx context.Context, sid string) bool
}

// DirectionLeadsHost lists the direction leads, so GET /api/v1/model-config/direction-pins can name the ones a client
// may pin. A host without it lists none (the pins are still listed).
type DirectionLeadsHost interface {
	DirectionLeads(ctx context.Context) []string
}

func (c *Component) isDirectionLead(ctx context.Context, sid string) bool {
	h, ok := c.host.(DirectionLeadHost)
	return ok && sid != "" && h.IsDirectionLead(ctx, sid)
}

func (c *Component) readDirectionPins(ctx context.Context) (map[string]assistantwire.ModelDirectionPin, int64, error) {
	st := c.host.Store()
	if st == nil {
		return nil, 0, nil
	}
	pins := map[string]assistantwire.ModelDirectionPin{}
	if store, ok := st.(overrideStore); ok {
		revision, _, err := store.SettingWithRevision(ctx, DirectionPinsKey, &pins)
		return pins, revision, err
	}
	_, err := st.Setting(ctx, DirectionPinsKey, &pins) // a store without revisions can be read, not written
	return pins, 0, err
}

// DirectionModelPin is the pin of direction lead dir, when it has one and is still a lead.
func (c *Component) DirectionModelPin(ctx context.Context, dir string) (assistantwire.ModelDirectionPin, bool) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return assistantwire.ModelDirectionPin{}, false
	}
	pins, _, err := c.readDirectionPins(ctx)
	if err != nil {
		c.host.Logf("direction pins: %v", err)
		return assistantwire.ModelDirectionPin{}, false
	}
	pin, ok := pins[dir]
	if !ok || pin.Provider == "" || !c.isDirectionLead(ctx, dir) {
		return assistantwire.ModelDirectionPin{}, false
	}
	return pin, true
}

// DirectionPinLauncher is the launcher of dir's pin, with its model and effort; ok false without a pin.
func (c *Component) DirectionPinLauncher(ctx context.Context, dir string) (launcher, model, effort string, ok bool) {
	pin, ok := c.DirectionModelPin(ctx, dir)
	if !ok {
		return "", "", "", false
	}
	l, ok := strings.CutPrefix(pin.Provider, "launcher.")
	return l, pin.Model, pin.Effort, ok && l != ""
}

// writeDirectionPin sets (pin non-nil) or removes dir's pin with a revision check, retried once on a race.
func (c *Component) writeDirectionPin(ctx context.Context, dir string, pin *assistantwire.ModelDirectionPin) (bool, error) {
	store, ok := c.host.Store().(overrideStore)
	if !ok {
		return false, i18n.Err("assistant-models.err_no_database")
	}
	for range 2 {
		pins, revision, err := c.readDirectionPins(ctx)
		if err != nil {
			return false, err
		}
		_, had := pins[dir]
		if pin == nil && !had {
			return false, nil
		}
		next := maps.Clone(pins)
		if pin == nil {
			delete(next, dir)
		} else {
			next[dir] = *pin
		}
		_, updated, err := store.CompareSettingsRevisions(ctx, map[string]int64{DirectionPinsKey: revision}, map[string]any{DirectionPinsKey: next})
		if err != nil {
			return false, err
		}
		if updated {
			c.dropDirectionPinCache()
			c.host.Publish(ctx) // a lead's model_pick.pinned follows its pin
			return true, nil
		}
	}
	return false, ErrModelConflict
}

// MigrateDirectionPin moves a direction model pin from old direction conversation from to replacement to
// when from has a pin and to does not. A store without revision checks is a no-op.
func (c *Component) MigrateDirectionPin(ctx context.Context, from, to string) error {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" || to == "" || from == to {
		return nil
	}
	store, ok := c.host.Store().(overrideStore)
	if !ok {
		return nil
	}
	for range 2 {
		pins, revision, err := c.readDirectionPins(ctx)
		if err != nil {
			return err
		}
		pin, had := pins[from]
		if !had || pin.Provider == "" {
			return nil
		}
		next := maps.Clone(pins)
		delete(next, from)
		if existing, exists := next[to]; !exists || existing.Provider == "" {
			pin.DirectionID = wireids.SessionID(to)
			next[to] = pin
		}
		_, updated, err := store.CompareSettingsRevisions(ctx, map[string]int64{DirectionPinsKey: revision}, map[string]any{DirectionPinsKey: next})
		if err != nil {
			return err
		}
		if updated {
			c.dropDirectionPinCache()
			c.host.Publish(ctx)
			return nil
		}
	}
	return ErrModelConflict
}

func (c *Component) directionPinList(ctx context.Context) (assistantwire.ModelDirectionPins, error) {
	pins, _, err := c.readDirectionPins(ctx)
	if err != nil {
		return assistantwire.ModelDirectionPins{}, err
	}
	out := assistantwire.ModelDirectionPins{Pins: []assistantwire.ModelDirectionPin{}}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		if pin := pins[id]; pin.Provider != "" {
			pin.DirectionID = wireids.SessionID(id)
			out.Pins = append(out.Pins, pin)
		}
	}
	if h, ok := c.host.(DirectionLeadsHost); ok {
		out.Leads = []assistantwire.ModelDirectionLead{}
		for _, id := range h.DirectionLeads(ctx) {
			title, _, _ := c.switchAllConversation(ctx, "", id)
			out.Leads = append(out.Leads, assistantwire.ModelDirectionLead{DirectionID: wireids.SessionID(id), Title: cmp.Or(title, id),
				Pinned: pins[id].Provider != ""})
		}
	}
	return out, nil
}

var errDirectionPinLead = i18n.Err("assistant-models.err_direction_pin_lead")

// checkDirectionPin refuses a pin that is not a launcher the hub knows or names a model or effort it cannot run.
func (c *Component) checkDirectionPin(ctx context.Context, in assistantwire.ModelDirectionPinRequest) error {
	l, ok := strings.CutPrefix(in.Provider, "launcher.")
	if !ok || l == "" || !slices.ContainsFunc(c.ModelProviders(ctx), func(p ModelProvider) bool { return p.ID == in.Provider && !p.Hidden }) {
		return i18n.Err("assistant-models.err_direction_pin_provider")
	}
	if in.Model != "" {
		if err := CheckModelID(in.Model); err != nil {
			return err
		}
	}
	if in.Effort != "" && !ValidPickEffort(in.Effort) {
		return i18n.Err("assistant-models.err_direction_pin_provider")
	}
	return nil
}

func (c *Component) serveDirectionPins(w http.ResponseWriter, r *http.Request) {
	out, err := c.directionPinList(r.Context())
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	apierr.WriteJSON(w, out)
}

func (c *Component) serveDirectionPinPut(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Header.Get(assistantwire.RoleHeader) != "full" {
		apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return
	}
	dir := strings.TrimSpace(r.PathValue("direction"))
	var in assistantwire.ModelDirectionPinRequest
	if err := jsonv2.UnmarshalRead(http.MaxBytesReader(w, r.Body, DirectionPinBodyMax), &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	in.Provider, in.Model, in.Effort = strings.TrimSpace(in.Provider), strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	if !c.isDirectionLead(ctx, dir) {
		apierr.Write(w, http.StatusBadRequest, errDirectionPinLead)
		return
	}
	if err := c.checkDirectionPin(ctx, in); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	pin := assistantwire.ModelDirectionPin{DirectionID: wireids.SessionID(dir), Provider: in.Provider, Model: in.Model, Effort: in.Effort,
		UpdatedAt: time.Now().UTC().Truncate(time.Second)}
	if _, err := c.writeDirectionPin(ctx, dir, &pin); err != nil {
		apierr.Write(w, directionPinStatus(err), err)
		return
	}
	apierr.WriteJSON(w, pin)
}

func (c *Component) serveDirectionPinDelete(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(assistantwire.RoleHeader) != "full" {
		apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return
	}
	dir := strings.TrimSpace(r.PathValue("direction"))
	removed, err := c.writeDirectionPin(r.Context(), dir, nil)
	if err != nil {
		apierr.Write(w, directionPinStatus(err), err)
		return
	}
	apierr.WriteJSON(w, map[string]bool{"removed": removed})
}

func directionPinStatus(err error) int {
	if errors.Is(err, ErrModelConflict) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// planPins lists every pinned direction lead as skipped, so a preview says why it keeps its model, and returns their
// session ids for planFollow to leave alone.
func (s *switchAllPlan) planPins(ctx context.Context) (map[string]bool, error) {
	c := s.plan.next.c
	pins, _, err := c.readDirectionPins(ctx)
	if err != nil {
		return nil, err
	}
	pinned := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		pin := pins[id]
		if pin.Provider == "" || !c.isDirectionLead(ctx, id) {
			continue
		}
		pinned[id] = true
		title, _, _ := c.switchAllConversation(ctx, "", id)
		s.skip(assistantwire.ModelSwitchTargetKindConversation, id, cmp.Or(title, id), assistantwire.ModelSwitchSkipCodePinnedDirection, "")
	}
	return pinned, nil
}
