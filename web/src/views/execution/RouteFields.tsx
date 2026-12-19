// The "Advanced / route" fields (docs/assistant/execution-spec.md): engine, channel, model and
// effort, each "Automatic" (inherited) by default; the effort's empty choice says what then runs, as the model panel's
// slider does (no level is sent: the launcher's own or the model's default). The choices narrow one another: the
// engines are the catalog's, the channels are the computer's that run the engine, the models are the channel's, the
// efforts the model's (else the engine's). A value no longer offered stays shown, so nothing changes under the user's
// hand.
import { useId } from "react";
import { t } from "../../i18n";
import { withModelSource } from "../../lib/model-copy";
import {
  channelAllowsModelID, channelLabel, channelOptions, effortOptions, modelLabel, modelOptions, narrowSpec, runtimeLabel, runtimeOptions,
  type ExecutionCatalog, type ExecutionSpec,
} from "../../lib/execution";
import { effortTitle } from "../../lib/session-actions";

/** The same field as Settings' model pickers (views/settings/ModelBindingPickers.tsx pickerInputClass). */
export const routeInputClass =
  "h-9 w-full rounded-control bg-field px-3 text-meta text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

export type RouteDimension = "runtime" | "channel" | "model" | "effort";

function Field({ label, value, options, onChange, disabled, testId, fallbackLabel, unsetLabel = t("execution.automatic") }: {
  label: string;
  value: string;
  options: { id: string; label: string; disabled?: boolean; reason?: string }[];
  onChange: (value: string) => void;
  disabled?: boolean;
  testId: string;
  fallbackLabel?: (id: string) => string;
  /** What the empty choice is called: "Automatic" (inherited) unless the dimension says what then runs. */
  unsetLabel?: string;
}) {
  const id = useId();
  const shown = value && !options.some((o) => o.id === value) ? [{ id: value, label: fallbackLabel ? fallbackLabel(value) : value }, ...options] : options;
  return (
    <label htmlFor={id} className="block min-w-0">
      <span className="mb-1 block text-label font-medium text-ink-2">{label}</span>
      <select id={id} data-testid={testId} aria-label={label} className={routeInputClass} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
        <option value="">{unsetLabel}</option>
        {shown.map((o) => (
          <option key={o.id} value={o.id} disabled={o.disabled} title={o.reason}>{o.reason ? `${o.label} — ${o.reason}` : o.label}</option>
        ))}
      </select>
    </label>
  );
}

const DEFAULT_DIMENSIONS: RouteDimension[] = ["runtime", "channel", "model", "effort"];

export function RouteFields({ catalog, machine, spec, onChange, dimensions = DEFAULT_DIMENSIONS, disabled }: {
  catalog: ExecutionCatalog | null;
  machine?: string;
  spec: ExecutionSpec;
  onChange: (spec: ExecutionSpec) => void;
  /** The fields shown, in this order (a form whose own pickers choose the model and effort shows only the route). */
  dimensions?: RouteDimension[];
  disabled?: boolean;
}) {
  const set = (patch: ExecutionSpec) => onChange(narrowSpec(catalog, machine, spec, patch));
  const runtimes = runtimeOptions(catalog).map((r) => ({ id: r, label: runtimeLabel(r) }));
  // four-dimension picker: a channel the engine doesn't run on, an effort the model doesn't take, stays listed greyed with why
  const runnable = new Set(channelOptions(catalog, machine, spec.runtime).map((c) => c.name));
  const channels = channelOptions(catalog, machine, undefined).map((c) => runnable.has(c.name)
    ? { id: c.name, label: channelLabel(catalog, c.name) }
    : { id: c.name, label: channelLabel(catalog, c.name), disabled: true, reason: t("ui-modelpanel.axis_channel_not_runtime", { runtimes: (c.runtimes ?? []).map(runtimeLabel).join(" / ") }) });
  const models = modelOptions(catalog, spec.channel).map((m) => ({ id: m.canonical, label: [modelLabel(catalog, m.canonical), withModelSource(m.owned_by)].filter(Boolean).join(" · ") }));
  const channel = catalog?.channels.find((c) => c.name === spec.channel);
  const passthrough = channelAllowsModelID(channel);
  const model = spec.model === "default" && !models.some((m) => m.id === "default") ? "" : spec.model ?? "";
  const modelInputId = useId();
  const taken = effortOptions(catalog, spec.channel, spec.model, spec.runtime);
  const engineEfforts = catalog?.runtimes.find((r) => r.runtime === spec.runtime)?.efforts ?? [];
  const efforts = [
    ...taken.map((e) => ({ id: e, label: effortTitle(e) })),
    ...(spec.model ? engineEfforts.filter((e) => !taken.includes(e)).map((e) => ({ id: e, label: effortTitle(e), disabled: true, reason: t("ui-modelpanel.axis_effort_not_model") })) : []),
  ];
  return (
    <div data-route-fields="" className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      {dimensions.map((d) =>
        d === "runtime" ? (
          <Field key={d} testId="route-runtime" label={t("execution.runtime")} value={spec.runtime ?? ""} options={runtimes} disabled={disabled} fallbackLabel={runtimeLabel} onChange={(runtime) => set({ runtime })} />
        ) : d === "channel" ? (
          <Field key={d} testId="route-channel" label={t("execution.channel")} value={spec.channel ?? ""} options={channels} disabled={disabled} fallbackLabel={(id) => channelLabel(catalog, id)} onChange={(channel) => set({ channel })} />
        ) : d === "model" ? (
          <div key={d} className="min-w-0 space-y-2">
            <Field testId="route-model" label={t(passthrough ? "execution.recommended_models" : "execution.model")} value={model} options={models} disabled={disabled} fallbackLabel={(id) => modelLabel(catalog, id)} onChange={(model) => set({ model })} />
            {passthrough && <div>
              <label htmlFor={modelInputId} className="mb-1 block text-label font-medium text-ink-2">{t("execution.model_id")}</label>
              <input id={modelInputId} data-testid="route-model-id" className={routeInputClass} value={model} disabled={disabled} placeholder={t("execution.automatic")} spellCheck={false} onChange={(e) => set({ model: e.target.value })} />
            </div>}
          </div>
        ) : (
          <Field key={d} testId="route-effort" label={t("execution.effort")} value={spec.effort ?? ""} options={efforts} disabled={disabled} fallbackLabel={effortTitle} unsetLabel={t("ui-modelpanel.effort_unset")} onChange={(effort) => set({ effort })} />
        ),
      )}
    </div>
  );
}
