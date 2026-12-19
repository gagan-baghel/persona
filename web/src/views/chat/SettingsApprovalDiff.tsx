import { useMemo } from "react";
import { t } from "../../i18n";
import { settingValueText, type ApprovalSettingChange } from "../../lib/setting-changes";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import type { Interaction } from "../../lib/types";
import { cx, Pill } from "../../ui/atoms";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { NARROW_QUERY, useMedia } from "../../ui/overlay";
import { SETTINGS_APPROVAL_CHANGE_ITEM, SETTINGS_APPROVAL_SELECT_ALL, projectSettingsApproval } from "./settings-approval-placements";

type CandidateChange = "added" | "removed" | "unchanged" | "moved";

type Candidate = {
  change: CandidateChange;
  change_label: string;
  order: string;
  launcher: string;
  model: string;
  model_id?: string;
  effort: string;
  permission: string;
  options?: string;
};

type Field = { label: string; before: string; after?: string };
type Group = { title: string; candidates?: Candidate[]; fields?: Field[]; note?: string };
type Labels = { order: string; model: string; effort: string; permission: string; details: string };
type SettingsDiff = { version: 1; labels: Labels; groups: Group[]; context?: string };

const marks = { added: "+", removed: "−", unchanged: "=", moved: "↕" } as const;

