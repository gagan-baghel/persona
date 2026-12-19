package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// Keep the existing settings format so an older manager can restore the choices.
const connectorSettingsKey = "connectors"

type connectorSettings struct {
	Switch  map[string]bool            `json:"switch,omitempty"`
	Options map[string]json.RawMessage `json:"options,omitempty"`
	Archive map[string]bool            `json:"archive,omitempty"`
	Inbox   map[string]bool            `json:"inbox,omitempty"`
}

func (cs *connectorSettings) feeds(f connector.Feed) *map[string]bool {
	if f == connector.FeedInbox {
		return &cs.Inbox
	}
	return &cs.Archive
}

// connectorPatch names only the preferences supplied by the caller. Options
// retains its existing contract as the connector's own options document.
type connectorPatch struct {
	Enabled  *bool           `json:"enabled"`
	Archive  *bool           `json:"archive"`
	Inbox    *bool           `json:"inbox"`
	Options  json.RawMessage `json:"options"`
	RepoMute *repoMuteChange `json:"repo_mute"`
	// Internal single-option writers derive their value under the same
	// publication lock as a whole options save.
	editOptions  func(json.RawMessage) (json.RawMessage, error)
	migrateMutes bool // move the connector's saved repositories to Inbox at startup
}

func (p connectorPatch) hasOptions() bool {
	return p.Options != nil || p.editOptions != nil || p.migrateMutes
}

func (p connectorPatch) fields() map[string]json.RawMessage {
	fields := make(map[string]json.RawMessage)
	for field, value := range map[string]*bool{"switch": p.Enabled, "archive": p.Archive, "inbox": p.Inbox} {
		if value != nil {
			fields[field], _ = json.Marshal(*value)
		}
	}
	if p.Options != nil {
		fields["options"] = p.Options
	}
	return fields
}

// The lock orders local publication with other changes and connector replacement.
// The storage transaction independently arbitrates all writes to the shared row.
type connectorChange struct {
	mu                sync.Mutex
	restart           sync.Mutex
	cleanup           *connectorCleanup
	preferencesUnread bool
	// registering is held while an extension's connector is added: registered off until its saved switches apply.
	// The program that starts with it reads whether the connector is on (connectorOnForProgram) only outside it.
	registering sync.Mutex
}

// connectorOnForProgram says whether connector id is on, for the initialize of the extension program that owns it. It
// waits out a registration in progress (addExtensionConnector), whose transient off state is not the user's switch:
// without that, a restart for a connector just switched on could list it as off to the program it starts. For the
// Messages package it reports the owner's stored generic switch (connectorSwitchShown), not the derived effective
// registry switch that the Hand-to-Persona/visibility/readiness hold can force off while the owner's choice stays on.
func (h *Manager) connectorOnForProgram(id string) bool {
	ch := h.connectorChange(id)
	ch.registering.Lock()
	defer ch.registering.Unlock()
	return h.connectorSwitchShown(id)
}

// The Messages hold pauses processing without changing the owner's saved switch.
func (h *Manager) connectorSwitchShown(id string) bool {
	if id == imessagewire.ID {
		if rec := h.imessageSwitch.Load(); rec != nil && rec.hostOff {
			return rec.known && rec.generic && !rec.unread
		}
	}
	return h.connectors.Enabled(id)
}

func (h *Manager) connectorChange(id string) *connectorChange {
	ch, _ := h.connectorChanges.LoadOrStore(id, &connectorChange{})
	return ch.(*connectorChange)
}

// Unread preferences keep a connector stopped until its saved switches can be recovered. The Messages switch is
// derived through the single regime equation in imessageSwitchLocked (readiness is an input, so a pre-bridge
// package with a nil bridge stays off); every restore path — startup, retry, commit re-restore, registration and
// restoreOwnConnector — goes through this same function, so a transient read failure during registration is retained
// as unread transition state and retried by retryConnectorPreferences rather than releasing the package early.
func (h *Manager) restoreConnectorPreferences(c connector.Connector, cs connectorSettings, readErr error, ch *connectorChange) {
	ch.preferencesUnread = readErr != nil
	if readErr != nil {
		h.connectors.StartOff(c.ID())
		h.connectorSettingsPending.Store(true)
		if c.ID() == imessagewire.ID {
			h.imessageSwitchLocked(c, false, true)
		}
		return
	}
	h.restoreSwitchesOf(c, cs)
}

