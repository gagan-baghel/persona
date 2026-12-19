// Settings › Notifications › Browser notifications (#18024): the closed-page delivery status and test that belong to the
// unified switch in NotificationSettings. This component deliberately has no switch of its own. The browser subscribes
// when that switch turns on where Web Push is supported; elsewhere these rows explain the local-only fallback (#7459).
import { useEffect, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { errorText } from "../../lib/api";
import { sendTestPush, type WebPushState, type WebPushSupport } from "../../lib/web-push";
import { Button, toast } from "../../ui/atoms";
import { Pill, Row } from "./SettingsParts";

const SUPPORT_KEY: Record<Exclude<WebPushSupport, "ok">, string> = {
  "desktop-app": "settings-notifications.webpush_desktop_app",
  dev: "settings-notifications.webpush_dev",
  subpath: "settings-notifications.webpush_subpath",
  insecure: "settings-notifications.webpush_insecure",
  "home-screen": "settings-notifications.webpush_home_screen",
  unsupported: "settings-notifications.webpush_unsupported",
};

type Permission = NotificationPermission | "unsupported";

/** The closed-page row's second line: why it is unavailable, or how its subscription stands. */
export function webPushHint(support: WebPushSupport, s: WebPushState, permission: Permission): string {
  if (support !== "ok") return t(SUPPORT_KEY[support]);
  if (s.hubMissing) return t("settings-notifications.webpush_old_hub");
  if (!s.loaded) return t("settings-notifications.webpush_loading");
  if (permission === "denied") return t("settings-notifications.webpush_denied");
  const st = s.status;
  if (s.error && !st?.subscribed) return t("settings-notifications.webpush_auto_failed", { error: s.error });
  if (s.working) return t("settings-notifications.webpush_loading");
  if (!st?.subscribed) return t("settings-notifications.webpush_off");
  if (st.failed_at) return t("settings-notifications.webpush_failed", { error: st.error ?? "" });
  if (st.current === false) return t("settings-notifications.webpush_renewing");
  const service = st.service || st.host || "";
  if (st.last_ok_at) return t("settings-notifications.webpush_on_last", { service, time: formatDate(st.last_ok_at, { dateStyle: "medium", timeStyle: "short" }) });
  return t("settings-notifications.webpush_on", { service });
}

export function WebPushSettings({ active, support, state: s, permission }: { active: boolean; support: WebPushSupport; state: WebPushState; permission: Permission }) {
  const on = !!s.status?.subscribed;
  const usable = support === "ok" && s.loaded && !s.hubMissing;
  const [testing, setTesting] = useState(false);
  const mountedRef = useRef(true);
  const testingRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);

  const test = async () => {
    if (testingRef.current || s.working) return;
    testingRef.current = true;
    setTesting(true);
    try {
      await sendTestPush();
      if (!mountedRef.current) return;
      toast(t("settings-notifications.webpush_test_sent"));
    } catch (e) {
      if (!mountedRef.current) return;
      toast(t("settings-notifications.webpush_test_failed", { error: errorText(e) }), "error");
    } finally {
      testingRef.current = false;
      if (mountedRef.current) setTesting(false);
    }
  };

  if (!active) return null;
  return (
    <>
      <Row icon="send" anchor="web-push" label={t("settings-notifications.webpush_title")} hint={webPushHint(support, s, permission)} wrapHint>
        {on && s.status?.failed_at ? <Pill tone="orange">{t("settings-notifications.webpush_failed_pill")}</Pill> : undefined}
      </Row>
      {on && usable && (
        <Row label={t("settings-notifications.webpush_test_label")} hint={t("settings-notifications.webpush_test_hint")} wrapHint>
          <Button tone="secondary" onClick={() => void test()} disabled={s.working || testing} busy={s.working || testing}>
            {t("settings-notifications.webpush_test")}
          </Button>
        </Row>
      )}
    </>
  );
}
