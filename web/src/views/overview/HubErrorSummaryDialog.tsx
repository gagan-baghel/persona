import { useEffect, useState } from "react";
import { formatDate, t } from "../../i18n";
import { api, ApiError } from "../../lib/api";
import { Dialog, Loading } from "../../ui/atoms";

type ErrorBucket = {
  category: string;
  route: string;
  status?: number;
  count: number;
  last_at: string;
};

type ErrorSummary = { errors: number; errors_hours: number; buckets: ErrorBucket[] };
type Result = { kind: "ready"; summary: ErrorSummary | null } | { kind: "unavailable" | "failed" };

const categories = {
  http_5xx: "overview-morning.hub_error_http_5xx",
  panic: "overview-morning.hub_error_panic",
  relay: "overview-morning.hub_error_relay",
  bus: "overview-morning.hub_error_bus",
  other: "overview-morning.hub_error_other",
} as const;

function ErrorGroups({ result }: { result?: Result }) {
  if (!result) return <Loading />;
  if (result.kind !== "ready") {
    const key = result.kind === "unavailable" ? "overview-morning.hub_error_unavailable" : "overview-morning.hub_error_failed";
    return <p role="status" className="text-tree-row text-ink-2">{t(key)}</p>;
  }
  const buckets = result.summary?.buckets ?? [];
  if (buckets.length === 0) return <p className="text-tree-row text-ink-2">{t("overview-morning.hub_error_empty")}</p>;
  return (
    <ul className="divide-y divide-line">
      {buckets.map(({ category, route, status, count, last_at: lastAt }) => (
        <li key={JSON.stringify([category, route, status])} className="space-y-1 py-2.5">
          <div className="flex flex-wrap items-baseline justify-between gap-x-3 text-tree-row">
            <span className="font-semibold text-ink">
              {t(Object.hasOwn(categories, category) ? categories[category as keyof typeof categories] : categories.other)}
            </span>
            <span className="text-ink-2 tabular-nums">{t("overview-morning.hub_error_occurrences", { count })}</span>
          </div>
          {(route || status) && (
            <p className="flex flex-wrap items-baseline gap-x-2 text-label text-ink-2">
              {route && <code className="min-w-0 break-all font-mono">{route}</code>}
              {status && <span className="font-mono tabular-nums">{t("overview-morning.hub_error_status", { status })}</span>}
            </p>
          )}
          <time dateTime={lastAt} className="block text-label text-ink-3">
            {t("overview-morning.hub_error_last_at", { time: formatDate(lastAt, { dateStyle: "medium", timeStyle: "short" }) })}
          </time>
        </li>
      ))}
    </ul>
  );
}

function Summary({ errors, hours }: { errors: number; hours: number }) {
  const [result, setResult] = useState<Result>();
  useEffect(() => {
    const controller = new AbortController();
    void api<ErrorSummary | null>("/hub/errors/summary", { signal: controller.signal }).then(
      (summary) => { if (!controller.signal.aborted) setResult({ kind: "ready", summary }); },
      (error: unknown) => {
        if (!controller.signal.aborted) {
          setResult({ kind: error instanceof ApiError && error.status === 404 ? "unavailable" : "failed" });
        }
      },
    );
    return () => controller.abort();
  }, []);
  const summary = result?.kind === "ready" ? result.summary : null;
  return (
    <div className="space-y-3">
      <div className="rounded-control bg-inset p-3">
        <p className="text-card-title font-semibold text-ink">
          {t("overview-morning.hub_errors", { count: summary?.errors ?? errors, hours: summary?.errors_hours ?? hours })}
        </p>
        <p className="mt-1 text-tree-row text-ink-2">{t("overview-morning.hub_error_redacted")}</p>
      </div>
      <ErrorGroups result={result} />
    </div>
  );
}

export function HubErrorSummaryDialog({ open, onClose, errors, hours }: { open: boolean; onClose: () => void; errors: number; hours: number }) {
  return (
    <Dialog open={open} onClose={onClose} title={t("overview-morning.hub_error_title")} closeOnBack>
      {open && <Summary errors={errors} hours={hours} />}
    </Dialog>
  );
}
