package extension

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Notification categories declared in the manifest's `notification_categories` contribution point (#13402): a package
// names the kinds of alerts it sends — an id, a 1–40 character title and a default priority P0/P1/P2 (default P1,
// the same grading as POST /api/v1/notify push_level). This slice only declares, validates and discloses them: the
// hub accepting `category` on notify and the categories list/report come in later #13402 slices (T11, T12).
//
// Categories are shown at install but not agreed to: a category only labels alerts the `notify` scope (or hub_api's
// full token) already allows, so they are deliberately absent from the permission digest, AddedWith and
// MorePermissions. Each category is nevertheless a contribution `<point>/<id>` with the existing switch, which later
// becomes the owner's mute for that kind of alert.

const (
	// NotificationCategoryTitleMost is the largest title rune count (manifest.schema.json NotificationCategoryItem
	// title maxLength).
	NotificationCategoryTitleMost = 40
	// NotificationCategoriesMost is the largest number of categories one manifest may declare
	// (manifest.schema.json notification_categories maxItems).
	NotificationCategoriesMost = 16
)

func init() {
	Points["notification_categories"] = Point{
		Name: "notification_categories", Namespace: "", Version: 1,
		// Declarative: a category is metadata the host reads; no method is called on the program for this point.
		NeedsRPC: false,
		Item: func(raw json.RawMessage) (string, error) {
			// Check the raw object's keys against the schema's exact, case-sensitive property names before typed
			// decoding. encoding/json's DisallowUnknownFields matches struct tags case-insensitively, so a key such
			// as "Priority" binds to the `priority` tag instead of being rejected as additionalProperties:false;
			// the exact-key presence lookup below would then miss it and an out-of-enum value (e.g. "P3") would
			// bypass the priority validation. JSON Schema keys are case-sensitive, so an alias is an admission
			// error regardless of the aliased value.
			if err := checkNotificationCategoryKeys(raw); err != nil {
				return "", err
			}
			var item wire.NotificationCategoryItem
			if err := strict(raw, &item); err != nil {
				return "", err
			}
			// Presence is read from the raw object: the generated NotificationPriority string decodes both an
			// explicit `"priority": ""` and `"priority": null` to the empty zero value, indistinguishable from a
			// property the manifest omitted. The schema enum admits only P0/P1/P2, so a present priority must be
			// valid; an explicit empty string or null is refused instead of silently defaulting to P1.
			var present map[string]json.RawMessage
			if err := json.Unmarshal(raw, &present); err != nil {
				return "", err
			}
			id := item.ID.String()
			if !ValidID(id) {
				return id, fmt.Errorf("notification_categories: invalid id %q", item.ID)
			}
			if !shortText(item.Title, NotificationCategoryTitleMost) {
				return id, fmt.Errorf("notification_categories %s: title must have 1 to %d characters of plain text", id, NotificationCategoryTitleMost)
			}
			// The priority is optional and defaults to P1 (NotificationCategoryPriority). An explicit value must be
			// one of the generated closed enum's values; P3, an empty string and null fail the manifest even though
			// the schema enum says so.
			if _, hasPriority := present["priority"]; hasPriority && !item.Priority.Valid() {
				return id, fmt.Errorf("notification_categories %s: priority %q must be one of %s", id, item.Priority,
					strings.Join([]string{string(wire.NotificationPriorityP0), string(wire.NotificationPriorityP1), string(wire.NotificationPriorityP2)}, ", "))
			}
			return id, nil
		},
	}
	catalogItemTypes["notification_categories"] = reflect.TypeFor[wire.NotificationCategoryItem]()
}

// notificationCategoryAllowedKeys are the exact JSON property names the
// NotificationCategoryItem schema admits (additionalProperties: false). They are matched
// case-sensitively: unlike encoding/json's struct-field matching, a schema key is an exact
// token, so "Priority" is not the same property as "priority".
var notificationCategoryAllowedKeys = map[string]struct{}{
	"id":       {},
	"title":    {},
	"priority": {},
}

// checkNotificationCategoryKeys refuses any object key that is not an exact schema property,
// including a case alias of an allowed key (for example "Priority" or "ID"). It runs before
// the typed strict decode so the decoder's case-insensitive field matching cannot admit an
// aliased key and let its value bypass the per-field validation.
func checkNotificationCategoryKeys(raw json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key := range fields {
		if _, ok := notificationCategoryAllowedKeys[key]; !ok {
			return fmt.Errorf("notification_categories: unknown field %q (keys are case-sensitive; allowed: id, title, priority)", key)
		}
	}
	return nil
}

// NotificationCategories lists the manifest's declared alert categories (contributes.notification_categories), in
// manifest order.
func (m *Manifest) NotificationCategories() []wire.NotificationCategoryItem {
	var items []wire.NotificationCategoryItem
	_ = json.Unmarshal(m.Contributes["notification_categories"], &items)
	return items
}

// NotificationCategoryPriority is the category's default push grading: an omitted priority reads as P1, matching the
// notify API's default push_level. A validated manifest never carries another value; the helper still returns the
// decoded value as-is for a caller that read a raw projection.
func NotificationCategoryPriority(item wire.NotificationCategoryItem) wire.NotificationPriority {
	if item.Priority == "" {
		return wire.NotificationPriorityP1
	}
	return item.Priority
}

// notificationCategoriesLine is the install/preview disclosure for alert categories: the localized title of each
// category joined with the catalog's list separator. ts carries the package's l10n translations for the request
// language; when it is nil (or has no notification_categories.<id> text) the manifest's own title is used. The
// translation only changes the presentation copy: the manifest and the consent digest are never rewritten.
func notificationCategoriesLine(l i18n.Lang, ts Translations, title string, items []wire.NotificationCategoryItem) PermissionLine {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		name := item.Title
		if ts != nil {
			name = ts.NotificationCategoryTitle(l, item.ID.String(), item.Title)
		}
		parts = append(parts, name)
	}
	return PermissionLine{Key: "notification_categories", Title: title,
		Detail: strings.Join(parts, permissionText(l, "list_separator"))}
}
