// "Computer control" on a Mac's page while the hub's extension cua is on (docs/extensions/computer-use.md, iOS ComputerSection): the switch that
// lets the assistant operate it through Cua Driver, and whether it can now. What is missing comes with what to do:
// "Install Cua Driver" (after a confirmation) when it is not there, "Grant access" when a permission is missing (macOS asks on the
// Mac's own screen), the node's progress while it works, and how to turn on Screen Sharing while it is off. The live screen
// itself (/screen/<mid>) is the page's "View screen" button (MachineDetail), whatever Cua Driver's state; while macOS asks
// for access, the section points to it to click Allow from here. The hub is asked again
// when the page opens, and every 2 s while a job runs and the tab is shown.
import { useState } from "react";
import { computerView, computerWatching, GRANT_HINT, NO_SCREEN_SHARING, type ComputerAction, type MachineComputer } from "../../lib/computer";
import { Button, cx, Dialog, EASE, Spinner } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Switch } from "../settings/SettingsParts";
import { t } from "../../i18n";
import { AllowedComputerApps } from "./AllowedComputerApps";
import { useMachineExtensionControl } from "./useMachineExtensionControl";

export function ComputerSection({ mid, computer, online, manager }: { mid: string; computer: MachineComputer; online: boolean; manager?: string }) {
  const [confirmInstall, setConfirmInstall] = useState(false);
  const { shown, enabled, saving, acting, toggle, postAction } = useMachineExtensionControl({
    mid,
    resource: "computer",
    initial: computer,
    online,
    pollEvery: (s) => (computerWatching(s, online) ? 2000 : 0),
    toggleError: (on, error) =>
      on ? t("machines-computersection.turn_on_failed", { error }) : t("machines-computersection.turn_off_failed", { error }),
  });

  const v = computerView(shown, online);
  // Screen Sharing as the machine list has it: the top bar's "View screen" reads the same answer (showsScreen), so the
  // section never says to turn it on while that link is up, nor the other way round.
  const sharing = !!computer.screen_sharing;
  const allowing = v.kind === "granted" || (v.kind === "running" && shown.job?.kind === "grant");
  const action = (title: string, what: ComputerAction, prominent = false) => (
    <Button tone={prominent ? "primary" : "secondary"} busy={acting} onClick={() => (what === "install" ? setConfirmInstall(true) : void postAction(what))}>
      {title}
    </Button>
  );

  return (
    <section data-testid="computer-section">
      <div className="mb-2.5 flex min-h-7 items-center gap-2 px-1">
        <h2 className="text-meta font-medium text-ink">{t("machines-computersection.title")}</h2>
      </div>
      <div className="overflow-hidden rounded-card bg-surface shadow-card" style={{ animation: `fade-up 420ms ${EASE} both` }}>
        <div className="flex items-center gap-3 px-4 py-3">
          <div className="min-w-0 flex-1">
            <div className="truncate text-meta text-ink">{t("machines-computersection.allow")}</div>
            <div className="mt-0.5 truncate text-submeta text-ink-3">
              {t(shown.backend === "lcu" ? "machines-computersection.allow_detail_lcu" : "machines-computersection.allow_detail")}
            </div>
          </div>
          {saving && <Spinner />}
          <Switch on={enabled} onChange={(on) => void toggle(on)} disabled={saving || !online} label={t("machines-computersection.allow")} />
        </div>
        {v.kind !== "off" && (
          <div className="flex flex-col items-start gap-2.5 border-t border-line px-4 py-3">
            {v.kind === "offline" && <Line text={t("machines-computersection.offline")} />}
            {v.kind === "running" && (
              <>
                <p className="flex items-center gap-2 text-tree-row text-ink-2" role="status">
                  <Spinner />
                  {v.text}
                </p>
                {v.cancel && action(t("common.cancel"), "cancel")}
              </>
            )}
            {v.kind === "install" && (
              <>
                <Line text={v.text} />
                <p className="text-submeta leading-relaxed text-ink-3">
                  {t(shown.backend === "lcu" ? "machines-computersection.install_detail_lcu" : "machines-computersection.install_detail")}
                </p>
                {action(
                  v.retry
                    ? t("machines-computersection.reinstall")
                    : t(shown.backend === "lcu" ? "machines-computersection.install_title_lcu" : "machines-computersection.install_title"),
                  "install",
                  true,
                )}
              </>
            )}
            {v.kind === "granted" && (
              <>
                <Line text={GRANT_HINT} />
                {action(t("machines-computersection.ask_again"), "grant")}
              </>
            )}
            {v.kind === "grant" && (
              <>
                <Line text={v.text} />
                {action(t("machines-computersection.grant"), "grant", true)}
              </>
            )}
            {v.kind === "ready" && <Line text={v.text} ok />}
            {v.kind === "unknown" && <Line text={v.text} />}
            {v.kind !== "offline" && !sharing && <p className="text-submeta leading-relaxed text-ink-3">{NO_SCREEN_SHARING}</p>}
            {allowing && sharing && <p className="text-submeta leading-relaxed text-ink-3">{t("machines-computersection.allow_from_here")}</p>}
          </div>
        )}
        <AllowedComputerApps mid={mid} manager={manager} />
      </div>
      <Dialog
        open={confirmInstall}
        onClose={() => setConfirmInstall(false)}
        title={t(shown.backend === "lcu" ? "machines-computersection.install_title_lcu" : "machines-computersection.install_title")}
        footer={
          <>
            <Button tone="quiet" onClick={() => setConfirmInstall(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              tone="primary"
              onClick={() => {
                setConfirmInstall(false);
                void postAction("install");
              }}
            >
              {t("machines-computersection.install")}
            </Button>
          </>
        }
      >
        <p className="text-tree-row leading-relaxed text-ink-2">
          {t(shown.backend === "lcu" ? "machines-computersection.install_confirm_lcu" : "machines-computersection.install_confirm")}
        </p>
      </Dialog>
    </section>
  );
}

function Line({ text, ok }: { text: string; ok?: boolean }) {
  return (
    <p className="flex items-start gap-2 text-tree-row" role="status">
      <span className={cx("mt-[3px] flex size-3.5 shrink-0 items-center justify-center rounded-full", ok ? "bg-green-tint text-green" : "bg-orange-tint text-orange")}>
        <Icon name={ok ? "check" : "info"} size={9} stroke={2.8} />
      </span>
      <span className={cx("min-w-0 break-words", ok ? "text-ink" : "text-ink-2")}>{text}</span>
    </p>
  );
}
