package hub

import (
	"context"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/changelogwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const changelogAutoPopupKey = "hub.changelog_auto_popup"

func (h *Hub) changelogAutoPopup(ctx context.Context) (bool, error) {
	if h.store == nil {
		return false, errors.New("hub settings unavailable")
	}
	var enabled bool
	found, err := h.store.Setting(ctx, changelogAutoPopupKey, &enabled)
	return err == nil && (!found || enabled), err
}

func (h *Hub) changelogSettings(w http.ResponseWriter, r *http.Request) {
	if !changelogAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPut {
		enabled, err := h.changelogAutoPopup(r.Context())
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			return
		}
		writeJSON(w, changelogwire.Preference{AutoPopupEnabled: enabled})
		return
	}
	var body struct {
		AutoPopupEnabled *bool `json:"auto_popup_enabled"`
	}
	if err := decodeJSONBody(w, r, &body, 4<<10); err != nil || body.AutoPopupEnabled == nil {
		writeBodyErr(w, err, i18n.Err("http-status.bad_request"))
		return
	}
	if h.store == nil || h.store.PutSetting(r.Context(), changelogAutoPopupKey, *body.AutoPopupEnabled) != nil {
		writeErr(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
		return
	}
	writeJSON(w, changelogwire.Preference{AutoPopupEnabled: *body.AutoPopupEnabled})
}

type changelogSetting struct {
	key, description, path string
	action                 changelogwire.Action
	readLocal              func(*Hub, context.Context) (bool, error)
}

// Every entry pairs an existing Settings v2 location with a server-owned key. Only reviewed Hub boolean
// preferences with no external side effects have a direct toggle. Keep new entries on the Settings page by default.
var changelogSettingsCatalog = []changelogSetting{
	{readSettingsKey, "Leave conversations unread until you mark them as read", "/settings/hub#read-group", changelogwire.Toggle, (*Hub).manualRead},
	{changelogAutoPopupKey, "Automatically show what's new after a Hub upgrade", "/settings/hub#hub-version", changelogwire.Toggle, (*Hub).changelogAutoPopup},
	{assistantwire.OrchestrationPolicySettingKey, "Choose how independently the assistant can orchestrate work", "/settings/automation#orchestration-policy", changelogwire.OpenSettings, nil},
	{assistantwire.AgentCommunicationSettingKey, "Allow owner-confirmed grants for agents to communicate", "/settings/safety#outbound-messages", changelogwire.OpenSettings, nil},
	{assistantwire.StandingAuthSettingKey, "Review grants for computers, directories and outward messages", "/settings/safety#standing-authorizations", changelogwire.OpenSettings, nil},
}

func (h *Hub) changelogCatalog(ctx context.Context) []assistantwire.ChangelogSummarySetting {
	items := make([]assistantwire.ChangelogSummarySetting, 0, len(changelogSettingsCatalog))
	for _, setting := range changelogSettingsCatalog {
		item := assistantwire.ChangelogSummarySetting{Key: setting.key, Description: setting.description, SettingsPath: setting.path}
		if setting.readLocal != nil && h.store != nil {
			if enabled, err := setting.readLocal(h, ctx); err == nil {
				item.Enabled = changelogwire.SettingStateFor(enabled)
			}
		}
		items = append(items, item)
	}
	return items
}

func (h *Hub) changelogSettingAction(ctx context.Context, key string, popup changelogwire.SettingState) *changelogwire.TryIt {
	for _, setting := range changelogSettingsCatalog {
		if setting.key != key {
			continue
		}
		out := &changelogwire.TryIt{Action: setting.action, SettingKey: setting.key, SettingsPath: setting.path}
		switch setting.action {
		case changelogwire.OpenSettings:
			return out
		case changelogwire.Toggle:
			if key == changelogAutoPopupKey {
				if popup == changelogwire.SettingStateUnset {
					return nil
				}
				out.Enabled = popup
				return out
			}
			if setting.readLocal != nil && h.store != nil {
				if enabled, err := setting.readLocal(h, ctx); err == nil {
					out.Enabled = changelogwire.SettingStateFor(enabled)
					return out
				}
			}
		}
		return nil
	}
	return nil
}