func (h *Manager) retryConnectorPreferences(ctx context.Context) {
	if !h.connectorSettingsPending.Swap(false) {
		return
	}
	type waitingConnector struct {
		connector.Connector
		change *connectorChange
	}
	var waiting []waitingConnector
	for _, listed := range h.connectors.All() {
		ch := h.connectorChange(listed.ID())
		if !ch.mu.TryLock() {
			h.connectorSettingsPending.Store(true)
			continue
		}
		if c := h.connectors.Get(listed.ID()); c != nil && ch.preferencesUnread {
			waiting = append(waiting, waitingConnector{Connector: c, change: ch})
			continue
		}
		ch.mu.Unlock()
	}
	if len(waiting) > 0 {
		cs, err := h.readConnectorSettings(ctx)
		for _, c := range waiting {
			h.restoreConnectorPreferences(c.Connector, cs, err, c.change)
			c.change.mu.Unlock()
		}
	}
}

// patchConnectorPreferences edits only id's named fields. A nil value removes
// the field for id. Other connectors and unfamiliar settings survive unchanged.
func (h *Manager) patchConnectorPreferences(ctx context.Context, id string, fields map[string]json.RawMessage) (connectorSettings, error) {
	edit := func(raw json.RawMessage) (json.RawMessage, error) {
		var groups map[string]json.RawMessage
		if raw != nil {
			if err := json.Unmarshal(raw, &groups); err != nil {
				return nil, err
			}
		}
		if groups == nil {
			groups = make(map[string]json.RawMessage)
		}
		changed := false
		for field, value := range fields {
			var entries map[string]json.RawMessage
			if current := groups[field]; current != nil {
				if err := json.Unmarshal(current, &entries); err != nil {
					return nil, err
				}
			}
			if value == nil {
				if _, exists := entries[id]; !exists {
					continue
				}
				delete(entries, id)
			} else {
				if entries == nil {
					entries = make(map[string]json.RawMessage)
				}
				entries[id] = value
			}
			changed = true
			if len(entries) == 0 {
				delete(groups, field)
			} else {
				next, err := json.Marshal(entries)
				if err != nil {
					return nil, err
				}
				groups[field] = next
			}
		}
		if !changed {
			return nil, nil
		}
		next, err := json.Marshal(groups)
		if err != nil {
			return nil, err
		}
		var checked connectorSettings
		return next, json.Unmarshal(next, &checked)
	}
	var raw json.RawMessage
	var err error
	if h.store == nil {
		raw, err = edit(nil)
	} else {
		store, ok := h.store.(connectorSettingsStore)
		if !ok {
			return connectorSettings{}, i18n.Err("hub-connectors.settings_unavailable")
		}
		raw, err = store.UpdateSetting(ctx, connectorSettingsKey, edit)
	}
	var committed connectorSettings
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, &committed)
	}
	return committed, err
}

var errConnectorCleanupRunning = i18n.Err("hub-connectors.cleanup_in_progress")

type invalidConnectorPreference struct{ error }

func writeConnectorChangeErr(w http.ResponseWriter, invalidStatus int, err error) {
	var invalid invalidConnectorPreference
	switch {
	case errors.Is(err, errConnectorCleanupRunning):
		writeErrCode(w, http.StatusConflict, "cleanup_in_progress", err)
	case errors.As(err, &invalid):
		writeErr(w, invalidStatus, invalid.error)
	default:
		writeErr(w, http.StatusInternalServerError, err)
	}
}

func (h *Manager) setConnectorEnabled(ctx context.Context, id string, on bool) error {
	return h.changeConnectorSettings(ctx, id, connectorPatch{Enabled: &on})
}

func (h *Manager) setConnectorFeed(ctx context.Context, id string, feed connector.Feed, on bool) error {
	switch feed {
	case connector.FeedArchive:
		return h.changeConnectorSettings(ctx, id, connectorPatch{Archive: &on})
	case connector.FeedInbox:
		return h.changeConnectorSettings(ctx, id, connectorPatch{Inbox: &on})
	default:
		return fmt.Errorf("no feed %q", feed)
	}
}

func (h *Manager) setConnectorOptions(ctx context.Context, id string, raw json.RawMessage) error {
	return h.changeConnectorSettings(ctx, id, connectorPatch{Options: raw})
}

