// Accessible bottom drawer listing important turns with category filter chips (mobile + keyboard alternative, #18867).
import { useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { withInputPreview, type NavRailTick } from "../../lib/nav-rail";
import {
  countHighlightCategories,
  HIGHLIGHT_TIER_STYLE,
  tickMatchesFilter,
  type HighlightFilter,
  type HighlightMark,
} from "../../lib/nav-rail-highlights";
import type { UserInputPosition } from "../../lib/user-input-index";
import { Icon } from "../../ui/icons";
import { HighlightMarkPills, HighlightShapeGlyph, highlightOriginLabel } from "./TimelineHighlightsShape";
import type { TurnStarControl } from "./timeline-star";
import "./nav-rail.css";
import { useSidewaysRow } from "../../ui/use-sideways-row";

const DRAWER_FILTERS: { id: HighlightFilter; labelKey: string; mark?: HighlightMark }[] = [
  { id: "important", labelKey: "filter_important" },
  { id: "needs_you", labelKey: "filter_needs_you", mark: "needs_you" },
  { id: "starred", labelKey: "filter_starred", mark: "starred" },
  { id: "decision", labelKey: "filter_decision", mark: "decision" },
  { id: "conclusion", labelKey: "filter_conclusion", mark: "conclusion" },
];

export function TimelineHighlightsDrawer({
  open,
  onClose,
  ticks,
  onJump,
  onPreview,
  previewAt,
  pending = false,
  turnStar,
}: {
  open: boolean;
  onClose: () => void;
  ticks: readonly NavRailTick[];
  onJump: (id: string) => void | Promise<void>;
  onPreview?: (index: number) => void;
  previewAt?: (index: number) => { excerpt?: UserInputPosition; loading: boolean } | undefined;
  pending?: boolean;
  turnStar?: (tick: NavRailTick, nextTickSeq?: number) => TurnStarControl | undefined;
}) {
  const [filter, setFilter] = useState<HighlightFilter>("important");
  const chipsRow = useSidewaysRow({ chosen: filter });
  const panelRef = useRef<HTMLDivElement>(null);

  const counts = useMemo(() => countHighlightCategories(ticks), [ticks]);
  const rows = useMemo(() => {
    const out: { tick: NavRailTick; index: number }[] = [];
    for (let i = 0; i < ticks.length; i++) {
      if (tickMatchesFilter(ticks[i], filter)) out.push({ tick: ticks[i], index: i });
    }
    return out;
  }, [ticks, filter]);

  // Request excerpts for unloaded important turns shown at the top of the drawer.
  useEffect(() => {
    if (!open || !onPreview) return;
    for (const row of rows.slice(0, 12)) {
      if (row.tick.loadPreview) onPreview(row.index);
    }
  }, [open, rows, onPreview]);

  useEffect(() => {
    if (!open) return;
    panelRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div
      data-timeline-highlights-drawer
      className="nav-hl-drawer-backdrop"
      onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-label={t("chat-navrail.important_turns")}
        tabIndex={-1}
        className="nav-hl-drawer"
      >
        <div className="nav-hl-drawer-head">
          <h2 className="nav-hl-drawer-title">{t("chat-navrail.important_turns")}</h2>
          <button
            type="button"
            aria-label={t("common.close")}
            className="nav-hl-drawer-close"
            onClick={onClose}
          >
            <Icon name="x" size={15} />
          </button>
        </div>

        <div ref={chipsRow} className="nav-hl-drawer-chips" role="group" aria-label={t("chat-navrail.filter_button")}>
          {DRAWER_FILTERS.map((item) => {
            const count = counts[item.id];
            if (item.id !== "important" && count === 0) return null;
            return (
              <button
                key={item.id}
                type="button"
                data-drawer-filter={item.id}
                aria-pressed={filter === item.id}
                className="nav-hl-drawer-chip"
                onClick={() => setFilter(item.id)}
              >
                {item.mark && <HighlightShapeGlyph shape={HIGHLIGHT_TIER_STYLE[item.mark].shape} size={8} />}
                <span>{t(`chat-navrail.${item.labelKey}`)}</span>
                <span className="nav-hl-filter-count">{count}</span>
              </button>
            );
          })}
        </div>

        {pending && (
          <p data-drawer-pending role="status" className="nav-hl-drawer-pending">
            {t("chat-navrail.important_turns_pending")}
          </p>
        )}

        <div className="nav-hl-drawer-list">
          {rows.length === 0 ? (
            <div className="nav-hl-drawer-empty">
              <p>{counts.important === 0 ? t("chat-navrail.important_turns_empty") : t("chat-navrail.important_turns_filter_empty")}</p>
              {counts.important > 0 && filter !== "important" && (
                <button type="button" className="nav-hl-bucket-expand" onClick={() => setFilter("important")}>
                  {t("chat-navrail.important_turns_show_all")}
                </button>
              )}
            </div>
          ) : rows.map(({ tick: base, index }) => {
            const read = previewAt?.(index);
            const tick = withInputPreview(base, read?.excerpt);
            const nextSeq = index + 1 < ticks.length ? ticks[index + 1].seq : undefined;
            const starControl = turnStar?.(tick, nextSeq);
            const originLabel = highlightOriginLabel(tick.origin);
            const title = tick.preview
              || (tick.comments?.length ? tick.comments.join(" · ") : "")
              || (tick.attachmentsOnly ? t("chat-navrail.attachments", { count: tick.attachmentsOnly }) : "")
              || t("chat-navrail.important_turns_turn", { index: tick.ordinal ?? index + 1 });
            return (
              <div key={tick.id} className="nav-hl-drawer-row-wrap">
                <button
                  type="button"
                  data-drawer-turn={tick.id}
                  className="nav-hl-drawer-row"
                  onClick={() => {
                    onClose();
                    void onJump(tick.id);
                  }}
                >
                  <div className="nav-hl-drawer-row-head">
                    <span className="nav-hl-drawer-ord">#{tick.ordinal ?? index + 1}</span>
                    {originLabel && <span className="nav-hl-origin" style={{ marginBottom: 0 }}>{originLabel}</span>}
                    <HighlightMarkPills marks={tick.marks} max={3} />
                  </div>
                  <p className="nav-hl-drawer-q">{title}</p>
                  {tick.answerExcerpt && <p className="nav-hl-drawer-a">{tick.answerExcerpt}</p>}
                </button>
                {starControl && (
                  <button
                    type="button"
                    data-drawer-star={tick.id}
                    aria-pressed={starControl.starred}
                    aria-busy={starControl.pending || undefined}
                    aria-label={t(starControl.starred ? "chat-navrail.unstar_turn" : "chat-navrail.star_turn")}
                    title={t(starControl.starred ? "chat-navrail.unstar_turn" : "chat-navrail.star_turn")}
                    disabled={starControl.pending || starControl.disabled}
                    className="nav-hl-star-btn nav-hl-drawer-star"
                    onClick={() => starControl.toggle()}
                  >
                    <Icon name="star" size={14} className={starControl.starred ? "fill-current" : undefined} />
                  </button>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
