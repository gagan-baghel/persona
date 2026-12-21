import { useCallback, useEffect, useId, useRef, useState, type MouseEvent } from "react";
import { formatDate, t } from "../../i18n";
import { api, ApiError, credentialOwner, enc, getToken } from "../../lib/api";
import { BASE } from "../../lib/base";
import { pageOfPath } from "../../lib/deep-links";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import {
  isMemoryDreamPreferenceEvidenceSummary, isMemoryDreamRegressionSummary,
} from "../../lib/memory-quality";
import {
  parseMemoryDreamPhase, parseMemoryDreamReason, parseMemoryDreamState, parseMemoryDreamUndo,
  type MemoryDreamChange, type MemoryDreamOperationID, type MemoryDreamRun, type MemoryDreamSource, type MemoryDreamStatus,
} from "../../lib/memory-dream-wire";
import {
  parseMemoryDreamBoundaryPattern, parseMemoryDreamPreferenceEvidenceStatus, parseMemoryDreamProposalScope,
  parseMemoryDreamRegressionGateStatus,
  type MemoryDreamPreferenceEvidenceSummary, type MemoryDreamProposal, type MemoryDreamProposalDecisionResponse,
  type MemoryDreamProposalID, type MemoryDreamProposalsResponse, type MemoryDreamRegressionGateStatus,
  type MemoryDreamRegressionSummary,
} from "../../lib/memory-dream-proposals-wire";
import { navigate } from "../../lib/router";
import { Button, Dialog, Pill, cx, type PillTone } from "../../ui/atoms";
import { computeLineDiff } from "../machines/fileDiff";
import { CompactRowHints, Disclosure, Row, RowFailed } from "./SettingsParts";

const PATH = "/assistant/memory/dreams";
const PROPOSALS_PATH = `${PATH}/proposals`;
const REFRESH_MS = 10_000;

function word(key: string) {
  return t(`settings-memory-dreams.${key}`);
}

function why(reason?: string) {
  if (!reason) return;
  const known = parseMemoryDreamReason(reason);
  return word(typeof known === "string" ? `reason_${known}` : "reason_unknown");
}

function when(value?: string) {
  return value && Number.isFinite(Date.parse(value)) ? formatDate(value, { dateStyle: "medium", timeStyle: "short" }) : undefined;
}

function hasDreams(data: unknown): data is MemoryDreamStatus {
  if (!data || typeof data !== "object" || !("current" in data) || !("history" in data)) return false;
  return !!data.current && typeof data.current === "object" && "state" in data.current
    && typeof data.current.state === "string" && Array.isArray(data.history);
}

function isValidProposal(item: unknown): item is MemoryDreamProposal {
  if (!item || typeof item !== "object") return false;
  const p = item as Record<string, unknown>;
  return typeof p.id === "string"
    && typeof p.scope === "string"
    && typeof p.entity_label === "string"
    && typeof p.lang === "string"
    && typeof p.after === "string"
    && Array.isArray(p.pairs)
    && p.pairs.every((pair) => !!pair && typeof pair === "object"
      && typeof (pair as Record<string, unknown>).before === "string"
      && typeof (pair as Record<string, unknown>).after === "string");
}

function hasProposals(data: unknown): data is MemoryDreamProposalsResponse {
  if (!data || typeof data !== "object" || !("proposals" in data) || !("regression_count" in data)) return false;
  const obj = data as { proposals: unknown; regression_count: unknown };
  return Array.isArray(obj.proposals)
    && typeof obj.regression_count === "number"
    && obj.proposals.every(isValidProposal);
}

function hasDecision(data: unknown): data is MemoryDreamProposalDecisionResponse {
  return !!data && typeof data === "object" && "proposal" in data && !!data.proposal && typeof data.proposal === "object";
}

function safeSources(list?: MemoryDreamSource[]): MemoryDreamSource[] {
  return (list ?? []).flatMap((source) => {
    // eslint-disable-next-line no-control-regex
    if (typeof source.href !== "string" || !/^\/(?![\/\\])/.test(source.href) || /[\\\u0000-\u001f\u007f]/.test(source.href)) return [];
    const url = new URL(source.href, "https://placeholder.invalid");
    const page = pageOfPath(url.pathname, url.search, url.hash);
    return page ? [source] : [];
  });
}

