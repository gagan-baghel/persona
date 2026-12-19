package hub

import (
	"github.com/nwverse/persona/server/internal/extwire"
)

// Alert category resolution for POST /api/v1/notify (#13402, design section 6.4). An extension's manager reports the
// categories its enabled extensions declare (contributes.notification_categories) together with the owner's
// contribution-switch state and each category's priority. The hub enforces the mute where delivery happens: a
// switched-off category reuses the existing muted answer, a category's priority is the alert's default push level,
// and the category id rides in extension_notification.category so clients can route it (Android channels).

// Stable machine-readable codes for the two category refusals (apierr.WriteCode). They are untyped string constants
// like the hub's other error codes; the protocol docs list them with the POST /api/v1/notify row.
const (
	codeCategoryRequired = "category_required"
	codeUnknownCategory  = "unknown_category"
)

// alertCategory resolves one notify request's category against the report of the caller's manager
// (h.extReportOf(manager), the same report the manager sends over extensions.report). It returns the category's
// priority ("" when no priority applies), whether the category's contribution switch is off (the mute), and a
// non-empty error code when the request must be refused with 400.
//
// The six resolution cases of design 6.4:
//  1. no report or the report predates notify_categories_declared (an older manager): unchecked, accepted;
//  2. the report lists no category for this extension (its report has not caught up after an upgrade): unchecked;
//  3. the extension has categories and the request names none: codeCategoryRequired;
//  4. the named id is not among the extension's categories: codeUnknownCategory;
//  5. the category is switched off: off=true, and the caller answers {sent:false, reason:"muted"};
//  6. otherwise the priority is returned and the alert is delivered.
func (h *Hub) alertCategory(manager, extension, category string) (priority string, off bool, code string) {
	r := h.extReportOf(manager)
	if r == nil || !r.NotifyCategoriesDeclared {
		return "", false, ""
	}
	var cats []extwire.ExtensionAlertCategory
	for _, c := range r.NotifyCategories {
		if string(c.Extension) == extension {
			cats = append(cats, c)
		}
	}
	if category == "" {
		if len(cats) > 0 {
			return "", false, codeCategoryRequired
		}
		return "", false, ""
	}
	// The extension declares no categories in this report: accept the named category unchecked (case 2).
	if len(cats) == 0 {
		return "", false, ""
	}
	for _, c := range cats {
		if string(c.ID) != category {
			continue
		}
		return string(c.Priority), !c.Enabled, ""
	}
	return "", false, codeUnknownCategory
}

// categoryCodeMessage is the short English error text for a category refusal code. It is never localized here: the
// hub's error body carries the stable code for clients and the English sentence for logs and older readers.
func categoryCodeMessage(code string) string {
	switch code {
	case codeCategoryRequired:
		return "category is required: the extension declares notification categories"
	case codeUnknownCategory:
		return "unknown category: the id is not declared by the extension"
	default:
		return "invalid notification category"
	}
}
