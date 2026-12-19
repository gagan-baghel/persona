import { useId, useState } from "react";
import { t } from "../../i18n";
import type { VisualAnswersDensity } from "../../lib/labs-visual-answers";
import { cx } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";

const surface = "mt-2 rounded-control border border-line bg-inset p-2.5 text-submeta leading-snug text-ink-2";
const frame = "rounded-control border border-line-strong bg-surface p-2.5";
const bars = ["h-3", "h-4", "h-3", "h-5", "h-7"];

function SampleChart() {
  return (
    <div role="img" aria-label={t("settings-labs.preview_chart_summary")} data-preview-chart="" className="mt-1.5 flex h-8 items-end gap-1.5 border-b border-line pb-0.5">
      {bars.map((height, index) => (
        <span key={index} className={cx("max-w-16 flex-1 rounded-sm", height, index === bars.length - 1 ? "bg-accent" : "bg-accent/50")} />
      ))}
    </div>
  );
}

export function VisualDensityPreview({ density }: { density: VisualAnswersDensity }) {
  const [expanded, setExpanded] = useState(false);
  const chartId = useId();
  const compact = density === "compact";
  const textOnly = density === "text_only";

  return (
    <div className={surface} data-settings-preview="visual-density" data-preview-value={density}>
      <p className="mb-1.5 font-medium">{t("settings-labs.preview")}</p>
      <div className={textOnly ? "px-2.5 py-1" : frame}>
        {!textOnly && <p className="font-semibold text-ink">{t("settings-labs.preview_chart_title")}</p>}
        {(compact || textOnly) && <p>{t("settings-labs.preview_chart_summary")}</p>}
        {!textOnly && (
          <div id={chartId} hidden={compact && !expanded}>
            <SampleChart />
          </div>
        )}
        {compact && (
          <button
            type="button"
            className="flex min-h-11 items-center gap-1.5 rounded-control px-2 text-accent focus-visible:outline-2 focus-visible:outline-accent hover:bg-hover"
            aria-controls={chartId}
            aria-expanded={expanded}
            onClick={() => setExpanded(!expanded)}
          >
            <Icon name={expanded ? "up" : "chevron"} size={12} className="shrink-0" />
            {t(expanded ? "ui-htmlcard.compact_collapse" : "ui-htmlcard.compact_expand")}
          </button>
        )}
      </div>
    </div>
  );
}

const cardModes = [
  ["inline", "appWindow", "ui-htmlcard.mode_inline"],
  ["side_panel", "sidebar", "ui-htmlcard.mode_side_panel"],
  ["fullscreen", "expand", "ui-htmlcard.mode_fullscreen"],
] as const satisfies readonly [string, IconName, string][];

function FramelessCardSketch() {
  const [mode, setMode] = useState<(typeof cardModes)[number][0]>("inline");

  return (
    <div className="group rounded-control bg-surface p-2.5" data-preview-card-mode={mode}>
      <div className="flex flex-wrap items-center justify-between gap-x-2">
        <p className="font-semibold text-ink">{t("settings-labs.preview_chart_title")}</p>
        <div
          role="group"
          aria-label={t("settings-labs.preview_card_controls")}
          className="flex flex-wrap gap-1 opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 [@media(hover:none)]:opacity-100"
        >
          {cardModes.map(([value, icon, label]) => (
            <button
              key={value}
              type="button"
              aria-pressed={mode === value}
              aria-label={t(label)}
              title={t(label)}
              onClick={() => setMode(value)}
              className={cx(
                "flex size-11 items-center justify-center rounded-control focus-visible:outline-2 focus-visible:outline-accent",
                mode === value ? "bg-accent-tint text-accent ring-1 ring-accent" : "text-ink-2 hover:bg-hover",
              )}
            >
              <Icon name={icon} size={16} />
            </button>
          ))}
        </div>
      </div>
      <div className="flex min-w-0 gap-2">
        {mode === "side_panel" && (
          <div aria-hidden="true" className="flex w-1/3 shrink-0 flex-col justify-center gap-2 border-r border-line pr-2">
            <span className="h-1.5 w-2/3 rounded-full bg-line-strong" />
            <span className="ml-auto h-1.5 w-1/2 rounded-full bg-accent/20" />
            <span className="h-1.5 w-2/3 rounded-full bg-line-strong" />
          </div>
        )}
        <div className={cx("min-w-0", mode === "inline" ? "w-2/3" : "flex-1")}>
          <SampleChart />
        </div>
      </div>
    </div>
  );
}

export function VisualCardStylePreview({ frameless }: { frameless: boolean }) {
  return (
    <div className={surface} data-settings-preview="visual-frame" data-preview-value={frameless ? "frameless" : "framed"}>
      <p className="mb-1.5 font-medium">{t("settings-labs.preview")}</p>
      {frameless ? <FramelessCardSketch /> : (
        <div className={frame}>
          <p className="font-semibold text-ink">{t("settings-labs.preview_chart_title")}</p>
          <SampleChart />
        </div>
      )}
    </div>
  );
}
