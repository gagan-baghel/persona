// Send now on a queued message (#6088), and the one case it cannot go in yet: background work holds the
// conversation's current request open and the message cannot join it (an Antigravity conversation whose new message
// needs other settings, #32474). The hub's refusal names the background tasks; the owner chooses whether to stop them
// and send now (the queue stays and this message goes in as a new turn) or to keep it queued until they end.
import { t } from "../../i18n";
import { api, ApiError, errorText, sessionPath } from "../../lib/api";
import { askConfirm } from "../../ui/confirm";

/** Sends the queue's head now. When background work holds it back, asks whether to stop that work and send; false
 *  when the owner keeps it queued instead. Any other failure is thrown. */
export async function sendQueuedNow(mid: string, sid: string): Promise<boolean> {
  const path = `${sessionPath(mid, sid)}/queue/send-now`;
  try {
    await api(path, { method: "POST", json: {} });
    return true;
  } catch (e) {
    if (!(e instanceof ApiError) || e.body.reason !== "background_tasks") throw e;
    const ok = await askConfirm({
      title: t("chat-queuepanel.stop_background_title"),
      message: t("chat-queuepanel.stop_background_body", { reason: errorText(e) }),
      confirmLabel: t("chat-queuepanel.stop_background_confirm"),
    });
    if (ok) await api(path, { method: "POST", json: { stop_background: true } });
    return ok;
  }
}
