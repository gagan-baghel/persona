package models

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Pinned conversations (docs/assistant/model-config.md "Pinning a conversation's model"): the model panel can pin a
// conversation's own model, so Switch all models never makes it follow the defaults, even with follow_defaults on
// (it is listed as skipped, pinned_conversation). A pin belongs to the conversation's pick: it is set and cleared
// with PUT /api/v1/assistant/conversations/{id}/model {"pinned"}, means nothing without a pick, and goes when the pick
// goes. Nothing is pinned until someone pins it, so without a pin every rule below is the one before.
//
// A direction lead is pinned through its direction pin (direction_pins.go), not this book: pinning it writes the
// pick's launcher, model and effort as the direction's pin, which Switch all models already leaves alone and which
// the Agents the lead starts run on too.

// ModelPickPinsKey is the book's key in the manager's settings: session id → where and when it was pinned. Kept apart
// from assistant.model_picks so a conversation switched to another agent (its pick is its segment's) pins the same way.
const ModelPickPinsKey = "assistant.model_pick_pins"

// pickPin is one pinned conversation.
type pickPin struct {
	MachineID string    `json:"machine_id"`
	At        time.Time `json:"at"`
}

// dirPinCache keeps the direction pins the snapshot reads, so a publish does not query the store each time; a write
// through writeDirectionPin drops it.
type dirPinCache struct {
	mu     sync.Mutex
	loaded bool
	m      map[string]assistantwire.ModelDirectionPin
}

func (c *Component) cachedDirectionPins(ctx context.Context) map[string]assistantwire.ModelDirectionPin {
	k := &c.dirPins
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.loaded {
		return k.m
	}
	pins, _, err := c.readDirectionPins(ctx)
	if err != nil {
		c.host.Logf("direction pins: %v", err)
		return nil
	}
	k.m, k.loaded = pins, true
	return pins
}

func (c *Component) dropDirectionPinCache() {
	k := &c.dirPins
	k.mu.Lock()
	k.loaded, k.m = false, nil
	k.mu.Unlock()
}

// pickPinBook is the pins in memory, read from the store once. m is replaced, never changed in place; write is held
// over the store's write, which readers never wait on.
type pickPinBook struct {
	mu     sync.Mutex
	write  sync.Mutex
	loaded bool
	m      map[string]pickPin
}

func (c *Component) pickPins(ctx context.Context) (map[string]pickPin, bool) {
	b := &c.pickPinsBook
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b.m, true
	}
	st := c.host.Store()
	if st == nil {
		return nil, false
	}
	m := map[string]pickPin{}
	if _, err := st.Setting(ctx, ModelPickPinsKey, &m); err != nil {
		c.host.Logf("load pinned conversations: %v", err)
		return nil, false
	}
	if m == nil {
		m = map[string]pickPin{}
	}
	b.m, b.loaded = m, true
	return m, true
}

// updatePickPins applies change to a copy of the book and saves it when change says something changed. The book is
// bounded like the picks it marks.
func (c *Component) updatePickPins(ctx context.Context, change func(map[string]pickPin) bool) error {
	st := c.host.Store()
	if st == nil {
		return i18n.Err("assistant-models.err_no_database")
	}
	b := &c.pickPinsBook
	b.write.Lock()
	defer b.write.Unlock()
	cur, ok := c.pickPins(ctx)
	if !ok {
		return i18n.Err("assistant-model_pick.err_unreadable") // nothing is written over a book that cannot be read
	}
	next := maps.Clone(cur)
	if !change(next) {
		return nil
	}
	for len(next) > MaxModelPicks {
		oldest := ""
		for id, p := range next {
			if oldest == "" || p.At.Before(next[oldest].At) {
				oldest = id
			}
		}
		delete(next, oldest)
	}
	if err := st.PutSetting(ctx, ModelPickPinsKey, next); err != nil {
		return err
	}
	b.mu.Lock()
	b.m = next
	b.mu.Unlock()
	return nil
}

// conversationPinMarked says whether conversation sid on machine is in the pin book. An unreadable book pins nothing.
func (c *Component) conversationPinMarked(ctx context.Context, machine, sid string) bool {
	pins, ok := c.pickPins(ctx)
	if !ok {
		return false
	}
	p, had := pins[sid]
	return had && (machine == "" || p.MachineID == machine)
}

// ConversationPinned says whether conversation sid on machine has its own model pinned: a pick and a pin (a direction
// lead's is its direction pin). The apps get it as model_pick.pinned.
func (c *Component) ConversationPinned(ctx context.Context, machine, sid string) bool {
	if c.isDirectionLead(ctx, sid) {
		_, ok := c.DirectionModelPin(ctx, sid)
		return ok
	}
	return c.conversationPinMarked(ctx, machine, sid)
}

// PinnedPicks says which of picks (by session id) are pinned, for the snapshot: the pin book's, and a direction lead's
// (one of leads that is not main) when it has a direction pin. The direction pins are read (once, then kept until
// they are written) only when a lead has a pick.
func (c *Component) PinnedPicks(ctx context.Context, main string, leads []string, picks map[string]ModelPick) map[string]bool {
	out := map[string]bool{}
	if len(picks) == 0 {
		return out
	}
	marks, _ := c.pickPins(ctx)
	var dirPins map[string]assistantwire.ModelDirectionPin
	dirRead := false
	for sid, p := range picks {
		if sid != main && slices.Contains(leads, sid) {
			if !dirRead {
				dirPins = c.cachedDirectionPins(ctx)
				dirRead = true
			}
			out[sid] = dirPins[sid].Provider != ""
			continue
		}
		m, had := marks[sid]
		out[sid] = had && m.MachineID == p.MachineID
	}
	return out
}

