// A launcher's /model list to pick from (#794, #943): "New agent"'s "Model" and "Models"' "Model". A trigger showing the pick,
// a searchable list under it with "Default" first; "Models" also takes an id the list does not have (`custom`). "New
// agent" also lists the IDs typed before (each can be forgotten) and "Other model…", a field for a model ID (#1644).
import { useEffect, useState } from "react";
import type { ModelBinding } from "../lib/model-config";
import { exactModelMatch, foldLauncherModels, type LauncherModelOption } from "../lib/launcher-model-binding";
import { customModel, defaultDetail, defaultModel, LAUNCHER_DEFAULT_MODEL_ID, listedModel, matches, modelDetail, modelName, modelRows, type AgentModel, type LauncherModels } from "../lib/launcher-models";
import { localizeModelDescription, localizeModelName, withModelSource } from "../lib/model-copy";
import { cleanModelId } from "../lib/model-id";
import { suggestModelId, typedModelProblem } from "../lib/model-id-input";
import { contextSize } from "../lib/model-panel";
import { modelQuotaReason } from "../lib/quota";
import { Collapse, cx, IconButton, Spinner } from "./atoms";
import { Icon } from "./icons";
import { ModelIdField } from "./ModelIdField";
import { t } from "../i18n";

/** The list for the launcher that runs: idle (no launcher to ask), loading, the answer (null: an older hub), failed. */
export interface ModelList {
  status: "idle" | "loading" | "ready" | "error";
  list?: LauncherModels | null;
  error?: string;
}

