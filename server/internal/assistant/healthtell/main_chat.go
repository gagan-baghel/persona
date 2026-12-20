package healthtell

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistant/featurechannel/featurechanneladapt"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

const mainChatKey = "health.main_chat"

// keepMainChatTimeout bounds the persisted pointer read/write and the manual adoption wait. It is a variable so
// tests can shrink it deterministically.
var keepMainChatTimeout = 5 * time.Second

// mainChatEnabled says whether the ongoing Health conversation is on for this manager: the owner's choice, or else
// its feature channel (featurechannel), with the Health module running since this component is its.
func (c *Component) mainChatEnabled(ctx context.Context) bool {
	var stored struct {
		assistantwire.UILabs
		featurechanneladapt.Record
	}
	st := c.host.Store()
	if st == nil {
		return false
	}
	if _, err := st.Setting(ctx, settings.ProfileKey, &stored); err != nil {
		c.host.Logf("health: read ongoing conversation preference: %v", err)
		return false
	}
	return featurechanneladapt.FromSettings(stored.Channel(), stored.UILabs, stored.Record, featurechannel.ModuleHealth()).
		On(featurechannel.FeatureHealthMainChat())
}

// MainChat returns the logical conversation's public identity. The normal send path
// resolves that identity to the current segment at dispatch time.
func (c *Component) MainChat(ctx context.Context) assistantwire.SessionRef {
	if !c.mainChatEnabled(ctx) {
		return assistantwire.SessionRef{}
	}
	ref, _ := c.readMainChat(ctx)
	return ref
}

func (c *Component) readMainChat(ctx context.Context) (assistantwire.SessionRef, error) {
	var ref assistantwire.SessionRef
	if _, err := c.host.Store().Setting(ctx, mainChatKey, &ref); err != nil {
		c.host.Logf("health: read ongoing conversation: %v", err)
		return assistantwire.SessionRef{}, err
	}
	if ref.MachineID == "" || ref.SessionID == "" || !c.host.TrainingChatOpen(ctx, ref.MachineID, ref.SessionID, true) {
		return assistantwire.SessionRef{}, nil
	}
	return ref, nil
}

// ProjectMainChat keeps the selected chat visible even when it was opened on
// a different computer. The session row retains the public routing identity.
func (c *Component) ProjectMainChat(ctx context.Context, rows []proto.Session, session func(context.Context, string, string) (proto.Session, bool)) ([]proto.Session, string) {
	ref := c.MainChat(ctx)
	if ref.SessionID == "" {
		return rows, ""
	}
	if slices.ContainsFunc(rows, func(row proto.Session) bool { return row.SessionID == ref.SessionID }) {
		return rows, ref.SessionID
	}
	if row, ok := session(ctx, ref.MachineID, ref.SessionID); ok && !row.Archived && !row.IsDeleted() {
		return append(rows, row), ref.SessionID
	}
	return rows, ""
}

// lockMainChat serializes selection, delivery and adoption across automatic callers.
// A caller whose context ends while waiting gets a no-op release and on=false instead of blocking on the lock:
// the caller then abandons its own update (or falls back to its non-ongoing path). The token itself is still
// released by the holder exactly once, so mutual exclusion and ownership are unchanged.
func (c *Component) lockMainChat(ctx context.Context) (func(), bool) {
	if !c.mainChatEnabled(ctx) {
		return func() {}, false
	}
	select {
	case c.mainChatLock <- struct{}{}:
	case <-ctx.Done():
		return func() {}, false
	}
	if ctx.Err() != nil || !c.mainChatEnabled(ctx) {
		<-c.mainChatLock
		return func() {}, false
	}
	return func() { <-c.mainChatLock }, true
}

func (c *Component) keepMainChat(ctx context.Context, ref, replaced assistantwire.SessionRef) {
	if ref.MachineID == "" || ref.SessionID == "" || !c.mainChatEnabled(ctx) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, keepMainChatTimeout)
	defer cancel()
	if current, err := c.readMainChat(ctx); err != nil || (current.SessionID != "" && current != replaced) {
		return
	}
	if err := c.host.Store().PutSetting(ctx, mainChatKey, ref); err != nil {
		c.host.Logf("health: keep ongoing conversation: %v", err)
	}
}

// KeepManualMainChat adopts the first successful owner message while the setting
// is enabled. Empty starts and temporary chats leave the current selection alone.
func (c *Component) KeepManualMainChat(ctx context.Context, p assistantwire.StartParams, sess proto.Session) {
	if p.Space != identity.SpaceHealth || (strings.TrimSpace(p.Text) == "" && len(p.Images) == 0) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keepMainChatTimeout)
	defer cancel()
	release, on := c.lockMainChat(ctx)
	defer release()
	if on {
		c.keepMainChat(ctx, assistantwire.SessionRef{MachineID: sess.MachineID, SessionID: sess.SessionID}, assistantwire.SessionRef{})
	}
}

// RouteWorkout chooses the ongoing conversation for every workout report when
// enabled, and the report day's training chat when the strength prompt supplied a day.
func (c *Component) RouteWorkout(ctx context.Context, task schedule.Task, day string) (schedule.Task, schedule.WorkoutRouting, error) {
	if !task.HealthWorkoutReport() {
		return task, schedule.WorkoutRouting{}, nil
	}
	release, on := c.lockMainChat(ctx)
	if on {
		ref, err := c.readMainChat(ctx)
		if err != nil {
			release()
			return task, schedule.WorkoutRouting{}, err
		}
		task.MachineID, task.SessionID = ref.MachineID, ref.SessionID
		task.RunMachineID, task.RunSessionID, task.RunLauncher = "", "", ""
		return task, schedule.OngoingWorkoutRouting(release, func(next assistantwire.SessionRef, replace bool) {
			if !replace {
				ref = assistantwire.SessionRef{}
			}
			c.keepMainChat(context.WithoutCancel(ctx), next, ref)
		}), nil
	}
	if day == "" {
		return task, schedule.WorkoutRouting{}, nil
	}
	if ref, ok := c.TrainingChat(ctx, day); ok {
		task.MachineID, task.SessionID = ref.MachineID, ref.SessionID
	}
	return task, schedule.DailyWorkoutRouting(func(ref assistantwire.SessionRef, replace bool) {
		c.KeepTrainingChat(ctx, day, ref, replace)
	}), nil
}