export function MemoryDreams({ manager, owner, saving, readOnly, refreshKey, onMemoryChanged }: {
  manager: string;
  owner: string;
  saving: boolean;
  readOnly: boolean;
  refreshKey?: number;
  onMemoryChanged: () => void;
}) {
  const [data, setData] = useState<MemoryDreamStatus>();
  const [proposals, setProposals] = useState<MemoryDreamProposal[]>([]);
  const [regressionCount, setRegressionCount] = useState(0);
  const [preferenceEvidence, setPreferenceEvidence] = useState<MemoryDreamPreferenceEvidenceSummary>();
  const [error, setError] = useState(false);
  const [open, setOpen] = useState<MemoryDreamOperationID>();
  const [historyOpen, setHistoryOpen] = useState(false);
  const [undoing, setUndoing] = useState(false);
  const [undoError, setUndoError] = useState(false);
  const [deciding, setDeciding] = useState<{ id: MemoryDreamProposalID; action: "approve" | "reject" }>();
  const [proposalError, setProposalError] = useState<"failed" | "conflict" | "gate_conflict" | "denied" | "forbidden">();
  const read = useRef<AbortController | null>(null);
  const write = useRef<AbortController | null>(null);
  const unsupported = useRef(false);
  const proposalsUnsupported = useRef(false);
  const selected = open === data?.last?.id ? data?.last : data?.history.find((run) => run.id === open);

  const scope = useCallback((signal: AbortSignal) => {
    const token = getToken();
    return {
      headers: { [MANAGER_HEADER]: manager }, signal, token, tokenOwner: owner,
      isAuthContextCurrent: () => !signal.aborted && owner === credentialOwner() && token === getToken(),
    };
  }, [manager, owner]);

  const load = useCallback(async () => {
    if (read.current || write.current || unsupported.current || document.hidden) return;
    const controller = new AbortController();
    const request = scope(controller.signal);
    if (!request.isAuthContextCurrent()) return;
    read.current = controller;
    try {
      const next = await api<unknown>(PATH, request);
      if (!request.isAuthContextCurrent()) return;
      if (hasDreams(next)) {
        setData(next);
        if (!proposalsUnsupported.current) {
          try {
            const pNext = await api<unknown>(PROPOSALS_PATH, request);
            if (!request.isAuthContextCurrent()) return;
            if (hasProposals(pNext)) {
              setProposals(pNext.proposals);
              setRegressionCount(pNext.regression_count);
              setPreferenceEvidence(
                isMemoryDreamPreferenceEvidenceSummary(pNext.preference_evidence) ? pNext.preference_evidence : undefined,
              );
            } else {
              proposalsUnsupported.current = true;
              setPreferenceEvidence(undefined);
            }
          } catch (pCause) {
            if (!request.isAuthContextCurrent()) return;
            if (pCause instanceof ApiError && (pCause.status === 403 || pCause.status === 404)) {
              proposalsUnsupported.current = true;
              setProposals([]);
              setRegressionCount(0);
              setPreferenceEvidence(undefined);
            }
          }
        }
      } else {
        unsupported.current = true;
      }
      setError(false);
    } catch (cause) {
      if (!request.isAuthContextCurrent()) return;
      if (cause instanceof ApiError && (cause.status === 403 || cause.status === 404)) {
        unsupported.current = true;
        setData(undefined);
        setProposals([]);
        setRegressionCount(0);
        setPreferenceEvidence(undefined);
        setError(false);
      } else {
        setError(true);
      }
    } finally {
      if (read.current === controller) read.current = null;
    }
  }, [scope]);

  useEffect(() => {
    unsupported.current = false;
    proposalsUnsupported.current = false;
    setData(undefined);
    setProposals([]);
    setRegressionCount(0);
    setPreferenceEvidence(undefined);
    setError(false);
    setProposalError(undefined);
    setOpen(undefined);
    setDeciding(undefined);
    return () => {
      write.current?.abort();
      write.current = null;
    };
  }, [manager, owner]);

  useEffect(() => {
    if (!refreshKey || saving || write.current) return;
    read.current?.abort();
    read.current = null;
    void load();
  }, [refreshKey, load, saving]);

  useEffect(() => {
    if (saving) return;
    const refresh = () => { void load(); };
    refresh();
    const interval = window.setInterval(refresh, REFRESH_MS);
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    return () => {
      window.clearInterval(interval);
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      read.current?.abort();
      read.current = null;
    };
  }, [load, saving]);

  useEffect(() => () => { write.current?.abort(); }, []);

  async function undo(run: MemoryDreamRun) {
    if (readOnly || run.change?.undo !== "available" || write.current) return;
    const controller = new AbortController();
    const request = scope(controller.signal);
    if (!request.isAuthContextCurrent()) return;
    read.current?.abort();
    read.current = null;
    write.current = controller;
    setUndoing(true);
    setUndoError(false);
    let reload = false;
    try {
      const next = await api<unknown>(`${PATH}/${enc(run.id)}/undo`, { ...request, method: "POST" });
      if (!request.isAuthContextCurrent()) return;
      if (hasDreams(next)) setData(next);
      else reload = true;
      onMemoryChanged();
    } catch (cause) {
      if (!request.isAuthContextCurrent()) return;
      if (cause instanceof ApiError && cause.status === 409 && hasDreams(cause.body)) {
        setData(cause.body);
      } else {
        setUndoError(true);
        reload = true;
      }
    } finally {
      if (write.current === controller) write.current = null;
      if (request.isAuthContextCurrent()) {
        setUndoing(false);
        if (reload) void load();
      }
    }
  }

  async function decideProposal(proposal: MemoryDreamProposal, action: "approve" | "reject") {
    if (readOnly || write.current) return;
    const controller = new AbortController();
    const request = scope(controller.signal);
    if (!request.isAuthContextCurrent()) return;
    read.current?.abort();
    read.current = null;
    write.current = controller;
    setDeciding({ id: proposal.id, action });
    setProposalError(undefined);
    let shouldReload = true;
    try {
      const res = await api<unknown>(`${PROPOSALS_PATH}/${enc(proposal.id)}/${action}`, { ...request, method: "POST" });
      if (!request.isAuthContextCurrent()) return;
      setProposals((prev) => prev.filter((item) => item.id !== proposal.id));
      if (action === "approve") {
        if (hasDecision(res) && res.applied_run) {
          const applied = res.applied_run;
          setData((prev) => prev ? {
            ...prev,
            last: applied,
            history: [applied, ...prev.history.filter((run) => run.id !== applied.id)],
          } : prev);
        }
        onMemoryChanged();
      }
    } catch (cause) {
      if (!request.isAuthContextCurrent()) return;
      if (cause instanceof ApiError && cause.status === 422) {
        setProposalError("denied");
      } else if (cause instanceof ApiError && cause.status === 403) {
        setProposalError("forbidden");
      } else if (cause instanceof ApiError && cause.status === 409) {
        setProposalError(isMemoryDreamRegressionSummary(proposal.regression) ? "gate_conflict" : "conflict");
      } else {
        setProposalError("failed");
      }
    } finally {
      if (write.current === controller) write.current = null;
      if (request.isAuthContextCurrent()) {
        setDeciding(undefined);
        if (shouldReload) void load();
      }
    }
  }

  if (!data && !error) return null;
  const previous = data?.history.filter((run) => run.id !== data.last?.id) ?? [];
  const nextCheck = when(data?.current.next_at);
  const phase = data && parseMemoryDreamPhase(data.current.state);
  const evidenceRun = preferenceEvidence?.run_id
    ? (data?.last?.id === preferenceEvidence.run_id ? data.last : data?.history.find((run) => run.id === preferenceEvidence.run_id))
    : undefined;
  const proposalErrorText = proposalError === "denied"
    ? word("proposal_gate_denied")
    : proposalError === "gate_conflict"
      ? word("proposal_gate_conflict")
      : proposalError === "conflict"
        ? word("proposal_conflict")
        : proposalError === "forbidden"
          ? word("proposal_read_only")
          : proposalError === "failed"
            ? word("proposal_failed")
            : undefined;
  function openRun(run: MemoryDreamRun) {
    setUndoError(false);
    setOpen(run.id);
  }
  return (
    <>
      {data && (
        <CompactRowHints.Provider value={false}>
          <div data-testid="memory-dreams" className="divide-y divide-line">
            {preferenceEvidence && (
              <PreferenceEvidenceBanner
                evidence={preferenceEvidence}
                onInspect={evidenceRun?.change ? () => openRun(evidenceRun) : undefined}
              />
            )}
            {(proposals.length > 0 || proposalErrorText) && (
              <div data-testid="memory-dream-proposals" className="space-y-3 px-4 py-3">
                <div className="flex items-center gap-2">
                  <h3 className="text-meta font-medium text-ink">{word("proposals_title")}</h3>
                  {proposals.length > 0 && <Pill>{proposals.length}</Pill>}
                </div>
                {proposalErrorText && (
                  <p role="alert" className="text-meta text-red">
                    {proposalErrorText}
                  </p>
                )}
                {proposals.map((proposal) => (
                  <ProposalCard
                    key={proposal.id}
                    proposal={proposal}
                    readOnly={readOnly}
                    deciding={deciding}
                    onApprove={() => void decideProposal(proposal, "approve")}
                    onReject={() => void decideProposal(proposal, "reject")}
                  />
                ))}
              </div>
            )}
            {regressionCount > 0 && (
              <p data-testid="memory-dream-regression-note" className="px-4 py-2 text-meta text-ink-3">
                {t("settings-memory-dreams.regression_note", { count: regressionCount })}
              </p>
            )}
            <div role="status" aria-live="polite">
              <Row
                label={word("current")}
                hint={[why(data.current.reason), nextCheck && t("settings-memory-dreams.next_check", { when: nextCheck })].filter(Boolean).join(" ")}
                wrapHint
                wrapLabel
              >
                {word(typeof phase === "string" ? phase : "unknown")}
              </Row>
            </div>
            {data.last ? <RunRow label={word("last")} run={data.last} onOpen={openRun} /> : (
              <Row label={word("last")} hint={word("never")} wrapHint />
            )}
            {previous.length > 0 && (
              <div className="px-4 py-2">
                <Disclosure title={word("history")} open={historyOpen} onToggle={() => setHistoryOpen(!historyOpen)}>
                  <div className="divide-y divide-line">
                    {previous.map((run) => <RunRow key={run.id} label={runName(run)} run={run} onOpen={openRun} />)}
                  </div>
                </Disclosure>
              </div>
            )}
          </div>
        </CompactRowHints.Provider>
      )}
      {error && <RowFailed text={word("load_failed")} retry={word("retry")} onRetry={() => void load()} />}
      {selected?.change && (
        <DreamReview
          run={selected}
          change={selected.change}
          readOnly={readOnly}
          undoing={undoing}
          undoError={undoError}
          preferenceEvidence={selected.kind === "preferences" && preferenceEvidence?.run_id === selected.id ? preferenceEvidence : undefined}
          onClose={() => setOpen(undefined)}
          onUndo={() => void undo(selected)}
        />
      )}
    </>
  );
}

