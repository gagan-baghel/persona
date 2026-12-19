// What the switch divider's chip opens (#5054, EngineSwitchDivider.tsx): the handoff the new engine was given, under a
// title saying what it is, selectable; the rest of a handoff the hub cut for the page loads on "View full text". Off the
// first screen: the divider loads it as it is drawn, so it is in before the chip is first pressed.
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { api, enc, errorText, sessionPath } from "../../lib/api";
import { agentName } from "../../lib/agent-kind";
import { apiTaskTwin, taskOwnerHeaders } from "../../lib/task-twin";
import { ENGINE_SWITCH_KIND, engineSwitchOf, type EngineSwitch } from "../../lib/engine-switch";
import { bytes } from "../../lib/format";
import { withoutCutMark } from "../../lib/tool-detail";
import { parseUserText } from "../../lib/turns";
import type { Item, ItemsPage } from "../../lib/types";
import { t } from "../../i18n";
import { cx, Spinner } from "../../ui/atoms";
import { DisclosureHeader, DisclosureSection } from "../../ui/DisclosureSection";
import { Icon } from "../../ui/icons";
import { useFullText } from "./FullText";
import { HandoffActions } from "./HandoffActions";

/** The handoff in the whole text of the message, once fetched. */
function wholeHandoff(raw: string): string | undefined {
  for (const c of parseUserText(raw).contexts) if (c.kind === ENGINE_SWITCH_KIND) return engineSwitchOf(c)?.text;
  return undefined;
}

export type EngineHandoffFullItem = string | Pick<Item, "text" | "source_fingerprint">;

export interface EngineHandoffPanelProps {
  /** The panel's DOM id (referenced by the switch chip's `aria-controls`). */
  id: string;
  sw: EngineSwitch;
  /** The message's transcript item, for the rest of a handoff the hub cut for the page (`full_size`). */
  item?: Item;
  /** Session machine id for the default full-text fetcher; also scopes controlled full-text state when provided. */
  mid?: string;
  /** Session id for the default full-text fetcher; also scopes controlled full-text state when provided. */
  sid?: string;
  /** Optional stable source scope for controlled full-text state when `mid`/`sid` are absent or do not identify the loader source. */
  scopeKey?: string;
  /** Explicit complete handoff text owned by a controlled panel; skips the default full-text loader. */
  fullText?: string;
  /** Controlled loader for a truncated item (`item.full_size`); replaces the default `fullItem` API call. */
  loadFullItem?: (item: Item) => Promise<EngineHandoffFullItem>;
  /** Optional custom footer control (or `null`) when a controlled panel owns full-text loading UI itself. */
  more?: ReactNode;
  /** Optional notification when `loadFullItem` rejects or fails fingerprint validation. */
  onLoadError?: (error: unknown) => void;
}

function resolveLoadedHandoff(cut: Item, result: EngineHandoffFullItem): string | undefined {
  if (typeof result === "string") {
    return wholeHandoff(result) ?? (result || undefined);
  }
  if (cut.source_fingerprint && cut.source_fingerprint !== result.source_fingerprint) {
    throw new Error(t("chat-fulltext.failed"));
  }
  return wholeHandoff(result.text ?? "");
}

function isControlled(props: EngineHandoffPanelProps): boolean {
  return props.fullText !== undefined || props.loadFullItem !== undefined || props.more !== undefined;
}

/** `id`: the panel's (the chip's aria-controls). `item`: the message's transcript item, for the rest of a handoff the
 *  hub cut for the page (`full_size`). */
export function EngineHandoffPanel(props: EngineHandoffPanelProps) {
  if (isControlled(props)) return <ControlledEngineHandoffPanel {...props} />;
  return <DefaultEngineHandoffPanel id={props.id} sw={props.sw} item={props.item} mid={props.mid} sid={props.sid} />;
}

function DefaultEngineHandoffPanel({ id, sw, item, mid, sid }: Pick<EngineHandoffPanelProps, "id" | "sw" | "item" | "mid" | "sid">) {
  const cut = item?.full_size ? item : undefined;
  const full = useFullText(cut, mid, sid);
  const handoff = cut ? ((!full.more && wholeHandoff(full.text)) || withoutCutMark(sw.text)) : sw.text;
  return <EngineHandoffPanelView id={id} sw={sw} handoff={handoff} more={full.more} mid={mid} />;
}

function controlledFullTextKey(
  cut: Item | undefined,
  canLoad: boolean,
  mid: string | undefined,
  sid: string | undefined,
  scopeKey: string | undefined,
): string {
  if (!cut || !canLoad) return "";
  return JSON.stringify([
    scopeKey ?? null,
    mid ?? null,
    sid ?? null,
    cut.id,
    cut.text ?? null,
    cut.full_size,
    cut.source_fingerprint ?? null,
  ]);
}

