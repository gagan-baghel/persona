// Lazy-loaded Second Opinion panel for TaskPlan and Decision cards.
// Enforces anti-rubber-stamp design: no green approve badges, neutral no_blocking_found state
// with expandable uncovered_scope, and immediate stale warning when content_hash diverges.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import type { TaskPlan } from "../../lib/feed";
import {
  decisionContentHash,
  planContentHash,
  planDraftTasks,
  requestSecondOpinion,
  type FindingSeverity,
  type SecondOpinionDraftTask,
  type SecondOpinionResponse,
} from "../../lib/second-opinion";
import type { Todo, TodoAsk } from "../../lib/todos";
import { Button, cx, Loading } from "../../ui/atoms";

export interface SecondOpinionPanelProps {
  kind: "plan" | "decision";
  plan?: TaskPlan;
  draftTasks?: readonly SecondOpinionDraftTask[];
  decision?: { todo: Pick<Todo, "id" | "title" | "manager">; ask?: TodoAsk };
  manager?: string;
  autoRun?: boolean;
  onClose?: () => void;
}

function severityTone(severity: FindingSeverity): string {
  switch (severity) {
    case "blocking":
      return "bg-red-tint text-red";
    case "concern":
      return "bg-orange-tint text-orange";
    default:
      return "bg-field text-ink-2";
  }
}

function severityLabel(severity: FindingSeverity): string {
  switch (severity) {
    case "blocking":
      return t("assistant-second-opinion.severity_blocking");
    case "concern":
      return t("assistant-second-opinion.severity_concern");
    default:
      return t("assistant-second-opinion.severity_note");
  }
}

function formatError(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === "not_configured") {
      return t("assistant-second-opinion.not_configured");
    }
    if (err.code === "quota_exceeded") {
      const q = err.body.quota as { used?: number; limit?: number } | undefined;
      return t("assistant-second-opinion.quota_exceeded", {
        used: q?.used ?? 0,
        limit: q?.limit ?? 10,
      });
    }
  }
  return t("assistant-second-opinion.failed", { error: errorText(err) });
}

