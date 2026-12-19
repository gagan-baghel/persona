package attentionmode

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Attention modes (#13503, docs/server/server.md "Attention modes"): the user sets a mode for a while (fragment,
// immersive, quiet), and it reinterprets the push levels until it ends by itself and is normal again. This manager
// keeps the mode (assistant.attention) and reports it to the hub in its profile (assistantwire.Profile.Attention); the
// hub's push filter reads it there (hub/push_attention.go, assistantwire.DecideAttention). A mode other than normal
// counts as the low-distraction switch being on (notifygate's QuietModeOn), and in the root package immersive mode
// takes every question an agent reports to its supervisor as one that can wait (agent_control.go). A track's push_cap
// is not the mode's business: notifygate's CapPush holds every push to it, once, in the root's pushResult and deliver.
// The mode never touches hub.ln_mode, so when it ends the switch is what it was.

const attentionSettingsKey = "assistant.attention"

// attentionCacheTTL bounds how often the mode is read from the database while something keeps asking (QuietModeOn
// runs on every card's tick); a change made here refreshes it at once.
const attentionCacheTTL = 15 * time.Second

// attentionIdle is how long Loop sleeps with no mode to end.
const attentionIdle = time.Hour

// Clock is the mode as last read, and what wakes Loop: the state the root keeps in its Service (service.go's attention
// field) and hands to New, so every Component made on it reads one cache. Its zero value is ready.
type Clock struct {
	mu       sync.Mutex
	cached   *assistantwire.Attention
	cachedAt time.Time
	// gen counts putAttention's writes: a read that began before one does not cache what it read (it may be older
	// than the write).
	gen  uint64
	wake chan struct{}
	// now replaces time.Now (tests).
	now func() time.Time
	// decayConfig is the manager.json the decay settings live in (tests); "" is the built-in assistant's.
	decayConfig string
}

func (s *Component) attentionTime() time.Time {
	c := s.clock
	c.mu.Lock()
	now := c.now
	c.mu.Unlock()
	if now != nil {
		return now()
	}
	return time.Now()
}

// attentionWake is the channel that wakes Loop (made on first use).
func (s *Component) attentionWake() chan struct{} {
	c := s.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wake == nil {
		c.wake = make(chan struct{}, 1)
	}
	return c.wake
}

// attentionStored is the mode as stored, normal before the user ever set one or when the store cannot be read (a
// mode is never turned on by an outage).
func (s *Component) attentionStored(ctx context.Context) assistantwire.Attention {
	c := s.clock
	c.mu.Lock()
	if c.cached != nil && time.Since(c.cachedAt) < attentionCacheTTL {
		a := *c.cached
		c.mu.Unlock()
		return a
	}
	gen := c.gen
	c.mu.Unlock()
	a := assistantwire.Attention{Mode: assistantwire.AttentionNormal}
	st := s.host.Store()
	if st == nil {
		return a
	}
	var stored assistantwire.Attention
	found, err := st.Setting(ctx, attentionSettingsKey, &stored)
	if err != nil {
		return a
	}
	if found && assistantwire.KnownAttentionMode(stored.Mode) {
		a = stored
	}
	c.remember(gen, a)
	return a
}

// remember caches a, read from the store when the write count was gen, unless putAttention wrote since: then what
// was read may be older than the cache, which the write already refreshed.
func (c *Clock) remember(gen uint64, a assistantwire.Attention) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == gen {
		c.cached, c.cachedAt = &a, time.Now()
	}
}

// Now is the mode in force now: normal once the stored one's time is over.
func (c *Component) Now(ctx context.Context) assistantwire.Attention {
	a := c.attentionStored(ctx)
	return a.Effective(c.attentionTime())
}

// Profile is the mode for the profile the hub reads: the stored one while it is in force, nil when normal.
func (c *Component) Profile(ctx context.Context) *assistantwire.Attention {
	a := c.Now(ctx)
	if !a.Active() {
		return nil
	}
	return &a
}