function ControlledEngineHandoffPanel({
  id,
  sw,
  item,
  mid,
  sid,
  scopeKey,
  fullText,
  loadFullItem,
  more,
  onLoadError,
}: EngineHandoffPanelProps) {
  const cut = item?.full_size ? item : undefined;
  const canLoad = Boolean(cut && loadFullItem && fullText === undefined && more === undefined);
  const key = controlledFullTextKey(cut, canLoad, mid, sid, scopeKey);
  const [scope, setScope] = useState<{ key: string; epoch: number }>(() => ({ key, epoch: 1 }));
  const [loaded, setLoaded] = useState<{ epoch: number; text: string } | null>(null);
  const [status, setStatus] = useState<{ epoch: number; state: "idle" | "loading" | "failed" } | null>(null);
  if (scope.key !== key) {
    setScope({ key, epoch: scope.epoch + 1 });
    setLoaded(null);
    setStatus(null);
  }
  const activeEpoch = useRef(0);
  const pending = useRef<{ epoch: number; promise: Promise<void> } | null>(null);
  const onLoadErrorRef = useRef(onLoadError);

  useLayoutEffect(() => {
    onLoadErrorRef.current = onLoadError;
  }, [onLoadError]);

  useLayoutEffect(() => {
    activeEpoch.current = scope.epoch;
    return () => {
      activeEpoch.current = 0;
      if (pending.current?.epoch === scope.epoch) pending.current = null;
    };
  }, [scope.epoch]);

  const state = status?.epoch === scope.epoch ? status.state : "idle";
  const resolved = loaded?.epoch === scope.epoch ? loaded.text : undefined;

  const load = () => {
    const loadEpoch = scope.epoch;
    if (!cut || !loadFullItem || !canLoad || resolved !== undefined || pending.current?.epoch === loadEpoch) return;
    setStatus({ epoch: loadEpoch, state: "loading" });
    let request: Promise<EngineHandoffFullItem>;
    try {
      request = Promise.resolve(loadFullItem(cut));
    } catch (error) {
      request = Promise.reject(error);
    }
    const promise = request
      .then((result) => {
        if (activeEpoch.current !== loadEpoch) return;
        const extracted = resolveLoadedHandoff(cut, result);
        setLoaded({ epoch: loadEpoch, text: extracted || withoutCutMark(sw.text) });
        setStatus({ epoch: loadEpoch, state: "idle" });
      })
      .catch((error: unknown) => {
        if (activeEpoch.current === loadEpoch) {
          setStatus({ epoch: loadEpoch, state: "failed" });
          onLoadErrorRef.current?.(error);
        }
      })
      .finally(() => {
        if (pending.current?.promise === promise) pending.current = null;
      });
    pending.current = { epoch: loadEpoch, promise };
  };

  const handoff = fullText !== undefined ? fullText : cut ? (resolved ?? withoutCutMark(sw.text)) : sw.text;
  const footer =
    more !== undefined
      ? more
      : fullText === undefined && cut && loadFullItem && resolved === undefined
        ? <HandoffFullTextButton size={cut.full_size!} state={state} onClick={load} />
        : null;

  return <EngineHandoffPanelView id={id} sw={sw} handoff={handoff} more={footer} mid={mid} />;
}

function EngineHandoffPanelView({ id, sw, handoff, more, mid }: { id: string; sw: EngineSwitch; handoff: string; more: ReactNode; mid?: string }) {
  return (
    <div id={id} className="mx-auto mt-2 max-w-full rounded-card border border-line-strong bg-inset px-4 py-3 select-text" data-engine-handoff>
      <div className={sw.handoffId ? "mb-3 text-card-title font-semibold text-ink" : "mb-1.5 text-label font-medium text-ink-2"}>
        {t(sw.handoffId ? "chat-engine.handoff_summary" : "chat-engine.handoff_title")}
      </div>
      {sw.handoffId && sw.todoId
        ? <CompactHandoff key={`${sw.todoId}/${sw.handoffId}`} todo={sw.todoId} id={sw.handoffId} sw={sw} fallback={handoff} more={more} mid={mid} />
        : <>{handoffBody(handoff)}{more}</>}
    </div>
  );
}

interface SourceRange {
  machine_id: string;
  session_id: string;
  from_seq: number;
  to_seq: number;
  history?: string;
  omitted?: boolean;
}

interface HandoffRecord {
  id: string;
  summary: string;
  source_model?: string;
  target_model?: string;
  source_tier?: string;
  target_tier?: string;
  target_machine?: string;
  budget?: { limit_tokens: number; kept_tokens: number; reserved_tokens?: number; omitted_items: number };
  source_ranges?: SourceRange[];
}

