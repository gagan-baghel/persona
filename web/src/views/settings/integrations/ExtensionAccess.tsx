import { t } from "../../../i18n";
import { tRich } from "../../../i18n/rich";
import { useAdminReachable } from "../../../lib/admin-reach";
import { permissionDetail, permissionTitle, sandboxState, type ExtensionPermission, type ExtensionSandbox } from "../../../lib/extensions";
import { ago } from "../../../lib/format";
import type { ScopedAssistantClient } from "../../../lib/scoped-assistant-api";
import { Button, cx, Dialog } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { SettingsHint } from "../SettingsParts";

export function SandboxGroup({ s, id, name, client }: { s: ExtensionSandbox; id: string; name: string; client: ScopedAssistantClient }) {
  const e = s.egress;
  const blocked = e?.denied ?? 0;
  // Outside the hub's admin scope the admin page does not exist from this browser: say where to open it instead of
  // linking to the web client's "page not found" (#21792).
  const adminHere = useAdminReachable();
  return (
    <div className="divide-y divide-line">
      <div className="flex items-start gap-3 px-4 py-2.5">
        <Icon name={s.enabled ? "lock" : "unlock"} size={14} className={cx("mt-0.5 shrink-0", s.active ? "text-green" : s.enabled ? "text-orange" : "text-ink-3")} />
        <div className="min-w-0 flex-1">
          <div className="text-meta text-ink">{sandboxState(s)}</div>
          {s.why && <div className="mt-0.5 text-submeta leading-snug break-words text-ink-3">{s.why}</div>}
        </div>
      </div>
      {e && (
        <div className="flex items-center gap-3 px-4 py-2.5" data-sandbox-egress>
          <span className="min-w-0 flex-1 text-meta text-ink">{t("settings-extensions.sandbox_network")}</span>
          <span className="shrink-0 text-label whitespace-nowrap tabular-nums">
            <span className="text-green">{t("settings-extensions.sandbox_allowed_count", { count: e.allowed ?? 0 })}</span>
            <span className="text-ink-3"> · </span>
            <span className={blocked ? "text-red" : "text-ink-3"}>{t("settings-extensions.sandbox_blocked_count", { count: blocked })}</span>
          </span>
        </div>
      )}
      {e?.last_denied && (
        <div className="px-4 py-2.5" data-sandbox-blocked>
          <div className="flex items-start gap-2.5 rounded-control bg-orange-tint px-3 py-2.5">
            <Icon name="warning" size={14} className="mt-0.5 shrink-0 text-orange" />
            <div className="min-w-0 flex-1">
              <p className="text-meta leading-snug break-words text-ink">
                {tRich("settings-extensions.sandbox_blocked_sentence", { name, host: <span className="font-mono text-label select-text">{e.last_denied}</span> })}
              </p>
              {e.denied_at && <p className="mt-0.5 text-submeta text-ink-3">{ago(e.denied_at)}</p>}
              {adminHere === false ? (
                <p className="mt-1.5 text-submeta leading-snug break-words text-ink-2" data-sandbox-admin-elsewhere>
                  {t("settings-extensions.sandbox_admin_elsewhere", { name })}
                </p>
              ) : (
                <Button tone="secondary" icon="external" className="mt-2" onClick={() => window.open(client.adminUrl(`extensions?extension=${encodeURIComponent(id)}#network`), "_blank", "noopener")}>
                  {t("settings-extensions.sandbox_go_admin")}
                </Button>
              )}
            </div>
          </div>
        </div>
      )}
      {e && <SettingsHint>{t("settings-extensions.sandbox_footer")}</SettingsHint>}
    </div>
  );
}

/** Plain-language confirmation before revoking all implied event grants for an extension (#19652). */
export function StopImpliedEventsDialog({ name, busy, disabled = false, onClose, onConfirm }: {
  name: string;
  busy: boolean;
  disabled?: boolean;
  onClose: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog
      open
      title={t("settings-extensions.permission_implied_events_stop_title", { name })}
      onClose={() => !busy && onClose()}
      footer={
        <>
          <Button tone="quiet" disabled={busy} onClick={onClose}>{t("common.cancel")}</Button>
          <Button tone="danger" busy={busy} disabled={busy || disabled} onClick={onConfirm}>{t("settings-extensions.permission_implied_events_stop")}</Button>
        </>
      }
    >
      <p className="text-ink-2">{t("settings-extensions.permission_implied_events_stop_body")}</p>
    </Dialog>
  );
}

/** What an extension may do, in user-facing terms: internal point keys and socket filenames stay behind the explanation. */
export function Permissions({
  permissions,
  onStopImpliedEvents,
  stoppingImpliedEvents = false,
  stopDisabled = false,
}: {
  permissions: ExtensionPermission[];
  onStopImpliedEvents?: () => void;
  stoppingImpliedEvents?: boolean;
  stopDisabled?: boolean;
}) {
  return (
    <div className="divide-y divide-line">
      <div className="px-4 pt-2.5 pb-1 text-label font-medium text-ink-3">{t("settings-extensions.permissions_title")}</div>
      {permissions.map((perm) => {
        const canStop = perm.key === "implied_events" && !!onStopImpliedEvents;
        return (
          <div key={perm.key} className={cx("px-4 py-2.5", canStop && "flex items-start gap-3")} data-permission-key={perm.key}>
            <div className={cx(canStop && "min-w-0 flex-1")}>
              <div className="text-meta text-ink">{permissionTitle(perm)}</div>
              {permissionDetail(perm) && <div className="mt-0.5 text-submeta leading-snug break-words text-ink-3">{permissionDetail(perm)}</div>}
            </div>
            {canStop && (
              <Button
                tone="quiet"
                className="shrink-0 whitespace-nowrap"
                disabled={stopDisabled || stoppingImpliedEvents}
                onClick={onStopImpliedEvents}
              >
                {t("settings-extensions.permission_implied_events_stop")}
              </Button>
            )}
          </div>
        );
      })}
      {permissions.some((perm) => perm.key === "network") && <SettingsHint>{t("settings-extensions.permission_network_hint")}</SettingsHint>}
      <SettingsHint>{t("settings-extensions.permissions_footer")}</SettingsHint>
    </div>
  );
}