function object(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function textFields(value: Record<string, unknown>, names: string[]) {
  return names.every((name) => typeof value[name] === "string");
}

function optionalText(value: unknown) {
  return value === undefined || typeof value === "string";
}

function validCandidates(value: unknown) {
  return value === undefined || Array.isArray(value) && value.every((raw) => {
    const row = object(raw);
    return row && typeof row.change === "string" && Object.hasOwn(marks, row.change) &&
      textFields(row, ["change_label", "order", "launcher", "model", "effort", "permission"]) &&
      optionalText(row.model_id) && optionalText(row.options);
  });
}

function validFields(value: unknown) {
  return value === undefined || Array.isArray(value) && value.every((raw) => {
    const row = object(raw);
    return row && textFields(row, ["label", "before"]) && optionalText(row.after);
  });
}

export function settingsApprovalDiff(ix: Interaction): SettingsDiff | undefined {
  if (ix.tool_name !== "persona_settings" || ix.fields?.some((field) => field.secret)) return;
  const input = object(ix.tool_input);
  if (input?.redacted === true) return;
  const diff = object(input?.settings_diff);
  const labels = object(diff?.labels);
  if (diff?.version !== 1 || !labels || !textFields(labels, ["order", "model", "effort", "permission", "details"]) ||
      !Array.isArray(diff.groups) || !diff.groups.length || !optionalText(diff.context)) return;
  if (!diff.groups.every((raw) => {
    const group = object(raw);
    return group && typeof group.title === "string" && optionalText(group.note) &&
      (Array.isArray(group.candidates) && group.candidates.length > 0 ||
        Array.isArray(group.fields) && group.fields.length > 0 || typeof group.note === "string" && group.note.trim() !== "") &&
      validCandidates(group.candidates) && validFields(group.fields);
  })) return;
  return diff as unknown as SettingsDiff;
}

const grid = "grid grid-cols-[minmax(2.25rem,0.6fr)_minmax(0,2.6fr)_minmax(2rem,0.75fr)_minmax(3.375rem,1.3fr)] items-center gap-x-1.5 px-2 py-1.5 [overflow-wrap:anywhere]";

function Candidates({ rows, labels }: { rows: Candidate[]; labels: Labels }) {
  return (
    <>
      <div className={cx(grid, "border-y border-line bg-inset text-label text-ink-2")} aria-hidden="true">
        <span>{labels.order}</span><span>{labels.model}</span><span>{labels.effort}</span><span>{labels.permission}</span>
      </div>
      <ul className="m-0 list-none p-0">
        {rows.map((row) => (
          <li key={row.change + row.order} data-settings-candidate={row.change}
            className={cx(grid, "border-b border-line text-label",
              row.change === "added" && "bg-diff-add-bg", row.change === "removed" && "bg-diff-del-bg",
              row.change === "unchanged" && "text-ink-2")}>
            <span className="tabular-nums">
              <span className="sr-only">{row.change_label} · {labels.order} </span>
              <span aria-hidden="true" className={cx("me-1 font-mono font-medium", row.change === "added" && "text-green", row.change === "removed" && "text-red")}>
                {marks[row.change]}
              </span>
              {row.order}
            </span>
            <span className="min-w-0">
              <span className="block text-meta font-semibold">{row.model}</span>
              <span className="block text-ink-2">{row.launcher}</span>
            </span>
            <span><span className="sr-only">{labels.effort} </span>{row.effort}</span>
            <span><span className="sr-only">{labels.permission} </span>{row.permission}</span>
            {row.options && <span className="col-span-3 col-start-2 text-ink-2">{row.options}</span>}
          </li>
        ))}
      </ul>
    </>
  );
}

function ModelIDs({ rows, title }: { rows: Candidate[]; title: string }) {
  const withIDs = rows.filter((row) => row.model_id && row.model_id !== row.model);
  if (!withIDs.length) return null;
  return (
    <DisclosureSection header={title} lazy
      headerClassName="touch-hit flex min-w-0 items-center gap-1.5 rounded-control py-1.5 text-label text-ink-2 hover:text-ink"
      bodyClassName="pb-1 text-label [overflow-wrap:anywhere]">
      <ul className="list-none p-0">
        {withIDs.map((row) => (
          <li key={row.change + row.order} className="flex items-baseline gap-2 py-0.5">
            <span className="shrink-0 text-ink-2">{row.change_label} {row.order}</span>
            <code className="min-w-0">{row.model_id}</code>
          </li>
        ))}
      </ul>
    </DisclosureSection>
  );
}

export function SettingsApprovalDiff({ diff }: { diff: SettingsDiff }) {
  return (
    <div className="my-2 flex min-w-0 flex-col gap-3" data-settings-approval-diff="">
      {diff.groups.map((group, index) => (
        <section key={index} className="min-w-0 [overflow-wrap:anywhere]" data-settings-diff-group="">
          <h3 className="mb-1.5 text-card-title font-semibold">{group.title}</h3>
          {group.candidates?.length ? <Candidates rows={group.candidates} labels={diff.labels} /> : null}
          {group.fields?.length ? (
            <dl className="my-1 flex flex-col gap-1 text-label">
              {group.fields.map((field, row) => (
                <div key={row} className="flex min-w-0 items-baseline gap-2">
                  <dt className="max-w-[42%] shrink-0 text-ink-2">{field.label}</dt>
                  <dd className="min-w-0 whitespace-pre-wrap">
                    {field.before}
                    {field.after !== undefined && <> <span className="text-ink-2">→</span> {field.after}</>}
                  </dd>
                </div>
              ))}
            </dl>
          ) : null}
          {group.note && <p className="whitespace-pre-wrap text-label text-ink-2">{group.note}</p>}
          {group.candidates?.length ? <ModelIDs rows={group.candidates} title={diff.labels.details} /> : null}
        </section>
      ))}
      {diff.context && <p className="whitespace-pre-wrap text-label text-ink-2 [overflow-wrap:anywhere]">{diff.context}</p>}
    </div>
  );
}


/** Controlled checkboxes for the individually addressable entries of a new settings card. Selection state lives in
 *  PermissionCard so the resolution and every rendered copy of the list share it. */
export interface SettingsChangeSelection {
  changes: ApprovalSettingChange[];
  selectedIds: ReadonlySet<string>;
  disabled?: boolean;
  onToggle: (changeId: string, selected: boolean) => void;
  onToggleAll: (selected: boolean) => void;
}

export function SettingsChangeApprovalList({ selection, "data-ui-placement": dataUIPlacement }: {
  selection: SettingsChangeSelection;
  "data-ui-placement"?: string;
}) {
  const { changes, selectedIds, disabled, onToggle, onToggleAll } = selection;
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW_QUERY);
  const approvalPlacement = useMemo(
    () => projectSettingsApproval(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );
  const selected = changes.filter((change) => selectedIds.has(change.changeId)).length;
  const total = changes.length;
  const allSelected = selected === total;
  const someSelected = selected > 0 && !allSelected;
  const selectAllRef = (input: HTMLInputElement | null) => {
    if (input) input.indeterminate = someSelected;
  };
  return (
    <section
      className="my-2 flex min-w-0 flex-col gap-2 rounded-control bg-inset px-2.5 py-2 shadow-hairline"
      aria-label={t("assistant-changes.approval_label")}
      data-settings-change-list=""
      data-ui-placement={dataUIPlacement}
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        {approvalPlacement.showSelectAll && (
          <label className="flex cursor-pointer items-center gap-1.5 text-label font-medium text-ink-2">
            <input
              ref={selectAllRef}
              type="checkbox"
              data-ui-placement={SETTINGS_APPROVAL_SELECT_ALL}
              className="shrink-0 accent-[var(--accent)]"
              checked={allSelected}
              disabled={disabled}
              onChange={(event) => onToggleAll(event.target.checked)}
            />
            {t(allSelected ? "assistant-changes.deselect_all" : "assistant-changes.select_all")}
          </label>
        )}
        <span className="text-submeta text-ink-3">
          {t("assistant-changes.selected_count", { selected, total })}
        </span>
      </div>
      <p className="text-submeta leading-relaxed text-ink-3">{t("assistant-changes.approval_hint")}</p>
      {selected === 0 && (
        <p role="status" className="text-label text-orange">{t("assistant-changes.select_none")}</p>
      )}
      <ul className="m-0 list-none divide-y divide-line p-0">
        {changes.map((change, index) => {
          const checked = selectedIds.has(change.changeId);
          const title = change.title || change.key || t("assistant-changes.untitled");
          const showKey = Boolean(change.key) && change.key !== title;
          const hasValues = change.before !== undefined || change.after !== undefined;
          return (
            <li
              key={`${change.changeId}:${index}`}
              className="py-2 first:pt-1 last:pb-0"
              data-settings-change-option=""
              data-change-id={change.changeId}
            >
              <label className="flex cursor-pointer items-start gap-2">
                {approvalPlacement.showChangeItem && (
                  <input
                    type="checkbox"
                    data-ui-placement={SETTINGS_APPROVAL_CHANGE_ITEM}
                    className="mt-1 shrink-0 accent-[var(--accent)]"
                    checked={checked}
                    disabled={disabled}
                    onChange={(event) => onToggle(change.changeId, event.target.checked)}
                  />
                )}
                <span className="min-w-0 flex-1">
                  <span className="flex flex-wrap items-center gap-1.5">
                    <span className="min-w-0 break-words text-meta font-medium text-ink">{title}</span>
                    {change.scope && (
                      <Pill tone="outline" size="sm" wrap>
                        <span className="sr-only">{t("assistant-changes.scope")}: </span>
                        {change.scope}
                      </Pill>
                    )}
                    {change.sensitive && <Pill tone="orange" size="sm">{t("assistant-changes.sensitive")}</Pill>}
                    {change.revertible === false && (
                      <Pill tone="outline" size="sm">{t("assistant-changes.not_revertible")}</Pill>
                    )}
                  </span>
                  {showKey && <code className="mt-0.5 block break-all text-submeta text-ink-3">{change.key}</code>}
                  {change.sensitive ? (
                    <span className="mt-1 block text-label text-ink-3">{t("assistant-changes.values_redacted")}</span>
                  ) : hasValues ? (
                    <span className="mt-1 grid min-w-0 gap-1 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-center">
                      <span className="min-w-0 break-words text-label text-ink-2">
                        <span className="me-1 text-submeta text-ink-3">{t("assistant-changes.before")}</span>
                        <span className="line-clamp-2 whitespace-pre-wrap [overflow-wrap:anywhere]">{settingValueText(change.before) || t("assistant-changes.empty_value")}</span>
                      </span>
                      <span aria-hidden="true" className="hidden text-ink-3 sm:inline">→</span>
                      <span className="min-w-0 break-words text-label text-ink-2">
                        <span className="me-1 text-submeta text-ink-3">{t("assistant-changes.after")}</span>
                        <span className="line-clamp-2 whitespace-pre-wrap [overflow-wrap:anywhere]">{settingValueText(change.after) || t("assistant-changes.empty_value")}</span>
                      </span>
                    </span>
                  ) : null}
                </span>
              </label>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