// PinnedConversations is every conversation in the pin book by session id, with its machine; false while the book
// cannot be read. A current direction lead is left out, as ConversationPinned leaves it: its pin is its direction pin
// (DirectionModelPin), so a mark it got before it became a lead neither pins it nor shows, and counts again once it
// is no longer a lead.
func (c *Component) PinnedConversations(ctx context.Context) (map[string]string, bool) {
	pins, ok := c.pickPins(ctx)
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(pins))
	for sid, p := range pins {
		if c.isDirectionLead(ctx, sid) {
			continue
		}
		out[sid] = p.MachineID
	}
	return out, true
}

// SetConversationPin pins (or unpins) conversation sid's own model, pick being the pick it has now. A direction lead's
// pin is its direction pin, written from the pick; any other conversation is marked in the pin book. Unpinning what is
// not pinned is no error.
func (c *Component) SetConversationPin(ctx context.Context, sid string, pick ModelPick, pinned bool) error {
	if c.isDirectionLead(ctx, sid) {
		if !pinned {
			_, err := c.writeDirectionPin(ctx, sid, nil)
			return err
		}
		pin := assistantwire.ModelDirectionPin{DirectionID: wireids.SessionID(sid), Provider: LauncherProvider(pick.Launcher),
			Model: pick.Model, Effort: pick.Effort, UpdatedAt: time.Now().UTC().Truncate(time.Second)}
		if err := c.checkDirectionPin(ctx, assistantwire.ModelDirectionPinRequest{Provider: pin.Provider, Model: pin.Model, Effort: pin.Effort}); err != nil {
			return RefusePick(http.StatusBadRequest, err)
		}
		_, err := c.writeDirectionPin(ctx, sid, &pin)
		return err
	}
	return c.updatePickPins(ctx, func(next map[string]pickPin) bool {
		old, had := next[sid]
		if !pinned {
			delete(next, sid)
			return had
		}
		if had && old.MachineID == pick.MachineID {
			return false
		}
		next[sid] = pickPin{MachineID: pick.MachineID, At: time.Now().UTC()}
		return true
	})
}

// pickChangedPinned keeps a pinned direction lead's pin on its new pick: the panel shows the lead pinned, so a model
// picked there is the one it stays on. A conversation in the pin book needs nothing: its pin is not a model.
func (c *Component) pickChangedPinned(ctx context.Context, sid string, pick ModelPick) {
	if !c.isDirectionLead(ctx, sid) {
		return
	}
	pin, ok := c.DirectionModelPin(ctx, sid)
	if !ok || pin.Provider == LauncherProvider(pick.Launcher) && pin.Model == pick.Model && pin.Effort == pick.Effort {
		return
	}
	if err := c.SetConversationPin(ctx, sid, pick, true); err != nil {
		c.host.Logf("pin %s on its new model: %v", textfmt.Short(sid), err)
	}
}

// pickDroppedUnpin takes the pin away with the pick it pinned (DELETE …/model): the conversation follows the default
// again. A direction lead's pin goes only when it is the pick that was dropped, so a pin set through
// /api/v1/model-config/direction-pins for another model stays.
func (c *Component) pickDroppedUnpin(ctx context.Context, sid string, dropped ModelPick, had bool) {
	if c.isDirectionLead(ctx, sid) {
		pin, ok := c.DirectionModelPin(ctx, sid)
		if !had || !ok || pin.Provider != LauncherProvider(dropped.Launcher) || pin.Model != dropped.Model || pin.Effort != dropped.Effort {
			return
		}
		if _, err := c.writeDirectionPin(ctx, sid, nil); err != nil {
			c.host.Logf("unpin %s with its pick: %v", textfmt.Short(sid), err)
		}
		return
	}
	if !c.conversationPinMarked(ctx, "", sid) {
		return
	}
	if err := c.SetConversationPin(ctx, sid, ModelPick{}, false); err != nil {
		c.host.Logf("unpin %s with its pick: %v", textfmt.Short(sid), err)
	}
}

// PinnedProtoPick is pick as the apps get it, with pinned set when the conversation is pinned.
func (c *Component) PinnedProtoPick(ctx context.Context, sid string, pick ModelPick) *proto.ModelPick {
	p := pick.ProtoPick()
	p.Pinned = c.ConversationPinned(ctx, pick.MachineID, sid)
	return p
}

// pinOnly pins or unpins conversation sid's pick without changing it (PUT …/model {"pinned"} alone). A conversation
// with no pick has nothing to pin (it follows the defaults): refused with 400.
func (c *Component) pinOnly(ctx context.Context, sid, machine string, pinned bool) (ModelPick, error) {
	machine = c.host.ConversationMachine(ctx, sid, machine)
	pick, ok, err := c.ReadModelPick(ctx, machine, sid)
	if err != nil {
		return ModelPick{}, err
	}
	if !ok {
		return ModelPick{}, RefusePick(http.StatusBadRequest, i18n.Err("assistant-model_pick.err_pin_no_pick"))
	}
	if err := c.SetConversationPin(ctx, sid, pick, pinned); err != nil {
		return ModelPick{}, err
	}
	c.host.Publish(ctx) // the apps get model_pick.pinned now
	return pick, nil
}
