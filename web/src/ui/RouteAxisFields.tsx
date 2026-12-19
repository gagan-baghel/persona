// The engine and channel of a form's launcher as two independent dimensions (four-dimension picker): Settings' preset candidates
// and a task's execution fields pick a launcher, but people choose it as an engine (real runtimes only) and a channel
// (native sign-in, a gateway, a computer's launcher) — the same split and the same greyed reasons as the model
// panel's columns (lib/route-axes.ts, ui/model-panel/Columns.tsx). The model and effort fields follow below it.
import { useMemo } from "react";
import { t } from "../i18n";
import { axisChoices, entryOf, pairSource, routeAxes, sourceFor, type AxisSource } from "../lib/route-axes";
import { AxisChips } from "./model-panel/Columns";

export function RouteAxisFields({ sources, value, onChange, disabled, autoLabel }: {
  sources: readonly AxisSource[];
  /** The launcher (source id) chosen; "" with autoLabel: follow the inherited one. */
  value: string;
  onChange: (id: string) => void;
  disabled?: boolean;
  /** Offers an "Automatic" engine that clears the choice (a task following the assistant). */
  autoLabel?: string;
}) {
  const axes = useMemo(() => routeAxes(sources), [sources]);
  const entry = entryOf(axes, value);
  const choices = axisChoices(axes, { runtime: entry?.runtime, channel: entry?.channel });
  const AUTO = "@auto";
  const runtimes = autoLabel ? [{ id: AUTO, label: autoLabel }, ...choices.runtimes] : choices.runtimes;
  return (
    <div data-route-axis-fields="" data-route-launcher={value} aria-disabled={disabled || undefined} className="grid grid-cols-1 gap-2 sm:grid-cols-2">
      <AxisChips
        axis="runtime"
        title={t("ui-modelpanel.axis_runtime")}
        options={runtimes}
        selected={entry?.runtime ?? (autoLabel && !value ? AUTO : undefined)}
        frozen={Boolean(disabled)}
        onSelect={(runtime) => {
          if (runtime === AUTO) return onChange("");
          const id = sourceFor(axes, runtime, entry?.channel);
          if (id) onChange(id);
        }}
      />
      <AxisChips
        axis="channel"
        title={t("ui-modelpanel.axis_channel")}
        options={choices.channels}
        selected={entry?.channel}
        frozen={Boolean(disabled)}
        onSelect={(channel) => {
          const runtime = entry?.runtime ?? axes.entries.find((e) => e.channel === channel)?.runtime;
          const id = pairSource(axes, runtime, channel);
          if (id) onChange(id);
        }}
      />
    </div>
  );
}
