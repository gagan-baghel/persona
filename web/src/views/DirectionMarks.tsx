// The direction tree's two marks (#4352) in the sidebar's "By pinned" tree and on the To-dos page: what a direction has
// going, as the sidebar's 常驻 rows show it, and a task's state word. Text where a state needs words, so it never rides
// on color alone.
import { memo } from "react";
import { formatLocale, t } from "../i18n";
import { countsLabel, userCheckLabel } from "../lib/direction-names";
import { DIRECTION_STATE_TONE, directionStateName, type Direction, type DirectionTaskState } from "../lib/direction-tree";
import type { WaitReason } from "../lib/state-labels";
import { cx } from "../ui/atoms";
import { StatusMark } from "../ui/StatusMark";

/** A direction's end, as its sidebar pinned row's (#6626): the working arc while anything under it runs (the hub's
 *  `running`: an Agent of its tasks at work, the one rule on every client), then "N need you" in the needs-you tone,
 *  and optionally "M to verify" in calm secondary ink for completed tasks awaiting owner verification; nothing when none. */
export const DirectionCountsText = memo(function DirectionCountsText({ direction, className }: { direction: Pick<Direction, "counts" | "running">; className?: string }) {
  const needsYou = countsLabel(direction.counts, t);
  const toVerify = userCheckLabel(direction.counts, t);
  if (!direction.running && !needsYou && !toVerify) return null;
  const title = [needsYou, toVerify].filter(Boolean).join(" · ") || undefined;
  return (
    <span title={title} data-direction-counts data-running={direction.running || undefined} className={cx("flex shrink-0 items-center gap-1 whitespace-nowrap text-[11px] text-ink-3 tabular-nums", className)}>
      {direction.running && <StatusMark state="working" size="sm" />}
      {needsYou && <span className="font-semibold text-status-needs-ink">{needsYou}</span>}
      {needsYou && toVerify && <span aria-hidden>·</span>}
      {toVerify && <span data-direction-user-check className="text-ink-3">{toVerify}</span>}
    </span>
  );
});

function stateSlotClass(): string {
  const locale = formatLocale();
  if (locale.startsWith("en")) return "basis-[5.25rem]";
  if (locale.startsWith("ja")) return "basis-[4.75rem]";
  return "basis-[3.75rem]";
}

/** The task's projected state, in the same words as To-dos. When `aligned` is set (sidebar direction trees), reserve a
 *  locale-sized right-aligned flex-basis slot so preceding single-agent icons and multi-agent counts form one vertical
 *  column across short and long state words while still shrinking cleanly in ultra-narrow sidebars. */
export const DirectionStateText = memo(function DirectionStateText({ state, waitKind, aligned = false }: { state: DirectionTaskState; waitKind?: WaitReason; aligned?: boolean }) {
  const label = directionStateName(state, waitKind);
  return (
    <span
      data-task-state={state}
      title={aligned ? label : undefined}
      className={cx(
        "text-[11px] font-semibold whitespace-nowrap",
        aligned ? cx("min-w-0 shrink truncate text-right", stateSlotClass()) : "shrink-0",
        DIRECTION_STATE_TONE[state],
      )}
    >
      {label}
    </span>
  );
});
