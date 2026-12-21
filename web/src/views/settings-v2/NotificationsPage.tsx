// Settings v2 consolidated Notifications page (#23352):
// Replaces legacy NotificationSettings's 6 fragmented cards (4 untitled) + 5 outer footers + separate MessagesSettings
// with 4 high-cohesion titled cards, 1:1 SSOT right-rail TOC alignment, and inline single-line compact hints:
// 1. Browser & Offline (browser notification permission, always-show, Web Push status/test, MacBook notch)
// 2. Sound & Quiet Hours (alert sound, urgent calls ring computers, quiet hours schedule)
// 3. Agent Alerts (when something needs you, when an agent finishes, all-device low-distraction rule + held pushes)
// 4. Message Sources (lazy-loaded Messages sidebar entry, discovered sources, AI assistants & coding Agents mix)
import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { api, errorText, isAbort, onCredentialChange } from "../../lib/api";
import { setAttentionSoundEnabled, useAttentionSoundSetting } from "../../lib/attention";
import { setIslandOn } from "../../lib/desktop-island";
import type { DesktopIsland } from "../../lib/desktop-types";
import { lazyPage } from "../../lib/lazy-page";
import {
  DEFAULT_QUIET,
  durationText,
  loadNotifyPrefs,
  notifyPrefsGeneration,
  saveNotifyPrefs,
  setSystemNotify,
  setSystemNotifyAlways,
  useNotifyPrefs,
  useNotifyPrefsGeneration,
  useSystemNotify,
  type DonePref,
  type Permission,
  type QuietHours,
} from "../../lib/notify";
import { lnModeEnabled } from "../../lib/push-intercepts";
import { setPushGrading } from "../../lib/store";
import {
  loadWebPush,
  turnOffWebPush,
  turnOnWebPush,
  useWebPush,
  WebPushError,
  webPushFlag,
  webPushSupport,
} from "../../lib/web-push";
import { Button, cx, Loading, Spinner, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { HeldPushesDialog } from "../assistant/HeldPushes";
import { AttentionDecaySettings } from "../settings/AttentionDecaySettings";
import { ExtensionAlertSettings } from "../settings/ExtensionAlertSettings";
import {
  Group,
  Pill,
  Row,
  RowFailed,
  SettingMetaBadge,
  settingsFieldClass,
  Switch,
} from "../settings/SettingsParts";
import { WebPushSettings } from "../settings/WebPushSettings";

const NotificationsMessagesCard = lazyPage(() =>
  import("./NotificationsMessagesCard").then((m) => m.NotificationsMessagesCard),
);

const DONE: readonly { v: DonePref; key: string }[] = [
  { v: "off", key: "settings-notifications.done_off" },
  { v: "long", key: "settings-notifications.done_long" },
  { v: "always", key: "settings-notifications.done_always" },
];

type UrgentSettings = Record<string, unknown> & { ring_computers?: boolean };
type LowDistractionState = "loading" | "unsupported" | { on: boolean } | { error: string };

function missingRoute(e: unknown): boolean {
  return (
    typeof e === "object" &&
    e !== null &&
    "status" in e &&
    (e.status === 404 || e.status === 405)
  );
}

function browserZone(): string | undefined {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
  } catch {
    return undefined;
  }
}

function clockText(hhmm: string): string {
  const [h, m] = hhmm.split(":").map(Number);
  return formatDate(new Date(2000, 0, 1, h, m), { timeStyle: "short" });
}

function permissionHint(p: Permission, on: boolean, always: boolean): string {
  if (p === "unsupported") return t("settings-notifications.system_unsupported");
  if (p === "denied") return t("settings-notifications.system_denied");
  if (p === "default" || !on) return t("settings-notifications.system_ask");
  return t(always ? "settings-notifications.system_on_always" : "settings-notifications.system_on");
}

function pushFailure(e: unknown): string {
  if (e instanceof WebPushError) {
    return t(
      e.reason === "denied"
        ? "settings-notifications.webpush_denied"
        : "settings-notifications.webpush_no_worker",
    );
  }
  return t("settings-notifications.webpush_auto_failed", { error: errorText(e) });
}