// DefersQuestion: immersive mode is in force and a task's question, reported from machine/session, is not about the
// matter the user focuses on, so it waits as one that can wait. The task was opened from conversation origin and is
// supervised by conversation supervisor ("" for none of either). In focus (never deferred): the focus names the
// track the task was opened from, the reporting session, or the task's supervising conversation (the way
// assistantwire.Attention.inFocus reads a push).
func (c *Component) DefersQuestion(ctx context.Context, origin, supervisor, machine, session string) bool {
	a := c.Now(ctx)
	if a.Mode != assistantwire.AttentionImmersive {
		return false
	}
	return !questionInFocus(a.Focus, c.todoTrack(ctx, origin), c.host.SelfMachine(ctx), supervisor, machine, session)
}

// todoTrack is the track (space slug) a task opened from conversation origin was opened from: its origin
// conversation's; "" for the main space or none.
func (c *Component) todoTrack(ctx context.Context, origin string) string {
	if origin == "" {
		return ""
	}
	space, _ := c.host.SelfSpace(ctx, origin)
	return space
}

// questionInFocus: focus f names track (the task's), the session machine/session that reports, or the task's
// supervising conversation supervisor on the assistant's machine self.
func questionInFocus(f *assistantwire.AttentionFocus, track, self, supervisor, machine, session string) bool {
	if f == nil {
		return false
	}
	if ft := strings.TrimSpace(f.Track); ft != "" && ft == track {
		return true
	}
	if f.SessionID == "" {
		return false
	}
	if f.SessionID == session && (f.MachineID == "" || f.MachineID == machine) {
		return true
	}
	return supervisor != "" && f.SessionID == supervisor && (f.MachineID == "" || f.MachineID == self)
}

// attentionFieldMax bounds a focus's slug and ids.
const attentionFieldMax = 200

// newAttention is the mode set asks for, set by by at now; ok false when it is not valid: an unknown mode, a mode
// other than normal without minutes within the limits, or a focus that is too long or names a track the registry
// does not know (known reports that). A focus is kept for immersive mode only.
func newAttention(set assistantwire.AttentionSet, by string, now time.Time, known func(string) bool) (assistantwire.Attention, bool) {
	mode := strings.TrimSpace(set.Mode)
	if !assistantwire.KnownAttentionMode(mode) {
		return assistantwire.Attention{}, false
	}
	a := assistantwire.Attention{Mode: mode, SetBy: by, SetAt: now.UTC()}
	if mode == assistantwire.AttentionNormal {
		return a, true
	}
	d := time.Duration(set.Minutes) * time.Minute
	if d < assistantwire.AttentionMinDuration || d > assistantwire.AttentionMaxDuration {
		return assistantwire.Attention{}, false
	}
	a.Until = now.Add(d).UTC()
	if f := set.Focus; f != nil && mode == assistantwire.AttentionImmersive {
		focus := assistantwire.AttentionFocus{Track: strings.TrimSpace(f.Track), MachineID: strings.TrimSpace(f.MachineID),
			SessionID: strings.TrimSpace(f.SessionID)}
		if len(focus.Track) > attentionFieldMax || len(focus.MachineID) > attentionFieldMax || len(focus.SessionID) > attentionFieldMax {
			return assistantwire.Attention{}, false
		}
		if focus.Track != "" && (known == nil || !known(focus.Track)) {
			return assistantwire.Attention{}, false
		}
		if focus != (assistantwire.AttentionFocus{}) {
			a.Focus = &focus
		}
	}
	return a, true
}

// putAttention stores a, refreshes the cache, wakes Loop to end it on time, and reports the new profile to the hub.
func (s *Component) putAttention(ctx context.Context, a assistantwire.Attention) error {
	if s.host.Store() == nil {
		return errAttentionStore
	}
	if err := s.host.Store().PutSetting(ctx, attentionSettingsKey, a); err != nil {
		return err
	}
	c := s.clock
	c.mu.Lock()
	c.gen++
	c.cached, c.cachedAt = &a, time.Now()
	c.mu.Unlock()
	select {
	case s.attentionWake() <- struct{}{}:
	default:
	}
	s.host.PublishSoon() // the hub's push filter reads the mode in the profile
	return nil
}

var errAttentionStore = i18n.Err("assistant-attention.store")