function handoffBody(handoff: string, compact = false) {
  return <pre className={cx(
    "max-h-64 overflow-y-auto whitespace-pre-wrap [overflow-wrap:anywhere]",
    compact ? "font-sans text-[length:var(--chat-secondary)] leading-relaxed text-ink" : "font-mono text-[12px] leading-[1.55] text-tool-ink",
  )}>{handoff}</pre>;
}

function HandoffEndpoint({ label, value }: { label: string; value: string }) {
  return (
    <dl className="min-w-0">
      <dt className="text-label text-ink-3">{label}</dt>
      <dd className="font-medium text-ink [overflow-wrap:anywhere]">{value}</dd>
    </dl>
  );
}

function CompactHandoff({ todo, id, sw, fallback, more, mid }: { todo: string; id: string; sw: EngineSwitch; fallback: string; more: ReactNode; mid?: string }) {
  const [state, setState] = useState<HandoffRecord | null>();
  const executionId = useId();
  useEffect(() => {
    const request = new AbortController();
    const todoId = enc(todo);
    void apiTaskTwin<{ handoffs: HandoffRecord[] }>(`/tasks/${todoId}/handoffs`, `/todos/${todoId}/handoffs`, { signal: request.signal, headers: taskOwnerHeaders(todoId) })
      .then(({ handoffs }) => { if (!request.signal.aborted) setState(handoffs.find((record) => record.id === id) ?? null); })
      .catch(() => { if (!request.signal.aborted) setState(null); });
    return () => request.abort();
  }, [id, todo]);
  const budget = state?.budget && state.budget.limit_tokens > 0 ? state.budget : undefined;
  const usage = budget ? t("chat-engine.handoff_budget", { kept: budget.kept_tokens.toLocaleString(), limit: budget.limit_tokens.toLocaleString() }) : "";
  const targetMachine = state?.target_machine || mid;
  const fromRole = state?.source_tier ?? sw.fromTier;
  const toRole = state?.target_tier ?? sw.toTier;
  const fromEngine = agentName(sw.from);
  const toEngine = agentName(sw.to);
  const fromDetails = [fromEngine, state?.source_model].filter(Boolean).join(" · ");
  const toDetails = [toEngine, state?.target_model ?? sw.model].filter(Boolean).join(" · ");
  const fromLabel = t("chat-engine.handoff_from");
  const toLabel = t("chat-engine.handoff_to");
  const ranges = state?.source_ranges?.filter((range) => range.omitted).slice(0, 20) ?? [];
  return (
    <>
      <div className="mb-3 grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-3 rounded-control border border-line bg-page px-3 py-2 text-sm sm:w-fit" data-handoff-route>
        <HandoffEndpoint label={fromLabel} value={fromRole ? `@${fromRole}` : fromEngine} />
        <div aria-hidden><Icon name="arrowRight" size={14} className="text-ink-3" /></div>
        <HandoffEndpoint label={toLabel} value={toRole ? `@${toRole}` : toEngine} />
      </div>
      {state === undefined && !fallback && <p role="status" className="text-label text-ink-3">{t("chat-fulltext.loading")}</p>}
      {state === null && !fallback && <p role="status" className="text-label text-ink-3">{t("chat-engine.handoff_unavailable")}</p>}
      {handoffBody(state?.summary || fallback, true)}
      {!state && more}
      <div className="mt-3 flex flex-col gap-2 border-t border-line pt-2">
        {budget && (
          <div className="flex flex-col gap-1 text-label text-ink-2" data-handoff-budget>
            <div className="flex flex-wrap justify-between gap-x-3 gap-y-1">
              <span>{usage}</span>
              {budget.omitted_items > 0 && <span className="text-ink-3">{t("chat-engine.handoff_omitted", { count: budget.omitted_items })}</span>}
            </div>
            <span role="meter" aria-label={t("chat-engine.handoff_budget_label")} aria-valuetext={usage} aria-valuenow={Math.min(budget.kept_tokens, budget.limit_tokens)}
              aria-valuemin={0} aria-valuemax={budget.limit_tokens} className="h-1.5 w-full overflow-hidden rounded-full bg-hover-2">
              <span className="block h-full rounded-full bg-accent" style={{ width: `${Math.min(100, budget.kept_tokens * 100 / budget.limit_tokens)}%` }} />
            </span>
          </div>
        )}
        {ranges.length > 0 && (
          <section aria-label={t("chat-engine.handoff_ranges")}>
            <p className="text-label font-medium text-ink-2">{t("chat-engine.handoff_ranges")}</p>
            <ul className="flex flex-col divide-y divide-line">
              {ranges.map((range) => <HandoffRange key={`${range.machine_id}/${range.session_id}/${range.history ?? ""}/${range.from_seq}/${range.to_seq}`} range={range} />)}
            </ul>
          </section>
        )}
        {(fromRole || toRole || state?.source_model || state?.target_model || sw.model) && (
          <DisclosureSection header={t("chat-engine.handoff_execution")} lazy bodyId={executionId}
            headerClassName="touch-hit flex w-full items-center gap-2 rounded-control py-1 text-label text-ink-3 hover:text-ink-2">
            <div className="grid grid-cols-2 gap-3 border-s border-line ps-3 text-label">
              <HandoffEndpoint label={fromLabel} value={fromDetails} />
              <HandoffEndpoint label={toLabel} value={toDetails} />
            </div>
          </DisclosureSection>
        )}
      </div>
      <HandoffActions key={targetMachine} todo={todo} machine={targetMachine} />
    </>
  );
}

