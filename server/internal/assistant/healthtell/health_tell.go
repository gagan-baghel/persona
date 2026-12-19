package healthtell

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/rpc"
)

type healthTellStore interface {
	InsertHealthTell(context.Context, db.HealthTell) (db.HealthTell, bool, error)
	HealthTellsPending(context.Context, int) ([]db.HealthTell, error)
	ReserveHealthTellTarget(context.Context, string, string, string) (db.HealthTell, error)
	ReserveHealthTellSession(context.Context, string, string) (string, error)
	SetHealthTellResult(context.Context, string, string, string, string, string, bool) (bool, error)
}

var _ healthTellStore = (*db.DB)(nil)

// Routes serves POST /api/v1/assistant/health/tell, the owner's sentence from the Shortcut or the watch.
func (c *Component) Routes() {
	c.host.Handle("POST /api/v1/assistant/health/tell", c.healthTellCreate)
}

func (c *Component) healthTellCreate(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if !requestrole.Full(r) && !c.host.AnswerOnly(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-health_tell.forbidden"))
		return
	}
	st, ok := c.host.Store().(healthTellStore)
	if !ok {
		apierr.Write(w, http.StatusServiceUnavailable, errors.New("Tell Health store unavailable"))
		return
	}
	var in assistantwire.HealthTell
	// Ignore unknown fields: no caller-supplied conversation, space or source can select a destination.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	if !utf8.ValidString(in.Text) {
		apierr.Write(w, http.StatusBadRequest, errors.New("text: invalid UTF-8"))
		return
	}
	in.Text = strings.TrimSpace(strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) && ch != '\n' && ch != '\t' {
			return -1
		}
		return ch
	}, in.Text))
	if !captureClientID.MatchString(in.ClientID) || in.Text == "" || len(in.Text) > 8<<10 {
		apierr.Write(w, http.StatusBadRequest, errors.New("client_id: 8-128 letters, digits, dots, dashes, underscores or colons; text: 1-8192 bytes"))
		return
	}
	got, created, err := st.InsertHealthTell(r.Context(), db.HealthTell{ID: "tell_" + randomHex(8), ClientID: in.ClientID, Text: in.Text, Source: "shortcut"})
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	code := http.StatusOK
	if created {
		code = http.StatusAccepted
		c.healthTells.kick()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(assistantwire.HealthTellReceipt{ID: got.ID, Status: got.Status, Duplicate: !created})
	c.host.Logf("health tell %s received after %s", got.ID, time.Since(started))
}

const trainingChatKey = "health.training_chat"

type healthTrainingChat struct {
	Day       string `json:"day"`
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
}

// TrainingChat is day's training chat in the Health space: the conversation the saved pointer names for day on the
// assistant's computer, while it is still there and still the Health space's.
func (c *Component) TrainingChat(ctx context.Context, day string) (assistantwire.SessionRef, bool) {
	var v healthTrainingChat
	st := c.host.Store()
	if st == nil {
		return assistantwire.SessionRef{}, false
	}
	ok, err := st.Setting(ctx, trainingChatKey, &v)
	if err != nil {
		c.host.Logf("health tell: read training chat: %v", err)
		return assistantwire.SessionRef{}, false
	}
	if !ok || v.Day != day || v.MachineID != c.host.MachineID(ctx) || v.SessionID == "" {
		return assistantwire.SessionRef{}, false
	}
	if !c.host.TrainingChatOpen(ctx, v.MachineID, v.SessionID, false) {
		return assistantwire.SessionRef{}, false
	}
	return assistantwire.SessionRef{MachineID: v.MachineID, SessionID: v.SessionID}, true
}

