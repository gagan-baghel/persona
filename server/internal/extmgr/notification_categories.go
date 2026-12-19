package extmgr

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Notification categories (#13402): the owner-facing list of the alert kinds every enabled extension declares with
// contributes.notification_categories[], with the localized title and the current contribution switch. The same
// rows go to the hub in extensions.report (notify_categories / notify_categories_declared), so the hub can resolve
// POST /api/v1/notify's category against the manager's list and mute a switched-off one (the hub enforcement is a
// later slice). The mute itself is the existing per-contribution switch PUT
// /api/v1/extensions/{id}/-/contributions/notification_categories/{cid}: it is stored on the server, applies on
// every device and restarts the extension like any contribution switch.

// notificationCategoriesPoint is the manifest contribution point whose items are alert categories.
const notificationCategoriesPoint = "notification_categories"

// notificationCategoryRoutes registers the category list route on the manager's API mux. The pattern is a literal
// so the hub's route-scope scan (internal/hub/route_scopes_test.go) reads it; it is in extwire.KeptRoutes so the hub
// serves the last answer while the manager is away, and its scope is "-" (full credentials only), so an extension
// token is refused with 403.
func (h *Manager) notificationCategoryRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/extensions/-/notification-categories", h.notificationCategories)
}

// notificationCategories answers GET /api/v1/extensions/-/notification-categories with every category of every
// enabled extension, titles and extension names localized for the request language. The list is never nil on the
// wire: with no categories, no extensions or extensions not started it answers {"categories": []}.
func (h *Manager) notificationCategories(w http.ResponseWriter, r *http.Request) {
	list := h.alertCategories(r.Context(), h.requestLang(r))
	writeJSON(w, extwire.ExtensionAlertCategories{Categories: list})
}

// alertCategories builds the category rows for l: one per declared category of each enabled extension, in manifest
// order within an extension, sorted by the localized extension name and then the extension id. The switch state comes
// from the registry's disabled contribution keys (notification_categories/<id>); hub.json's read-only extensions
// report can_disable false, exactly as their contribution rows do.
func (h *Manager) alertCategories(_ context.Context, l i18n.Lang) []extwire.ExtensionAlertCategory {
	list := []extwire.ExtensionAlertCategory{}
	ps := h.extensions
	if ps == nil || ps.reg == nil {
		return list
	}
	for _, p := range ps.reg.List() {
		if p == nil || !p.Record.Enabled || p.Full == nil {
			continue
		}
		extensionName := p.L10n.Name(l, p.Full.Name)
		for _, item := range p.Full.NotificationCategories() {
			categoryID := item.ID.String()
			list = append(list, extwire.ExtensionAlertCategory{
				Extension:     wireids.ExtensionID(p.Record.ID),
				ExtensionName: extensionName,
				ID:            extwire.ExtensionAlertCategoryID(categoryID),
				Title:         p.L10n.NotificationCategoryTitle(l, categoryID, item.Title),
				Priority:      extwire.ExtensionAlertPriority(extension.NotificationCategoryPriority(item)),
				Enabled:       !slices.Contains(p.Record.DisabledContributions, extension.ContributionKey(notificationCategoriesPoint, categoryID)),
				CanDisable:    !p.ReadOnly(),
			})
		}
	}
	slices.SortStableFunc(list, func(a, b extwire.ExtensionAlertCategory) int {
		return cmp.Or(
			cmp.Compare(a.ExtensionName, b.ExtensionName),
			cmp.Compare(string(a.Extension), string(b.Extension)),
		)
	})
	return list
}
