// Extension alert categories (#13402): the owner-wide list of the alert kinds extensions declare with
// `contributes.notification_categories[]` and the mute switch for each. The list comes from the manager route
// `GET /api/v1/extensions/-/notification-categories` (generated types in extension-notifications-wire.ts); the mute is
// the existing per-contribution switch `PUT /api/v1/extensions/{id}/-/contributions/notification_categories/{cid}`
// (setContribution in extensions.ts), stored on the server and enforced for every device by the hub. The Settings ›
// Notifications "Extension alerts" section draws this as thin views over the server values; clients never derive the
// switch state or the category words.
import { api } from "./api";
import { extRoot } from "./extension-api";
import { setContribution, type ExtensionWriteAuth } from "./extensions";
import type { ExtensionAlertCategories, ExtensionAlertCategory } from "./extension-notifications-wire";

/** The hub hello feature that announces category enforcement and the list route (server/internal/proto). */
export const EXTENSION_NOTIFY_CATEGORIES_FEATURE = "extension_notify_categories";

/** The manifest contribution point whose items are alert categories. */
export const NOTIFICATION_CATEGORIES_POINT = "notification_categories";

/**
 * Loads the owner's alert categories with their localized titles and switch state. Returns the unwrapped list, or
 * null when the route is missing (an older manager/hub answers 404) or the read fails for any reason: the caller hides
 * the whole Extension alerts section rather than showing an error row, because the feature gate already means a hub
 * that announces the flag and a transient read failure is retried on the next mount. The optional signal aborts the
 * read when the mounted section retires its credential generation (sign-in/out or another tab replacing the token).
 */
export async function loadAlertCategories(signal?: AbortSignal): Promise<ExtensionAlertCategory[] | null> {
  try {
    const answer = await api<ExtensionAlertCategories>(
      `${extRoot()}/-/notification-categories`,
      signal ? { signal } : undefined,
    );
    return Array.isArray(answer?.categories) ? answer.categories : [];
  } catch {
    return null;
  }
}

/**
 * Flips one category's contribution switch. This is the same PUT the extension page's contribution list uses, so the
 * mute is owner-wide, audited and reaches the extension as `initialize.active`; the returned detail is ignored here
 * because the row keeps its optimistic value and reverts on failure.
 *
 * `auth` is the credential context captured with the loaded rows and synchronously re-verified by the caller just
 * before dispatch (#23142): it pins the token and owner generation onto this PUT, so the request never borrows a
 * replacement login's token (for example another tab wrote the new token to localStorage but this tab's `storage`
 * event is still queued). When omitted the client uses the ambient credential, as the extension page's own switches
 * do.
 */
export function setAlertCategory(category: ExtensionAlertCategory, enabled: boolean, auth?: ExtensionWriteAuth) {
  return setContribution(category.extension, NOTIFICATION_CATEGORIES_POINT, category.id, enabled, undefined, auth);
}