export function NotificationsPage() {
  const prefs = useNotifyPrefs();
  const generation = useNotifyPrefsGeneration();
  const system = useSystemNotify();
  const sound = useAttentionSoundSetting();
  const [pushSupport] = useState(webPushSupport);
  const push = useWebPush();
  const [loaded, setLoaded] = useState<{
    generation: typeof generation;
    state: "loading" | "ready" | { error: string };
  }>({ generation, state: "loading" });
  const state = loaded.generation === generation ? loaded.state : "loading";
  const [asking, setAsking] = useState(false);
  const reconciled = useRef(false);

  const load = useCallback(() => {
    setLoaded({ generation, state: "loading" });
    loadNotifyPrefs().then(
      () => {
        if (generation === notifyPrefsGeneration()) setLoaded({ generation, state: "ready" });
      },
      (e) => {
        if (generation === notifyPrefsGeneration() && !isAbort(e)) {
          setLoaded({ generation, state: { error: errorText(e) } });
        }
      },
    );
  }, [generation]);

  useEffect(load, [load]);

  useEffect(() => {
    if (pushSupport === "ok") void loadWebPush();
  }, [pushSupport]);

  useEffect(() => {
    if (reconciled.current || asking || system.permission !== "granted") return;
    const pushOptIn = !!push.status?.subscribed || webPushFlag();
    if (pushSupport === "ok" && !push.loaded) return;
    if (!system.on && !pushOptIn) {
      reconciled.current = true;
      return;
    }
    if (system.on && pushSupport !== "ok") {
      reconciled.current = true;
      return;
    }
    reconciled.current = true;
    if (!system.on && pushOptIn) {
      void setSystemNotify(true).catch((e) =>
        toast(t("settings-notifications.system_toggle_failed", { error: errorText(e) }), "error"),
      );
    }
    if (pushSupport === "ok" && !push.hubMissing && !push.status?.subscribed) {
      void turnOnWebPush().catch((e) => toast(pushFailure(e), "error"));
    }
  }, [
    asking,
    system.on,
    system.permission,
    push.loaded,
    push.hubMissing,
    push.status?.subscribed,
    pushSupport,
  ]);

  const save = (patch: Parameters<typeof saveNotifyPrefs>[0]) =>
    saveNotifyPrefs(patch).catch((e) => {
      if (!isAbort(e)) {
        toast(t("settings-notifications.save_failed", { error: errorText(e) }), "error");
      }
    });

  const toggleSystem = async (on: boolean) => {
    reconciled.current = true;
    setAsking(true);
    try {
      const p = await setSystemNotify(on);
      if (on) {
        if (p === "denied") {
          toast(t("settings-notifications.system_denied"), "error");
          return;
        }
        if (p !== "granted" || pushSupport !== "ok" || push.status?.subscribed) return;
        try {
          const current = push.loaded ? push : await loadWebPush();
          if (!current.hubMissing && !current.status?.subscribed) await turnOnWebPush();
        } catch (e) {
          toast(pushFailure(e), "error");
        }
      } else if (pushSupport === "ok" || push.status?.subscribed || webPushFlag()) {
        try {
          await turnOffWebPush();
        } catch (e) {
          toast(
            t("settings-notifications.webpush_toggle_failed", { error: errorText(e) }),
            "error",
          );
        }
      }
    } catch (e) {
      toast(t("settings-notifications.system_toggle_failed", { error: errorText(e) }), "error");
    } finally {
      setAsking(false);
    }
  };

  const ready = state === "ready";
  const systemActive = system.on && system.permission === "granted";
  const pushActive = !!push.status?.subscribed;
  const browserActive = systemActive || pushActive;
  const quiet = prefs.quiet ?? DEFAULT_QUIET;
  const saveQuiet = (patch: Partial<QuietHours>) =>
    void save({ quiet: { ...quiet, tz: browserZone(), ...patch } });
  const long = durationText(prefs.long_turn_seconds, {
    s: (count) => t("settings-notifications.seconds", { count }),
    m: (count) => t("settings-notifications.minutes", { count }),
  });

  return (
    <>
      <Group title={t("settings-v2.section_notify_browser")} anchor="system">
        <Row
          icon="bell"
          anchor="notify-system"
          label={t("settings-notifications.system")}
          hint={permissionHint(system.permission, browserActive, system.always)}
          wrapHint
        >
          {system.permission === "denied" && (
            <Pill tone="orange">{t("settings-notifications.denied_pill")}</Pill>
          )}
          <Switch
            on={browserActive}
            onChange={(on) => void toggleSystem(on)}
            disabled={
              asking ||
              push.working ||
              system.permission === "unsupported" ||
              (system.permission === "denied" && !pushActive)
            }
            label={t("settings-notifications.system")}
          />
        </Row>

        <Row
          icon="appWindow"
          anchor="notify-system-always"
          label={t("settings-notifications.system_always")}
          hint={t(
            systemActive
              ? "settings-notifications.system_always_hint"
              : "settings-notifications.system_always_needs",
          )}
          wrapHint
        >
          <Switch
            on={systemActive && system.always}
            onChange={setSystemNotifyAlways}
            disabled={!systemActive}
            label={t("settings-notifications.system_always")}
          />
        </Row>

        <WebPushSettings
          active={browserActive}
          support={pushSupport}
          state={push}
          permission={system.permission}
        />

        <DesktopIslandRow />
      </Group>

      <Group title={t("settings-v2.section_notify_sound_quiet")} anchor="notify-sound-quiet">
        <Row
          icon="volume"
          anchor="notify-sound"
          label={t("settings-notifications.sound")}
          hint={t("settings-notifications.sound_hint")}
          wrapHint
        >
          <Switch
            on={sound}
            onChange={setAttentionSoundEnabled}
            label={t("settings-notifications.sound")}
          />
        </Row>

        <UrgentCallRingRow />

        {state === "loading" && (
          <Row
            icon="moon"
            anchor="notify-quiet"
            label={t("settings-notifications.quiet")}
            hint={t("settings-notifications.quiet_hint")}
            wrapHint
          >
            <Spinner />
          </Row>
        )}

        {typeof state === "object" && (
          <Row
            icon="moon"
            anchor="notify-quiet"
            label={t("settings-notifications.load_failed")}
            hint={state.error}
            wrapHint
          >
            <Button tone="secondary" onClick={load}>
              {t("settings-notifications.retry")}
            </Button>
          </Row>
        )}

        {ready && (
          <>
            <Row
              icon="moon"
              anchor="notify-quiet"
              label={t("settings-notifications.quiet")}
              hint={
                quiet.enabled
                  ? t("settings-v2.notify_quiet_active_hint", {
                      start: clockText(quiet.start),
                      end: clockText(quiet.end),
                    })
                  : t("settings-notifications.quiet_hint")
              }
              wrapHint
            >
              <Switch
                on={quiet.enabled}
                onChange={(enabled) => saveQuiet({ enabled })}
                label={t("settings-notifications.quiet")}
              />
            </Row>
            {quiet.enabled && (
              <>
                <Row label={t("settings-notifications.quiet_start")} anchor="notify-quiet-start">
                  <input
                    type="time"
                    className={cx(settingsFieldClass, "sv2-time-field")}
                    aria-label={t("settings-notifications.quiet_start")}
                    value={quiet.start}
                    onChange={(e) =>
                      e.target.value && saveQuiet({ start: e.target.value.slice(0, 5) })
                    }
                  />
                </Row>
                <Row label={t("settings-notifications.quiet_end")} anchor="notify-quiet-end">
                  <input
                    type="time"
                    className={cx(settingsFieldClass, "sv2-time-field")}
                    aria-label={t("settings-notifications.quiet_end")}
                    value={quiet.end}
                    onChange={(e) =>
                      e.target.value && saveQuiet({ end: e.target.value.slice(0, 5) })
                    }
                  />
                </Row>
              </>
            )}
          </>
        )}
      </Group>

      <Group title={t("settings-v2.section_notify_agents")} anchor="done">
        {state === "loading" && (
          <Row
            icon="hand"
            anchor="notify-input"
            label={t("settings-notifications.input")}
            hint={t("settings-notifications.input_hint")}
            wrapHint
          >
            <Spinner />
          </Row>
        )}

        {typeof state === "object" && (
          <Row
            icon="hand"
            anchor="notify-input"
            label={t("settings-notifications.load_failed")}
            hint={state.error}
            wrapHint
          >
            <Button tone="secondary" onClick={load}>
              {t("settings-notifications.retry")}
            </Button>
          </Row>
        )}

        {ready && (
          <>
            <Row
              icon="hand"
              anchor="notify-input"
              label={t("settings-notifications.input")}
              hint={t("settings-notifications.input_hint")}
              wrapHint
            >
              <Switch
                on={prefs.input}
                onChange={(input) => void save({ input })}
                label={t("settings-notifications.input")}
              />
            </Row>

            <div
              data-row=""
              data-settings-row="notify-done"
              className="flex flex-col items-stretch gap-3 px-4 py-2.5 sm:flex-row sm:items-center"
            >
              <div className="flex min-w-0 flex-1 items-center gap-3">
                <span className="flex size-7 shrink-0 items-center justify-center rounded-control bg-inset text-ink-2 shadow-hairline">
                  <Icon name="check" size={14} />
                </span>
                <div className="min-w-0 flex-1">
                  <div data-row-label="" className="truncate text-meta text-ink">
                    {t("settings-notifications.done_title")}
                  </div>
                  <div
                    data-row-hint=""
                    data-compact-hint=""
                    title={t("settings-notifications.done_footer", { long })}
                    className="mt-0.5 truncate text-submeta text-ink-3"
                  >
                    {t("settings-notifications.done_footer", { long })}
                  </div>
                </div>
              </div>
              <div
                role="radiogroup"
                aria-label={t("settings-notifications.done_title")}
                className="sv2-segmented shrink-0 max-sm:w-full"
              >
                {DONE.map((option) => {
                  const on = prefs.done === option.v;
                  return (
                    <button
                      key={option.v}
                      type="button"
                      role="radio"
                      aria-checked={on}
                      onClick={() => !on && void save({ done: option.v })}
                      className="sv2-segment-btn"
                    >
                      {t(option.key)}
                    </button>
                  );
                })}
              </div>
            </div>
          </>
        )}

        <LowDistractionRows />
      </Group>

      <AttentionDecaySettings />

      <ExtensionAlertSettings />

      <Group title={t("settings-v2.section_notify_messages")} anchor="messages-sources" collapsible>
        <Suspense
          fallback={
            <div className="px-4 py-3">
              <Loading />
            </div>
          }
        >
          <NotificationsMessagesCard />
        </Suspense>
      </Group>
    </>
  );
}

