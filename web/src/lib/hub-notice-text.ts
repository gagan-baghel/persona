// Notice copy loads with the notice view, after the full locale catalog is ready.
import { t } from "../i18n";
import type { HubNotice } from "./hub-update";

/** Whether a hub version string belongs to the rolling web-dev channel. */
export function isWebDevVersion(version: string): boolean {
  return version.startsWith("web-dev-");
}

export function hubNoticeText(notice: HubNotice): string {
  if (notice.kind === "rolled_back") return notice.why;
  if (notice.kind === "client_compat_paused") {
    return notice.count > 0
      ? t("lib-hub-update.notice_client_compat_paused_count", { count: notice.count })
      : t("lib-hub-update.notice_client_compat_paused");
  }
  if (notice.kind === "client_compat_warning") {
    return notice.count > 0
      ? t("lib-hub-update.notice_client_compat_warning_count", { count: notice.count })
      : t("lib-hub-update.notice_client_compat_warning");
  }
  if (notice.kind === "available" && isWebDevVersion(notice.version)) {
    return t("lib-hub-update.notice_available_dev");
  }
  return t(`lib-hub-update.notice_${notice.kind}`, notice);
}

/** Full tooltip / accessible label for the sidebar notice, keeping the raw version and Settings destination. */
export function hubNoticeTitle(notice: HubNotice): string {
  const detail = notice.kind === "rolled_back"
    ? notice.why
    : notice.kind === "client_compat_paused"
      ? (notice.count > 0
        ? t("lib-hub-update.notice_detail_client_compat_paused_count", { version: notice.version, count: notice.count })
        : t("lib-hub-update.notice_detail_client_compat_paused", { version: notice.version }))
      : notice.kind === "client_compat_warning"
        ? (notice.count > 0
          ? t("lib-hub-update.notice_detail_client_compat_warning_count", { version: notice.version, count: notice.count })
          : t("lib-hub-update.notice_detail_client_compat_warning", { version: notice.version }))
        : t(`lib-hub-update.notice_detail_${notice.kind}`, notice);
  return `${detail} · ${t("lib-hub-update.notice_open")}`;
}
