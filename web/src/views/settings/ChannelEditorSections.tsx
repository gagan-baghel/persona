// The channel editor's two folded sections (docs/assistant/execution-spec.md "Runtime settings" and "Model discovery"):
// the models the channel offers, each with its context window and thinking levels, and what Claude Code starts with
// on the channel (its default model and level, the model of each Claude tier, its small and subagent models, its
// windows and extra arguments). Both are advanced settings, folded until opened (principle 2); the hub checks every
// value again and keeps what a save leaves out (lib/channel-runtime.ts).
import { useId, useState } from "react";
import { t } from "../../i18n";
import { withModelSource } from "../../lib/model-copy";
import type { ChannelModel } from "../../lib/execution";
import {
  addModel, filterModels, hasModel, patchModel, removeModel, toggleLevel,
  type RuntimeFlagField, type RuntimeForm, type RuntimeNumberField, type RuntimeTextField,
} from "../../lib/channel-runtime";
import { modelIdProblem } from "../../lib/model-id";
import { modelIdProblemText } from "../../lib/model-id-input";
import { EFFORT_LEVELS } from "../../lib/providers";
import { effortLabel } from "../../lib/routines";
import { formatTokens } from "../../lib/tokens";
import { Button, IconButton, Pill } from "../../ui/atoms";
import { Disclosure, settingsInputClass } from "./SettingsParts";

// Settings' own field look (SettingsParts.tsx), at the channel editor's height.
const field = `${settingsInputClass} h-9 px-3`;
const chip = (on: boolean) => on
  ? "touch-hit h-6 whitespace-nowrap rounded-chip bg-accent-tint px-2 text-label font-medium text-accent"
  : "touch-hit h-6 whitespace-nowrap rounded-chip bg-inset px-2 text-label text-ink-3 shadow-hairline hover:text-ink-2";

function Label({ id, children }: { id?: string; children: React.ReactNode }) {
  return <span id={id} className="mb-1 block text-label font-medium text-ink-2">{children}</span>;
}

/** The models the channel offers: search, untick or remove one, add one by ID, set each one's context window and
 *  thinking levels, and make one Claude Code's default. Models the owner removed that the gateway still lists come
 *  last, to tick back. */
