// Post-meeting owner-private review of real-time auto-explanations and direct private Q&As on the
// Recording Detail page (/kb/recordings/<id>). Renders a chronological timeline with a filter
// and clickable timestamps that jump straight to the matching transcript line.
import { useId, useMemo, useState } from "react";
import { t } from "../../i18n";
import type { KBDetail, LiveExplanation, PrivateAsk } from "../../lib/kb";
import { navigate, routePath } from "../../lib/router";
import { Icon } from "../../ui/icons";
import { Segmented } from "../../views/assistant/parts";
import { Card, SectionTitle } from "../../views/knowledge/KBParts";
import { recordingClock, transcriptTarget, type RecordingView } from "./recording-view";

type FilterKind = "all" | "explanations" | "asks";

type TimelineItem =
  | { kind: "explanation"; sortAt: number; sortIso: string; data: LiveExplanation }
  | { kind: "ask"; sortAt: number; sortIso: string; data: PrivateAsk };

function askOffsetSeconds(ask: PrivateAsk, startedAt: string | undefined): number | null {
  if (typeof ask.at === "number" && Number.isFinite(ask.at) && ask.at >= 0) return ask.at;
  if (typeof ask.ref_at === "number" && Number.isFinite(ask.ref_at) && ask.ref_at >= 0) return ask.ref_at;
  const startMs = Date.parse(startedAt ?? "");
  const askedMs = Date.parse(ask.asked_at ?? "");
  if (Number.isFinite(startMs) && Number.isFinite(askedMs) && askedMs >= startMs) {
    return Math.max(0, (askedMs - startMs) / 1000);
  }
  return null;
}