function PreferenceEvidenceBanner({
  evidence,
  onInspect,
}: {
  evidence: MemoryDreamPreferenceEvidenceSummary;
  onInspect?: () => void;
}) {
  const parsed = parseMemoryDreamPreferenceEvidenceStatus(evidence.status);
  const verified = parsed === "verified";
  return (
    <div
      data-testid="memory-dream-preference-evidence"
      className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5"
    >
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          <Pill tone={verified ? "green" : "orange"}>
            {word(verified ? "evidence_verified_badge" : "evidence_unavailable_badge")}
          </Pill>
        </div>
        <p className="text-submeta leading-snug text-ink-2">
          {verified
            ? t("settings-memory-dreams.evidence_verified_detail", { count: evidence.source_message_count })
            : word("evidence_unavailable_detail")}
        </p>
      </div>
      {onInspect && (
        <Button tone="quiet" size="sm" className="touch-hit" onClick={onInspect}>
          {word("evidence_inspect_run")}
        </Button>
      )}
    </div>
  );
}

function ProposalRegressionGate({
  regression,
  status,
  reasonId,
}: {
  regression: MemoryDreamRegressionSummary;
  status: MemoryDreamRegressionGateStatus | "unknown";
  reasonId: string;
}) {
  const tone: PillTone | undefined =
    status === "ready"
      ? "green"
      : status === "failed"
        ? "red"
        : status === "missing" || status === "stale" || status === "unverified"
          ? "orange"
          : undefined;
  const badge = word(`gate_${status}_badge`);
  const detail = (() => {
    switch (status) {
      case "ready":
        return t("settings-memory-dreams.gate_ready_detail", {
          pass: regression.pass,
          executable: regression.executable,
        });
      case "failed":
        return regression.hard_block > 0
          ? t("settings-memory-dreams.gate_failed_hard_block_detail", {
            fail: regression.fail,
            hardBlock: regression.hard_block,
            pass: regression.pass,
            executable: regression.executable,
          })
          : t("settings-memory-dreams.gate_failed_detail", {
            fail: regression.fail,
            pass: regression.pass,
            executable: regression.executable,
          });
      case "missing":
        return t("settings-memory-dreams.gate_missing_detail", {
          required: regression.required_executable,
        });
      case "stale":
        return t("settings-memory-dreams.gate_stale_detail", {
          pass: regression.pass,
          executable: regression.executable,
        });
      case "unverified":
        return t("settings-memory-dreams.gate_unverified_detail", {
          executable: regression.executable,
          required: regression.required_executable,
          unverified: regression.unverified,
        });
      default:
        return word("gate_unknown_detail");
    }
  })();
  const hasCounts =
    regression.executable > 0 ||
    regression.fail > 0 ||
    regression.hard_block > 0 ||
    regression.unverified > 0;
  return (
    <div
      data-testid="memory-dream-proposal-regression"
      data-gate-status={status}
      className="space-y-1.5 rounded-control bg-field px-2.5 py-2"
    >
      <div className="flex flex-wrap items-center gap-2">
        <Pill tone={tone}>{badge}</Pill>
      </div>
      <p
        id={reasonId}
        className={cx("text-meta leading-snug", status === "failed" ? "text-red" : "text-ink-2")}
      >
        {detail}
      </p>
      {hasCounts && (
        <p className="text-submeta leading-snug text-ink-3 tabular-nums">
          {t("settings-memory-dreams.gate_metrics_summary", {
            pass: regression.pass,
            fail: regression.fail,
            hardBlock: regression.hard_block,
            unverified: regression.unverified,
            executable: regression.executable,
            required: regression.required_executable,
          })}
        </p>
      )}
    </div>
  );
}

