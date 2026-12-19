// Settings › Notifications › Extension alerts (#13402): one owner-wide switch per alert category an installed
// extension declares with `contributes.notification_categories[]`. The section is a thin view over the server list
// (lib/extension-alerts.ts, generated wire types): it appears only when the hub announces `extension_notify_categories`
// and the list is non-empty, so an older hub or a manager without the route shows nothing. Each switch is the existing
// contribution mute (`PUT .../contributions/notification_categories/<id>`), which holds for every device; the change
// shows at once and goes back with a message if the hub refuses. A category the server marks `can_disable: false`
// (for example a read-only hub.json extension) and a read-only view session cannot flip a switch, the same editability
// rule the extension page's contribution switches use. A dimmed switch is never unexplained: the row's secondary line
// appends a plain-words reason after the extension name — set in this assistant's configuration file (`can_disable: false`,
// for example a read-only hub.json/manager.json extension), only the owner can change it (read-only/view session), or
// Saving… while that row's write is in flight — with the same English / zh-Hans / ja wording Android #23289 and iOS #23141 use.
//
// Credential isolation: the list and every toggle belong to the credential generation that loaded them (the login
// token / pairing epoch, including another tab replacing the token). The loaded snapshot carries the owner generation
// AND the exact token read at load. On a generation change the loaded rows are hidden in the same render, the previous
// list read is aborted and its late answer fenced out, pending switch state is cleared, and the list is read again under
// the new credential. A toggle builds ONE synchronous live-context predicate (`credentialOwner() === gen` and
// `getToken() === snapshot.token`, both re-read from storage on every call): it gates the optimistic mutation and the
// dispatch (so a token written to localStorage by another tab but whose `storage` event is still queued retires the
// click with no PUT), is pinned onto the PUT as its `isAuthContextCurrent` fence, and is re-run in catch/finally
// before any revert, toast or pending change. Thus a write already in flight under the old login whose ordinary failure
// (for example HTTP 500, which api does not fence through `isAuthContextCurrent`) lands inside the storage-event window
// is dropped wholesale and can never revert or toast into the replacement login. This is the same mounted-control rule
// KnowledgeSelection/NotificationConsumers follow (ExtensionAlertSettings.credential-race.test.tsx covers both the
// pre-dispatch and the in-flight 500 direct-storage races with the real component and api chain;
// notify-credential-order.test.ts "detects a credential replaced directly in storage before dispatch";
// docs/web/web.md "Notification settings").
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, errorText, getToken, isAbort, subscribeCredentialOwner } from "../../lib/api";
import { getState, hubHas, useStore } from "../../lib/store";
import type { ExtensionAlertCategory } from "../../lib/extension-notifications-wire";
import { loadAlertCategories, setAlertCategory, EXTENSION_NOTIFY_CATEGORIES_FEATURE } from "../../lib/extension-alerts";
import type { ExtensionWriteAuth } from "../../lib/extensions";
import { toast } from "../../ui/atoms";
import { Group, Row, Switch } from "./SettingsParts";

function categoryKey(c: Pick<ExtensionAlertCategory, "extension" | "id">): string {
  return `${c.extension}/${c.id}`;
}

function sameCategory(a: ExtensionAlertCategory, b: Pick<ExtensionAlertCategory, "extension" | "id">): boolean {
  return a.extension === b.extension && a.id === b.id;
}

/**
 * The categories loaded for one credential generation. `gen` is the opaque `credentialOwner()` value and `token`
 * the exact bearer token read with the list; both are re-verified synchronously before a toggle dispatches and are
 * pinned onto the write request (#23142 round 4).
 */
type LoadedCategories = { gen: string; token: string; categories: ExtensionAlertCategory[] };

