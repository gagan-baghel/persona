package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/larksyncwire"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

// SourceSyncIncidents reads durable health without calling provider APIs or
// using account names, subscription labels, or provider error messages.
func (h *Manager) SourceSyncIncidents(ctx context.Context) ([]connectorwire.SyncIncident, error) {
	select {
	case <-h.started:
	default:
		return nil, errors.New("source sync state is starting")
	}
	var out []connectorwire.SyncIncident
	var readErr error
	if h.mail != nil && h.connectors.Enabled("mail") {
		var state mailSyncState
		if h.store != nil {
			_, readErr = h.store.Setting(ctx, mailSyncHealthKey, &state)
		}
		if readErr == nil {
			out = h.mailIncidents(state)
		}
	}
	if c := h.connectors.Get(larksyncwire.ConnectorID); c != nil && h.sourceArchiveEnabled(c.ID()) {
		if local, ok := c.(localSourceSync); ok {
			incidents, err := local.SourceSyncIncidents(ctx)
			if err != nil {
				readErr = errors.Join(readErr, err)
			}
			out = append(out, incidents...)
		}
	}
	if subs := h.subsLive.Load(); subs != nil {
		list, _, err := subs.List(ctx, subscriptions.Filter{})
		if err != nil {
			readErr = errors.Join(readErr, err)
		}
		for _, sub := range list {
			if incident, ok := h.subscriptionIncident(sub, h.sourceHealthTime()); ok {
				out = append(out, incident)
			}
		}
	}
	return out, readErr
}

type localSourceSync interface {
	SourceSyncIncidents(context.Context) ([]connectorwire.SyncIncident, error)
	QueueSourceSyncNotices(context.Context, time.Time, func(connectorwire.SyncNotice) assistantwire.Notification) error
}

func (h *Manager) sourceArchiveEnabled(id string) bool {
	return h.connectors.Enabled(id) && h.connectors.Feeds(id, connector.FeedArchive) && !h.kbOff() && !h.kbReadOnly() && !h.inboxVisibilityBlocksSource(id)
}

func (h *Manager) mailIncidents(state mailSyncState) []connectorwire.SyncIncident {
	inbox := h.connectors.Feeds("mail", connector.FeedInbox)
	archive := h.connectors.Feeds("mail", connector.FeedArchive)
	var out []connectorwire.SyncIncident
	for _, record := range h.projectMailSync(state.Stages, h.connectors.Enabled("mail"), &inbox, &archive) {
		entry := false
		var since time.Time
		switch record.Stage {
		case connectorwire.SyncInboxAccounts:
			entry, since = true, record.FailureSince
		case connectorwire.SyncInboxAccount:
			var observed bool
			since, observed = state.InboxBlockedSince[record.Subject]
			entry = !since.IsZero() || !observed && record.State == connectorwire.SyncReconnect
		case connectorwire.SyncArchiveAccounts, connectorwire.SyncArchiveAccount:
		default:
			continue // stage outcomes roll up into the account outcome
		}
		out = append(out, connectorwire.SyncIncident{Source: "mail", Category: connectorwire.SyncCategoryMail, Health: record, BlocksInbox: entry, InboxSince: since,
			OutageSince: state.Outages[record.Subject]})
	}
	return out
}

func (h *Manager) subscriptionIncident(sub subscriptions.Subscription, at time.Time) (connectorwire.SyncIncident, bool) {
	_, migrated := subscriptions.MigratedFrom(sub)
	inbox := (sub.ToInbox || migrated) && (!migrated || h.connectors.Feeds(sub.Connector, connector.FeedInbox))
	archive := sub.ToKB && !h.kbOff() && !h.kbReadOnly()
	if subscriptions.IsPush(sub) || h.connectors.Get(sub.Connector) == nil || !h.connectors.Enabled(sub.Connector) || !h.inboxVisibilitySubscriptionAllowed(sub.ID, sub.Connector) || !inbox && !archive {
		return connectorwire.SyncIncident{}, false
	}
	health := sub.SyncHealthAt(at)
	if health == nil {
		return connectorwire.SyncIncident{}, false
	}
	return connectorwire.SyncIncident{Source: sub.ID, Category: connectorwire.SyncCategorySubscription, Health: *health, BlocksInbox: inbox && migrated, InboxSince: health.FailureSince}, true
}

// QueueSourceSyncNotices reserves each source's notices on the same row that
// owns its health. Each edit rechecks the current state under the write lock.
func (h *Manager) QueueSourceSyncNotices(ctx context.Context, at time.Time, build func(connectorwire.SyncNotice) assistantwire.Notification) error {
	select {
	case <-h.started:
	default:
		return nil
	}
	store, ok := h.store.(sourceSyncNoticeStore)
	if !ok {
		return nil
	}
	if h.mail != nil && h.connectors.Enabled("mail") {
		if err := store.UpdateSettingWithPushes(ctx, mailSyncHealthKey, at, func(raw json.RawMessage) (json.RawMessage, []assistantwire.Notification, error) {
			var state mailSyncState
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &state); err != nil {
					return nil, nil, err
				}
			}
			incidents := h.mailIncidents(state)
			issued := connectorwire.SyncNotices(incidents, at, true)
			if len(issued) == 0 {
				return nil, nil, nil
			}
			for _, incident := range incidents {
				record := incident.Health
				// A disabled projection has no timestamps. Keep its durable history.
				if record.State != connectorwire.SyncDisabled {
					state.Stages[record.Stage][record.Subject] = record
				}
			}
			next, err := json.Marshal(state)
			return next, renderSourceSyncNotices(issued, build), err
		}); err != nil {
			return err
		}
	}
	if c := h.connectors.Get(larksyncwire.ConnectorID); c != nil && h.sourceArchiveEnabled(c.ID()) {
		if local, ok := c.(localSourceSync); ok {
			if err := local.QueueSourceSyncNotices(ctx, at, build); err != nil {
				return err
			}
		}
	}
	if subs := h.subsLive.Load(); subs != nil {
		list, _, err := subs.List(ctx, subscriptions.Filter{})
		if err != nil {
			return err
		}
		for _, sub := range list {
			incident, ok := h.subscriptionIncident(sub, at)
			if !ok || len(connectorwire.SyncNotices([]connectorwire.SyncIncident{incident}, at, true)) == 0 {
				continue
			}
			project := func(current subscriptions.Subscription) (connectorwire.SyncIncident, bool) {
				return h.subscriptionIncident(current, at)
			}
			if err := subs.QueueSyncNotices(ctx, sub.ID, at, project, build); err != nil {
				return err
			}
		}
	}
	return nil
}

type sourceSyncNoticeStore interface {
	UpdateSettingWithPushes(context.Context, string, time.Time, func(json.RawMessage) (json.RawMessage, []assistantwire.Notification, error)) error
}

func renderSourceSyncNotices(notices []connectorwire.SyncNotice, build func(connectorwire.SyncNotice) assistantwire.Notification) []assistantwire.Notification {
	out := make([]assistantwire.Notification, 0, len(notices))
	for _, n := range notices {
		out = append(out, build(n))
	}
	return out
}