export function ChannelModelsSection({ models, removed, onChange, busy, claudeDefault, onClaudeDefault }: {
  models: ChannelModel[];
  /** Models discovery lists that were removed (read-only on the hub); ticking one sends it in the list again. */
  removed: ChannelModel[];
  onChange: (models: ChannelModel[]) => void;
  busy: boolean;
  /** Claude Code's default model on this channel; undefined when Claude Code does not run on it. */
  claudeDefault?: string;
  onClaudeDefault?: (id: string) => void;
}) {
  const ids = useId();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [adding, setAdding] = useState("");
  const [expanded, setExpanded] = useState<string | null>(null);
  const shown = filterModels(models, query);
  const back = removed.filter((m) => !hasModel(models, m.canonical));
  const id = adding.trim();
  const idProblem = id ? modelIdProblem(id) : null;
  const addProblem = idProblem ? "invalid" : id && hasModel(models, id) ? "exists" : "";
  const add = () => {
    if (!id || addProblem) return;
    onChange(addModel(models, id));
    setAdding("");
  };
  return (
    <Disclosure title={t("execution.channel_models")} open={open} onToggle={() => setOpen((o) => !o)}
      badge={models.length ? t("execution.channel_models_badge", { count: models.length }) : undefined}>
      <p className="text-submeta text-ink-3">{t("execution.channel_models_note")}</p>
      {models.length > 6 && (
        <input data-testid="channel-models-search" aria-label={t("execution.channel_models_search")} placeholder={t("execution.channel_models_search")}
          className={field} value={query} onChange={(e) => setQuery(e.target.value)} spellCheck={false} />
      )}
      {models.length === 0 && <p className="text-submeta text-ink-3">{t("execution.channel_models_empty")}</p>}
      {models.length > 0 && shown.length === 0 && <p className="text-submeta text-ink-3">{t("execution.channel_models_no_match", { query })}</p>}
      <ul className="flex flex-col divide-y divide-hairline" aria-label={t("execution.channel_models")}>
        {shown.map((m) => {
          const isOpen = expanded === m.canonical;
          const isDefault = claudeDefault !== undefined && claudeDefault === m.canonical;
          return (
            <li key={m.canonical} data-channel-model={m.canonical} className="flex flex-col gap-2 py-1.5">
              <div className="flex items-center gap-2">
                <label className="flex min-w-[40%] flex-1 items-center gap-1.5 text-meta text-ink">
                  <input type="checkbox" className="accent-[var(--accent)]" checked disabled={busy} data-testid={`channel-model-on-${m.canonical}`}
                    aria-label={t("execution.channel_model_remove", { model: m.canonical })} onChange={() => onChange(removeModel(models, m.canonical))} />
                  <span className="min-w-0 truncate font-mono" title={m.canonical}>{m.canonical}</span>
                </label>
                {m.owned_by && <span className="min-w-0 truncate text-submeta text-ink-3" title={m.owned_by}>{withModelSource(m.owned_by)}</span>}
                {isDefault && <Pill size="sm">{t("execution.channel_model_is_default")}</Pill>}
                {m.context_window ? <span className="shrink-0 text-submeta text-ink-3">{formatTokens(m.context_window)}</span> : null}
                {/* the levels in a word while folded; the id keeps its width first */}
                {!isOpen && (m.efforts?.length ?? 0) > 0 && (
                  <span className="hidden min-w-0 max-w-[40%] truncate text-submeta text-ink-3 sm:inline" title={m.efforts!.map(effortLabel).join(" · ")}>
                    {m.efforts!.map(effortLabel).join(" · ")}
                  </span>
                )}
                <IconButton icon="sliders" size={26} iconSize={12} label={t("execution.channel_model_details", { model: m.canonical })} active={isOpen}
                  onClick={() => setExpanded(isOpen ? null : m.canonical)} />
              </div>
              {isOpen && (
                <div data-channel-model-details={m.canonical} className="flex flex-col gap-2 rounded-control bg-surface px-3 py-2 shadow-hairline">
                  <label className="block">
                    <Label>{t("execution.channel_model_context")}</Label>
                    <input data-testid={`channel-model-context-${m.canonical}`} className={field} inputMode="numeric" disabled={busy}
                      placeholder={t("execution.channel_model_context_placeholder")} value={m.context_window ? String(m.context_window) : ""}
                      onChange={(e) => {
                        const v = e.target.value.replace(/\D/g, "");
                        onChange(patchModel(models, m.canonical, { context_window: v ? Number(v) : undefined }));
                      }} />
                  </label>
                  <fieldset className="flex flex-col gap-1.5">
                    <legend className="mb-1 text-label font-medium text-ink-2">{t("execution.channel_model_levels")}</legend>
                    <p className="text-submeta text-ink-3">{t("execution.channel_model_levels_note")}</p>
                    <div role="group" aria-label={t("execution.channel_model_levels")} className="flex flex-wrap gap-1">
                      {EFFORT_LEVELS.map((e) => {
                        const on = (m.efforts ?? []).includes(e);
                        return (
                          <button key={e} type="button" data-testid={`channel-model-level-${m.canonical}-${e}`} aria-pressed={on} disabled={busy}
                            onClick={() => onChange(patchModel(models, m.canonical, toggleLevel(m, e, EFFORT_LEVELS)))} className={chip(on)}>
                            {effortLabel(e)}
                          </button>
                        );
                      })}
                    </div>
                    {(m.efforts?.length ?? 0) > 0 && (
                      <label className="flex items-center gap-2 text-meta text-ink-2">
                        <span className="whitespace-nowrap">{t("execution.channel_model_default_level")}</span>
                        <select data-testid={`channel-model-default-level-${m.canonical}`} className={field} value={m.default_effort ?? ""} disabled={busy}
                          onChange={(e) => onChange(patchModel(models, m.canonical, { default_effort: e.target.value || undefined }))}>
                          <option value="">{t("execution.automatic")}</option>
                          {m.efforts!.map((e) => <option key={e} value={e}>{effortLabel(e)}</option>)}
                        </select>
                      </label>
                    )}
                  </fieldset>
                  {onClaudeDefault && !isDefault && (
                    <Button size="sm" tone="secondary" className="self-start" disabled={busy} testId={`channel-model-make-default-${m.canonical}`}
                      onClick={() => onClaudeDefault(m.canonical)}>
                      {t("execution.channel_model_make_default")}
                    </Button>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
      <div className="flex flex-col gap-1">
        <Label id={`${ids}-add`}>{t("execution.channel_model_add")}</Label>
        <div className="flex items-center gap-2">
          <input aria-labelledby={`${ids}-add`} data-testid="channel-model-add" className={`${field} font-mono`} value={adding} disabled={busy}
            placeholder={t("execution.channel_model_add_placeholder")} spellCheck={false}
            onChange={(e) => setAdding(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(); } }} />
          <Button size="sm" icon="plus" disabled={busy || !id || !!addProblem} testId="channel-model-add-button" onClick={add}>{t("execution.channel_model_add")}</Button>
        </div>
        {addProblem === "exists" && <p className="text-submeta text-ink-3">{t("execution.channel_model_add_exists", { model: id })}</p>}
        {idProblem && <p role="alert" className="text-submeta text-red">{modelIdProblemText(idProblem)}</p>}
      </div>
      {back.length > 0 && (
        <fieldset className="flex flex-col gap-1">
          <legend className="mb-1 text-label font-medium text-ink-2">{t("execution.channel_models_removed")}</legend>
          <p className="text-submeta text-ink-3">{t("execution.channel_models_removed_note")}</p>
          {back.map((m) => (
            <label key={m.canonical} data-channel-model-removed={m.canonical} className="flex items-center gap-1.5 text-meta text-ink-2">
              <input type="checkbox" className="accent-[var(--accent)]" checked={false} disabled={busy} data-testid={`channel-model-offer-${m.canonical}`}
                aria-label={t("execution.channel_model_offer", { model: m.canonical })} onChange={() => onChange([...models, m])} />
              <span className="min-w-0 truncate font-mono">{m.canonical}</span>
            </label>
          ))}
        </fieldset>
      )}
    </Disclosure>
  );
}

const TIERS: { field: RuntimeTextField; name: string }[] = [
  { field: "opus_model", name: "Opus" },
  { field: "sonnet_model", name: "Sonnet" },
  { field: "haiku_model", name: "Haiku" },
  { field: "fable_model", name: "Fable" },
];

/** Claude Code's settings on the channel: shown only when Claude Code runs on it (the hub lists its slot). */
export function ClaudeCodeSection({ form, onChange, models, busy, problem }: {
  form: RuntimeForm;
  onChange: (form: RuntimeForm) => void;
  /** The channel's models, offered in each model field's list; any other ID can be typed. */
  models: ChannelModel[];
  busy: boolean;
  /** A problem a save found with this form ("window", "args"), shown beside its field. */
  problem?: "window" | "args" | null;
}) {
  const ids = useId();
  const [open, setOpen] = useState(false);
  const listId = `${ids}-models`;
  const setText = (f: RuntimeTextField, v: string) => onChange({ ...form, text: { ...form.text, [f]: v } });
  const setNumber = (f: RuntimeNumberField, v: string) => onChange({ ...form, numbers: { ...form.numbers, [f]: v } });
  const setFlag = (f: RuntimeFlagField, v: boolean) => onChange({ ...form, flags: { ...form.flags, [f]: v } });
  const set = Object.values(form.text).some(Boolean) || Object.values(form.numbers).some(Boolean) || Object.values(form.flags).some(Boolean) || !!form.args.trim();
  const modelInput = (f: RuntimeTextField, label: string, placeholder: string, hint?: string) => (
    <label className="block">
      <Label>{label}</Label>
      <input data-testid={`channel-claude-${f}`} list={listId} className={`${field} font-mono`} value={form.text[f]} disabled={busy}
        placeholder={placeholder} spellCheck={false} onChange={(e) => setText(f, e.target.value)} />
      {hint && <span className="mt-1 block text-submeta text-ink-3">{hint}</span>}
    </label>
  );
  const numberInput = (f: RuntimeNumberField, label: string, hint: string) => (
    <label className="block">
      <Label>{label}</Label>
      <input data-testid={`channel-claude-${f}`} inputMode="numeric" className={field} value={form.numbers[f]} disabled={busy}
        aria-invalid={problem === "window" || undefined} onChange={(e) => setNumber(f, e.target.value)} />
      <span className="mt-1 block text-submeta text-ink-3">{hint}</span>
    </label>
  );
  const flagInput = (f: RuntimeFlagField, label: string, hint?: string) => (
    <label className="flex items-start gap-1.5 text-meta text-ink">
      <input type="checkbox" className="mt-0.5 accent-[var(--accent)]" data-testid={`channel-claude-${f}`} checked={form.flags[f]} disabled={busy}
        onChange={(e) => setFlag(f, e.target.checked)} />
      <span className="min-w-0">
        {label}
        {hint && <span className="block text-submeta text-ink-3">{hint}</span>}
      </span>
    </label>
  );
  return (
    <Disclosure title={t("execution.channel_claude_code")} open={open} onToggle={() => setOpen((o) => !o)}
      badge={set ? t("execution.channel_claude_code_badge") : undefined}>
      <div data-channel-claude-code={form.alias ?? ""} className="flex flex-col gap-3">
        <p className="text-submeta text-ink-3">{t("execution.channel_claude_code_note", { alias: form.alias ?? "" })}</p>
        <datalist id={listId}>{models.map((m) => <option key={m.canonical} value={m.canonical} label={m.owned_by ? withModelSource(m.owned_by) : undefined} />)}</datalist>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {modelInput("model", t("execution.channel_claude_model"), t("execution.channel_runtime_auto"))}
          <label className="block">
            <Label>{t("execution.channel_claude_effort")}</Label>
            <select data-testid="channel-claude-effort" className={field} value={form.text.effort} disabled={busy} onChange={(e) => setText("effort", e.target.value)}>
              <option value="">{t("execution.automatic")}</option>
              {EFFORT_LEVELS.map((e) => <option key={e} value={e}>{effortLabel(e)}</option>)}
              {form.text.effort && !EFFORT_LEVELS.includes(form.text.effort) && <option value={form.text.effort}>{form.text.effort}</option>}
            </select>
          </label>
        </div>
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-label font-medium text-ink-2">{t("execution.channel_claude_tiers")}</legend>
          <p className="text-submeta text-ink-3">{t("execution.channel_claude_tiers_note")}</p>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            {TIERS.map((tier) => (
              <div key={tier.field}>{modelInput(tier.field, tier.name, t("execution.channel_runtime_same_as_default"))}</div>
            ))}
          </div>
        </fieldset>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {modelInput("small_model", t("execution.channel_claude_small"), t("execution.channel_runtime_auto"), t("execution.channel_claude_small_hint"))}
          {modelInput("subagent_model", t("execution.channel_claude_subagent"), t("execution.channel_runtime_auto"), t("execution.channel_claude_subagent_hint"))}
        </div>
        {flagInput("subagent_force", t("execution.channel_claude_subagent_force"))}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {numberInput("compact_window", t("execution.channel_claude_compact"), t("execution.channel_claude_compact_hint"))}
          {numberInput("max_context", t("execution.channel_claude_max_context"), t("execution.channel_claude_max_context_hint"))}
        </div>
        {problem === "window" && <p role="alert" className="text-submeta text-red">{t("execution.err_runtime_window")}</p>}
        {flagInput("disable_one_million_suffix", t("execution.channel_claude_no_1m"), t("execution.channel_claude_no_1m_hint"))}
        <label className="block">
          <Label>{t("execution.channel_claude_args")}</Label>
          <input data-testid="channel-claude-args" className={`${field} font-mono`} value={form.args} disabled={busy} spellCheck={false}
            placeholder="--verbose" aria-invalid={problem === "args" || undefined} onChange={(e) => onChange({ ...form, args: e.target.value })} />
          <span className="mt-1 block text-submeta text-ink-3">{t("execution.channel_claude_args_hint")}</span>
        </label>
        {problem === "args" && <p role="alert" className="text-submeta text-red">{t("execution.err_runtime_args")}</p>}
      </div>
    </Disclosure>
  );
}
