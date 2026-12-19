// "Today" at the top of the Health home (#13176, docs/assistant/health.md): the water and protein
// rings with today's amount and goal, and the buttons that log them. A press moves the ring at once and the hub's total
// settles it (useHealthIntake.ts); a logged one offers Undo, a failed one says why and offers Retry with the same record
// number, so a retry never logs twice. Shown only when the hub says it has intake; on a hub that keeps what Health tracks
// (#14716, useHealthItems.ts) only the rings added there, in their order, and nothing when none is. Strength training
// (#14713), when the hub draws it and it is added, is the hub's own card at its place in that order (HealthStrength.tsx).
import { useEffect, useRef, useState } from "react";
import { errorText } from "../../lib/api";
import { currentLanguage, t } from "../../i18n";
import { Button, Dialog, Loading, toast } from "../../ui/atoms";
import { healthIntakePath } from "../../lib/health-intake-ui";
import { BASE } from "../../lib/base";
import { confirmedDefaultManager, defaultManager, onDefaultManager } from "../../lib/manager-choice";
import { navigate } from "../../lib/router";
import { Icon } from "../../ui/icons";
import { GaugeFace } from "../../ui/GaugeFace";
import { inputClass, SectionTitle } from "../../views/assistant/parts";
import { INTAKE_KINDS, INTAKE_MIN, INTAKE_MAX, newDraft, parseAmount, type IntakeDraft, type IntakeEntry, type IntakeKind } from "./intake";
import type { WebItem } from "./items";
import { StrengthHomeCard } from "./HealthStrength";
import type { StrengthDashboardOptions } from "./HealthStrengthDashboard";
import { StaleIntakeScopeError, useHealthIntake, type HealthIntake, type Ring } from "./useHealthIntake";
import type { HealthItems } from "./useHealthItems";

const num = (n: number) => new Intl.NumberFormat(currentLanguage(), { maximumFractionDigits: 1 }).format(n);
const COLOR: Record<IntakeKind, string> = { water: "var(--health-water)", protein: "var(--health-protein)" };
const unitOf = (kind: IntakeKind) => (kind === "water" ? t("health.today_unit_water") : t("health.today_unit_protein"));

/** What to draw, from the hub's list of what Health tracks: `kinds` null while it is being read (with its read's
 *  failure in `error`). Without it both rings are drawn, as before the list. */
export interface TodayItems {
  kinds: readonly WebItem[] | null;
  error: string;
  reload: () => void;
}

export function HealthToday({ items }: { items?: TodayItems }) {
  return <HealthTodayCards items={items} intake={useHealthIntake()} />;
}