export function ExtensionAlertSettings() {
  // Subscribe so the section appears as soon as the hello's features arrive; the gate reads the same state the rest
  // of Settings uses (hubHas(getState().features, …)).
  const features = useStore((s) => s.features);
  const readOnlySession = useStore((s) => s.readOnlySession);
  const featureOn = hubHas(features, EXTENSION_NOTIFY_CATEGORIES_FEATURE);
  // The current credential generation; a token replacement (sign-in/out or another tab) changes this snapshot and
  // immediately hides rows loaded for an older generation (the derived `categories` below).
  const credential = useSyncExternalStore(subscribeCredentialOwner, credentialOwner);
  const credentialRef = useRef(credential);
  credentialRef.current = credential;
  const [loaded, setLoaded] = useState<LoadedCategories | null>(null);
  const [pending, setPending] = useState<ReadonlySet<string>>(new Set());

  useEffect(() => {
    if (!featureOn) {
      setLoaded(null);
      setPending(new Set());
      return;
    }
    const gen = credential;
    // Capture the exact bearer token this generation loaded under, alongside the opaque generation, so a toggle can
    // prove the credential is still the same one before it mutates or dispatches and can pin it onto the PUT.
    const token = getToken();
    // Drop the previous generation's pending switches; the rows themselves are hidden by the generation compare
    // during render, and the old read is aborted by this cleanup.
    setPending(new Set());
    const controller = new AbortController();
    let alive = true;
    void loadAlertCategories(controller.signal).then((list) => {
      // Fence the answer: an aborted/superseded read (or a credential replacement) must not publish its categories.
      if (!alive || credentialRef.current !== gen) return;
      setLoaded({ gen, token, categories: list ?? [] });
    }).catch(() => {
      // loadAlertCategories maps every failure to null; keep the fence here for a rejected mock/transport.
    });
    return () => {
      alive = false;
      controller.abort();
    };
  }, [featureOn, credential]);

  // Only the list loaded for the CURRENT credential may render or be toggled; a replacement hides stale rows at once.
  const categories = loaded && loaded.gen === credential ? loaded.categories : null;

  if (!featureOn || !categories || categories.length === 0) return null;

  const deviceCanEdit = !readOnlySession && !getState().readOnlySession;

  const toggle = async (category: ExtensionAlertCategory, on: boolean) => {
    const snapshot = loaded;
    if (!snapshot) return;
    const key = categoryKey(category);
    const gen = snapshot.gen;
    // One synchronous live-context predicate for this write. Every call re-reads the opaque owner generation AND the
    // exact bearer token from storage, so a token written directly to localStorage by another tab but whose `storage`
    // event is still queued (or a same-document write that fires no event) is detected immediately — without waiting
    // for a React re-render to refresh `credentialRef`. The same predicate is pinned onto the request (api consults
    // it for the redirect/401 fencing) and re-run in catch/finally before any UI effect (#23142).
    const isCurrentContext = () => credentialOwner() === gen && getToken() === snapshot.token;
    // Synchronous credential verification BEFORE the optimistic mutation or dispatch. A stale row whose credential is
    // no longer current is retired here: no optimistic flip and no PUT that could submit the old category through the
    // replacement login's token. This is the direct-storage detection notify.ts performs before every save.
    if (!isCurrentContext()) {
      return;
    }
    // Pin the verified credential onto the request: the PUT's Authorization header and the 401/redirect fencing use
    // this exact token and owner generation instead of re-reading the ambient credential when the fetch is built.
    const auth: ExtensionWriteAuth = {
      token: snapshot.token || undefined,
      tokenOwner: gen,
      isAuthContextCurrent: isCurrentContext,
    };
    // Optimistic: the switch follows the click before the PUT answers (principle 7, fast feedback). The update is
    // gated to the generation that owns the rows this click came from.
    setLoaded((current) =>
      current && current.gen === gen
        ? { ...current, categories: current.categories.map((row) => (sameCategory(row, category) ? { ...row, enabled: on } : row)) }
        : current,
    );
    setPending((keys) => new Set(keys).add(key));
    try {
      await setAlertCategory(category, on, auth);
    } catch (e) {
      // Re-run the LIVE predicate before touching any UI. The render-time `credentialRef` can still name this
      // generation inside the cross-tab storage-event window (a direct localStorage replacement has not yet notified
      // this tab), so fencing the catch on `credentialRef` alone would let a retired A-login failure revert the row
      // and toast into the replacement B login. A result whose context is no longer current is dropped wholesale:
      // no revert, no toast and no pending-state change here (the new generation's effect resets its own pending set).
      if (!isCurrentContext()) return;
      if (isAbort(e)) return;
      setLoaded((current) =>
        current && current.gen === gen
          ? { ...current, categories: current.categories.map((row) => (sameCategory(row, category) ? { ...row, enabled: !on } : row)) }
          : current,
      );
      toast(t("settings-notifications.extension_alerts_failed", { error: errorText(e) }), "error");
    } finally {
      // Only the write whose credential is still current may clear its pending key; a retired write leaves pending to
      // the replacement generation's own effect reset.
      if (isCurrentContext()) {
        setPending((keys) => {
          const next = new Set(keys);
          next.delete(key);
          return next;
        });
      }
    }
  };

  const title = t("settings-notifications.extension_alerts_title");
  return (
    <Group anchor="extension-alerts" title={title} footer={t("settings-notifications.extension_alerts_footer")}>
      {categories.map((category) => {
        const key = categoryKey(category);
        const rowPending = pending.has(key);
        // A switch is dimmed for one of three settled/transient reasons, and the row's secondary line says which in
        // plain words (controller review #23142 point 2; the same wording ships in Android #23289 and iOS #23141):
        // a config-file read-only extension (`can_disable: false`, e.g. set in hub.json/manager.json or with an
        // identity problem) must be changed in that configuration file; a read-only/view session (a temporary view
        // token or `read_only` hello) lets only the owner change it; and while this row's own PUT is in flight the
        // shared Saving word explains the transient dim. The reason is appended after the extension name as
        // "<extension name> · <reason>", the same composition the sibling clients use. Priority mirrors
        // ExtensionAlertsState.disabledReason: the in-flight word wins for the row being saved, then the stable
        // config-file read-only reason, then the session editability reason.
        const configReadOnly = !category.can_disable;
        const disabled = configReadOnly || !deviceCanEdit || rowPending;
        const reason = rowPending
          ? t("settings-notifications.extension_alerts_saving")
          : configReadOnly
            ? t("settings-notifications.extension_alerts_reason_config_readonly")
            : !deviceCanEdit
              ? t("settings-notifications.extension_alerts_reason_readonly")
              : null;
        const hint = reason ? `${category.extension_name} · ${reason}` : category.extension_name;
        return (
          <Row key={key} label={category.title} hint={hint} wrapHint>
            <Switch
              label={category.title}
              on={category.enabled}
              disabled={disabled}
              onChange={(on) => void toggle(category, on)}
            />
          </Row>
        );
      })}
    </Group>
  );
}