// KeepTrainingChat points day's training chat at ref, unless the pointer already names a later day; without replace,
// only when day has no training chat that is still open.
func (c *Component) KeepTrainingChat(ctx context.Context, day string, ref assistantwire.SessionRef, replace bool) {
	c.trainingChatMu.Lock()
	defer c.trainingChatMu.Unlock()
	st := c.host.Store()
	if st == nil {
		return
	}
	var old healthTrainingChat
	_, err := st.Setting(ctx, trainingChatKey, &old)
	if err != nil {
		c.host.Logf("health tell: read training chat: %v", err)
		return
	}
	if day < old.Day {
		return
	}
	if !replace {
		if _, ok := c.TrainingChat(ctx, day); ok {
			return
		}
	}
	if err := st.PutSetting(ctx, trainingChatKey, healthTrainingChat{Day: day, MachineID: ref.MachineID, SessionID: ref.SessionID}); err != nil {
		c.host.Logf("health tell: keep training chat: %v", err)
	}
}

const healthTellRetryInterval = 30 * time.Second

// Loop delivers the kept sentences until ctx ends: when one comes in, and each retry interval.
// A single worker preserves sentence order, including while the computer is offline or a send is uncertain.
func (c *Component) Loop(ctx context.Context) {
	st, ok := c.host.Store().(healthTellStore)
	if !ok {
		return
	}
	tick := time.NewTicker(healthTellRetryInterval)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if c.healthTellRound(ctx, st) {
			c.healthTells.kick()
		}
		select {
		case <-ctx.Done():
			return
		case <-c.healthTells.wakeup():
		case <-tick.C:
		}
	}
}

func (c *Component) healthTellRound(ctx context.Context, st healthTellStore) bool {
	newFailure := false
	defer func() {
		if newFailure {
			c.host.TellUnconfirmed(ctx)
		}
	}()
	rows, err := st.HealthTellsPending(ctx, 32)
	if err != nil {
		c.host.Logf("health tell: pending: %v", err)
		return false
	}
	for _, r := range rows {
		if ctx.Err() != nil {
			return false
		}
		advance, failed := c.deliverHealthTell(ctx, st, r)
		newFailure = newFailure || failed
		if !advance {
			return false
		}
	}
	return len(rows) == 32
}

func healthTellOffline(err error) bool {
	return errors.Is(err, apierr.ErrOffline) || errors.Is(err, assistantwire.ErrNoDevice)
}