function DesktopIslandRow() {
  const desktop = typeof window === "undefined" ? undefined : window.personaDesktop;
  const [island, setIsland] = useState<DesktopIsland | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!desktop?.getIsland) return;
    let live = true;
    desktop.getIsland().then(
      (v: DesktopIsland) => {
        if (!live) return;
        setIsland(v);
        setIslandOn(v.enabled);
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [desktop]);

  if (!island?.supported || !desktop?.setIslandEnabled) return null;

  const toggle = async (on: boolean) => {
    setBusy(true);
    try {
      const next = await desktop.setIslandEnabled!(on);
      setIsland(next);
      setIslandOn(next.enabled);
    } catch (e) {
      toast(t("settings-notifications.island_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Row
      icon="machine"
      anchor="notify-island"
      label={t("settings-notifications.island")}
      hint={t("settings-notifications.island_hint")}
      wrapHint
    >
      <Switch
        on={island.enabled}
        onChange={(on) => void toggle(on)}
        disabled={busy}
        label={t("settings-notifications.island")}
      />
    </Row>
  );
}

function UrgentCallRingRow() {
  const [urgent, setUrgent] = useState<UrgentSettings | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let live = true;
    api<{ settings?: UrgentSettings; can_write?: boolean }>("/assistant/urgent-call").then(
      (r) =>
        live &&
        r.can_write !== false &&
        typeof r.settings?.ring_computers === "boolean" &&
        setUrgent(r.settings),
      () => {},
    );
    return () => {
      live = false;
    };
  }, []);

  if (!urgent) return null;

  const change = async (on: boolean) => {
    setSaving(true);
    try {
      const r = await api<{ settings?: UrgentSettings }>("/assistant/urgent-call", {
        method: "PUT",
        json: { ...urgent, ring_computers: on },
      });
      if (r.settings) setUrgent(r.settings);
    } catch {
      // Keep the saved state shown by the switch.
    } finally {
      setSaving(false);
    }
  };

  return (
    <Row
      icon="call"
      anchor="notify-urgent-computers"
      label={t("settings-notifications.urgent_computers")}
      hint={t("settings-v2.notify_urgent_hint")}
      wrapHint
    >
      <Switch
        on={urgent.ring_computers === true}
        onChange={(on) => void change(on)}
        disabled={saving}
        label={t("settings-notifications.urgent_computers")}
      />
    </Row>
  );
}

function LowDistractionRows() {
  const [state, setState] = useState<LowDistractionState>("loading");
  const [busy, setBusy] = useState(false);
  const [heldOpen, setHeldOpen] = useState(false);
  const latest = useRef(0);
  const abort = useRef<AbortController | null>(null);

  const load = useCallback(() => {
    const id = ++latest.current;
    abort.current?.abort();
    const controller = new AbortController();
    abort.current = controller;
    setBusy(false);
    setHeldOpen(false);
    setState("loading");
    api<unknown>("/push/ln-mode", { signal: controller.signal }).then(
      (r) => {
        if (id !== latest.current) return;
        const on = lnModeEnabled(r);
        setState({ on });
        setPushGrading(on);
      },
      (e) => {
        if (id !== latest.current || isAbort(e)) return;
        setState(missingRoute(e) ? "unsupported" : { error: errorText(e) });
      },
    );
  }, []);

  useEffect(() => {
    load();
    const stop = onCredentialChange(load);
    return () => {
      stop();
      latest.current++;
      abort.current?.abort();
    };
  }, [load]);

  const toggle = async (on: boolean) => {
    const id = ++latest.current;
    abort.current?.abort();
    setBusy(true);
    setState({ on });
    setPushGrading(on);
    try {
      const r = await api<unknown>("/push/ln-mode", { method: "PUT", json: { enabled: on } });
      if (id === latest.current) {
        const next = lnModeEnabled(r);
        setState({ on: next });
        setPushGrading(next);
      }
    } catch (e) {
      if (id !== latest.current) return;
      setState({ on: !on });
      setPushGrading(!on);
      if (!isAbort(e)) {
        toast(t("settings-notifications.save_failed", { error: errorText(e) }), "error");
      }
    } finally {
      if (id === latest.current) setBusy(false);
    }
  };

  const label = t("settings-notifications.low_distraction");
  const scopedLabel = (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <span>{label}</span>
      <SettingMetaBadge kind="synced" />
    </span>
  );
  const enabled = typeof state === "object" && "on" in state && state.on;

  return (
    <>
      {typeof state === "object" && "error" in state ? (
        <div data-settings-row="low-distraction">
          <RowFailed
            text={t("settings-notifications.low_distraction_load_failed")}
            retry={t("settings-notifications.retry")}
            onRetry={load}
          />
        </div>
      ) : state === "unsupported" ? (
        <Row
          icon="bellOff"
          anchor="low-distraction"
          label={scopedLabel}
          hint={t("settings-notifications.low_distraction_unsupported")}
          wrapHint
        />
      ) : (
        <>
          <Row
            icon="bellOff"
            anchor="low-distraction"
            label={scopedLabel}
            hint={t("settings-notifications.low_distraction_hint")}
            wrapHint
          >
            {state === "loading" ? (
              <Spinner />
            ) : (
              <Switch
                on={state.on}
                onChange={(next) => void toggle(next)}
                disabled={busy}
                label={label}
              />
            )}
          </Row>
          {enabled && (
            <Row
              icon="bell"
              anchor="held-pushes"
              label={t("push-intercepts.held_entry")}
              hint={t("push-intercepts.held_entry_hint")}
              onClick={() => setHeldOpen(true)}
            />
          )}
        </>
      )}
      <HeldPushesDialog open={enabled && heldOpen} onClose={() => setHeldOpen(false)} />
    </>
  );
}
