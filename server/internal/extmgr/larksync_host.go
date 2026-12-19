package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botport"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// The extension manager's side of the Lark user sync (internal/modules/lark/larksync, #13404): a thin Host adapter
// and lazy lookup of the module's service behind botport. With the lark module left out or switched off, larkSync
// returns nil, no routes or connector are registered, and the scheduler loop does nothing.

var _ larksyncwire.Store = (*db.DB)(nil)

type larkSyncHost struct{ h *Manager }

func (a larkSyncHost) HasSettings() bool { return a.h.store != nil }

func (a larkSyncHost) Setting(ctx context.Context, key string, out any) (bool, error) {
	return a.h.store.Setting(ctx, key, out)
}

func (a larkSyncHost) PutSetting(ctx context.Context, key string, v any) error {
	return a.h.store.PutSetting(ctx, key, v)
}

func (a larkSyncHost) SyncStore() larksyncwire.Store {
	st, _ := a.h.store.(larksyncwire.Store)
	return st
}

func (a larkSyncHost) SealSecret(plain string) (string, error) { return a.h.sealKey(plain) }

func (a larkSyncHost) OpenSecret(sealed string) (string, error) { return a.h.openKey(sealed) }

func (a larkSyncHost) PrimaryApp(ctx context.Context) (appID, secret, domain string) {
	return a.h.botAppCredentials(ctx)
}

func (a larkSyncHost) PrimaryTokens(ctx context.Context) larksyncwire.TokenSource {
	return a.h.botAppTokens(ctx)
}

func (a larkSyncHost) Registrar() botport.SyncRegistrar {
	r := a.h.registrar()
	if r == nil {
		return nil
	}
	return r
}

func (a larkSyncHost) RegisteredDomain(region string) string { return a.h.registeredDomain(region) }

func (a larkSyncHost) CanWrite(r *http.Request) bool {
	p := principalOf(r.Context())
	return p.Role == roleFull && p.Extension == ""
}

func (a larkSyncHost) RunContext() context.Context { return a.h.ctx }

func (a larkSyncHost) Logf(format string, args ...any) { a.h.logf(format, args...) }

func (a larkSyncHost) BotLang(ctx context.Context) i18n.Lang { return a.h.botLang(ctx) }

func (a larkSyncHost) UserLang() i18n.Lang { return a.h.userLang() }

func (a larkSyncHost) Audit(ctx context.Context, action string, detail map[string]any) {
	a.h.auditBot(ctx, botRecord{action: action, detail: detail})
}

func (a larkSyncHost) KBKick(connectorID string, scope connectorwire.Scope) {
	a.h.kbKick(connectorID, scope)
}

func (a *larkSyncHost) EmitLarkMessages(binding string, msgs []larksyncwire.Message) {
	if a == nil || a.h == nil {
		return
	}
	a.h.emitLarkMessages(binding, msgs)
}

func (a larkSyncHost) PushLocalized(build func(i18n.Lang) map[string]any, collapseID string) {
	a.h.pushLocalized(build, collapseID)
}

func (a larkSyncHost) IsMember() bool { return a.h.isMember() }

// larkSync returns this manager's Lark user sync service, or nil when the lark module is absent or switched off.
func (h *Manager) larkSync() botport.SyncService {
	if !botport.Available(h.modules()) {
		return nil
	}
	h.bots.syncMu.Lock()
	defer h.bots.syncMu.Unlock()
	if h.bots.sync == nil {
		h.bots.sync = botport.NewSyncService(&larkSyncHost{h})
	}
	return h.bots.sync
}

func (h *Manager) larkSyncRoutes(api *http.ServeMux) {
	if svc := h.larkSync(); svc != nil {
		svc.Routes(api)
	}
}

func (h *Manager) larkSyncConnector() connectorwire.Connector {
	if svc := h.larkSync(); svc != nil {
		return svc.Connector()
	}
	return nil
}

func (h *Manager) larkSyncLoop(ctx context.Context) {
	if svc := h.larkSync(); svc != nil {
		svc.Loop(ctx)
	}
}

func (h *Manager) larkSyncPrimaryTier(ctx context.Context) string {
	if svc := h.larkSync(); svc != nil {
		return svc.PrimaryTier(ctx)
	}
	return larksyncwire.TierDocs
}

func (a larkSyncHost) UpdateSettingWithPushes(ctx context.Context, key string, at time.Time, edit func(json.RawMessage) (json.RawMessage, []assistantwire.Notification, error)) error {
	if store, ok := a.h.store.(sourceSyncNoticeStore); ok {
		return store.UpdateSettingWithPushes(ctx, key, at, edit)
	}
	return nil
}

// BodylessKBItems reads link-only document and meeting stubs recorded in the knowledge base by other connectors so
// Lark sync (including docs_standard bindings) can backfill their content through links_queue. Returns nil without
// failing the sync run when the knowledge base is disabled or offline.
func (a larkSyncHost) BodylessKBItems(ctx context.Context, excludeSource string, limit int) ([]kbwire.Item, error) {
	if a.h == nil || a.h.kbOff() {
		return nil, nil
	}
	var res assistantwire.KBBodylessItemsResult
	err := a.h.kbAsk(ctx, assistantwire.MethodKBBodylessItems, assistantwire.KBBodylessItemsParams{
		Kinds:         []assistantwire.KBEntityKind{"docs", "meetings"},
		ExcludeSource: excludeSource,
		Limit:         limit,
	}, &res)
	if err != nil {
		if kbOffline(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]kbwire.Item, 0, len(res.Items))
	for _, row := range res.Items {
		var at time.Time
		if row.At != "" {
			at, _ = time.Parse(time.RFC3339, row.At)
		}
		out = append(out, kbwire.Item{
			Kind:   row.Kind.String(),
			ID:     row.ID.String(),
			Source: row.Source,
			URL:    row.URL,
			At:     at,
		})
	}
	return out, nil
}