function ProposalCard({ proposal, readOnly, deciding, onApprove, onReject }: {
  proposal: MemoryDreamProposal;
  readOnly: boolean;
  deciding?: { id: MemoryDreamProposalID; action: "approve" | "reject" };
  onApprove: () => void;
  onReject: () => void;
}) {
  const [sourcesOpen, setSourcesOpen] = useState(false);
  const gateReasonId = useId();
  const scope = parseMemoryDreamProposalScope(proposal.scope);
  const isGlobal = scope === "global_boundary";
  const pattern = isGlobal && proposal.boundary_pattern ? parseMemoryDreamBoundaryPattern(proposal.boundary_pattern) : undefined;
  const knownPattern = typeof pattern === "string" ? pattern : undefined;
  const pairs = Array.isArray(proposal.pairs) ? proposal.pairs : [];
  const sources = safeSources(proposal.sources);
  const regression = isMemoryDreamRegressionSummary(proposal.regression) ? proposal.regression : undefined;
  const parsedGate = regression ? parseMemoryDreamRegressionGateStatus(regression.status) : undefined;
  const regressionStatus: MemoryDreamRegressionGateStatus | "unknown" | undefined =
    regression ? (typeof parsedGate === "string" ? parsedGate : "unknown") : undefined;
  const approveBlocked = regression !== undefined && regressionStatus !== "ready";
  const anyBusy = deciding !== undefined;
  const approvingThis = deciding?.id === proposal.id && deciding.action === "approve";
  const rejectingThis = deciding?.id === proposal.id && deciding.action === "reject";
  const title = isGlobal
    ? word(knownPattern ? `boundary_title_${knownPattern}` : "boundary_title_unknown")
    : proposal.entity_label;
  const entitySummary = !isGlobal
    ? (pairs.length > 0
      ? t("settings-memory-dreams.proposal_summary_entity", { count: pairs.length, entity: proposal.entity_label })
      : proposal.summary)
    : undefined;
  const globalGuidance = isGlobal
    ? (knownPattern ? word(`boundary_guidance_${knownPattern}`) : proposal.after)
    : undefined;
  const hasBeforeStyle = !isGlobal && typeof proposal.before === "string" && proposal.before.trim() !== "";

  const openSource = (event: MouseEvent<HTMLAnchorElement>, path: string) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    navigate(path);
  };

  return (
    <div data-testid={`memory-dream-proposal-${proposal.id}`} className="space-y-2.5 rounded-card bg-inset p-3 shadow-hairline">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-body font-medium text-ink">{title}</span>
        <Pill tone={isGlobal ? "accent" : undefined}>
          {word(isGlobal ? "scope_global_boundary" : "scope_entity_style")}
        </Pill>
        {!isGlobal && <Pill tone="outline">{proposal.lang.toUpperCase()}</Pill>}
      </div>
      {entitySummary && <p className="text-meta text-ink-2">{entitySummary}</p>}
      {globalGuidance && (
        <p className="rounded-control bg-field px-2.5 py-2 text-body text-ink">{globalGuidance}</p>
      )}
      {hasBeforeStyle && (
        <div data-testid="memory-dream-proposal-replace-diff" className="space-y-1 rounded-control bg-field px-2.5 py-2 text-meta">
          <div className="text-ink-2">
            <span className="mr-1.5 font-medium text-ink-3">{word("before")}:</span>
            <span className="rounded bg-red-tint px-1 py-0.5">{proposal.before}</span>
          </div>
          <div className="text-ink">
            <span className="mr-1.5 font-medium text-ink-3">{word("after")}:</span>
            <span className="rounded bg-green-tint px-1 py-0.5">{proposal.after}</span>
          </div>
        </div>
      )}
      {pairs.length > 0 && (
        <ul className="space-y-1.5">
          {pairs.map((pair, idx) => (
            <li key={`${idx}-${pair.before}`} className="rounded-control bg-field px-2.5 py-2 text-meta leading-relaxed text-ink">
              <span className="rounded bg-red-tint px-1 py-0.5 text-ink-2">{pair.before}</span>
              <span className="mx-1.5 text-ink-3" aria-hidden="true">→</span>
              <span className="rounded bg-green-tint px-1 py-0.5 text-ink">{pair.after}</span>
            </li>
          ))}
        </ul>
      )}
      {sources.length > 0 && (
        <Disclosure
          title={t("settings-memory-dreams.proposal_sources", { count: sources.length })}
          open={sourcesOpen}
          onToggle={() => setSourcesOpen(!sourcesOpen)}
        >
          <ul className="divide-y divide-line">
            {sources.map((source, index) => (
              <li key={source.href}>
                <a href={BASE + source.href} onClick={(event) => openSource(event, source.href)}
                  className="touch-hit inline-flex items-center text-meta text-accent-ink underline underline-offset-2">
                  {source.label || t(source.kind === "message" ? "settings-memory-dreams.source_message" : "settings-memory-dreams.source_conversation", { index: index + 1 })}
                </a>
              </li>
            ))}
          </ul>
        </Disclosure>
      )}
      {regression && regressionStatus && (
        <ProposalRegressionGate regression={regression} status={regressionStatus} reasonId={gateReasonId} />
      )}
      {!readOnly && (
        <div className="flex items-center justify-end gap-2 pt-1">
          <Button tone="quiet" size="sm" className="touch-hit" disabled={anyBusy} busy={rejectingThis} onClick={onReject}>
            {word("reject")}
          </Button>
          <Button
            tone="primary"
            size="sm"
            className="touch-hit"
            disabled={anyBusy || approveBlocked}
            busy={approvingThis}
            aria-describedby={approveBlocked ? gateReasonId : undefined}
            onClick={onApprove}
          >
            {word("approve")}
          </Button>
        </div>
      )}
    </div>
  );
}

