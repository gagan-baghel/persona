// Settings › Notifications (#2971, the app's NotificationSettingsView): this browser's notifications, and what it is told
// about: "When something needs you" and "When an agent finishes" ("Don't notify" / "Long tasks only" / "Every time"). The two choices are kept by the hub per device
// (GET / PUT /devices/{id}/prefs, lib/notify.ts), as the phone's are. One "Browser notifications" switch owns both the page's
// notifications and, where this browser and hub support it, their Web Push subscription (#18024). A push failure leaves the
// page's notifications on and says why. The "Alert sound" switch sits here too (#4057): it is this browser's alone
// (lib/attention.ts), so it shows while the hub's prefs load, and it follows them. In the desktop app on a Mac,
// "Show at the MacBook notch" follows (#7669, DesktopIslandSettings.tsx). Last, after the note that the rest is this browser's:
// low-distraction mode, the hub's switch for every device (#8157, LowDistractionSettings.tsx), and the hub-wide
// Extension alerts per category (#13402, ExtensionAlertSettings.tsx), shown only when the hub announces the feature.
import { useCallback, useEffect, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { errorText, isAbort } from "../../lib/api";
import { setAttentionSoundEnabled, useAttentionSoundSetting } from "../../lib/attention";
import { DEFAULT_QUIET, durationText, loadNotifyPrefs, notifyPrefsGeneration, saveNotifyPrefs, setSystemNotify, setSystemNotifyAlways, useNotifyPrefs, useNotifyPrefsGeneration, useSystemNotify, type DonePref, type Permission, type QuietHours } from "../../lib/notify";
import { Button, cx, Loading, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { LowDistractionSettings } from "./LowDistractionSettings";
import { ExtensionAlertSettings } from "./ExtensionAlertSettings";
import { Group, Pill, Row, Switch } from "./SettingsParts";
// Keep Web Push after LowDistractionSettings: their lazy preload order also changes App's measured first-screen bytes.
import { loadWebPush, turnOffWebPush, turnOnWebPush, useWebPush, WebPushError, webPushFlag, webPushSupport } from "../../lib/web-push";
import { WebPushSettings } from "./WebPushSettings";
import { DesktopIslandSettings } from "./DesktopIslandSettings";
import { UrgentCallRingSettings } from "./UrgentCallRingSettings";

const DONE: { v: DonePref; key: string }[] = [
  { v: "off", key: "settings-notifications.done_off" },
  { v: "long", key: "settings-notifications.done_long" },
  { v: "always", key: "settings-notifications.done_always" },
];

/** This browser's time zone, kept with the window so the hub reads it as this browser does. */
function browserZone(): string | undefined {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
  } catch {
    return undefined;
  }
}

/** "23:00" as this language writes a time of day ("11:00 PM" in English), as the time fields show it. */
function clockText(hhmm: string): string {
  const [h, m] = hhmm.split(":").map(Number);
  return formatDate(new Date(2000, 0, 1, h, m), { timeStyle: "short" });
}

const timeClass =
  "h-8 w-28 rounded-control bg-field px-2.5 text-[12.5px] tabular-nums text-ink shadow-inset-field outline-none focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

function permissionHint(p: Permission, on: boolean, always: boolean): string | undefined {
  if (p === "unsupported") return t("settings-notifications.system_unsupported");
  if (p === "denied") return t("settings-notifications.system_denied_short");
  if (p === "default" || !on) return t("settings-notifications.system_ask");
  return t(always ? "settings-notifications.system_on_always" : "settings-notifications.system_on");
}

function systemFooter(p: Permission, active: boolean, always: boolean): string {
  if (p === "denied") return t("settings-notifications.system_denied");
  return t(active && always ? "settings-notifications.system_footer_always" : "settings-notifications.system_footer");
}

function pushFailure(e: unknown): string {
  if (e instanceof WebPushError) return t(e.reason === "denied" ? "settings-notifications.webpush_denied" : "settings-notifications.webpush_no_worker");
  return t("settings-notifications.webpush_auto_failed", { error: errorText(e) });
}

export function NotificationSettings() {
  const prefs = useNotifyPrefs();
  const generation = useNotifyPrefsGeneration();
  const system = useSystemNotify();
  const sound = useAttentionSoundSetting();
  const [pushSupport] = useState(webPushSupport);
  const push = useWebPush();
  const [loaded, setLoaded] = useState<{ generation: typeof generation; state: "loading" | "ready" | { error: string } }>({ generation, state: "loading" });
  const state = loaded.generation === generation ? loaded.state : "loading";
  const [asking, setAsking] = useState(false);
  const reconciled = useRef(false);

  const load = useCallback(() => {
    setLoaded({ generation, state: "loading" });
    loadNotifyPrefs().then(
      () => { if (generation === notifyPrefsGeneration()) setLoaded({ generation, state: "ready" }); },
      (e) => { if (generation === notifyPrefsGeneration() && !isAbort(e)) setLoaded({ generation, state: { error: errorText(e) } }); },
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
    // Reconcile the two independent choices older versions could leave behind, without asking for permission on load.
    if (system.on && pushSupport !== "ok") {
      reconciled.current = true;
      return;
    }
    reconciled.current = true;
    if (!system.on && pushOptIn) {
      void setSystemNotify(true).catch((e) => toast(t("settings-notifications.system_toggle_failed", { error: errorText(e) }), "error"));
    }
    if (pushSupport === "ok" && !push.hubMissing && !push.status?.subscribed) void turnOnWebPush().catch((e) => toast(pushFailure(e), "error"));
  }, [asking, system.on, system.permission, push.loaded, push.hubMissing, push.status?.subscribed, pushSupport]);

  const save = (patch: Parameters<typeof saveNotifyPrefs>[0]) => saveNotifyPrefs(patch).catch((e) => {
    if (!isAbort(e)) toast(t("settings-notifications.save_failed", { error: errorText(e) }), "error");
  });

  const toggleSystem = async (on: boolean) => {
    reconciled.current = true; // An explicit choice supersedes legacy reconciliation, including after a failed attempt.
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
          // A status read already in flight may be older than this subscription. Finish a read of our own first.
          const current = push.loaded ? push : await loadWebPush();
          if (!current.hubMissing && !current.status?.subscribed) await turnOnWebPush();
        } catch (e) {
          // Local notifications remain on when background delivery is unavailable.
          toast(pushFailure(e), "error");
        }
      } else if (pushSupport === "ok" || push.status?.subscribed || webPushFlag()) {
        try {
          await turnOffWebPush();
        } catch (e) {
          toast(t("settings-notifications.webpush_toggle_failed", { error: errorText(e) }), "error");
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
  const saveQuiet = (patch: Partial<QuietHours>) => void save({ quiet: { ...quiet, tz: browserZone(), ...patch } });
  const long = durationText(prefs.long_turn_seconds, {
    s: (count) => t("settings-notifications.seconds", { count }),
    m: (count) => t("settings-notifications.minutes", { count }),
  });

  return (
    <>
      <Group title={t("settings-notifications.system_title")} anchor="system" footer={systemFooter(system.permission, browserActive, system.always)}>
        <Row icon="bell" anchor="notify-system" label={t("settings-notifications.system")} hint={permissionHint(system.permission, browserActive, system.always)}>
          {system.permission === "denied" && <Pill tone="orange">{t("settings-notifications.denied_pill")}</Pill>}
          <Switch
            on={browserActive}
            onChange={(on) => void toggleSystem(on)}
            disabled={asking || push.working || system.permission === "unsupported" || (system.permission === "denied" && !pushActive)}
            label={t("settings-notifications.system")}
          />
        </Row>
        {/* depends on the page's own notifications (#2451): reads off and can't be changed until they go out */}
        <Row icon="appWindow" anchor="notify-system-always" label={t("settings-notifications.system_always")} hint={t(systemActive ? "settings-notifications.system_always_hint" : "settings-notifications.system_always_needs")}>
          <Switch on={systemActive && system.always} onChange={setSystemNotifyAlways} disabled={!systemActive} label={t("settings-notifications.system_always")} />
        </Row>
        <WebPushSettings active={browserActive} support={pushSupport} state={push} permission={system.permission} />
      </Group>

      <DesktopIslandSettings />

      <UrgentCallRingSettings />

      <Group footer={t("settings-notifications.sound_footer")}>
        <Row icon="volume" anchor="notify-sound" label={t("settings-notifications.sound")} hint={t("settings-notifications.sound_hint")}>
          <Switch on={sound} onChange={setAttentionSoundEnabled} label={t("settings-notifications.sound")} />
        </Row>
      </Group>

      {state === "loading" && (
        <div className="mb-6 flex justify-center py-6">
          <Loading />
        </div>
      )}
      {typeof state === "object" && (
        <Group>
          <Row label={t("settings-notifications.load_failed")} hint={state.error}>
            <Button tone="secondary" onClick={load}>
              {t("settings-notifications.retry")}
            </Button>
          </Row>
        </Group>
      )}

      {ready && (
        <>
          <Group footer={t("settings-notifications.input_footer")}>
            <Row icon="hand" anchor="notify-input" label={t("settings-notifications.input")} hint={t("settings-notifications.input_hint")}>
              <Switch on={prefs.input} onChange={(input) => void save({ input })} label={t("settings-notifications.input")} />
            </Row>
          </Group>

          <Group title={t("settings-notifications.done_title")} anchor="done" footer={t("settings-notifications.done_footer", { long })}>
            <div role="radiogroup" aria-label={t("settings-notifications.done_title")} className="divide-y divide-line">
              {DONE.map((o) => {
                const on = prefs.done === o.v;
                return (
                  <button
                    key={o.v}
                    type="button"
                    role="radio"
                    aria-checked={on}
                    onClick={() => !on && void save({ done: o.v })}
                    className="flex w-full items-center gap-3 whitespace-nowrap px-4 py-2.5 text-left transition-colors hover:bg-hover pointer-coarse:min-h-11"
                  >
                    <span className="min-w-0 flex-1 truncate text-[13px] text-ink">{t(o.key)}</span>
                    <span
                      aria-hidden
                      className={cx(
                        "flex size-[18px] shrink-0 items-center justify-center rounded-full transition-[background-color,box-shadow] duration-150",
                        on ? "bg-accent text-white" : "shadow-[inset_0_0_0_1.5px_var(--line-strong)]",
                      )}
                    >
                      {on && <Icon name="check" size={11} stroke={3} />}
                    </span>
                  </button>
                );
              })}
            </div>
          </Group>

          <Group footer={t("settings-notifications.quiet_footer")}>
            <Row
              icon="moon"
              anchor="notify-quiet"
              label={t("settings-notifications.quiet")}
              hint={quiet.enabled ? t("settings-notifications.quiet_range", { start: clockText(quiet.start), end: clockText(quiet.end) }) : t("settings-notifications.quiet_hint")}
            >
              <Switch on={quiet.enabled} onChange={(enabled) => saveQuiet({ enabled })} label={t("settings-notifications.quiet")} />
            </Row>
            {quiet.enabled && (
              <>
                <Row label={t("settings-notifications.quiet_start")}>
                  <input
                    type="time"
                    className={timeClass}
                    aria-label={t("settings-notifications.quiet_start")}
                    value={quiet.start}
                    onChange={(e) => e.target.value && saveQuiet({ start: e.target.value.slice(0, 5) })}
                  />
                </Row>
                <Row label={t("settings-notifications.quiet_end")}>
                  <input
                    type="time"
                    className={timeClass}
                    aria-label={t("settings-notifications.quiet_end")}
                    value={quiet.end}
                    onChange={(e) => e.target.value && saveQuiet({ end: e.target.value.slice(0, 5) })}
                  />
                </Row>
              </>
            )}
          </Group>
        </>
      )}

      <p className="px-1 text-[11.5px] leading-relaxed text-ink-3">{t("settings-notifications.device_note")}</p>

      {/* the hub's, for every device (#8157): after the note that says the rows above are this browser's */}
      <div className="mt-6">
        <LowDistractionSettings />
      </div>

      {/* Extension alerts (#13402): the owner-wide mute per declared alert category, after the other hub-wide rows;
          the component renders nothing unless the hub announces extension_notify_categories and the list is non-empty. */}
      <ExtensionAlertSettings />
    </>
  );
}
