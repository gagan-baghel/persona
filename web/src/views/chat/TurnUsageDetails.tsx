// What a priced exchange cost, drawn to be read at a glance (the owner, 2026-12-02: the plain lines were "a lump of text"):
// the value large, each model's share as a bar when there are several, the tokens as one stacked bar with its legend
// and the cache hits as a ring, then the time, the first token's wait and the model with their marks, and the low-cache
// suggestion. One card for an Agent's turn and a Persona reply (the owner, 2026-12-05: "one component, the same look"):
// a Persona reply's value says it is estimated at list prices, and what an exchange did not report has no row. The model
// that wrote the reply, when known, has a row of its own with its id as reported and a copy button: the card is where a
// priced reply names its model (#28697, the quiet label under the reply gives way to it).
// Loaded with the reply bar (TurnUsage.tsx), never on the first screen.
import { t } from "../../i18n";
import { replyModelName } from "../../lib/model-change";
import { formatLatencyMs } from "../../lib/session-insights";
import { formatTokens } from "../../lib/tokens";
import { formatCost, formatPercent, lowCache, usageTotals, type TurnCost, type UsageSummary } from "../../lib/turn-cost";
import { workDuration } from "../../lib/work-groups";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { ModelId } from "./ModelId";

/** The four kinds of tokens, in the bar's order, each with its colour (a semantic token, so it follows the theme). */
const KINDS = [
  { key: "cache_read", label: "chat-replybar.cache_read", color: "var(--green)" },
  { key: "cache_write", label: "chat-replybar.cache_write", color: "var(--orange)" },
  { key: "in", label: "chat-replybar.input", color: "var(--accent)" },
  { key: "out", label: "chat-replybar.output", color: "var(--ai)" },
] as const;

/** Each model's share of the cost, a bar each, when there were several. */
function ModelShares({ cost }: { cost: TurnCost }) {
  return (
    <ul data-usage-models className="flex flex-col gap-1.5">
      {cost.models.map((m) => (
        <li key={m.model} className="flex flex-col gap-1">
          <span className="flex items-baseline justify-between gap-2">
            <span className="min-w-0 truncate text-ink-2">{replyModelName(m.model)}</span>
            <span className="shrink-0 text-ink tabular-nums">{formatCost(m.cost)}</span>
          </span>
          <span aria-hidden className="h-1 overflow-hidden rounded-full bg-hover">
            <span className="block h-full rounded-full bg-accent" style={{ width: `${Math.max(2, (m.cost / cost.total) * 100)}%` }} />
          </span>
        </li>
      ))}
    </ul>
  );
}