function runName(run: MemoryDreamRun) {
  switch (run.kind) {
    case "preferences": return word("preferences");
    case "communication_style": return word("communication_style");
    default: return word("unknown");
  }
}

function RunRow({ label, run, onOpen }: { label: string; run: MemoryDreamRun; onOpen: (run: MemoryDreamRun) => void }) {
  const details = run.change?.source_deleted === true ? word("source_deleted") : (
    run.change?.summary || why(run.reason) || (run.state === "no_change" ? word("no_change_detail") : runName(run))
  );
  const date = when(run.finished_at || run.started_at);
  const state = parseMemoryDreamState(run.state);
  return (
    <Row label={label} hint={[date, details].filter(Boolean).join(" · ")} wrapHint wrapLabel
      onClick={run.change ? () => onOpen(run) : undefined}>
      <span className={state === "failed" ? "text-red" : undefined}>{word(typeof state === "string" ? state : "unknown")}</span>
    </Row>
  );
}

function DreamReview({ run, change, readOnly, undoing, undoError, preferenceEvidence, onClose, onUndo }: {
  run: MemoryDreamRun; change: MemoryDreamChange; readOnly: boolean; undoing: boolean;
  undoError: boolean; preferenceEvidence?: MemoryDreamPreferenceEvidenceSummary; onClose: () => void; onUndo: () => void;
}) {
  const sourceDeleted = change.source_deleted === true;
  const sources = safeSources(change.sources);
  const evidenceStatus = preferenceEvidence ? parseMemoryDreamPreferenceEvidenceStatus(preferenceEvidence.status) : undefined;
  const undoState = parseMemoryDreamUndo(change.undo);
  const undoNotice = undoing ? word("undoing") : undoState === "available" ? undefined : word(
    typeof undoState === "string" ? `undo_${undoState}` : "unknown",
  );
  const openSource = (event: MouseEvent<HTMLAnchorElement>, path: string) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    onClose();
    navigate(path);
  };
  return (
    <Dialog open onClose={() => { if (!undoing) onClose(); }} title={runName(run)} width={600} footer={
      <>
        <Button tone="quiet" className="touch-hit" disabled={undoing} onClick={onClose}>{word("close")}</Button>
        {!readOnly && change.undo === "available" && <Button className="touch-hit" busy={undoing} onClick={onUndo}>{word("undo")}</Button>}
      </>
    }>
      <div className="space-y-4">
        {sourceDeleted ? <p className="text-meta text-ink-2">{word("source_deleted")}</p> : <DreamDiff change={change} />}
        {preferenceEvidence && (
          <div data-testid="dream-review-preference-evidence" className="flex flex-wrap items-center gap-2">
            <Pill tone={evidenceStatus === "verified" ? "green" : "orange"}>
              {word(evidenceStatus === "verified" ? "evidence_verified_badge" : "evidence_unavailable_badge")}
            </Pill>
            <span className="text-submeta text-ink-2">
              {evidenceStatus === "verified"
                ? t("settings-memory-dreams.evidence_verified_detail", { count: preferenceEvidence.source_message_count })
                : word("evidence_unavailable_detail")}
            </span>
          </div>
        )}
        {sources.length > 0 && (
          <div>
            <h3 className="text-meta font-medium text-ink">{word("sources")}</h3>
            <ul className="divide-y divide-line">
              {sources.map((source, index) => (
                <li key={source.href}>
                  <a href={BASE + source.href} onClick={(event) => openSource(event, source.href)}
                    className="touch-hit inline-flex items-center text-meta text-accent-ink underline underline-offset-2">
                    {source.label || t(source.kind === "message" ? "settings-memory-dreams.source_message" : "settings-memory-dreams.source_conversation", { index: index + 1 })}
                  </a>
                </li>
              ))}
            </ul>
          </div>
        )}
        {undoNotice && <p role="status" className={cx("text-meta", change.undo === "conflict" ? "text-red" : "text-ink-2")}>{undoNotice}</p>}
        {undoError && <p role="alert" className="text-meta text-red">{word("undo_failed")}</p>}
      </div>
    </Dialog>
  );
}

