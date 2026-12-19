// Ultracode controls used only by New Agent and the model panel, which already load on demand. The workflow mark,
// plan chip and resume-lost notice stay in Ultracode.tsx for cold callers.
import { useState } from "react";
import { t } from "../../i18n";
import type { Session } from "../../lib/types";
import {
  quotaAge, quotaText, quotaWarnShown, setUltracode, ULTRACODE, ultracodeQuota, ultracodeSwitch, useUltracodeAsk,
  type UltracodeQuota,
} from "../../lib/ultracode";
import { useUsageWindows } from "../../lib/usage-windows";
import { cx, Spinner, Switch } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

/** The Claude subscription's 5-hour and weekly use under the switch (#2432's windows), one line, and past 80% a
 *  warning when `warn` (a switch that is on or can simply be turned on; not under a reason it can't, nor while it is
 *  being turned off). Nothing without data. */
export function UltracodeQuotaLine({ warn = true, className }: { warn?: boolean; className?: string }) {
  return <QuotaLine quota={ultracodeQuota(useUsageWindows())} warn={warn} className={className} />;
}

/** The line itself. Numbers the hub marked out of date fade and say so with their age, as the usage bars do (#1906):
 *  use only grows, so an old 62% may be past 80% by now. */
export function QuotaLine({ quota, warn, className, now }: { quota: UltracodeQuota | null; warn: boolean; className?: string; now?: number }) {
  if (!quota) return null;
  const age = quotaAge(quota, now);
  return (
    <div data-ultracode-quota className={cx("flex flex-col gap-0.5 text-[11px] leading-snug", className)}>
      <span className={cx("truncate text-ink-3 tabular-nums", quota.stale && "opacity-70")}>{t("ultracode.quota", { name: quota.name, windows: quotaText(quota) })}</span>
      {age && <span data-ultracode-quota-stale className="truncate text-ink-3 opacity-70">{age}</span>}
      {warn && quota.warn && <span data-ultracode-quota-warn className="text-orange">{t("ultracode.quota_warn")}</span>}
    </div>
  );
}

/** The switch's head: the mark, the name and the switch, one line. Grayed, its track keeps a hairline: the shared
 *  switch's 50% on a white card all but vanishes, and here it sits beside the reason it can't be used. */
function SwitchHead({ on, disabled, busy, onChange }: { on: boolean; disabled: boolean; busy?: boolean; onChange: (on: boolean) => void }) {
  return (
    <div className="flex items-center gap-2">
      <Icon name="layers" size={13} stroke={2.2} className="shrink-0 text-ai" />
      <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium text-ink">{ULTRACODE}</span>
      {busy && <Spinner size={11} />}
      <Switch on={on} disabled={disabled} onChange={onChange} label={ULTRACODE} className="disabled:shadow-[inset_0_0_0_1px_var(--ink-3)]" />
    </div>
  );
}

/** The row under the controls of the model panel's flyout for the model that runs (its `currentExtra`, #5032): the switch
 *  applies at once (its own request, never part of a pick); Enter / Space on it are its own. A failure, a refusal too,
 *  puts it back and says why under it until the next try; the node's own reason (`ultracode_note`) is already the line,
 *  so a failure that only repeats it is not said twice. */
export function UltracodeSwitchRow({ session }: { session: Session }) {
  const ask = useUltracodeAsk(session);
  const sw = ultracodeSwitch(session, ask);
  const [error, setError] = useState("");
  const toggle = async (on: boolean) => {
    setError("");
    const r = await setUltracode(session, on);
    if (!r.ok && r.error.trim() !== (session.ultracode_note ?? "").trim()) setError(t("ultracode.failed", { error: r.error }));
  };
  return (
    // in the model panel's bottom bar, which draws the line above it (it drew a second one, 2026-12-02)
    <div data-popover-switch data-testid="ultracode-row" className="px-2">
      <SwitchHead on={sw.on} disabled={sw.disabled} busy={ask?.sending} onChange={(on) => void toggle(on)} />
      <p data-ultracode-line className={cx("mt-1 pl-[21px] text-[11px] leading-snug break-words", sw.caution ? "text-orange" : "text-ink-3")}>{sw.line}</p>
      {error && <p role="alert" className="mt-1 pl-[21px] text-[11px] leading-snug break-words text-red">{error}</p>}
      <UltracodeQuotaLine warn={quotaWarnShown(sw)} className="mt-1 pl-[21px]" />
    </div>
  );
}

/** The same switch for an agent about to start: in "New agent", under "Thinking effort" (off each time the sheet opens,
 *  never remembered), and for each task in a plan's "Edit" (#12). `blocked`: why this computer can't start with it (its
 *  Claude Code is too old), grayed and said instead of the line. */
export function UltracodeStartRow({ on, onChange, blocked }: { on: boolean; onChange: (on: boolean) => void; blocked: string }) {
  return (
    <div className="rounded-control bg-surface px-3 py-2 shadow-hairline">
      <SwitchHead on={on && !blocked} disabled={Boolean(blocked)} onChange={onChange} />
      <p data-ultracode-line className={cx("mt-1 pl-[21px] text-[11.5px] leading-snug break-words", blocked ? "text-orange" : "text-ink-3")}>{blocked || t("ultracode.subtitle")}</p>
      <UltracodeQuotaLine warn={!blocked} className="mt-1 pl-[21px]" />
    </div>
  );
}
