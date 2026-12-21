// A launcher summary stays visible when its model rows are folded (#10249).
import { t } from "../../i18n";
import { agentName } from "../../lib/agent-kind";
import { modelCount, type PanelProvider, type PanelState } from "../../lib/model-panel";
import { weeklyQuota, quotaReset, type LauncherQuotaAnswer } from "../../lib/quota";
import { cx } from "../atoms";
import { Icon } from "../icons";
import { DirectApiTag } from "./DirectApiTag";
import { isDirectApiEngine, ProviderMark } from "./ProviderMark";
import { AgyProfileBadge } from "./AgyProfileBadge";
import { isAgyAccount } from "../../lib/agy-account-group";

export function LauncherRow({
  provider: p,
  product,
  state,
  quota: answer,
  expanded,
  frozen,
  onToggle,
  onReload,
  onHelp,
  onHide,
  channel,
}: {
  provider: PanelProvider;
  product?: boolean;
  /** four-dimension picker: the channel this launcher stands for under its engine's heading (native sign-in, a gateway); its
   *  visible name, the launcher's own name following in the detail line. */
  channel?: string;
  state: PanelState;
  quota?: LauncherQuotaAnswer;
  expanded: boolean;
  frozen: boolean;
  onToggle: () => void;
  onReload?: (id: string) => void;
  onHelp?: (id: string) => void;
  onHide?: () => void;
}) {
  const quota = isAgyAccount(p.id) ? undefined : weeklyQuota(answer);
  const current = state.current?.provider === p.id;
  const direct = isDirectApiEngine(p.engine, p.direct);
  const why = product ? undefined : p.unavailable || p.locked;
  const label = product ? "Antigravity" : p.name;
  const shown = channel || (isAgyAccount(p.id) ? "Antigravity" : p.name);
  const named = p.idNote ? `${label} (${p.idNote})` : label;
  const status = p.status && p.status !== why ? p.status : undefined;
  // the launcher the chat runs on says so and no more: its model is on the pill, in the header and lit in its list
  const detail = current
    ? ""
    : [
        channel ? (channel !== p.name ? p.name : "") : direct ? t("ui-modelpanel.direct_api") : agentName(p.engine, p.engineLabel),
        p.defaultModel || t("chat-modelpill.default_model"),
        p.models !== null && t("ui-modelpanel.model_count", { count: modelCount(p.models) }),
      ]
        .filter(Boolean)
        .join(" · ");
  const quotaText = quota
    ? [
        t("ui-modelpanel.weekly_left", {
          label: quota.window.label,
          percent: quota.remaining,
        }),
        quotaReset(quota.window.resets_at ?? ""),
      ]
        .filter(Boolean)
        .join(" · ")
    : "";
  return (
    <>
      <div className="group/launcher relative flex min-w-0 items-center">
        <button
          type="button"
          data-panel-launcher={p.id}
          aria-label={label}
          aria-description={why || undefined}
          title={why ? `${named}: ${why}` : named}
          aria-expanded={expanded}
          disabled={frozen || Boolean(!product && p.unavailable && p.unavailableUntil)}
          onClick={onToggle}
          className={cx(
            "relative z-[1] flex min-h-11 min-w-0 flex-1 shrink-0 items-center gap-2 rounded-control px-3 py-2 text-left outline-none transition-colors duration-150 hover:bg-hover-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent",
            why && "text-ink-3",
            frozen && "cursor-not-allowed opacity-50",
          )}
        >
          <ProviderMark engine={p.engine} label={p.engineLabel} direct={p.direct} size={16} />
          <span className="min-w-0 flex-1">
            <span className="flex min-w-0 items-center gap-1.5 text-meta font-medium">
              <span className="min-w-0 truncate">{shown}</span>
              <DirectApiTag engine={p.engine} direct={p.direct} />
              {p.id !== "agy" && <AgyProfileBadge id={p.id} />}
              {/* folded, why it can't take a pick is a mark and a tooltip, not a line under every such launcher (#12315) */}
              {why && !expanded && <Icon name="info" size={12} className="shrink-0 text-ink-3" />}
              {(current || p.isDefault) && <span className="shrink-0 text-submeta text-ink-3">{current ? t("ui-modelpanel.current_launcher") : t("ui-modelpanel.default_launcher")}</span>}
            </span>
            {detail && (
              <span className="block truncate text-submeta text-ink-3" title={detail}>
                {detail}
              </span>
            )}
            {!product && p.unavailableUntil && <span className="block text-submeta text-ink-3">{t("ui-modelpanel.quota_exhausted")} · {t("ui-modelpanel.quota_reset_estimate", { reset: quotaReset(p.unavailableUntil) })}</span>}
            {p.idNote && <span className="block truncate font-mono text-submeta text-ink-3">{p.idNote}</span>}
            {p.alsoNote && <span className="block truncate text-submeta text-ink-3">{p.alsoNote}</span>}
          </span>
          {quota && (
            <span title={quotaText} aria-label={quotaText} className="flex shrink-0 flex-col items-end gap-1 text-submeta text-ink-3">
              <span>{quota.remaining}%</span>
              <span aria-hidden className="h-1 w-8 overflow-hidden rounded-full bg-hover-2">
                <span data-weekly-remaining={quota.remaining} className={cx("block h-full rounded-full", quota.tone === "red" ? "bg-red" : quota.tone === "orange" ? "bg-orange" : "bg-accent")} style={{ width: `${quota.remaining}%` }} />
              </span>
            </span>
          )}
          <Icon name="chevron" size={12} className={cx("shrink-0 text-ink-3", expanded && "rotate-180")} />
        </button>
        {onHide && (
          <button
            type="button"
            data-panel-hide-launcher={p.id}
            aria-label={t("ui-modelpanel.hide_launcher", { provider: label })}
            title={t("ui-modelpanel.hide_launcher", { provider: label })}
            disabled={frozen}
            onClick={onHide}
            className="relative z-[1] mr-1 flex size-7 shrink-0 items-center justify-center rounded-control text-ink-3 opacity-0 transition-opacity duration-150 group-hover/launcher:opacity-100 group-focus-within/launcher:opacity-100 hover:bg-hover-2 hover:text-ink focus-visible:opacity-100 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent disabled:cursor-not-allowed [@media(pointer:coarse)]:opacity-100"
          >
            <Icon name="eyeOff" size={13} />
          </button>
        )}
      </div>
      {((why && expanded) || status || p.error) && (
        <div className="relative z-[1] px-3 pb-1 text-submeta text-ink-3">
          {why && expanded && (
            <div className="break-words">
              {why}{" "}
              {p.unavailable && onHelp && (
                <button type="button" disabled={frozen} onClick={() => onHelp(p.id)} className="text-accent-ink hover:underline">
                  {t("ui-modelpanel.how_to_fix")}
                </button>
              )}
            </div>
          )}
          {status && <div className="break-words">{status}</div>}
          {p.error && (
            <div role="alert" className="break-words">
              {p.error}{" "}
              {onReload && (
                <button type="button" disabled={frozen} onClick={() => onReload(p.id)} className="text-accent-ink hover:underline">
                  {t("ui-modelpanel.retry")}
                </button>
              )}
            </div>
          )}
        </div>
      )}
    </>
  );
}