export function ModelPicker({ models, model, followed = {}, defaultLabel, ownModel, ariaLabel, open, onToggle, query, onQuery, search, onPick, onReload, custom, typing, onForget, foldVariants = true, failedNote }: {
  models: ModelList;
  /** The pick's id; "": "Default". */
  model: string;
  /** "Models"' binding when it is what runs with no pick ("New agent" following it). */
  followed?: ModelBinding;
  /** Names the source of the default when a caller inherits another configuration. */
  defaultLabel?: string;
  /** What the launcher passes as its own --model (shown when it is locked). */
  ownModel?: string;
  /** The form field's label, spoken with its selected value. */
  ariaLabel?: string;
  open: boolean;
  onToggle: () => void;
  query: string;
  onQuery: (q: string) => void;
  search: React.RefObject<HTMLInputElement | null>;
  onPick: (id: string) => void;
  onReload: () => void;
  /** An id the list does not have can be picked: what is typed in the search, and the current one stays shown. */
  custom?: boolean;
  /** "Other model…" (#1644): a field for a model ID the list doesn't have, also when the list is empty or couldn't be
   *  read; a typed pick stays shown as one. */
  typing?: boolean;
  /** Forgets an ID typed before (the hub's `custom` rows); absent: they can't be forgotten here. */
  onForget?: (id: string) => void;
  /** Leave the variants individually selectable for a field without a paired effort control. */
  foldVariants?: boolean;
  /** The list's last line when it could not be read. */
  failedNote: string;
}) {
  const all = models.list?.models ?? [];
  const options: LauncherModelOption[] = foldVariants ? foldLauncherModels(all) : all;
  const locked = models.list?.locked;
  const loading = models.status === "loading";
  // a model saved as a spelling the hub folded into another row (`opus` under the concrete model's id) is that row's
  const picked = model ? listedModel(options, model) : undefined;
  const unlisted = !picked && model ? model : ""; // "Models"' id from before, or one typed in
  const { showDefault: matchedDefault, rows } = modelRows(options, query, followed);
  const followLabel = defaultLabel || t("ui-modelpicker.default");
  const showDefault = matchedDefault || (Boolean(defaultLabel && query.trim()) && matches([defaultLabel], query));
  const count = options.length + Number(options.length > 0 && !options.some((m) => m.id === LAUNCHER_DEFAULT_MODEL_ID));
  const own = rows.filter((m) => !m.custom);
  const remembered = rows.filter((m) => m.custom);
  const isCurrentDefault = (m: AgentModel) => Boolean(m.default && m.id !== LAUNCHER_DEFAULT_MODEL_ID && !m.custom);
  const takesTyped = custom || typing;
  const queryId = cleanModelId(query);
  const exact = exactModelMatch(rows, queryId);
  const typed = takesTyped && !exact ? customModel(all, query) : "";
  // what is typed in the search, when it is no model's and the hub wouldn't take it as one: why
  const typedProblem = takesTyped && !rows.length && !listedModel(all, queryId) ? typedModelProblem(query) : "";
  const suggestedQuery = typedProblem ? suggestModelId(query, all) : null;
  const [entering, setEntering] = useState(false);
  useEffect(() => {
    if (!open) setEntering(false);
  }, [open]);
  const pickFirst = () => {
    if (exact) onPick(exact.id);
    else if (showDefault) onPick("");
    else if (rows[0]) onPick(rows[0].id);
    else if (typed) onPick(typed);
  };
  const label = picked ? localizeModelName(modelName(picked), picked.id) : unlisted ? modelName({ id: unlisted }) : followLabel;
  const detail = picked ? (picked.variants ? model : picked.custom ? t("ui-modelpicker.typed") : modelDetail(picked)) : unlisted ? (typing ? t("ui-modelpicker.typed") : t("ui-modelpicker.not_in_list")) : locked ? (ownModel ?? "") : defaultDetail(all, followed);
  const fallbackDescription = localizeModelDescription((picked ?? (locked ? undefined : defaultModel(all)))?.description);
  const followedOwner = followed.model ? listedModel(all, followed.model)?.owned_by : defaultModel(all)?.owned_by;
  const owner = model ? listedModel(all, model)?.owned_by : locked ? undefined : followedOwner;
  const secondary = withModelSource(owner, detail || fallbackDescription);
  const hasTriggerSecondary = Boolean((loading && !all.length) || (models.status === "error" && !unlisted && !typing) || secondary);
  const otherLabel = all.some((m) => m.id !== LAUNCHER_DEFAULT_MODEL_ID && !m.custom) ? t("ui-modelpicker.other") : t("ui-modelpicker.enter_id");
  const typedRow = (m: AgentModel) => (
    <div key={m.id} className="flex items-center gap-0.5">
      {/* under the "Typed before" heading: the hub's line saying what it is would only repeat it */}
      <ModelRow name={modelName(m)} selected={m.id === model} onPick={() => onPick(m.id)} mono />
      {onForget && <IconButton icon="x" label={t("ui-modelpicker.forget", { id: m.id })} size={24} iconSize={12} onClick={() => onForget(m.id)} />}
    </div>
  );
  return (
    <>
      <button
        type="button"
        disabled={!!locked}
        aria-label={ariaLabel ? [ariaLabel, label, owner && withModelSource(owner)].filter(Boolean).join(" · ") : undefined}
        aria-expanded={open}
        onClick={onToggle}
        title={owner ? [secondary, detail && fallbackDescription].filter(Boolean).join(" · ") : localizeModelDescription(picked?.description ?? (picked || unlisted ? undefined : defaultModel(all)?.description))}
        className="flex h-9 w-full items-center gap-2 rounded-control bg-inset px-3 text-left shadow-hairline outline-none transition-colors enabled:hover:bg-hover focus-visible:shadow-[0_0_0_1px_var(--line-strong)] disabled:cursor-not-allowed"
      >
        <span className={cx("min-w-0 truncate text-[12.5px]", hasTriggerSecondary && "max-w-[60%]", locked ? "text-ink-3" : "text-ink", unlisted && "font-mono")}>{label}</span>
        {loading && !all.length ? (
          <span className="flex min-w-0 flex-1 items-center gap-1.5 text-[11.5px] text-ink-3"><Spinner size={10} /><span className="truncate">{t("ui-modelpicker.loading")}</span></span>
        ) : models.status === "error" && !unlisted && !typing ? (
          <span className="min-w-0 flex-1 truncate text-[11.5px] text-ink-3">{t("ui-modelpicker.load_failed")}</span>
        ) : owner ? (
          <span className="min-w-0 flex-1 truncate text-submeta text-ink-3">{secondary}</span>
        ) : detail ? (
          <span className={cx("min-w-0 flex-1 truncate text-ink-3", unlisted ? "text-[11.5px]" : "font-mono text-[11px]")}>{detail}</span>
        ) : (
          <span className="min-w-0 flex-1 truncate text-[11.5px] text-ink-3">{fallbackDescription}</span>
        )}
        <Icon name={locked ? "lock" : "chevron"} size={13} className={cx("shrink-0 text-ink-3 transition-transform duration-200", open && !locked && "rotate-180")} />
      </button>
      {locked && <p className="mt-1.5 text-[11.5px] text-ink-3">{locked}</p>}
      {models.status === "error" && (
        <p className="mt-1.5 flex items-center gap-2 text-[11.5px] text-ink-3">
          <span className="min-w-0 truncate" title={models.error}>{models.error}</span>
          <button type="button" onClick={onReload} className="shrink-0 font-medium whitespace-nowrap text-accent-ink hover:underline">{t("ui-modelpicker.retry")}</button>
        </p>
      )}
      {/* -mx-px / px-px pb-px: room for the box's hairline inside Collapse's clip */}
      <Collapse open={open && !locked} className="-mx-px">
        <div inert={!open || !!locked} className="px-px pb-px"><div className="mt-1.5 rounded-control bg-surface shadow-hairline">
          <div className="flex items-center gap-2 border-b border-line pr-1 pl-2.5">
            <Icon name="search" size={13} className="shrink-0 text-ink-3" />
            <input
              ref={search}
              value={query}
              onChange={(e) => onQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                if (e.key === "Enter") { e.preventDefault(); pickFirst(); }
                if (e.key === "Escape") { e.stopPropagation(); onToggle(); }
              }}
              aria-label={t("ui-modelpicker.search_label")}
              placeholder={custom ? t("ui-modelpicker.search_custom") : t("ui-modelpicker.search")}
              spellCheck={false}
              autoComplete="off"
              className="h-8 min-w-0 flex-1 bg-transparent text-[12.5px] text-ink outline-none placeholder:text-ink-3"
            />
            {count > 0 && (
              <span className="shrink-0 text-[11px] text-ink-3 tabular-nums">
                {query.trim() ? `${rows.length + (showDefault ? 1 : 0)} / ${count}` : t("ui-modelpicker.count", { count })}
              </span>
            )}
            <IconButton icon="retry" label={t("ui-modelpicker.reload")} size={24} iconSize={12} disabled={loading} onClick={onReload} />
          </div>
          {/* the rows' 4 px corners: the box's 8 px less the list's 4 px padding (concentric) */}
          <div role="listbox" aria-label={t("ui-modelpicker.list_label")} className="max-h-[min(50vh,360px)] overflow-y-auto p-1">
            {showDefault && <ModelRow name={followLabel} owner={followedOwner} detail={defaultDetail(all, followed)} note={localizeModelDescription(defaultModel(all)?.description)} selected={!picked && !unlisted} onPick={() => onPick("")} />}
            {unlisted && !query.trim() && <ModelRow name={modelName({ id: unlisted })} note={typing ? t("ui-modelpicker.typed") : t("ui-modelpicker.current_unlisted")} selected onPick={() => onPick(unlisted)} mono />}
            {own.map((m) => (
              <ModelRow
                key={m.id}
                name={localizeModelName(modelName(m), m.id)}
                detail={[modelDetail(m), m.context_window && t("ui-modelpanel.context", { value: contextSize(m.context_window) })].filter(Boolean).join(" · ")}
                note={localizeModelDescription(m.description)}
                owner={m.owned_by}
                badge={isCurrentDefault(m) ? t("ui-modelpicker.current_default") : undefined}
                cooldown={modelQuotaReason(models.list, m.id)}
                pendingQuota={models.list?.pending_quota_models?.includes(m.id)}
                bridgeTier={m.edge_tier === "bridged_stable" || m.edge_tier === "bridged_experimental" ? m.edge_tier : undefined}
                selected={m === picked}
                onPick={() => onPick(m.id)}
              />
            ))}
            {remembered.length > 0 && (
              <div role="presentation" className="px-2 pt-2 pb-1 text-[10.5px] font-medium tracking-[0.06em] text-ink-3 uppercase">{t("ui-modelpicker.typed_before")}</div>
            )}
            {remembered.map(typedRow)}
            {typed && <ModelRow name={t("ui-modelpicker.use_custom", { id: typed })} note={t("ui-modelpicker.use_custom_note")} selected={typed === unlisted} onPick={() => onPick(typed)} />}
            {typedProblem && (
              <div data-testid="model-picker-problem" className="flex min-h-8 flex-wrap items-center gap-2 px-2 py-1 text-label text-red">
                <Icon name="warning" size={13} className="shrink-0" />
                <span className="min-w-0 flex-1 break-words">{typedProblem}</span>
                {suggestedQuery && (
                  <button
                    type="button"
                    data-testid="model-picker-suggestion"
                    onClick={() => onPick(suggestedQuery)}
                    className="shrink-0 font-mono font-medium text-accent-ink hover:underline"
                  >
                    {t("ui-modelpicker.use_custom", { id: suggestedQuery })}
                  </button>
                )}
              </div>
            )}
            {loading && (
              <div className="flex h-8 items-center gap-2 px-2 text-[12px] text-ink-3"><Spinner size={10} />{t("ui-modelpicker.loading_slow")}</div>
            )}
            {models.status === "error" && (
              <div className="flex h-8 items-center px-2 text-[12px] text-ink-3"><span className="truncate">{failedNote}</span></div>
            )}
            {models.status === "ready" && !showDefault && rows.length === 0 && !typed && !typedProblem && (
              <div className="flex h-8 items-center px-2 text-[12px] text-ink-3"><span className="truncate">{t("ui-modelpicker.no_match", { query: query.trim() })}</span></div>
            )}
          </div>
          {/* outside the scrolling list, so the field and what it says stay in view */}
          {typing && !query.trim() && models.status !== "loading" && (
            <div className="border-t border-line p-1">
              {entering ? (
                <ModelIdField className="p-0.5" initial={unlisted} suggestions={all} note={t("ui-modelpicker.typed_note")} onUse={(id) => { setEntering(false); onPick(id); }} onCancel={() => setEntering(false)} />
              ) : (
                <button
                  type="button"
                  data-testid="model-picker-other"
                  onClick={() => setEntering(true)}
                  className="flex h-8 w-full items-center gap-2 rounded-[4px] px-2 text-left text-[12.5px] text-ink-2 transition-colors hover:bg-hover hover:text-ink pointer-coarse:min-h-11"
                >
                  <Icon name="keyboard" size={13} className="shrink-0 text-ink-3" />
                  <span className="min-w-0 flex-1 truncate">{otherLabel}</span>
                </button>
              )}
            </div>
          )}
        </div></div>
      </Collapse>
    </>
  );
}