// deliverHealthTell reports whether later sentences may proceed and whether this row newly failed.
func (c *Component) deliverHealthTell(ctx context.Context, st healthTellStore, r db.HealthTell) (advance, newFailure bool) {
	if time.Since(r.CreatedAt) > 24*time.Hour {
		return c.healthTellResult(ctx, st, r, assistantwire.HealthTellFailed, assistantwire.SessionRef{}, "expired", false)
	}
	if r.Attempts >= 5 {
		return c.healthTellResult(ctx, st, r, assistantwire.HealthTellFailed, assistantwire.SessionRef{}, "attempts exhausted", false)
	}
	if r.Attempts > 0 && time.Since(r.UpdatedAt) < healthTellRetryInterval {
		return false, false
	}
	release, ongoing := c.lockMainChat(ctx)
	defer release()
	var ongoingRef assistantwire.SessionRef
	if ongoing && r.NewSessionID == "" {
		var err error
		ongoingRef, err = c.readMainChat(ctx)
		if err != nil {
			return false, false
		}
	}
	machine := c.host.MachineID(ctx)
	if ongoingRef.SessionID != "" {
		machine = ongoingRef.MachineID
	}
	if r.NewSessionID == "" && r.SessionID != "" {
		machine = r.MachineID
	}
	m, ok := c.host.Device(ctx, machine)
	if machine == "" || ((!ok || !m.Online) && ongoingRef.SessionID == "") {
		return false, false
	}
	day := r.CreatedAt.In(c.host.Location(ctx)).Format("2006-01-02")
	// Once reserved, always retry that start, even if its pointer was saved before the process stopped.
	if r.NewSessionID == "" {
		ref := assistantwire.SessionRef{MachineID: r.MachineID, SessionID: r.SessionID}
		if ref.SessionID == "" {
			candidate := ongoingRef
			if !ongoing {
				candidate, _ = c.TrainingChat(ctx, day)
			}
			if candidate.SessionID != "" {
				pinned, err := st.ReserveHealthTellTarget(ctx, r.ID, candidate.MachineID, candidate.SessionID)
				if err != nil {
					c.host.Logf("health tell %s: reserve target: %v", r.ID, err)
					return false, false
				}
				r = pinned
				ref = assistantwire.SessionRef{MachineID: r.MachineID, SessionID: r.SessionID}
			}
		}
		if ref.SessionID != "" {
			c.host.UserSpoke(ctx, ref)
			err := c.host.SendText(ctx, ref, r.Text, "health-tell:"+r.ID)
			if err == nil {
				return c.healthTellDelivered(ctx, st, r, ref)
			}
			if healthTellOffline(err) {
				return false, false
			}
			var refusal *rpc.Error
			deleted := errors.As(err, &refusal) && refusal.Code == "conversation_deleted" || ongoing && errors.Is(err, db.ErrConversationDeleted)
			if !schedule.TaskSourceDefinitelyUnsent(err, ref.SessionID) && !deleted {
				return c.healthTellAttempt(ctx, st, r, err, false)
			}
		}
	}
	// A pinned continuation may belong to a former assistant computer. Only a definite refusal reaches here.
	if current := c.host.MachineID(ctx); current != machine {
		machine = current
		m, ok = c.host.Device(ctx, machine)
		if machine == "" || !ok || !m.Online {
			return false, false
		}
	}
	sid, err := st.ReserveHealthTellSession(ctx, r.ID, newGuestSessionID())
	if err != nil {
		c.host.Logf("health tell %s: reserve: %v", r.ID, err)
		return false, false
	}
	sess, err := c.host.StartUserSignedIn(ctx, assistantwire.StartParams{Text: r.Text, Space: identity.SpaceHealth, MachineID: machine, NewSessionID: sid, Origin: conversationhistory.OriginUser})
	if err != nil {
		if healthTellOffline(err) {
			return false, false
		}
		claude := c.host.ClaudeHealthStart(ctx, machine)
		return c.healthTellAttempt(ctx, st, r, err, c.host.SendUnknown(err) && !claude)
	}
	ref := assistantwire.SessionRef{MachineID: sess.MachineID, SessionID: sess.SessionID}
	if ongoing {
		c.keepMainChat(context.WithoutCancel(ctx), ref, assistantwire.SessionRef{MachineID: r.MachineID, SessionID: r.SessionID})
	} else {
		c.KeepTrainingChat(ctx, day, ref, true)
	}
	return c.healthTellDelivered(ctx, st, r, ref)
}

func (c *Component) healthTellDelivered(ctx context.Context, st healthTellStore, r db.HealthTell, ref assistantwire.SessionRef) (advance, newFailure bool) {
	c.host.NoteReportTurn(ref.SessionID)
	return c.healthTellResult(ctx, st, r, assistantwire.HealthTellDelivered, ref, "", false)
}

func (c *Component) healthTellAttempt(ctx context.Context, st healthTellStore, r db.HealthTell, err error, unknownStart bool) (advance, newFailure bool) {
	status := assistantwire.HealthTellReceived
	if unknownStart || r.Attempts+1 >= 5 {
		status = assistantwire.HealthTellFailed
	}
	return c.healthTellResult(ctx, st, r, status, assistantwire.SessionRef{MachineID: r.MachineID, SessionID: r.SessionID}, err.Error(), true)
}

func (c *Component) healthTellResult(ctx context.Context, st healthTellStore, r db.HealthTell, status string, ref assistantwire.SessionRef, reason string, tried bool) (advance, newFailure bool) {
	changed, err := st.SetHealthTellResult(ctx, r.ID, status, ref.MachineID, ref.SessionID, reason, tried)
	if err != nil {
		c.host.Logf("health tell %s: record result: %v", r.ID, err)
		return false, false
	}
	if changed && status == assistantwire.HealthTellDelivered {
		c.host.Logf("health tell %s delivered after %s", r.ID, time.Since(r.CreatedAt))
	}
	return status != assistantwire.HealthTellReceived, changed && status == assistantwire.HealthTellFailed
}
