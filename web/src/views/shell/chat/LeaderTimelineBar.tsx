import { t } from "../../../i18n";
import type { ChatLine } from "../../../lib/turns";
import { Button, cx, IconButton } from "../../../ui/atoms";

export interface LeaderTimelineBarProps {
  /** Loaded lines: routine rounds counted here stay out of the first-screen bundle. */
  lines: readonly ChatLine[];
  /** Whether automated/routine rounds are expanded chronologically ("Full log") instead of folded ("Focused"). */
  expanded: boolean;
  /** Collapse routine automated rounds into compact inline summaries (Focused view). */
  collapse: () => void;
  /** Expand all automated rounds chronologically (Full activity log). */
  expand: () => void;
  /** Dismiss the bar when the conversation header can restore it. */
  onDismiss?: () => void;
}

export function leaderTimelineLabels() {
  return {
    focused: t("chat-leader-view.focused"),
    fullLog: t("chat-leader-view.full_log"),
    showBar: t("chat-leader-view.show_bar"),
    hideBar: t("chat-leader-view.hide_bar"),
  };
}

/** Lightweight Focused / Full log switcher for direction leader conversations; lazy-loaded so first screen costs 0 B. */
export default function LeaderTimelineBar({ lines, expanded, collapse, expand, onDismiss }: LeaderTimelineBarProps) {
  let foldedCount = 0, automatedCount = 0, core = 0;
  for (const line of lines) {
    if (line.kind === "supervision") {
      automatedCount++;
      if (line.foldCategory !== undefined) foldedCount++;
      else if (!line.activity) core++;
    } else if (line.kind === "segment" && (line.seg.user?.compactAutomated || line.seg.user?.injected?.kind === "task_notice")) {
      automatedCount++;
      core++;
    } else core++;
  }
  const onlyFolded = foldedCount > 0 && core === 0;
  const status = automatedCount === 0
    ? t("chat-leader-view.no_automated")
    : !expanded
      ? (foldedCount > 0 ? t("chat-leader-view.folded_count", { count: foldedCount }) : t("chat-leader-view.attention_count", { count: automatedCount }))
      : t("chat-leader-view.showing_count", { count: automatedCount });

  return (
    <div
      data-testid="leader-timeline-bar"
      data-leader-view-mode={expanded ? "full" : "focused"}
      className="shrink-0 border-b border-line bg-surface"
    >
      <div className="mx-auto flex w-full max-w-(--chat-stream-max) items-center gap-2 px-5 py-1.5 sm:px-8">
        <div
          role="group"
          aria-label={t("chat-leader-view.view_aria")}
          className="inline-flex shrink-0 items-center gap-0.5 rounded-control bg-inset p-0.5"
        >
          <Button
            size="sm"
            tone={!expanded ? "secondary" : "quiet"}
            aria-pressed={!expanded}
            testId="leader-view-focused"
            onClick={collapse}
            className={cx("touch-hit", !expanded ? "text-ink" : "text-ink-2")}
          >
            {t("chat-leader-view.focused")}
          </Button>
          <Button
            size="sm"
            tone={expanded ? "secondary" : "quiet"}
            aria-pressed={expanded}
            testId="leader-view-full"
            onClick={expand}
            className={cx("touch-hit", expanded ? "text-ink" : "text-ink-2")}
          >
            {t("chat-leader-view.full_log")}
          </Button>
        </div>
        <span
          data-testid="leader-timeline-status"
          className="min-w-0 flex-1 truncate text-right text-xs text-ink-3 tabular-nums"
          title={status}
        >
          {status}
        </span>
        {onDismiss && (
          <IconButton
            icon="x"
            label={t("chat-leader-view.dismiss_bar")}
            testId="leader-timeline-dismiss"
            onClick={onDismiss}
            iconSize={14}
          />
        )}
      </div>
      {onlyFolded && !expanded && (
        <div className="mx-auto w-full max-w-(--chat-stream-max) px-5 pb-2 sm:px-8">
          <p data-testid="leader-only-folded-hint" className="text-xs leading-relaxed text-ink-3">
            {t("chat-leader-view.only_folded_hint")}
          </p>
        </div>
      )}
    </div>
  );
}