export default function SecondOpinionPanel({
  kind,
  plan,
  draftTasks,
  decision,
  manager,
  autoRun = true,
  onClose,
}: SecondOpinionPanelProps) {
  const [opinion, setOpinion] = useState<SecondOpinionResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [currentHash, setCurrentHash] = useState("");
  const [showUncovered, setShowUncovered] = useState(true);
  const reqSeq = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  const targetKey = kind === "plan"
    ? `plan:${plan?.id ?? ""}`
    : `decision:${decision?.todo.id ?? ""}:${decision?.ask?.asked_at ?? ""}`;

  const normalizedTasks = useMemo(
    () => (draftTasks ? planDraftTasks(draftTasks) : plan ? planDraftTasks(plan.tasks) : undefined),
    [draftTasks, plan],
  );

  useEffect(() => {
    let active = true;
    const compute = async () => {
      if (kind === "plan" && plan && normalizedTasks) {
        const h = await planContentHash(plan.id, normalizedTasks);
        if (active) setCurrentHash(h);
      } else if (kind === "decision" && decision) {
        const h = await decisionContentHash(decision.todo.id, decision.todo.title, decision.ask);
        if (active) setCurrentHash(h);
      }
    };
    void compute();
    return () => {
      active = false;
    };
  }, [kind, plan, normalizedTasks, decision]);

  const runReview = useCallback(async (forceRefresh: boolean) => {
    const req = kind === "plan" && plan
      ? {
        kind: "plan" as const,
        plan_id: plan.id,
        draft_tasks: draftTasks ? planDraftTasks(draftTasks) : undefined,
        force_refresh: forceRefresh,
      }
      : kind === "decision" && decision
        ? {
          kind: "decision" as const,
          todo_id: decision.todo.id,
          force_refresh: forceRefresh,
        }
        : null;
    if (!req) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    const seq = ++reqSeq.current;
    setLoading(true);
    setError(null);
    try {
      const res = await requestSecondOpinion(req, manager ?? decision?.todo.manager, controller.signal);
      if (seq !== reqSeq.current || controller.signal.aborted) return;
      setOpinion(res);
      setShowUncovered(res.outcome === "no_blocking_found");
    } catch (e) {
      if (seq !== reqSeq.current || controller.signal.aborted) return;
      setError(formatError(e));
    } finally {
      if (seq === reqSeq.current) {
        setLoading(false);
      }
    }
  }, [kind, plan, draftTasks, decision, manager]);

  const runReviewRef = useRef(runReview);
  useEffect(() => {
    runReviewRef.current = runReview;
  });

  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    reqSeq.current += 1;
    setOpinion(null);
    setError(null);
    setLoading(false);
    setCurrentHash("");
    setShowUncovered(true);
    if (autoRun) {
      void runReviewRef.current(false);
    }
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
      reqSeq.current += 1;
    };
  }, [targetKey, autoRun]);

  const stale = Boolean(opinion && currentHash && opinion.content_hash !== currentHash);
  const uncovered = opinion?.uncovered_scope ?? [];
  const findings = opinion?.findings ?? [];

  return (
    <div
      data-second-opinion-panel
      className="flex min-w-0 flex-col gap-2 rounded-control bg-inset px-3 py-2.5 shadow-hairline"
    >
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="text-submeta font-semibold text-ink">
            {kind === "plan" ? t("assistant-second-opinion.kind_plan") : t("assistant-second-opinion.kind_decision")}
          </span>
          {opinion && (
            <span
              data-second-opinion-outcome={opinion.outcome}
              className={cx(
                "inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-submeta font-medium",
                opinion.outcome === "blocking_found" ? "bg-red-tint text-red" : "bg-field text-ink-2",
              )}
            >
              {opinion.outcome === "blocking_found"
                ? t("assistant-second-opinion.outcome_blocking")
                : t("assistant-second-opinion.outcome_no_blocking")}
            </span>
          )}
          {opinion?.cached && (
            <span className="inline-flex shrink-0 items-center rounded-full bg-field px-2 py-0.5 text-submeta text-ink-3">
              {t("assistant-second-opinion.cached_tag")}
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {!loading && (
            <Button tone="quiet" onClick={() => void runReview(true)} className="whitespace-nowrap">
              {t("assistant-second-opinion.re_evaluate")}
            </Button>
          )}
          {onClose && (
            <Button tone="quiet" onClick={onClose} className="whitespace-nowrap">
              {t("assistant-second-opinion.close")}
            </Button>
          )}
        </div>
      </div>

      {stale && (
        <div
          role="status"
          data-second-opinion-stale
          className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-orange-tint px-2.5 py-1.5 text-label text-orange"
        >
          <span className="min-w-0 flex-1">{t("assistant-second-opinion.stale_badge")}</span>
          <Button tone="secondary" disabled={loading} onClick={() => void runReview(true)} className="shrink-0 whitespace-nowrap">
            {t("assistant-second-opinion.re_evaluate")}
          </Button>
        </div>
      )}

      {loading && (
        <div data-second-opinion-loading className="flex items-center gap-2 py-1 text-label text-ink-2">
          <Loading />
          <span>{t("assistant-second-opinion.loading")}</span>
        </div>
      )}

      {error && (
        <p role="alert" data-second-opinion-error className="rounded-control bg-red-tint px-2.5 py-1.5 text-label text-red [overflow-wrap:anywhere]">
          {error}
        </p>
      )}

      {opinion && !loading && (
        <>
          <p data-second-opinion-summary className="text-label leading-snug text-ink [overflow-wrap:anywhere]">
            {opinion.summary}
          </p>

          {findings.length > 0 && (
            <ul data-second-opinion-findings className="flex min-w-0 flex-col gap-1.5">
              {findings.map((finding, idx) => (
                <li
                  key={idx}
                  data-second-opinion-finding={finding.severity}
                  className="flex min-w-0 flex-col gap-1 rounded-control bg-surface px-2.5 py-2 shadow-hairline"
                >
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className={cx("inline-flex shrink-0 rounded-full px-2 py-0.5 text-submeta font-medium", severityTone(finding.severity))}>
                      {severityLabel(finding.severity)}
                    </span>
                    <span className="min-w-0 text-label font-semibold text-ink [overflow-wrap:anywhere]">
                      {finding.title}
                    </span>
                  </div>
                  {finding.detail && (
                    <p className="text-label leading-snug text-ink-2 [overflow-wrap:anywhere]">
                      {finding.detail}
                    </p>
                  )}
                  {finding.evidence_ref && (
                    <p className="text-submeta text-ink-3 [overflow-wrap:anywhere]">
                      {t("assistant-second-opinion.evidence_label", { ref: finding.evidence_ref })}
                    </p>
                  )}
                  {finding.what_would_change_decision && (
                    <p className="text-submeta text-ink-2 [overflow-wrap:anywhere]">
                      {t("assistant-second-opinion.change_decision_label", { text: finding.what_would_change_decision })}
                    </p>
                  )}
                </li>
              ))}
            </ul>
          )}

          {uncovered.length > 0 && (
            <div data-second-opinion-uncovered className="flex min-w-0 flex-col gap-1">
              <button
                type="button"
                data-second-opinion-uncovered-toggle
                onClick={() => setShowUncovered((prev) => !prev)}
                className="flex w-full items-center justify-between text-left text-submeta font-medium text-ink-2 hover:text-ink"
              >
                <span>{t("assistant-second-opinion.uncovered_toggle", { count: uncovered.length })}</span>
              </button>
              {showUncovered && (
                <ul className="flex min-w-0 flex-col gap-1 rounded-control bg-field px-2.5 py-2 text-label text-ink-2">
                  {uncovered.map((item, idx) => (
                    <li key={idx} className="[overflow-wrap:anywhere]">• {item}</li>
                  ))}
                </ul>
              )}
            </div>
          )}

          {opinion.context_files && opinion.context_files.length > 0 && (
            <div data-second-opinion-files className="flex min-w-0 flex-col gap-1 text-submeta text-ink-3">
              <span className="font-medium">{t("assistant-second-opinion.files_read_heading", { count: opinion.context_files.length })}</span>
              <ul className="flex min-w-0 flex-col gap-0.5">
                {opinion.context_files.map((file) => (
                  <li key={file.path} className="truncate">
                    {file.path} ({file.sha256.slice(0, 12)})
                  </li>
                ))}
              </ul>
            </div>
          )}

          <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-line pt-2 text-submeta text-ink-3">
            <span>{t("assistant-second-opinion.advisory_only")}</span>
            <span>
              {opinion.model || opinion.provider}
              {" · "}
              {t("assistant-second-opinion.quota_line", { used: opinion.quota.used, limit: opinion.quota.limit })}
            </span>
          </div>
        </>
      )}
    </div>
  );
}