// Loop ends a mode when its time is over: it is stored as normal again (set by the system) and the hub is
// told in the profile. The hub reads the end itself too, so a late wake changes nothing it delivers.
func (c *Component) Loop(ctx context.Context) {
	wake := c.attentionWake()
	for {
		wait := attentionIdle
		if next := c.attentionDue(ctx); !next.IsZero() {
			wait = min(wait, max(time.Until(next), 50*time.Millisecond))
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// attentionDue puts a stored mode whose time is over back to normal, and returns when the one in force ends (zero:
// none in force).
func (c *Component) attentionDue(ctx context.Context) time.Time {
	stored := c.attentionStored(ctx)
	if stored.Mode == assistantwire.AttentionNormal || stored.Mode == "" {
		return time.Time{}
	}
	now := c.attentionTime()
	if stored.Effective(now).Active() {
		return stored.Until
	}
	if err := c.putAttention(ctx, assistantwire.Attention{Mode: assistantwire.AttentionNormal, SetBy: assistantwire.AttentionBySystem,
		SetAt: now.UTC()}); err != nil {
		c.host.Logf("assistant: attention: back to normal: %v", err)
	}
	return time.Time{}
}

// ---- the apps' routes ----

// Routes serves GET and PUT /api/v1/assistant/attention.
func (c *Component) Routes() {
	c.host.Handle("GET /api/v1/assistant/attention", c.getAttention)
	c.host.Handle("PUT /api/v1/assistant/attention", c.putAttentionRoute)
}

func attentionErr(w http.ResponseWriter, status int, code string) {
	apierr.WriteCode(w, status, "attention_"+code, i18n.Err("assistant-attention."+code))
}

// writeAttention answers the mode in force, the modes there are, whether this client may change it, and the decay
// policy's switch and current categories.
func writeAttention(w http.ResponseWriter, r *http.Request, a assistantwire.Attention, decay decayState) {
	if !requestrole.Full(r) {
		a.Focus = nil // which conversation the user is deep in is theirs: another client reads the mode only
	}
	apierr.WriteJSON(w, map[string]any{"attention": a, "modes": assistantwire.AttentionModes, "can_write": requestrole.Full(r),
		"max_minutes": int(assistantwire.AttentionMaxDuration / time.Minute), "decay": decay})
}

func (c *Component) getAttention(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := c.attentionTime()
	writeAttention(w, r, c.Now(ctx), c.decayNow(ctx, now))
}

// attentionSetRequest is PUT's body: the attention mode as before, and an optional decay part. A body with only
// decay leaves the mode as it is.
type attentionSetRequest struct {
	assistantwire.AttentionSet
	Decay *decayUpdate `json:"decay,omitempty"`
}

// putAttentionRoute sets the mode and, when the body carries it, the decay policy's switch: only the user, in an app
// (a full-access client).
func (c *Component) putAttentionRoute(w http.ResponseWriter, r *http.Request) {
	if !userOnly(w, r) {
		return
	}
	var set attentionSetRequest
	if err := reqbody.Decode(w, r, &set, 4<<10); err != nil {
		reqbody.WriteErr(w, err, err)
		return
	}
	if set.Mode == "" && set.Decay == nil {
		attentionErr(w, http.StatusBadRequest, "invalid")
		return
	}
	ctx := r.Context()
	now := c.attentionTime()
	a := c.Now(ctx)
	if set.Mode != "" {
		next, ok := newAttention(set.AttentionSet, assistantwire.AttentionByUser, now, func(slug string) bool { return c.host.TrackKnown(ctx, slug) })
		if !ok {
			attentionErr(w, http.StatusBadRequest, "invalid")
			return
		}
		a = next
	}
	if set.Decay != nil {
		if err := c.updateDecay(ctx, *set.Decay, now); err != nil {
			writeDecayError(w, err)
			return
		}
	}
	if set.Mode != "" {
		if err := c.putAttention(ctx, a); err != nil {
			attentionErr(w, http.StatusServiceUnavailable, "store")
			return
		}
	}
	writeAttention(w, r, a.Effective(now), c.decayNow(ctx, now))
}