func (h *Manager) changeConnectorSettings(ctx context.Context, id string, patch connectorPatch) error {
	if bytes.Equal(patch.Options, []byte("null")) {
		patch.Options = nil
	}
	if patch.RepoMute != nil {
		if id != "github" || patch.RepoMute.Muted == nil || len(patch.fields()) != 0 {
			return invalidConnectorPreference{i18n.Err("configuration.bad_request")}
		}
		return h.changeGitHubMute(ctx, patch.RepoMute.Repo, *patch.RepoMute.Muted)
	}
	if patch.Enabled == nil && patch.Archive == nil && patch.Inbox == nil && !patch.hasOptions() {
		return nil
	}
	ch := h.connectorChange(id)
	enabledChanged, err := h.commitConnectorPreferences(ctx, id, patch, ch)
	// A legacy Inbox write can fail after a switch was committed.
	if err != nil && !enabledChanged {
		return err
	}
	if enabledChanged {
		// Restart outside the publication lock: registration also takes it and
		// reads the committed preferences. Concurrent restarts use the latest switch.
		ch.restart.Lock()
		h.extensions.connectorSwitched(ctx, id, h.connectors.Enabled(id))
		ch.restart.Unlock()
	}
	// The wechat connector's switch and a connector that backs a host module's connectors/<id> contribution
	// (imessage -> module.imessage) change the report the hub holds, so push it now. The registry/provider
	// enable path reports itself through OnChange; the connector-switch path only restarts the connector.
	if patch.Enabled != nil && (id == "wechat" || moduleConnectorSwitch(id)) {
		h.sendReport()
	}
	return err
}

