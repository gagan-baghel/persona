// The PR-D2 server-owned overview digest surface on /overview: a ranked "handle these first" Top-N with the
// server's stable reason labels and click-through to the to-do/decision/task, plus theme-cluster cards with a
// switchable grouping axis (category/direction/project) and lazy ExtensionChart distributions. All scoring and
// grouping is the Go overviewdigest package; this component only fetches, localizes and renders.
import { useEffect, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../../../i18n";
import { onHubEvent } from "../../../lib/store";
import { href, onLinkClick } from "../../../lib/router";
import { cx } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { Quiet, Rule } from "../MorningParts";
import { DigestClusterCharts, type DigestChartLabels } from "./DigestCharts";
import { fetchOverviewDigest } from "./digest-client";
import type { DigestAxis, DigestPriorityItem, DigestReason, OverviewDigest } from "./digest-types";
import { DIGEST_AXES, clustersOf, topNOf } from "./digest-types";
import {
  CLUSTER_UNGROUPED,
  durationPart,
  digestRoute,
  kindKey,
  reasonCount,
  reasonKey,
} from "./digest-model";

/** Trailing debounce for hub-event refetches, the cap on how long a continuous event stream may defer one, and the
 *  visible-tab poll that re-scores ages. */
const DIGEST_REFRESH_DEBOUNCE_MS = 250;
const DIGEST_REFRESH_MAX_WAIT_MS = 2_000;
const DIGEST_POLL_MS = 60_000;

export function OverviewDigest() {
  const [axis, setAxis] = useState<DigestAxis>("category");
  const [reload, setReload] = useState(0);
  const [digest, setDigest] = useState<OverviewDigest | null>(null);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  const [selectedKey, setSelectedKey] = useState<string>("");
  const [showHistory, setShowHistory] = useState(false);
  // A background refresh (hub event, minute poll) keeps the last good digest of the same axis on screen: a failure
  // then only marks it stale instead of replacing it with the blocking error. An axis switch still loads/fails loudly.
  const [stale, setStale] = useState(false);
  const loadedAxis = useRef<DigestAxis | null>(null);
  const requestSeq = useRef(0);

  useEffect(() => {
    const seq = ++requestSeq.current;
    let alive = true;
    const background = loadedAxis.current === axis;
    if (!background) {
      setLoading(true);
      setFailed(false);
      setStale(false);
    }
    fetchOverviewDigest(axis, 10)
      .then((d) => {
        if (!alive || seq !== requestSeq.current) return;
        loadedAxis.current = axis;
        setDigest(d);
        setFailed(false);
        setStale(false);
      })
      .catch(() => {
        if (!alive || seq !== requestSeq.current) return;
        if (background) setStale(true);
        else setFailed(true);
      })
      .finally(() => {
        if (alive && seq === requestSeq.current) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [axis, reload]);

  useEffect(() => {
    // Trailing debounce with a max wait, so a continuous event stream still refreshes at least every
    // DIGEST_REFRESH_MAX_WAIT_MS. A hidden tab neither polls nor refetches; it catches up once when shown again.
    let timer: ReturnType<typeof setTimeout> | undefined;
    let firstAt = 0;
    let missedWhileHidden = false;
    const hidden = () => typeof document !== "undefined" && document.visibilityState === "hidden";
    const fire = () => {
      timer = undefined;
      firstAt = 0;
      if (hidden()) {
        missedWhileHidden = true;
        return;
      }
      setReload((n) => n + 1);
    };
    const scheduleReload = () => {
      if (hidden()) {
        missedWhileHidden = true;
        return;
      }
      const now = Date.now();
      if (timer) clearTimeout(timer);
      else firstAt = now;
      timer = setTimeout(fire, Math.max(0, Math.min(DIGEST_REFRESH_DEBOUNCE_MS, firstAt + DIGEST_REFRESH_MAX_WAIT_MS - now)));
    };
    const onVisibility = () => {
      if (!hidden() && missedWhileHidden) {
        missedWhileHidden = false;
        scheduleReload();
      }
    };
    const unsubscribe = [
      onHubEvent("todos", scheduleReload),
      onHubEvent("interaction_resolved", scheduleReload),
      onHubEvent("assistant_notifications", scheduleReload),
      onHubEvent("assistant_schedule", scheduleReload),
      onHubEvent("hello", scheduleReload),
    ];
    const ageTimer = setInterval(scheduleReload, DIGEST_POLL_MS);
    if (typeof document !== "undefined") document.addEventListener("visibilitychange", onVisibility);
    return () => {
      if (timer) clearTimeout(timer);
      clearInterval(ageTimer);
      if (typeof document !== "undefined") document.removeEventListener("visibilitychange", onVisibility);
      unsubscribe.forEach((off) => off?.());
    };
  }, []);

  const topN = topNOf(digest);
  const allClusters = clustersOf(digest);
  const historical = axis === "project" ? allClusters.filter((cluster) => (cluster.open ?? cluster.total) === 0) : [];
  const clusters = axis === "project" && !showHistory ? allClusters.filter((cluster) => (cluster.open ?? cluster.total) > 0) : allClusters;
  const chartsSuppressed = axis !== "project" && clusters.length === 1 && clusters[0]?.key === CLUSTER_UNGROUPED;
  const selected = useMemo(
    () => clusters.find((c) => c.key === selectedKey) ?? clusters[0] ?? null,
    [clusters, selectedKey],
  );

  const chartLabels: DigestChartLabels = useMemo(
    () => ({
      stateTitle: t("overview-digest.chart_buckets"),
      ageTitle: t("overview-digest.chart_ages"),
      lifecycleTitle: t("overview-digest.chart_lifecycle"),
      buckets: {
        needs_you: t("overview-digest.bucket_needs_you"),
        can_wait: t("overview-digest.bucket_can_wait"),
        in_progress: t("overview-digest.bucket_in_progress"),
        pending_review: t("overview-digest.bucket_pending_review"),
        waiting: t("overview-digest.bucket_waiting"),
        todo: t("overview-digest.bucket_todo"),
        someday: t("overview-digest.bucket_someday"),
        done: t("overview-digest.bucket_done"),
        cancelled: t("overview-digest.bucket_cancelled"),
      },
      ages: {
        lt_1d: t("overview-digest.age_lt_1d"),
        d1_7: t("overview-digest.age_d1_7"),
        d7_30: t("overview-digest.age_d7_30"),
        gt_30d: t("overview-digest.age_gt_30d"),
      },
      lifecycle: {
        active: t("overview-digest.life_active"),
        needs_recheck: t("overview-digest.life_needs_recheck"),
        expired: t("overview-digest.life_expired"),
        recipient_invalid: t("overview-digest.life_recipient_invalid"),
        unset: t("overview-digest.life_unset"),
      },
    }),
    // The catalog is fixed for the page's language; t is stable enough for a render-time label map.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [axis, digest?.generated_at],
  );

  return (
    <section data-overview-digest className="mt-10" aria-labelledby="overview-digest-title">
      <Rule
        title={t("overview-digest.title")}
        count={digest?.totals?.top_n ?? topN.length}
        tone="text-status-needs-ink"
      />
      <h2 id="overview-digest-title" className="sr-only">
        {t("overview-digest.title")}
      </h2>

      {loading && <DigestSkeleton />}
      {!loading && failed && (
        <div className="flex items-center gap-3 py-2">
          <Quiet>{t("overview-digest.error_load")}</Quiet>
          <button
            type="button"
            onClick={() => setReload((n) => n + 1)}
            className="inline-flex items-center gap-1 rounded-control bg-field px-2.5 py-1 text-label font-medium text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          >
            <Icon name="retry" size={13} stroke={2.2} />
            {t("overview-digest.retry")}
          </button>
        </div>
      )}

      {!loading && !failed && stale && (
        <div data-overview-digest-stale className="flex items-center gap-2 pb-1 text-submeta text-ink-3">
          <span>{t("overview-digest.error_load")}</span>
          <button
            type="button"
            onClick={() => setReload((n) => n + 1)}
            className="inline-flex items-center gap-1 rounded-control px-1.5 py-0.5 font-medium text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          >
            <Icon name="retry" size={12} stroke={2.2} />
            {t("overview-digest.retry")}
          </button>
        </div>
      )}
      {!loading && !failed && (
        <>
          {topN.length === 0 ? (
            <Quiet>{t("overview-digest.topn_empty")}</Quiet>
          ) : (
            <ol className="flex flex-col">
              {topN.map((item, i) => (
                <TopNRow key={item.id} item={item} rank={i + 1} />
              ))}
            </ol>
          )}

          {allClusters.length > 0 && (
            <div className="mt-8">
              <div className="mb-3 flex flex-wrap items-center gap-3">
                <h3 className="text-meta font-semibold text-ink-2">{t("overview-digest.clusters_title")}</h3>
                <span className="h-px min-w-4 flex-1 bg-line" aria-hidden />
                <AxisSwitch axis={axis} onChange={(next) => { setAxis(next); setShowHistory(false); }} />
                {axis === "project" && historical.length > 0 && (
                  <button
                    type="button"
                    data-history-toggle
                    aria-pressed={showHistory}
                    onClick={() => setShowHistory((shown) => !shown)}
                    className="rounded-control bg-field px-2.5 py-1 text-label font-medium text-ink-2 hover:bg-hover"
                  >
                    {t(showHistory ? "overview-digest.hide_history" : "overview-digest.show_history", { count: historical.length })}
                  </button>
                )}
              </div>
              {clusters.length === 0 && historical.length > 0 && <Quiet>{t("overview-digest.history_empty")}</Quiet>}
              <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                {clusters.map((c) => {
                  const active = selected?.key === c.key;
                  const label = c.label || (c.key === CLUSTER_UNGROUPED ? t("overview-digest.cluster_ungrouped") : c.key);
                  return (
                    <button
                      key={c.key}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setSelectedKey(c.key)}
                      className={cx(
                        "rounded-card border p-3 text-left transition-colors",
                        active
                          ? "border-accent bg-surface shadow-card"
                          : "border-line bg-surface/60 hover:border-line-strong hover:bg-hover",
                      )}
                    >
                      <div className="flex items-center gap-2">
                        <span className="min-w-0 flex-1 truncate text-meta font-medium text-ink" title={label}>
                          {label}
                        </span>
                        {c.needs_you ? (
                          <span className="shrink-0 rounded-full bg-status-needs/10 px-1.5 py-0.5 text-submeta font-semibold tabular-nums text-status-needs-ink">
                            {t("overview-digest.cluster_needs_you", { count: c.needs_you })}
                          </span>
                        ) : null}
                      </div>
                      <div className="mt-1 flex flex-wrap items-baseline gap-x-2 text-meta text-ink-3">
                        <span className="font-medium text-ink-2">
                          {t("overview-digest.cluster_open", { count: c.open ?? c.total })}
                        </span>
                        <span>{t("overview-digest.cluster_total", { count: c.total })}</span>
                      </div>
                    </button>
                  );
                })}
              </div>
              {selected && !chartsSuppressed && <div className="mt-4"><DigestClusterCharts cluster={selected} labels={chartLabels} /></div>}
            </div>
          )}
        </>
      )}
    </section>
  );
}

function AxisSwitch({ axis, onChange }: { axis: DigestAxis; onChange: (a: DigestAxis) => void }) {
  return (
    <div role="group" aria-label={t("overview-digest.axis")} className="inline-flex rounded-control bg-field p-0.5">
      {DIGEST_AXES.map((a) => (
        <button
          key={a}
          type="button"
          aria-pressed={axis === a}
          onClick={() => onChange(a)}
          className={cx(
            "rounded-chip px-2.5 py-1 text-label transition-colors",
            axis === a ? "bg-surface font-medium text-ink shadow-card" : "text-ink-3 hover:text-ink-2",
          )}
        >
          {t(`overview-digest.axis_${a}`)}
        </button>
      ))}
    </div>
  );
}

function TopNRow({ item, rank }: { item: DigestPriorityItem; rank: number }) {
  const route = digestRoute(item);
  const waiting = item.waiting_seconds ? durationPart(item.waiting_seconds) : null;
  const observedAt = item.observed_at && Number.isFinite(Date.parse(item.observed_at)) ? item.observed_at : undefined;
  const body = (
    <>
      <span className="mt-0.5 w-5 shrink-0 text-right text-meta tabular-nums text-ink-3" aria-hidden>
        {rank}
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="shrink-0 rounded bg-field px-1.5 py-0.5 text-submeta font-medium text-ink-3">
            {t(kindKey(item.kind))}
          </span>
          <span className="min-w-0 truncate text-meta font-medium text-ink">{item.title || item.id}</span>
          {item.blocked_children ? (
            <span className="shrink-0 text-submeta text-ink-3">
              {t("overview-digest.blocked_badge", { count: item.blocked_children })}
            </span>
          ) : null}
        </div>
        <div className="mt-1 flex flex-wrap items-center gap-1.5">
          {(item.reasons ?? []).map((r) => (
            <ReasonChip key={r.code} reason={r} />
          ))}
          {observedAt ? (
            <time dateTime={observedAt} className="text-submeta text-ink-3">
              {t("overview-digest.observed_at", { time: formatDate(observedAt, { dateStyle: "short", timeStyle: "short" }) })}
            </time>
          ) : null}
          {waiting ? (
            <span className="text-submeta text-ink-3">{t(waiting.key, { count: waiting.count })}</span>
          ) : null}
        </div>
      </div>
      {route ? <Icon name="arrowRight" size={14} stroke={2.2} className="mt-1 shrink-0 text-ink-3" /> : null}
    </>
  );
  const rowClass = "flex items-start gap-3 rounded-card px-2 py-2 transition-colors";
  if (!route) {
    return (
      <li className={rowClass} data-digest-item={item.id}>
        {body}
      </li>
    );
  }
  return (
    <li>
      <a
        href={href(route)}
        onClick={(e) => onLinkClick(e, route)}
        className={cx(rowClass, "hover:bg-hover")}
        data-digest-item={item.id}
      >
        {body}
      </a>
    </li>
  );
}

function ReasonChip({ reason }: { reason: DigestReason }) {
  const count = reasonCount(reason);
  return (
    <span className="inline-flex items-center gap-1 rounded-full bg-accent-tint px-2 py-0.5 text-submeta font-medium text-accent-ink">
      {t(reasonKey(reason.code))}
      {count != null ? <span className="tabular-nums">·{count}</span> : null}
    </span>
  );
}

function DigestSkeleton() {
  return (
    <div aria-busy="true" aria-label={t("overview-digest.loading")} className="flex flex-col gap-2 py-1">
      {[0, 1, 2].map((i) => (
        <div key={i} className="flex items-center gap-3 rounded-card px-2 py-2">
          <div className="h-4 w-5 shrink-0 animate-pulse busy-motion rounded bg-field" />
          <div className="min-w-0 flex-1">
            <div className="h-3.5 w-2/3 animate-pulse busy-motion rounded bg-field" />
            <div className="mt-2 h-3 w-1/3 animate-pulse busy-motion rounded bg-field" />
          </div>
        </div>
      ))}
    </div>
  );
}