// A row of the list: the model's name, then the id / concrete model it stands for, or its description when the name
// already says that (Codex's GPT-5.5-Mini), plus an optional restrained badge for the launcher's current default model.
function ModelRow({ name, detail, note, owner, badge, cooldown, pendingQuota, bridgeTier, selected, onPick, mono }: { name: string; detail?: string; note?: string; owner?: string; badge?: string; cooldown?: string; pendingQuota?: boolean; bridgeTier?: "bridged_stable" | "bridged_experimental"; selected: boolean; onPick: () => void; mono?: boolean }) {
  const secondary = withModelSource(owner, detail || note);
  const hasSecondary = Boolean(secondary);
  return (
    <button
      type="button"
      role="option"
      aria-selected={selected}
      onClick={onPick}
      title={owner ? [secondary, detail && note].filter(Boolean).join(" · ") : note}
      className={cx("flex min-h-8 w-full items-center gap-2 rounded-[4px] px-2 py-1 text-left outline-none transition-colors focus-visible:shadow-[0_0_0_1px_var(--line-strong)]", selected ? "bg-accent-tint" : "hover:bg-hover")}
    >
      <span className={cx("min-w-0 truncate text-[12.5px]", hasSecondary && "max-w-[60%]", selected ? "font-medium text-accent-ink" : "text-ink", mono && "font-mono")}>{name}</span>
      <span className={cx("min-w-0 flex-1 truncate text-ink-3", owner ? "text-submeta" : detail ? "font-mono text-[11px]" : "text-[11.5px]")}>{secondary}</span>
      {bridgeTier && (
        <span
          data-bridge-badge={bridgeTier}
          className="shrink-0 whitespace-nowrap rounded-full bg-orange-tint px-1.5 py-0.5 text-submeta font-medium text-orange"
        >
          {t(bridgeTier === "bridged_experimental" ? "ui-modelpanel.bridged_experimental" : "ui-modelpanel.bridged")}
        </span>
      )}
      {badge && (
        <span
          data-current-default-badge=""
          className={cx(
            "shrink-0 whitespace-nowrap rounded-full px-1.5 py-0.5 text-submeta font-medium",
            selected ? "bg-surface text-accent-ink" : "bg-inset text-ink-3 shadow-hairline",
          )}
        >
          {badge}
        </span>
      )}
      {cooldown && <span title={cooldown} data-model-cooldown="" className="shrink-0 whitespace-nowrap rounded-full bg-orange-tint px-1.5 py-0.5 text-submeta font-medium text-orange">{pendingQuota ? t("ui-modelpanel.quota_pending") : t("ui-modelpanel.quota_exhausted")}</span>}
      {selected && <Icon name="check" size={13} stroke={2.5} className="shrink-0 text-accent-ink" />}
    </button>
  );
}