export function HealthTodayCards({ items, intake, workspace, compact, dashboard }: {
  items?: TodayItems; intake: HealthIntake; workspace?: boolean; compact?: boolean; dashboard?: StrengthDashboardOptions;
}) {
  const [ask, setAsk] = useState<IntakeKind | null>(null);
  const [text, setText] = useState("");
  const [invalid, setInvalid] = useState(false);
  const scopeRef = useRef(0);
  useEffect(() => onDefaultManager((was) => {
    if (was.settled) scopeRef.current++;
  }), []);
  if (!intake.enabled) return null;
  const kinds = items ? items.kinds : INTAKE_KINDS;
  if (kinds?.length === 0) return null;

  const staleScope = (writeScope: number, writeManager: string | undefined) =>
    scopeRef.current !== writeScope || (writeManager !== undefined && defaultManager() !== writeManager);

  const undo = async (e: IntakeEntry, writeScope = scopeRef.current, writeManager = confirmedDefaultManager()) => {
    if (staleScope(writeScope, writeManager)) return;
    try {
      await intake.undo(e.id, e.kind, e.amount);
      if (staleScope(writeScope, writeManager)) return;
      toast(t("health.today_undone"), "info");
    } catch (err) {
      if (staleScope(writeScope, writeManager) || err instanceof StaleIntakeScopeError) return;
      toast(t("health.today_undo_failed", { error: errorText(err) }), "error", { label: t("health.retry"), run: () => void undo(e, writeScope, writeManager) });
    }
  };
  const record = async (draft: IntakeDraft, writeScope = scopeRef.current, writeManager = confirmedDefaultManager()) => {
    if (staleScope(writeScope, writeManager)) return;
    try {
      const e = await intake.log(draft);
      if (staleScope(writeScope, writeManager)) return;
      if (e.deleted_at) {
        toast(t("health.today_undone"), "info");
        return;
      }
      const said = e.kind === "water" ? t("health.today_logged_water", { amount: num(e.amount) }) : t("health.today_logged_protein", { amount: num(e.amount) });
      toast(said, "ok", { label: t("health.today_undo"), run: () => void undo(e, writeScope, writeManager) });
    } catch (err) {
      if (staleScope(writeScope, writeManager) || err instanceof StaleIntakeScopeError) return;
      toast(t("health.today_log_failed", { error: errorText(err) }), "error", { label: t("health.retry"), run: () => void record(draft, writeScope, writeManager) });
    }
  };

  const open = (kind: IntakeKind) => {
    setText("");
    setInvalid(false);
    setAsk(kind);
  };
  const submit = () => {
    const amount = ask && parseAmount(text, ask);
    if (!ask || amount === null) return setInvalid(true);
    setAsk(null);
    void record(newDraft(ask, amount));
  };

  return (
    <section className={compact ? "mb-3" : "mb-7"} data-testid="health-today">
      {!compact && <SectionTitle>{t("health.today_title")}</SectionTitle>}
      {kinds ? (
        <div className="flex flex-col gap-2">
          {runsOf(kinds).map((run, i) => run === "strength" ? (
            <StrengthHomeCard key="strength" dashboard={dashboard} />
          ) : intake.rings ? (
            <div key={`rings-${i}`} className={compact ? "health-intake-list" : workspace ? "health-ring-grid" : "grid grid-cols-2 gap-2"}>
              {run.map((kind) => kind === "water" ? (
                <RingCard key={kind} kind="water" ring={intake.rings!.water} compact={compact}>
                  <Button tone="primary" onClick={() => void record(newDraft("water"))}>{t("health.today_drank")}</Button>
                  <Button onClick={() => open("water")}>{t("health.today_other")}</Button>
                </RingCard>
              ) : (
                <RingCard key={kind} kind="protein" ring={intake.rings!.protein} compact={compact}>
                  <Button tone="primary" onClick={() => open("protein")}>{t("health.today_grams")}</Button>
                </RingCard>
              ))}
            </div>
          ) : (
            // the rings' read failed or is on its way: said once, where the first of them goes
            i === firstRings(kinds) && <Status key={`rings-${i}`} error={intake.error ? t("health.today_load_failed", { error: intake.error }) : ""} retry={intake.reload} />
          ))}
        </div>
      ) : (
        <Status error={items?.error ? t("health.items_load_failed", { error: items.error }) : ""} retry={items!.reload} />
      )}
      <Dialog
        open={ask !== null}
        onClose={() => setAsk(null)}
        title={ask === "protein" ? t("health.today_grams_title") : t("health.today_other_title")}
        footer={(
          <>
            <Button tone="quiet" onClick={() => setAsk(null)}>{t("health.today_cancel")}</Button>
            <Button tone="primary" onClick={submit}>{t("health.today_log")}</Button>
          </>
        )}
      >
        {ask && (
          <label className="block">
            <span className="mb-1 block text-label font-medium text-ink-2">{t("health.today_amount_label", { unit: unitOf(ask) })}</span>
            <input
              value={text}
              onChange={(e) => { setText(e.target.value); setInvalid(false); }}
              onKeyDown={(e) => { if (e.key === "Enter") submit(); }}
              inputMode="decimal"
              autoComplete="off"
              autoFocus
              aria-invalid={invalid || undefined}
              aria-describedby="health-today-amount-note"
              data-testid="health-today-amount"
              className={inputClass}
            />
            <span id="health-today-amount-note" className={invalid ? "mt-1 block text-label text-red" : "mt-1 block text-label text-ink-3"}>
              {t("health.today_amount_hint", { min: num(INTAKE_MIN[ask]), max: num(INTAKE_MAX[ask]), unit: unitOf(ask) })}
            </span>
          </label>
        )}
      </Dialog>
    </section>
  );
}