export function RecordingCompanionReview({
  detail,
  rec,
  onJump,
}: {
  detail: KBDetail;
  rec: RecordingView;
  onJump: (lineId: string) => void;
}) {
  const heading = useId();
  const [filter, setFilter] = useState<FilterKind>("all");

  const explanations = useMemo(
    () => (Array.isArray(detail.explanations) ? detail.explanations.filter((x) => x && x.term && x.explanation) : []),
    [detail.explanations],
  );
  const asks = useMemo(
    () => (Array.isArray(detail.private_asks) ? detail.private_asks.filter((x) => x && x.question) : []),
    [detail.private_asks],
  );

  const items = useMemo<TimelineItem[]>(() => {
    const out: TimelineItem[] = [];
    for (const ex of explanations) {
      out.push({
        kind: "explanation",
        sortAt: Number.isFinite(ex.at) ? ex.at : Number.MAX_SAFE_INTEGER,
        sortIso: ex.created_at ?? "",
        data: ex,
      });
    }
    for (const ask of asks) {
      const sec = askOffsetSeconds(ask, rec.startedAt);
      out.push({
        kind: "ask",
        sortAt: sec ?? Number.MAX_SAFE_INTEGER,
        sortIso: ask.asked_at ?? "",
        data: ask,
      });
    }
    out.sort((a, b) => {
      if (a.sortAt !== b.sortAt) return a.sortAt - b.sortAt;
      return a.sortIso.localeCompare(b.sortIso);
    });
    return out;
  }, [explanations, asks, rec.startedAt]);

  if (items.length === 0) return null;

  const visible = items.filter((it) => {
    if (filter === "explanations") return it.kind === "explanation";
    if (filter === "asks") return it.kind === "ask";
    return true;
  });

  const hasBoth = explanations.length > 0 && asks.length > 0;
  const canJump = !rec.trimmedAt && rec.lines.some((l) => !l.bookmark);

  return (
    <section aria-labelledby={heading} data-testid="recording-companion-review">
      <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2 px-1">
        <div className="flex items-center gap-1.5">
          <SectionTitle title={<span id={heading}>{t("recording.companion_review_title")}</span>} />
          <span className="inline-flex items-center gap-1 rounded-full bg-field px-2 py-0.5 text-submeta text-ink-3">
            <Icon name="lock" size={10} />
            {t("recording.meet_explainer_private_badge")}
          </span>
        </div>
        {hasBoth && (
          <Segmented<FilterKind>
            compact
            label={t("recording.companion_review_title")}
            value={filter}
            onChange={setFilter}
            options={[
              { v: "all", label: t("recording.companion_review_tab_all", { count: items.length }), testId: "companion-review-tab-all" },
              { v: "explanations", label: t("recording.companion_review_tab_explanations", { count: explanations.length }), testId: "companion-review-tab-explanations" },
              { v: "asks", label: t("recording.companion_review_tab_asks", { count: asks.length }), testId: "companion-review-tab-asks" },
            ]}
          />
        )}
      </div>

      <Card>
        <div className="divide-y divide-line">
          {visible.map((it) => {
            if (it.kind === "explanation") {
              const ex = it.data;
              const sec = Number.isFinite(ex.at) ? Math.max(0, ex.at) : null;
              const clock = ex.clock || (sec !== null ? recordingClock(rec.startedAt, sec, rec.tz) : "");
              const target = sec !== null && canJump ? transcriptTarget(rec.lines, sec) : undefined;
              return (
                <div key={`ex:${ex.id}`} data-testid="companion-review-item" data-kind="explanation" className="flex flex-col gap-1.5 px-4 py-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="inline-flex items-center gap-1 rounded-full bg-accent-tint px-2 py-0.5 text-submeta font-medium text-accent-ink">
                      <Icon name="sparkles" size={10} />
                      {t("recording.companion_review_kind_explanation")}
                    </span>
                    <span className="text-meta font-semibold text-ink">{ex.term}</span>
                    {clock &&
                      (target ? (
                        <button
                          type="button"
                          onClick={() => onJump(target)}
                          aria-label={t("recording.companion_review_jump", { time: clock })}
                          className="ml-auto rounded bg-field px-1.5 py-0.5 text-label text-accent-ink tabular-nums hover:bg-accent-tint"
                        >
                          {clock}
                        </button>
                      ) : (
                        <span className="ml-auto rounded bg-field px-1.5 py-0.5 text-label text-ink-3 tabular-nums">
                          {clock}
                        </span>
                      ))}
                  </div>
                  <p className="whitespace-pre-wrap text-meta leading-relaxed text-ink-2">{ex.explanation}</p>
                </div>
              );
            }
            const ask = it.data;
            const sec = askOffsetSeconds(ask, rec.startedAt);
            const clock = ask.clock || (sec !== null ? recordingClock(rec.startedAt, sec, rec.tz) : "");
            const target = sec !== null && canJump ? transcriptTarget(rec.lines, sec) : undefined;
            return (
              <div key={`ask:${ask.id}`} data-testid="companion-review-item" data-kind="ask" className="flex flex-col gap-1.5 px-4 py-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="inline-flex items-center gap-1 rounded-full bg-field px-2 py-0.5 text-submeta font-medium text-ink-2">
                    <Icon name="lock" size={10} />
                    {t("recording.companion_review_kind_ask")}
                  </span>
                  {ask.ref_term && (
                    <span className="rounded bg-accent-tint px-1.5 py-0.5 text-submeta text-accent-ink">
                      {ask.ref_term}
                    </span>
                  )}
                  {clock &&
                    (target ? (
                      <button
                        type="button"
                        onClick={() => onJump(target)}
                        aria-label={t("recording.companion_review_jump", { time: clock })}
                        className="ml-auto rounded bg-field px-1.5 py-0.5 text-label text-accent-ink tabular-nums hover:bg-accent-tint"
                      >
                        {clock}
                      </button>
                    ) : (
                      <span className="ml-auto rounded bg-field px-1.5 py-0.5 text-label text-ink-3 tabular-nums">
                        {clock}
                      </span>
                    ))}
                </div>
                <p className="text-meta font-medium text-ink">{ask.question}</p>
                {ask.state === "answered" && ask.answer ? (
                  <>
                    <p className="whitespace-pre-wrap text-meta leading-relaxed text-ink-2">{ask.answer}</p>
                    {ask.model && <span className="self-end text-submeta text-ink-3">{ask.model}</span>}
                  </>
                ) : ask.mode === "main_chat" ? (
                  <div className="flex flex-wrap items-center gap-2 text-label text-ink-3">
                    <span>{t("recording.companion_review_main_chat")}</span>
                    {ask.conversation?.machine_id && ask.conversation?.session_id && (
                      <button
                        type="button"
                        data-testid="companion-review-open-chat"
                        onClick={() =>
                          navigate(
                            routePath({
                              name: "persona",
                              sid: ask.conversation!.session_id,
                              mid: ask.conversation!.machine_id,
                            }),
                          )
                        }
                        className="font-medium text-accent-ink hover:underline"
                      >
                        {t("recording.meet_ask_open_chat")}
                      </button>
                    )}
                  </div>
                ) : ask.state === "failed" ? (
                  <p className="text-label text-orange">{t("recording.companion_review_failed")}</p>
                ) : (
                  <p className="text-label text-ink-3">{t("recording.companion_review_pending")}</p>
                )}
              </div>
            );
          })}
        </div>
      </Card>
      <p className="mt-1.5 px-1 text-submeta text-ink-3">{t("recording.companion_review_private_hint")}</p>
    </section>
  );
}