export function TurnUsageDetails({ usage, cost, ms, ttftMs, estimate, model }: {
  usage: UsageSummary;
  cost: TurnCost;
  ms?: number;
  ttftMs?: number;
  /** A Persona reply: its value is an estimate at list prices, and says so. */
  estimate?: boolean;
  /** The id of the model that wrote the reply, as reported (ReplyModel's `answered`): its own row, in place of the
   *  models the tokens name. */
  model?: string;
}) {
  const s = usageTotals(usage.models);
  const rate = formatPercent(s.hit);
  const names = model ? [] : [...new Set(usage.models.filter((m) => m.model).map((m) => replyModelName(m.model)))];
  const shares = cost.models.length >= 2 ? cost.models : [];
  const timed = ms !== undefined && ms > 0;
  const waited = ttftMs !== undefined && Number.isFinite(ttftMs) && ttftMs >= 0;
  return (
    <div data-usage-details className="flex flex-col gap-3 whitespace-normal">
      <div>
        <p className="text-submeta font-medium text-ink-3">{t("chat-replybar.details_title")}</p>
        <p className="mt-1 flex items-baseline gap-2">
          <span data-usage-value className="text-xl leading-none font-semibold text-ink tabular-nums">{formatCost(cost.total)}</span>
          <span className="text-ink-3">{t(estimate ? "chat-replybar.persona_basis" : "chat-replybar.value_label")}</span>
        </p>
      </div>

      {shares.length > 0 && <ModelShares cost={cost} />}

      {s.total > 0 && <div data-usage-tokens className="flex flex-col gap-2 border-t border-line pt-3">
        <div className="flex items-center justify-between gap-2">
          <span className="text-ink-2">{t("chat-replybar.tokens_total", { total: formatTokens(s.total) })}</span>
          {rate && (
            <span data-usage-hit className="flex items-center gap-1.5 text-ink-2 tabular-nums">
              <HitRing share={s.hit ?? 0} />
              {t("chat-replybar.hit_rate", { rate })}
            </span>
          )}
        </div>
        {/* one bar for all of them; a kind that used any token keeps a sliver, however small its share */}
        <div aria-hidden className="flex h-2 gap-px overflow-hidden rounded-full bg-hover">
          {KINDS.filter((k) => s[k.key] > 0).map((k) => (
            <span key={k.key} className="h-full" style={{ background: k.color, flexGrow: s[k.key], flexBasis: 0, minWidth: 3 }} />
          ))}
        </div>
        <dl className="grid grid-cols-2 gap-x-4 gap-y-1">
          {KINDS.map((k) => (
            <div key={k.key} className="flex items-center gap-1.5">
              <span aria-hidden className="size-2 shrink-0 rounded-full" style={{ background: k.color }} />
              <dt className="min-w-0 flex-1 truncate text-ink-3">{t(k.label)}</dt>
              <dd className="shrink-0 text-ink-2 tabular-nums">{formatTokens(s[k.key])}</dd>
            </div>
          ))}
        </dl>
      </div>}

      {(timed || waited || names.length > 0 || model) && (
        <div className="flex flex-col gap-1.5 border-t border-line pt-3 text-ink-2">
          {(timed || waited || names.length > 0) && (
            <div data-usage-facts className="flex flex-wrap items-center gap-x-3 gap-y-1">
              {timed && <Fact icon="clock">{t("chat-replybar.time_line", { duration: workDuration(ms) })}</Fact>}
              {waited && <Fact icon="bolt">{t("chat-replybar.ttft_line", { ttft: formatLatencyMs(ttftMs) })}</Fact>}
              {names.length > 0 && <Fact icon="sparkles">{names.length === 1 ? names[0] : t("chat-replybar.models", { count: names.length })}</Fact>}
            </div>
          )}
          {model && (
            <div data-usage-model className="flex min-w-0 flex-col gap-0.5">
              <Fact icon="sparkles">{replyModelName(model) || model}</Fact>
              <ModelId id={model} copy className="pl-[17px]" />
            </div>
          )}
        </div>
      )}

      {lowCache(usage) && (
        <p data-usage-suggestion className={cx("flex items-start gap-1.5 text-orange")}>
          <Icon name="info" size={13} className="mt-0.5 shrink-0" />
          <span>{t("chat-replybar.low_cache")}</span>
        </p>
      )}
    </div>
  );
}

function Fact({ icon, children }: { icon: "clock" | "bolt" | "sparkles"; children: string }) {
  return (
    <span className="flex items-center gap-1">
      <Icon name={icon} size={13} className="shrink-0 text-ink-3" />
      <span className="tabular-nums">{children}</span>
    </span>
  );
}

/** The cache hits' share of all input as a ring. */
function HitRing({ share }: { share: number }) {
  const r = 6, c = 2 * Math.PI * r;
  const part = Math.max(0, Math.min(1, share));
  return (
    <svg aria-hidden width={16} height={16} viewBox="0 0 16 16" className="shrink-0 -rotate-90">
      <circle cx={8} cy={8} r={r} fill="none" stroke="var(--hover)" strokeWidth={3} />
      <circle cx={8} cy={8} r={r} fill="none" stroke="var(--green)" strokeWidth={3} strokeDasharray={`${part * c} ${c}`} strokeLinecap="round" />
    </svg>
  );
}