func (h *Manager) commitConnectorPreferences(ctx context.Context, id string, patch connectorPatch, ch *connectorChange) (bool, error) {
	if id == "larkcli" {
		if h.larkCLIRecovery.preferencesUnread.Load() {
			h.requestLarkCLIRecovery(ctx)
			return false, errBotSettingsUnread
		}
		h.larkCLIRefreshMu.Lock()
		defer h.larkCLIRefreshMu.Unlock()
		if h.larkCLIRecovery.preferencesUnread.Load() {
			return false, errBotSettingsUnread
		}
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.cleanup.blocks(patch) {
		return false, errConnectorCleanupRunning
	}
	c := h.connectors.Get(id)
	if c == nil {
		return false, invalidConnectorPreference{fmt.Errorf("no connector %q", id)}
	}
	if ch.preferencesUnread {
		cs, err := h.readConnectorSettings(ctx)
		if err != nil {
			return false, err
		}
		h.restoreConnectorPreferences(c, cs, nil, ch)
	}
	if patch.Enabled != nil {
		if err := connector.CheckSwitch(c); err != nil {
			return false, invalidConnectorPreference{err}
		}
	}
	feeds := []struct {
		feed  connector.Feed
		value *bool
		was   bool
	}{{feed: connector.FeedArchive, value: patch.Archive}, {feed: connector.FeedInbox, value: patch.Inbox}}
	for _, f := range feeds {
		if f.value != nil {
			if err := connector.CheckFeed(c, f.feed); err != nil {
				return false, invalidConnectorPreference{err}
			}
		}
	}
	if ch.cleanup != nil && h.store == nil {
		return false, errNoDatabase
	}

	var publishOptions func()
	var rollbackOptions func() error
	var before json.RawMessage
	var mutedRepos []string
	if patch.hasOptions() {
		o, ok := connector.As[connector.Options](c)
		if !ok {
			return false, invalidConnectorPreference{fmt.Errorf("%s has no settings", id)}
		}
		before = bytes.Clone(h.optionsOf(id))
		var err error
		if patch.editOptions != nil {
			patch.Options, err = patch.editOptions(before)
			if err == nil && patch.Options == nil {
				return false, nil
			}
		} else if id == "github" {
			if patch.migrateMutes {
				patch.Options = before
			}
			patch.Options, mutedRepos, err = splitGitHubMutes(patch.Options, before)
			if err == nil && patch.migrateMutes && len(mutedRepos) == 0 {
				return false, nil
			}
		}
		if err != nil {
			return false, invalidConnectorPreference{err}
		}
		switch preparer := o.(type) {
		case *proc.Conn:
			raw, publish, discard, err := preparer.StageOptions(patch.Options)
			if err != nil {
				return false, invalidConnectorPreference{err}
			}
			patch.Options, publishOptions, rollbackOptions = raw, publish, discard
		case interface {
			PrepareOptions(json.RawMessage) (json.RawMessage, func(), error)
		}:
			raw, publish, err := preparer.PrepareOptions(patch.Options)
			if err != nil {
				return false, invalidConnectorPreference{err}
			}
			patch.Options, publishOptions = raw, publish
		default:
			// A connector with only the original Options interface validates
			// through SetOptions. Restore its prior value on a failed write.
			if err := o.SetOptions(patch.Options); err != nil {
				return false, invalidConnectorPreference{err}
			}
			patch.Options = o.Options()
			rollbackOptions = func() error { return o.SetOptions(before) }
		}
	}
	saved, err := h.patchConnectorPreferences(ctx, id, patch.fields())
	// Inbox may file messages as soon as it receives a mute. Wait for the
	// connector commit, including when importing a pre-migration list.
	var muteErr error
	if err == nil && mutedRepos != nil {
		muteErr = h.setGitHubMutes(ctx, mutedRepos, patch.migrateMutes)
		if muteErr != nil && patch.migrateMutes {
			// Inbox may have used the entire migration deadline. Restore the
			// source with a fresh deadline so the next connection can retry.
			restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_, restoreErr := h.patchConnectorPreferences(restoreCtx, id, map[string]json.RawMessage{"options": before})
			cancel()
			err = errors.Join(muteErr, restoreErr)
		}
	}
	if err != nil {
		if rollbackOptions != nil {
			err = errors.Join(err, rollbackOptions())
		}
		return false, err
	}

	if publishOptions != nil {
		publishOptions()
	}
	if patch.Options != nil {
		if !patch.migrateMutes && !bytes.Equal(before, h.optionsOf(id)) {
			h.auditConnector(ctx, id, auditConnectorOptions, nil)
		}
		h.kickInbox()
	}
	enabledChanged := false
	// Drain admitted posts before publishing the switches that stop them.
	batchesChange := patch.Enabled != nil || patch.Archive != nil || patch.Inbox != nil
	if batchesChange {
		h.kbPostsMu.Lock()
	}
	for i := range feeds {
		f := &feeds[i]
		if f.value == nil {
			continue
		}
		on := (*saved.feeds(f.feed))[id]
		f.was = h.connectors.Feeds(id, f.feed)
		if err := h.connectors.SetFeed(id, f.feed, on); err != nil {
			h.kbPostsMu.Unlock()
			return false, err
		}
	}
	if patch.Enabled != nil {
		// The persisted generic switch is the owner's Settings › Connectors choice G. For id imessage the effective
		// registry switch E is derived through the single regime equation (which can stay off while the package is
		// held by Hand to Persona/visibility/readiness); the stored value is saved as the user chose it, so
		// releasing the hold restores G without another user action. The restart trigger compares the OWNER's
		// switch S (connectorSwitchShown), not the effective registry state: a G change made while the package is
		// held still restarts the owning extension so its initialize's active.connectors matches the choice
		// (Round-3 generic-switch finding). For every other id S is the registry switch and this equals the base
		// Enabled comparison.
		on := saved.Switch[id]
		shownBefore := h.connectorSwitchShown(id)
		if id == imessagewire.ID {
			on = h.imessageSwitchLocked(c, on, false)
		}
		if err := h.connectors.SetEnabled(id, on); err != nil {
			h.kbPostsMu.Unlock()
			return false, err
		}
		enabledChanged = shownBefore != h.connectorSwitchShown(id)
	}
	if batchesChange {
		h.kbPostsMu.Unlock()
	}
	for _, f := range feeds {
		if f.value == nil {
			continue
		}
		on := (*saved.feeds(f.feed))[id]
		if f.was != on {
			h.auditConnector(ctx, id, auditConnectorFeed, map[string]any{"feed": f.feed, "on": on})
		}
		if on && f.feed == connector.FeedInbox {
			if c.Manifest().InboxSwitch {
				h.inbox.owed.Store(true)
			}
			h.kickInbox()
		} else if on {
			h.kbKick(id, connector.ScopeChats)
		}
	}
	if enabledChanged {
		h.auditConnector(ctx, id, auditConnectorEnabled, map[string]any{"enabled": saved.Switch[id]})
	}
	if muteErr != nil {
		return enabledChanged, invalidConnectorPreference{muteErr}
	}
	return enabledChanged, nil
}
