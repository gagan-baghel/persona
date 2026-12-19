// Scoped list indentation controls (heading_units, row_units, anchor) for Studio Editor & Quick Popover (#28869 Phase 13-3B).
import { t } from "../../../i18n";
import type { UIPlacementIndentAnchor } from "../../../lib/ui-placements-wire";
import { Icon } from "../../../ui/icons";
import type { ResolvedWorkbenchRegion } from "../interface-layout-model";
import type { WorkbenchController } from "./useWorkbenchController";

const INDENT_UNIT_PX = 4;

export interface RegionIndentControlsProps {
  resolved: ResolvedWorkbenchRegion;
  controller: WorkbenchController;
  popover?: boolean;
}

export function formatIndentUnits(units: number): string {
  return t("settings-ui-layout.indent_units_px", { units, px: units * INDENT_UNIT_PX });
}

export function indentAnchorLabel(anchor: UIPlacementIndentAnchor): string {
  return t(
    anchor === "dot"
      ? "settings-ui-layout.indent_anchor_dot"
      : "settings-ui-layout.indent_anchor_disclosure",
  );
}

export function RegionIndentControls({ resolved, controller, popover = false }: RegionIndentControlsProps) {
  const { region, indentChoices, indent } = resolved;
  if (!indentChoices || !indent) return null;

  const editable = controller.status.canWritePlacements;
  const resettable = controller.status.canResetIndent(resolved);
  const syncCanvas = () => {
    if (!popover) controller.navigation.syncCanvasToRegion(region.id);
  };

  const stepHeading = (next: number) => {
    if (!editable || next < indentChoices.min_heading_units || next > indentChoices.max_heading_units) return;
    syncCanvas();
    controller.edits.handleIndentChange(region, { heading_units: next });
  };

  const stepRow = (next: number) => {
    if (!editable || next < indentChoices.min_row_units || next > indentChoices.max_row_units) return;
    syncCanvas();
    controller.edits.handleIndentChange(region, { row_units: next });
  };

  const selectAnchor = (anchor: UIPlacementIndentAnchor) => {
    if (!editable || !indentChoices.anchors.includes(anchor) || indent.anchor === anchor) return;
    syncCanvas();
    controller.edits.handleIndentChange(region, { anchor });
  };

  const anchorHint = t(
    indent.anchor === "dot"
      ? "settings-ui-layout.indent_anchor_dot_hint"
      : "settings-ui-layout.indent_anchor_disclosure_hint",
  );

  return (
    <div
      className={popover ? "uil-rpop-indent-group" : "uil-indent-section"}
      data-testid={popover ? "uil-rpop-indent" : `uil-indent-${region.id}`}
    >
      <div className={popover ? "uil-rpop-indent-head" : "uil-indent-head"}>
        <span className={popover ? "uil-rpop-control-label" : "uil-block-label"}>
          {t("settings-ui-layout.indent_section")}
        </span>
        {resettable && (
          <button
            type="button"
            className={popover ? "uil-rpop-reset-btn" : "uil-subtle-btn uil-entry-reset-btn"}
            data-indent-reset={popover ? undefined : region.id}
            data-rpop-indent-reset={popover ? "true" : undefined}
            onClick={() => {
              syncCanvas();
              controller.edits.handleResetIndent(region);
            }}
          >
            {t("settings-ui-layout.indent_reset")}
          </button>
        )}
      </div>

      <div className={popover ? "uil-rpop-indent-rows" : "uil-indent-rows"}>
        <div className={popover ? "uil-rpop-indent-row" : "uil-indent-row"}>
          <span className={popover ? "uil-rpop-indent-label" : "uil-indent-row-label"}>
            {t("settings-ui-layout.indent_heading_label")}
          </span>
          <div className="uil-stepper" role="group" aria-label={t("settings-ui-layout.indent_heading_label")}>
            <button
              type="button"
              className="uil-step-btn"
              data-indent-heading-step={popover ? undefined : "dec"}
              data-rpop-indent-heading-step={popover ? "dec" : undefined}
              aria-label={t("settings-ui-layout.indent_heading_dec")}
              disabled={!editable || indent.heading_units <= indentChoices.min_heading_units}
              onClick={() => stepHeading(indent.heading_units - 1)}
            >
              <Icon name="minus" size={11} stroke={2.2} />
            </button>
            <span
              className="uil-step-val uil-indent-val whitespace-nowrap"
              data-indent-heading-value={popover ? undefined : indent.heading_units}
              data-rpop-indent-heading-value={popover ? indent.heading_units : undefined}
            >
              {formatIndentUnits(indent.heading_units)}
            </span>
            <button
              type="button"
              className="uil-step-btn"
              data-indent-heading-step={popover ? undefined : "inc"}
              data-rpop-indent-heading-step={popover ? "inc" : undefined}
              aria-label={t("settings-ui-layout.indent_heading_inc")}
              disabled={!editable || indent.heading_units >= indentChoices.max_heading_units}
              onClick={() => stepHeading(indent.heading_units + 1)}
            >
              <Icon name="plus" size={11} stroke={2.2} />
            </button>
          </div>
        </div>

        <div className={popover ? "uil-rpop-indent-row" : "uil-indent-row"}>
          <span className={popover ? "uil-rpop-indent-label" : "uil-indent-row-label"}>
            {t("settings-ui-layout.indent_row_label")}
          </span>
          <div className="uil-stepper" role="group" aria-label={t("settings-ui-layout.indent_row_label")}>
            <button
              type="button"
              className="uil-step-btn"
              data-indent-row-step={popover ? undefined : "dec"}
              data-rpop-indent-row-step={popover ? "dec" : undefined}
              aria-label={t("settings-ui-layout.indent_row_dec")}
              disabled={!editable || indent.row_units <= indentChoices.min_row_units}
              onClick={() => stepRow(indent.row_units - 1)}
            >
              <Icon name="minus" size={11} stroke={2.2} />
            </button>
            <span
              className="uil-step-val uil-indent-val whitespace-nowrap"
              data-indent-row-value={popover ? undefined : indent.row_units}
              data-rpop-indent-row-value={popover ? indent.row_units : undefined}
            >
              {formatIndentUnits(indent.row_units)}
            </span>
            <button
              type="button"
              className="uil-step-btn"
              data-indent-row-step={popover ? undefined : "inc"}
              data-rpop-indent-row-step={popover ? "inc" : undefined}
              aria-label={t("settings-ui-layout.indent_row_inc")}
              disabled={!editable || indent.row_units >= indentChoices.max_row_units}
              onClick={() => stepRow(indent.row_units + 1)}
            >
              <Icon name="plus" size={11} stroke={2.2} />
            </button>
          </div>
        </div>

        {indentChoices.anchors.length > 0 && (
          <div className={popover ? "uil-rpop-indent-anchor" : "uil-indent-anchor"}>
            <div className={popover ? "uil-rpop-indent-row" : "uil-indent-row"}>
              <span className={popover ? "uil-rpop-indent-label" : "uil-indent-row-label"}>
                {t("settings-ui-layout.indent_anchor_label")}
              </span>
              <div
                className="uil-seg uil-seg-compact"
                data-disabled={!editable ? "true" : undefined}
                role="group"
                aria-label={t("settings-ui-layout.indent_anchor_label")}
              >
                {indentChoices.anchors.map((anchor) => (
                  <button
                    key={anchor}
                    type="button"
                    className="uil-seg-btn"
                    data-indent-anchor={popover ? undefined : anchor}
                    data-rpop-indent-anchor={popover ? anchor : undefined}
                    disabled={!editable}
                    aria-pressed={indent.anchor === anchor}
                    onClick={() => selectAnchor(anchor)}
                  >
                    {indentAnchorLabel(anchor)}
                  </button>
                ))}
              </div>
            </div>
            <p className="uil-indent-hint" data-indent-anchor-hint={indent.anchor}>
              {anchorHint}
            </p>
          </div>
        )}
      </div>
    </div>
  );
}
