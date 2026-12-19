import type { Interaction } from "../../lib/types";
import { cx } from "../../ui/atoms";
import { DisclosureSection } from "../../ui/DisclosureSection";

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
