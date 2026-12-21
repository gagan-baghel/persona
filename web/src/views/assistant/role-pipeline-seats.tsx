// Compact read-only verification seat status pills shared by the full rail, the mini rail and the direction strip.
// The states come from the server document or its compact projection; tokens match the existing stage pills.
import { t } from "../../i18n";
import type { RolePipelineSeatState } from "../../lib/role-pipeline";
import { cx } from "../../ui/atoms";

export type VerifySeatLike = { role: string; state: RolePipelineSeatState | string };

export function seatGlyph(state: string): string {
  return state === "passed" ? "✓" : state === "running" ? "●" : state === "changes" || state === "failed" ? "!" : "○";
}

export function seatTone(state: string): string {
  return state === "passed" ? "border-green/30 bg-green-tint text-ink-2"
    : state === "changes" ? "border-orange/40 bg-orange-tint text-orange"
      : state === "failed" ? "border-red/30 bg-red-tint text-red"
        : state === "running" ? "border-accent/30 bg-accent-tint/40 text-ink"
          : "border-line bg-inset text-ink-3";
}

export function seatStateLabel(state: string): string {
  if (state === "running") return t("role-pipeline.seat_state_running");
  if (state === "passed") return t("role-pipeline.seat_state_passed");
  if (state === "changes") return t("role-pipeline.seat_state_changes");
  if (state === "failed") return t("role-pipeline.seat_state_failed");
  return t("role-pipeline.seat_state_pending");
}

/** Compact pills for a stage with several verify seats; a single seat keeps the existing single-role line. */
export function VerifySeatPills({ seats, className }: { seats: readonly VerifySeatLike[]; className?: string }) {
  if (seats.length < 2) return null;
  return (
    <span data-verify-seats className={cx("inline-flex min-w-0 flex-wrap items-center gap-1", className)}>
      {seats.map((seat, i) => {
        const label = `${seat.role} · ${seatStateLabel(seat.state)}`;
        return (
          <span key={`${seat.role}-${i}`} data-verify-seat={seat.role} data-verify-seat-state={seat.state} title={label} aria-label={label}
            className={cx("inline-flex items-center gap-0.5 whitespace-nowrap rounded-full border px-1.5 py-px text-xs", seatTone(seat.state))}>
            <span aria-hidden>{seatGlyph(seat.state)}</span>
            <span>{seat.role}</span>
          </span>
        );
      })}
    </span>
  );
}