function HandoffRange({ range }: { range: SourceRange }) {
  const [open, setOpen] = useState(false);
  const body = useId();
  const [items, setItems] = useState<Item[]>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [nextSeq, setNextSeq] = useState<number | undefined>(range.from_seq);
  const load = async () => {
    if (nextSeq === undefined || loading) return;
    setError("");
    setLoading(true);
    try {
      const query = new URLSearchParams({ from_seq: String(nextSeq), through_seq: String(range.to_seq), lazy_images: "1" });
      if (range.history) query.set("history", range.history);
      const page = await api<ItemsPage>(`${sessionPath(range.machine_id, range.session_id)}/items?${query}`);
      if (range.history && page.history !== range.history) throw new Error(t("chat-engine.handoff_unavailable"));
      const seen = (page.items ?? []).filter((it) => it.seq >= nextSeq && it.seq <= range.to_seq);
      const last = Math.max(nextSeq - 1, ...seen.map((it) => it.seq));
      setItems((previous) => [...(previous ?? []), ...seen]);
      setNextSeq((page.more || page.has_more) && last >= nextSeq && last < range.to_seq ? last + 1 : undefined);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setLoading(false);
    }
  };
  return (
    <li className="min-w-0">
      <DisclosureHeader open={open} controls={open ? body : undefined} chevronSize={12} chevronClassName="text-ink-3"
        className="flex min-h-8 w-full items-center gap-2 rounded-control text-label font-medium text-accent-ink hover:bg-hover [@media(pointer:coarse)]:min-h-11"
        onToggle={() => { setOpen(!open); if (!open && !items) void load(); }}>
        <span>{t("chat-engine.handoff_range", { from: range.from_seq, to: range.to_seq })}</span>
      </DisclosureHeader>
      {open && (
        <div id={body} className="mb-1 min-w-0 border-s border-line ps-5">
          {items?.map((item) => <pre key={item.id} className="mb-1 max-h-40 overflow-auto whitespace-pre-wrap text-label text-ink-2 [overflow-wrap:anywhere]">{item.text ?? item.tool_name ?? item.kind}</pre>)}
          {error && <p role="alert" className="break-words text-label text-red">{error}</p>}
          {loading ? <p role="status" className="text-label text-ink-3">{t("chat-fulltext.loading")}</p>
            : nextSeq !== undefined && <ButtonForRange onClick={() => void load()} retry={Boolean(error)} />}
          {items?.length === 0 && <p className="text-label text-ink-3">{t("chat-engine.handoff_unavailable")}</p>}
        </div>
      )}
    </li>
  );
}

function ButtonForRange({ onClick, retry }: { onClick: () => void; retry: boolean }) {
  return <button type="button" onClick={onClick} className="touch-hit text-label text-accent-ink">{t(retry ? "chat-fulltext.failed" : "chat-engine.handoff_range_more")}</button>;
}

function HandoffFullTextButton({ size, state, onClick }: { size: number; state: "idle" | "loading" | "failed"; onClick: () => void }) {
  const loading = state === "loading";
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation();
        if (!loading) onClick();
      }}
      disabled={loading}
      aria-busy={loading || undefined}
      className={cx(
        "mt-1.5 flex h-7 w-fit items-center gap-1.5 rounded-control px-1 font-sans text-label font-medium whitespace-nowrap transition-colors hover:bg-hover disabled:opacity-60",
        state === "failed" ? "text-red" : "text-accent-ink",
      )}
      data-full-text={state}
    >
      {loading ? <Spinner size={12} /> : <Icon name={state === "failed" ? "retry" : "external"} size={12} />}
      {loading ? t("chat-fulltext.loading") : state === "failed" ? t("chat-fulltext.failed") : t("chat-fulltext.show_all", { size: bytes(size) })}
    </button>
  );
}
