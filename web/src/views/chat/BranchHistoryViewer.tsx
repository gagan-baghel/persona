// Read-only history branch switcher pill, banner, read-only composer bar, and pure-rewind tail disclosure (#18238).
// Loaded lazily off the first screen only when a conversation has branch_group / tail_branches or opens history.
import { t } from "../../i18n";
import type { BranchBannerState, BranchSwitcherState } from "../../lib/branch-view";
import { Button, cx, Spinner } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

/** Quiet corner pill ("‹ 2/2 ›") on edited user bubbles that have prior versions. */
export function BranchSwitcherPill({
  switcher,
  loading,
  onSelect,
}: {
  switcher: BranchSwitcherState;
  loading?: boolean;
  onSelect: (groupId: string, versionIndex: number) => void;
}) {
  return (
    <div
      role="group"
      data-branch-switcher={switcher.group_id}
      aria-label={t("chat-rewind-edit.version_pill_aria", { current: switcher.current_index, total: switcher.total })}
      className="inline-flex items-center gap-0.5 rounded-full border border-line bg-surface/90 px-1 py-0.5 text-xs leading-none text-ink-3 tabular-nums shadow-hairline"
    >
      <button
        type="button"
        aria-label={t("chat-rewind-edit.version_prev")}
        title={t("chat-rewind-edit.version_prev")}
        disabled={!switcher.can_prev || loading}
        onClick={() => onSelect(switcher.group_id, switcher.current_index - 1)}
        className={cx(
          "touch-hit flex size-5 items-center justify-center rounded-full transition-colors",
          switcher.can_prev && !loading ? "text-ink-2 hover:bg-hover-2 hover:text-ink" : "cursor-default opacity-35",
        )}
      >
        <Icon name="chevronLeft" size={12} />
      </button>
      <span data-branch-version className="px-1 font-medium whitespace-nowrap text-ink-2">
        {switcher.current_index}/{switcher.total}
      </span>
      <button
        type="button"
        aria-label={t("chat-rewind-edit.version_next")}
        title={t("chat-rewind-edit.version_next")}
        disabled={!switcher.can_next || loading}
        onClick={() => onSelect(switcher.group_id, switcher.current_index + 1)}
        className={cx(
          "touch-hit flex size-5 items-center justify-center rounded-full transition-colors",
          switcher.can_next && !loading ? "text-ink-2 hover:bg-hover-2 hover:text-ink" : "cursor-default opacity-35",
        )}
      >
        <Icon name="chevronRight" size={12} />
      </button>
    </div>
  );
}

/** Calm read-only banner shown above the chat while viewing a historical branch version. */
export function HistoryBranchBanner({
  banner,
  loading,
  error,
  partial,
  onRetry,
  onReturn,
}: {
  banner: BranchBannerState | null;
  loading?: boolean;
  error?: string;
  partial?: boolean;
  onRetry?: () => void;
  onReturn: () => void;
}) {
  return (
    <div
      role="status"
      data-history-banner
      className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-inset/90 px-4 py-2 text-xs text-ink-2 backdrop-blur-sm sm:px-6"
    >
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Icon name="history" size={14} className="shrink-0 text-ink-3" />
        {loading ? (
          <span className="inline-flex items-center gap-1.5 text-ink-2">
            <Spinner size={12} />
            <span>{t("chat-rewind-edit.history_loading")}</span>
          </span>
        ) : error ? (
          <span className="inline-flex flex-wrap items-center gap-2 text-red">
            <span>{t("chat-rewind-edit.history_load_failed", { error })}</span>
            {onRetry && (
              <button type="button" onClick={onRetry} className="touch-hit font-medium whitespace-nowrap text-accent-ink hover:underline">
                {t("chat-rewind-edit.history_retry")}
              </button>
            )}
          </span>
        ) : (
          <>
            {/* An older hub, or a branch no longer in a version group, sends no count: still say what is on screen. */}
            <span className="font-medium text-ink">
              {banner
                ? t("chat-rewind-edit.history_banner", { current: banner.version_index, total: banner.total })
                : t("chat-rewind-edit.history_banner_uncounted")}
            </span>
            {partial && <span className="text-xs text-ink-3">{t("chat-rewind-edit.history_partial")}</span>}
          </>
        )}
      </div>
      <Button tone="secondary" size="sm" onClick={onReturn} testId="return-current" className="touch-hit shrink-0 whitespace-nowrap">
        {banner
          ? t("chat-rewind-edit.return_current", { current: banner.return_version_index, total: banner.total })
          : t("chat-rewind-edit.return_current_short")}
      </Button>
    </div>
  );
}

/** Replaces the bottom composer while viewing a read-only historical branch (original composer draft stays preserved). */
export function HistoryReadOnlyComposer({
  banner,
  onReturn,
}: {
  banner: BranchBannerState | null;
  onReturn: () => void;
}) {
  return (
    <div
      role="status"
      data-history-readonly-composer
      className="flex flex-wrap items-center justify-between gap-2 rounded-card border border-line bg-inset px-3.5 py-2.5 text-[length:var(--chat-secondary)] text-ink-2 shadow-hairline"
    >
      <span className="min-w-0 flex-1">{t("chat-rewind-edit.readonly_composer")}</span>
      <Button tone="primary" size="sm" onClick={onReturn} className="touch-hit shrink-0 whitespace-nowrap">
        {banner
          ? t("chat-rewind-edit.return_current", { current: banner.return_version_index, total: banner.total })
          : t("chat-rewind-edit.return_current_short")}
      </Button>
    </div>
  );
}

/** Quiet bottom disclosure row shown after a pure "Rewind to here" with no replacement message yet. */
export function RewoundTailRow({ count, onOpen }: { count: number; onOpen: () => void }) {
  return (
    <div className="flex justify-center pt-1" data-rewound-tail-row>
      <button
        type="button"
        onClick={onOpen}
        className="touch-hit inline-flex items-center gap-1.5 rounded-full border border-line bg-surface px-3 py-1.5 text-xs font-medium whitespace-nowrap text-ink-2 shadow-hairline transition-colors hover:bg-hover hover:text-ink"
      >
        <Icon name="history" size={13} className="shrink-0 text-ink-3" />
        <span>{t("chat-rewind-edit.tail_disclosure", { count })}</span>
        <Icon name="chevronRight" size={12} className="shrink-0 text-ink-3" />
      </button>
    </div>
  );
}
