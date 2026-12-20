import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { navigate } from "../../lib/router";
import { dismissHubNotice, extractConflictUpdateStatus, hubNoticeKey, hubNoticeText, hubNoticeTitle, setHubUpdateSettings, startHubUpdate, type HubNotice, type HubUpdateStatus } from "../../lib/hub-update";
import { Spinner, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export default function HubNoticeView({ notice, onNavigate, onStatus, onDismiss }: {
  notice: HubNotice;
  onNavigate?: () => void;
  onStatus: (status: HubUpdateStatus) => void;
  onDismiss: (dismissed: string[]) => void;
}) {
  function openSettings() {
    navigate("/settings?tab=hub");
    onNavigate?.();
  }
  async function update(request: Promise<HubUpdateStatus>) {
    try {
      onStatus(await request);
    } catch (error) {
      const conflict = extractConflictUpdateStatus(error);
      if (conflict) {
        onStatus(conflict);
        openSettings();
        return;
      }
      toast(errorText(error), "error");
    }
  }
  const warn =
    notice.kind === "rolled_back"
    || notice.kind === "client_compat_paused"
    || notice.kind === "client_compat_warning"
    || notice.kind === "upgrade_blocked";
  const showReview =
    notice.kind === "client_compat_paused"
    || notice.kind === "client_compat_warning"
    || notice.kind === "upgrade_blocked";
  const key = hubNoticeKey(notice);
  const title = hubNoticeTitle(notice);
  const action = "inline-flex h-6 shrink-0 items-center whitespace-nowrap rounded-control px-1.5 text-label font-medium text-accent-ink transition-colors hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent motion-reduce:transition-none [@media(pointer:coarse)]:min-h-11 [@media(pointer:coarse)]:px-2";
  return (
    <div
      data-testid="hub-notice"
      data-kind={notice.kind}
      className="relative z-10 flex shrink-0 flex-nowrap items-center gap-1 border-t border-line px-2.5 py-1 [@media(pointer:coarse)]:min-h-11"
    >
      <button
        type="button"
        onClick={openSettings}
        title={title}
        aria-label={title}
        aria-live="polite"
        className="flex h-6 min-w-0 flex-1 items-center gap-1.5 rounded-control px-1 text-left transition-colors hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent motion-reduce:transition-none [@media(pointer:coarse)]:min-h-11"
      >
        <span className={`flex size-3.5 shrink-0 items-center justify-center ${warn ? "text-orange" : "text-accent-ink"}`}>
          {notice.kind === "updating" ? <Spinner size={11} /> : <Icon name={warn ? "warning" : "retry"} size={12} stroke={2.2} />}
        </span>
        <span className="min-w-0 flex-1 truncate text-label leading-tight text-ink-2">{hubNoticeText(notice)}</span>
      </button>
      {notice.kind === "auto_on" && (
        <>
          <button type="button" data-testid="hub-notice-auto-off" onClick={() => void update(setHubUpdateSettings({ auto: false }))} className={action}>{t("lib-hub-update.notice_turn_off")}</button>
          <button type="button" data-testid="hub-notice-seen" onClick={() => void update(setHubUpdateSettings({ auto_notice_seen: true }))} className={action}>{t("lib-hub-update.notice_got_it")}</button>
        </>
      )}
      {showReview && (
        <button type="button" data-testid="hub-notice-review" onClick={openSettings} className={action}>{t("lib-hub-update.notice_review")}</button>
      )}
      {notice.kind === "available" && (
        <button type="button" data-testid="hub-notice-update" onClick={() => void update(startHubUpdate(false))} className={action}>{t("lib-hub-update.notice_update")}</button>
      )}
      {key && (
        <button
          type="button"
          data-testid="hub-notice-dismiss"
          aria-label={t("lib-hub-update.notice_dismiss")}
          title={t("lib-hub-update.notice_dismiss")}
          onClick={() => onDismiss(dismissHubNotice(key))}
          className="inline-grid size-6 shrink-0 place-items-center rounded-control text-ink-3 transition-colors hover:bg-hover hover:text-ink-2 focus-visible:outline-2 focus-visible:outline-accent motion-reduce:transition-none [@media(pointer:coarse)]:size-11"
        >
          <Icon name="x" size={12} stroke={2} />
        </button>
      )}
    </div>
  );
}