/** The phone's entry to the same dashboard, with no extra fetch or locally derived training counts. */
export function HealthSummary({ intake, items, open, onOpen, strength }: { intake: HealthIntake; items: HealthItems; open: boolean; onOpen: () => void; strength?: string | null }) {
  const kinds: readonly WebItem[] | null = items.enabled ? items.shown : INTAKE_KINDS;
  const parts = intake.enabled ? kinds?.flatMap<{ kind: WebItem; text: string }>((kind) => {
    if (kind === "strength") return [{ kind, text: strength || t("health.strength_title") }];
    const ring = intake.rings?.[kind];
    if (!ring) return [];
    const title = t(kind === "water" ? "health.today_water" : "health.today_protein");
    return [{ kind, text: `${title} ${num(ring.today)} ${unitOf(kind)}` }];
  }) : undefined;
  return (
    <button type="button" className="health-summary" aria-haspopup="dialog" aria-controls="health-dashboard" aria-expanded={open} onClick={onOpen}>
      {parts?.length ? parts.map(({ kind, text }) => (
        <span key={kind}>
          {text}
          {kind === "strength" && <Icon name="chevronRight" size={14} />}
        </span>
      )) : <span>{t("health.dashboard")}</span>}
      {!parts?.some(({ kind }) => kind === "strength") && <Icon name="chevronRight" size={14} />}
    </button>
  );
}

/** `kinds` cut where strength training's card goes: the rings on either side of it, in order, each run a grid of its own. */
function runsOf(kinds: readonly WebItem[]): (IntakeKind[] | "strength")[] {
  const out: (IntakeKind[] | "strength")[] = [];
  for (const k of kinds) {
    if (k === "strength") out.push("strength");
    else if (Array.isArray(out.at(-1))) (out.at(-1) as IntakeKind[]).push(k);
    else out.push([k]);
  }
  return out;
}
const firstRings = (kinds: readonly WebItem[]) => runsOf(kinds).findIndex((r) => r !== "strength");

/** A read that failed, with Retry, or one on its way. */
function Status({ error, retry }: { error: string; retry: () => void }) {
  return error ? (
    <div className="flex items-center gap-3 rounded-card bg-surface px-4 py-3 shadow-card">
      <p className="min-w-0 flex-1 text-meta break-words text-ink-2" role="alert">{error}</p>
      <Button icon="retry" onClick={retry}>{t("health.retry")}</Button>
    </div>
  ) : (
    <div className="flex justify-center py-8"><Loading /></div>
  );
}

/** One ring with its goal under it and its buttons. */
function RingCard({ kind, ring, children, compact }: { kind: IntakeKind; ring: Ring; children: React.ReactNode; compact?: boolean }) {
  const unit = unitOf(kind);
  const title = kind === "water" ? t("health.today_water") : t("health.today_protein");
  const percent = Math.round(ring.ratio * 100);
  const path = healthIntakePath(kind);
  const open = (event: React.MouseEvent) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
    event.preventDefault();
    navigate(path);
  };
  if (compact) {
    return (
      <div className="health-intake-row" data-testid={`health-today-${kind}`}>
        <a href={BASE + path} onClick={open} className="health-intake-link" data-testid={`health-today-${kind}-open`}>
          <span className="font-medium">{title}</span>
          <span className="text-meta text-ink-2">
            {t("health.dashboard_intake_amount", { amount: num(ring.today), goal: num(ring.goal), unit })}
          </span>
        </a>
        <div className="health-intake-actions">{children}</div>
      </div>
    );
  }
  return (
    <div className="flex min-w-0 flex-col items-center rounded-card bg-surface pb-3 shadow-card" data-testid={`health-today-${kind}`}>
      <a
        href={BASE + path}
        onClick={open}
        data-testid={`health-today-${kind}-open`}
        className="min-w-0 max-w-full rounded-card transition-colors hover:bg-hover"
      >
        <div
          role="meter"
          aria-label={title}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
          aria-valuetext={t("health.today_read", { amount: num(ring.today), goal: num(ring.goal), unit, percent })}
        >
          <GaugeFace
            percent={percent}
            color={COLOR[kind]}
            track={`color-mix(in srgb, ${COLOR[kind]} 14%, transparent)`}
            centre={num(ring.today)}
            unit={unit}
            title={title}
            subtitle={t("health.today_goal", { goal: num(ring.goal), unit })}
          />
        </div>
      </a>
      <div className="flex flex-wrap justify-center gap-1.5 px-3">{children}</div>
    </div>
  );
}