function DreamDiff({ change }: { change: MemoryDreamChange }) {
  const lines = computeLineDiff(change.before ?? "", change.after ?? "").hunks.flatMap((hunk) => hunk.lines);
  const removed = new Set(lines.flatMap((line) => line.type === "del" ? [line.oldLine] : []));
  const added = new Set(lines.flatMap((line) => line.type === "add" ? [line.newLine] : []));
  return (
    <>
      {change.summary && <p className="text-body text-ink">{change.summary}</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        <MemoryVersion title={word("before")} content={change.before} changed={removed} tone="bg-red-tint" />
        <MemoryVersion title={word("after")} content={change.after} changed={added} tone="bg-green-tint" />
      </div>
    </>
  );
}

function MemoryVersion({ title, content, changed, tone }: {
  title: string; content?: string; changed: ReadonlySet<number | undefined>; tone: string;
}) {
  const lines = content?.split("\n") ?? [];
  return (
    <div className="min-w-0 space-y-1.5">
      <h3 className="text-meta font-medium text-ink">{title}</h3>
      <div className="whitespace-pre-wrap break-words rounded-control bg-field p-3 text-body leading-relaxed text-ink">
        {content ? lines.map((line, index) => (
          <span key={index} className={changed.has(index + 1) ? tone : undefined}>{line}{index + 1 < lines.length && "\n"}</span>
        )) : <span className="text-ink-3">{word("empty")}</span>}
      </div>
    </div>
  );
}
