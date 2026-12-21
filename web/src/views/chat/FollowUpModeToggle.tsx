import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export interface FollowUpModeToggleProps {
  /** Current saved preference: true = Steer (send immediately), false = Queue. */
  steer: boolean;
  /** Whether a preference update is in flight. */
  busy?: boolean;
  /** Flips the unified Queue / Steer preference (syncs PUT /api/v1/assistant). */
  onToggle: () => void;
}

/**
 * Contextual busy-turn form control next to Stop/Send showing whether follow-ups will Queue or Steer,
 * letting the user flip the unified preference in one click without cluttering the idle composer.
 */
export function FollowUpModeToggle({ steer, busy, onToggle }: FollowUpModeToggleProps) {
  const tip = steer ? t("chat-composer.follow_up_steer_tip") : t("chat-composer.follow_up_queue_tip");
  return (
    <button
      type="button"
      data-ui-placement="core/composer.follow-up-mode"
      data-testid="composer-follow-up-mode"
      data-follow-up-mode={steer ? "immediate" : "queue"}
      aria-pressed={steer}
      aria-label={tip}
      title={tip}
      disabled={busy}
      onMouseDown={(e) => e.preventDefault()}
      onClick={onToggle}
      className={cx(
        "touch-hit inline-flex h-7 shrink-0 items-center gap-1 rounded-full border px-2 text-label font-medium whitespace-nowrap transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent disabled:opacity-60",
        steer
          ? "border-accent/40 bg-accent-tint text-accent-ink enabled:hover:opacity-90"
          : "border-line bg-inset text-ink-2 hover:border-line-strong hover:bg-hover hover:text-ink",
      )}
    >
      <Icon
        name={steer ? "zap" : "clock"}
        size={12}
        stroke={2}
        className={cx("shrink-0", !steer && "text-ink-3")}
      />
      <span className="@max-[420px]/composer:hidden">
        {steer ? t("chat-composer.follow_up_steer_short") : t("chat-composer.follow_up_queue_short")}
      </span>
    </button>
  );
}
