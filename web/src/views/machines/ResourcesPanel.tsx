import { useEffect, useId, useState } from "react";
import { t } from "../../i18n";
import { api, errorText } from "../../lib/api";
import { fromShownManager, onManagerChoice } from "../../lib/manager-choice";
import { onHubEvent } from "../../lib/store";
import { documentPage, visiblePoll } from "../../lib/visible-poll";
import { Button, Loading } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { ErrorDetailsText } from "../../ui/ErrorNotice";
import { settingsInputClass } from "../settings/SettingsParts";

export interface ResourceJob {
  ticket: string; run?: string; slot?: number; project: string; commit: string; groups: string[]; position?: number;
  started_at?: string; enqueued_at?: string; duplicate_of?: string;
}
interface ResourceDefinition {
  id: string; capacity: number;
  mirror: { machine: string; target: string; port?: number; identity?: string; [key: string]: unknown };
  repositories?: Record<string, string>;
  [key: string]: unknown;
}
export interface ResourceStatus extends ResourceDefinition {
  mirror_state: { unknown: boolean; observed_at: string; raw?: string; queue?: { slots: number; running: ResourceJob[]; waiting: ResourceJob[] } };
  leases: { id: string; state: string; holder: { label?: string; machine: string }; joiners?: string[] }[];
}
export function ageSeconds(at: string | undefined, now = Date.now()) {
  const parsed = at ? Date.parse(at) : NaN;
  return Number.isFinite(parsed) && parsed > 0 ? Math.max(0, Math.floor((now - parsed) / 1000)) : null;
}

export function jobAgeSeconds(job: ResourceJob, now: number) {
  return ageSeconds(job.enqueued_at, now) ?? ageSeconds(job.started_at, now);
}

type JsonObject = Record<string, unknown>;
type IssueKind = "array" | "object" | "id_required" | "id_invalid" | "id_duplicate" | "capacity" | "mirror" | "machine" | "target" | "port" | "identity" | "repositories" | "repository_duplicate";
interface ResourceIssue { runner: number; kind: IssueKind; repository?: number }
interface RepositoryDraft { key: string; name: string; url: string }
interface RunnerDraft {
  key: string;
  source: JsonObject;
  mirrorSource: JsonObject;
  id: string;
  capacity: string;
  machine: string;
  target: string;
  port?: string;
  identity?: string;
  repositories?: RepositoryDraft[];
}

let draftKeySequence = 0;
const nextDraftKey = () => `draft-${++draftKeySequence}`;
const object = (value: unknown): value is JsonObject => typeof value === "object" && value !== null && !Array.isArray(value);

/** JSON.parse's source access keeps unknown numbers exact instead of rounding or overflowing them. */
class RawNumber { constructor(readonly value: number, readonly source: string) {} }
const jsonNumber = (value: unknown) => value instanceof RawNumber ? value.value : typeof value === "number" ? value : undefined;
function parseJSON(text: string): unknown {
  return JSON.parse(text, function (_key, value: unknown, context?: { source?: string }) {
    if (typeof value !== "number") return value;
    if (context?.source !== undefined) return new RawNumber(value, context.source);
    // Older engines can still edit ordinary values, but must not silently damage an unsafe one.
    if (!Number.isFinite(value) || !Number.isSafeInteger(value)) throw new Error("Unsupported JSON number");
    return value;
  });
}

/** JSON.stringify cannot emit a raw numeric token, so keep that token in both the visible draft and the PUT body. */
function stringifyJSON(value: unknown, space = 0): string {
  const render = (item: unknown, depth: number): string => {
    if (item instanceof RawNumber) return item.source;
    if (item === null || typeof item === "string" || typeof item === "boolean") return JSON.stringify(item);
    if (typeof item === "number") return Number.isFinite(item) ? JSON.stringify(item) : "null";
    if (Array.isArray(item)) {
      if (!item.length) return "[]";
      const entries = item.map((entry) => render(entry, depth + 1));
      if (!space) return `[${entries.join(",")}]`;
      const indent = " ".repeat((depth + 1) * space);
      return `[\n${indent}${entries.join(`,\n${indent}`)}\n${" ".repeat(depth * space)}]`;
    }
    if (object(item)) {
      const entries = Object.entries(item).filter(([, entry]) => entry !== undefined).map(([key, entry]) => `${JSON.stringify(key)}:${space ? " " : ""}${render(entry, depth + 1)}`);
      if (!entries.length) return "{}";
      if (!space) return `{${entries.join(",")}}`;
      const indent = " ".repeat((depth + 1) * space);
      return `{\n${indent}${entries.join(`,\n${indent}`)}\n${" ".repeat(depth * space)}}`;
    }
    return "null";
  };
  return render(value, 0);
}

const validID = (id: string) => /^[A-Za-z0-9][A-Za-z0-9._/-]*$/.test(id) && !id.includes("..");
const issue = (runner: number, kind: IssueKind, repository?: number): ResourceIssue => ({ runner, kind, repository });
const issueText = (problem: ResourceIssue) => problem.kind === "array" ? t("resources.invalid") : t(`resources.error_${problem.kind}`, { number: problem.runner + 1, repository: (problem.repository ?? 0) + 1 });

function validateDrafts(drafts: RunnerDraft[]): ResourceIssue[] {
  const problems: ResourceIssue[] = [];
  const ids = new Set<string>();
  drafts.forEach((draft, runner) => {
    if (!draft.id) problems.push(issue(runner, "id_required"));
    else if (!validID(draft.id)) problems.push(issue(runner, "id_invalid"));
    if (ids.has(draft.id)) problems.push(issue(runner, "id_duplicate"));
    ids.add(draft.id);
    const capacity = Number(draft.capacity);
    if (!draft.capacity.trim() || !Number.isInteger(capacity) || capacity < 1 || capacity > 64) problems.push(issue(runner, "capacity"));
    if (!draft.machine) problems.push(issue(runner, "machine"));
    if (!draft.target) problems.push(issue(runner, "target"));
    if (draft.port !== undefined && (!draft.port.trim() || !Number.isSafeInteger(Number(draft.port)))) problems.push(issue(runner, "port"));
    const names = new Set<string>();
    draft.repositories?.forEach((repository, index) => {
      if (names.has(repository.name)) problems.push(issue(runner, "repository_duplicate", index));
      names.add(repository.name);
    });
  });
  return problems;
}

function draftFromDefinition(definition: ResourceDefinition): RunnerDraft {
  const mirror = definition.mirror;
  return {
    key: nextDraftKey(),
    source: definition,
    mirrorSource: mirror,
    id: definition.id,
    capacity: String(jsonNumber(definition.capacity)),
    machine: mirror.machine,
    target: mirror.target,
    port: mirror.port == null ? undefined : String(jsonNumber(mirror.port)),
    identity: mirror.identity ?? undefined,
    repositories: definition.repositories == null ? undefined : Object.entries(definition.repositories).map(([name, url]) => ({ key: nextDraftKey(), name, url })),
  };
}

/** Parse both syntax and the wire shape before raw JSON is allowed to replace the structured draft. */
function parseDefinitions(value: unknown): { drafts?: RunnerDraft[]; problem?: ResourceIssue } {
  if (!Array.isArray(value)) return { problem: issue(-1, "array") };
  const definitions: ResourceDefinition[] = [];
  for (let runner = 0; runner < value.length; runner++) {
    const definition = value[runner];
    if (!object(definition)) return { problem: issue(runner, "object") };
    if (typeof definition.id !== "string") return { problem: issue(runner, "id_required") };
    const capacity = jsonNumber(definition.capacity);
    if (capacity === undefined || !Number.isInteger(capacity)) return { problem: issue(runner, "capacity") };
    if (!object(definition.mirror)) return { problem: issue(runner, "mirror") };
    if (typeof definition.mirror.machine !== "string") return { problem: issue(runner, "machine") };
    if (typeof definition.mirror.target !== "string") return { problem: issue(runner, "target") };
    const port = jsonNumber(definition.mirror.port);
    if (definition.mirror.port !== undefined && definition.mirror.port !== null && (port === undefined || !Number.isSafeInteger(port))) return { problem: issue(runner, "port") };
    if (definition.mirror.identity !== undefined && definition.mirror.identity !== null && typeof definition.mirror.identity !== "string") return { problem: issue(runner, "identity") };
    if (definition.repositories !== undefined && definition.repositories !== null && (!object(definition.repositories) || Object.values(definition.repositories).some((url) => typeof url !== "string"))) return { problem: issue(runner, "repositories") };
    definitions.push(definition as ResourceDefinition);
  }
  const drafts = definitions.map(draftFromDefinition);
  const problem = validateDrafts(drafts)[0];
  return problem ? { problem } : { drafts };
}

/** Only the known fields are rebuilt. Everything else in the original objects is carried through unchanged. */
function definitionsFromDrafts(drafts: RunnerDraft[]): ResourceDefinition[] {
  return drafts.map((draft) => {
    const mirror: JsonObject = { ...draft.mirrorSource, machine: draft.machine, target: draft.target };
    if (draft.port === undefined) delete mirror.port;
    else mirror.port = draft.port.trim() && Number.isSafeInteger(Number(draft.port)) ? Number(draft.port) : draft.port;
    if (draft.identity === undefined) delete mirror.identity; else mirror.identity = draft.identity;
    const definition: JsonObject = { ...draft.source, id: draft.id, capacity: Number(draft.capacity), mirror };
    if (draft.repositories === undefined) delete definition.repositories;
    else definition.repositories = Object.fromEntries(draft.repositories.map((repository) => [repository.name, repository.url]));
    return definition as ResourceDefinition;
  });
}

function EditorField({ label, value, onChange, error = "", numeric = false, url = false }: {
  label: string; value: string; onChange: (value: string) => void; error?: string; numeric?: boolean; url?: boolean;
}) {
  const id = useId();
  const errorId = `${id}-error`;
  return <div className="min-w-0 space-y-1.5">
    <label htmlFor={id} className="block text-label font-medium text-ink">{label}</label>
    {/* Text preserves partial numbers such as "-"; type=number sanitizes them to an indistinguishable empty value. */}
    <input id={id} className={`${settingsInputClass} pointer-coarse:min-h-11`} type="text" inputMode={numeric ? "numeric" : url ? "url" : undefined}
      value={value} onChange={(event) => onChange(event.target.value)}
      autoComplete="off" spellCheck={false} aria-invalid={error ? true : undefined} aria-describedby={error ? errorId : undefined} />
    {error && <p id={errorId} role="alert" className="break-words text-submeta text-red">{error}</p>}
  </div>;
}

function RunnerEditor({ draft, runner, problems, onChange, onRemove }: {
  draft: RunnerDraft; runner: number; problems: ResourceIssue[]; onChange: (draft: RunnerDraft) => void; onRemove: () => void;
}) {
  const error = (...kinds: IssueKind[]) => {
    const problem = problems.find((item) => item.runner === runner && kinds.includes(item.kind));
    return problem ? issueText(problem) : "";
  };
  const repositories = draft.repositories ?? [];
  const updateRepository = (index: number, patch: Partial<RepositoryDraft>) => onChange({ ...draft, repositories: repositories.map((repository, i) => i === index ? { ...repository, ...patch } : repository) });
  const extraFields = Object.keys(draft.source).some((key) => !["id", "capacity", "mirror", "repositories"].includes(key))
    || Object.keys(draft.mirrorSource).some((key) => !["machine", "target", "port", "identity"].includes(key));
  return <section className="min-w-0 space-y-4 rounded-control border border-line bg-inset p-3 sm:p-4" aria-label={t("resources.runner", { number: runner + 1 })} data-testid={`resource-entry-${runner}`}>
    <div className="flex flex-wrap items-center gap-2">
      <h3 className="min-w-0 flex-1 break-words text-label font-semibold text-ink">{draft.id || t("resources.runner", { number: runner + 1 })}</h3>
      <Button size="sm" tone="quiet" icon="trash" onClick={onRemove} aria-label={t("resources.delete_runner", { number: runner + 1 })}>{t("resources.remove")}</Button>
    </div>
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <EditorField label={t("resources.id")} value={draft.id} onChange={(id) => onChange({ ...draft, id })} error={error("id_required", "id_invalid", "id_duplicate")} />
      <EditorField label={t("resources.capacity_label")} value={draft.capacity} onChange={(capacity) => onChange({ ...draft, capacity })} error={error("capacity")} numeric />
      <EditorField label={t("resources.machine")} value={draft.machine} onChange={(machine) => onChange({ ...draft, machine })} error={error("machine")} />
      <EditorField label={t("resources.target")} value={draft.target} onChange={(target) => onChange({ ...draft, target })} error={error("target")} url />
      <EditorField label={t("resources.port")} value={draft.port ?? ""} onChange={(port) => onChange({ ...draft, port: port || undefined })} error={error("port")} numeric />
      <EditorField label={t("resources.identity")} value={draft.identity ?? ""} onChange={(identity) => onChange({ ...draft, identity: identity || undefined })} />
    </div>
    <div className="space-y-3 border-t border-line pt-3">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="flex-1 text-label font-medium text-ink">{t("resources.repositories")}</h4>
        <Button size="sm" tone="quiet" icon="plus" onClick={() => onChange({ ...draft, repositories: [...repositories, { key: nextDraftKey(), name: "", url: "" }] })}>{t("resources.add_repository")}</Button>
      </div>
      {repositories.map((repository, index) => {
        const duplicate = problems.find((item) => item.runner === runner && item.kind === "repository_duplicate" && item.repository === index);
        return <div key={repository.key} className="grid min-w-0 grid-cols-1 items-start gap-3 sm:grid-cols-2">
          <EditorField label={t("resources.project_name")} value={repository.name} onChange={(name) => updateRepository(index, { name })} error={duplicate ? issueText(duplicate) : ""} />
          <EditorField label={t("resources.repository_url")} value={repository.url} onChange={(url) => updateRepository(index, { url })} url />
          <div className="sm:col-span-2 sm:-mt-1 sm:text-right"><Button size="sm" tone="quiet" onClick={() => onChange({ ...draft, repositories: repositories.filter((_, i) => i !== index) })} aria-label={t("resources.delete_repository", { number: runner + 1, repository: index + 1 })}>{t("resources.remove_repository")}</Button></div>
        </div>;
      })}
    </div>
    {extraFields && <p className="text-submeta leading-relaxed text-ink-3">{t("resources.extra_fields")}</p>}
  </section>;
}

function RegistryEditor({ initial, saving, onSave, onCancel }: {
  initial: ResourceDefinition[]; saving: boolean; onSave: (definitions: ResourceDefinition[]) => Promise<void>; onCancel: () => void;
}) {
  const [form, setForm] = useState(() => initial.map(draftFromDefinition));
  const [draft, setDraft] = useState(() => stringifyJSON(initial, 2));
  const [rawError, setRawError] = useState("");
  const [syncError, setSyncError] = useState("");
  const problems = validateDrafts(form);
  const replaceForm = (next: RunnerDraft[]) => {
    setForm(next);
    setRawError("");
    const duplicate = validateDrafts(next).find((problem) => problem.kind === "repository_duplicate");
    setSyncError(duplicate ? issueText(duplicate) : "");
    if (!duplicate) setDraft(stringifyJSON(definitionsFromDrafts(next), 2));
  };
  const changeRaw = (text: string) => {
    if (syncError) return;
    setDraft(text);
    setSyncError("");
    try {
      const parsed = parseDefinitions(parseJSON(text));
      if (parsed.problem) setRawError(issueText(parsed.problem));
      else { setForm(parsed.drafts!); setRawError(""); }
    } catch { setRawError(t("resources.invalid_json")); }
  };
  const invalid = Boolean(rawError) || problems.length > 0;
  return <div className="min-w-0 space-y-4 rounded-control border border-line bg-surface p-3 sm:p-4" data-testid="resources-form">
    <p className="text-submeta leading-relaxed text-ink-3">{t("resources.form_help")}</p>
    <fieldset disabled={saving || Boolean(rawError)} className="min-w-0 space-y-3">
      {form.length === 0 && <p className="rounded-control bg-inset p-4 text-label leading-relaxed text-ink-2">{t("resources.empty_editor")}</p>}
      {form.map((runner, index) => <RunnerEditor key={runner.key} draft={runner} runner={index} problems={problems}
        onChange={(next) => replaceForm(form.map((item, i) => i === index ? next : item))}
        onRemove={() => replaceForm(form.filter((_, i) => i !== index))} />)}
      <Button icon="plus" onClick={() => replaceForm([...form, { key: nextDraftKey(), source: {}, mirrorSource: {}, id: "", capacity: "1", machine: "", target: "" }])}>{t("resources.add_runner")}</Button>
    </fieldset>
    <DisclosureSection className="rounded-control bg-inset px-3 py-1" testId="resources-advanced" bodyClassName="space-y-2 pb-3"
      headerClassName="flex min-h-11 w-full min-w-0 items-center gap-2 text-label font-medium text-ink" header={t("resources.advanced_json")}>
        <label htmlFor="resources-raw-json" className="text-submeta text-ink-3">{t("resources.raw_json_help")}</label>
        <textarea id="resources-raw-json" data-testid="resources-raw-json" className="min-h-44 w-full rounded-control border border-line bg-field p-3 font-mono text-meta text-ink" rows={12}
          value={draft} onChange={(event) => changeRaw(event.target.value)} readOnly={Boolean(syncError)} aria-invalid={Boolean(rawError)} aria-describedby={rawError ? "resources-raw-error" : syncError ? "resources-sync-error" : undefined} spellCheck={false} />
        {syncError && <p id="resources-sync-error" role="alert" className="text-submeta text-red">{syncError}</p>}
    </DisclosureSection>
    {rawError && <p id="resources-raw-error" role="alert" className="break-words text-label text-red">{rawError}</p>}
    <div className="flex flex-wrap gap-2"><Button tone="primary" busy={saving} disabled={invalid} onClick={() => { if (!invalid) void onSave(definitionsFromDrafts(form)); }}>{t("resources.save")}</Button><Button onClick={onCancel}>{t("resources.cancel")}</Button></div>
  </div>;
}

export function ResourcesPanel() {
  const [resources, setResources] = useState<ResourceStatus[] | null>(null);
  const [error, setError] = useState("");
  const [now, setNow] = useState(Date.now());
  const [editing, setEditing] = useState(false);
  const [editorDefinitions, setEditorDefinitions] = useState<ResourceDefinition[]>([]);
  const [editorGeneration, setEditorGeneration] = useState(0);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    let dead = false;
    let generation = 0;
    const load = async () => {
      const request = ++generation;
      if (!dead) setNow(Date.now());
      try {
        const result = await api<{ resources: ResourceStatus[] }>("/resources");
        if (!dead && request === generation) { setResources(result.resources); setError(""); setNow(Date.now()); }
      } catch (e) { if (!dead && request === generation) setError(errorText(e)); }
    };
    const choice = onManagerChoice(() => { setResources(null); setEditing(false); setEditorDefinitions([]); void load(); });
    const stop = visiblePoll(() => void load(), 15_000, documentPage);
    const off = onHubEvent("resources", (event) => {
      if (fromShownManager(event) && Array.isArray(event.resources)) { ++generation; setError(""); setResources(event.resources as ResourceStatus[]); setNow(Date.now()); }
    });
    return () => { dead = true; stop(); off(); choice(); };
  }, []);
  const configure = () => {
    setEditorDefinitions((resources ?? []).map(({ mirror_state: _mirrorState, leases: _leases, ...definition }) => definition));
    setEditorGeneration((generation) => generation + 1);
    setEditing(true);
  };
  const save = async (definitions: ResourceDefinition[]) => {
    setSaving(true);
    try {
      await api("/resources", { method: "PUT", headers: { "Content-Type": "application/json" }, body: stringifyJSON({ resources: definitions }) });
      const result = await api<{ resources: ResourceStatus[] }>("/resources");
      setResources(result.resources); setEditing(false); setError("");
    } catch (e) { setError(errorText(e)); }
    finally { setSaving(false); }
  };
  return <section className="space-y-4" aria-label={t("resources.title")}>
    <div className="flex flex-wrap items-center gap-3">
      <h2 className="font-semibold text-ink">{t("resources.title")}</h2>
      <Button onClick={configure}>{t("resources.configure")}</Button>
    </div>
    {error && <p role="alert" className="text-red">{error}</p>}
    {resources === null && !error && <Loading />}
    {resources?.length === 0 && <div className="space-y-1 text-ink-2"><p>{t("resources.empty")}</p><p className="text-submeta text-ink-3">{t("resources.empty_help")}</p></div>}
    {editing && <RegistryEditor key={editorGeneration} initial={editorDefinitions} saving={saving} onSave={save} onCancel={() => setEditing(false)} />}
    {resources?.map((resource) => <ResourceCard key={resource.id} resource={resource} now={now} />)}
  </section>;
}

export function ResourceCard({ resource, now }: { resource: ResourceStatus; now: number }) {
  const mirror = resource.mirror_state;
  const age = ageSeconds(mirror.observed_at, now);
  const stale = mirror.unknown || age === null || age > 30;
  const queue = mirror.queue;
  const jobs = [...(queue?.running ?? []), ...(queue?.waiting ?? [])];
  return <article className="space-y-3 rounded-control border border-line bg-surface p-4">
    <h3 className="font-semibold text-ink">{resource.id}</h3>
    <p className="text-ink-2">{t("resources.capacity", { used: queue?.running.length ?? t("resources.unknown"), capacity: queue?.slots ?? resource.capacity })}</p>
    <p role={stale ? "status" : undefined} className={stale ? "text-attention" : "text-ink-2"}>
      {age === null ? t("resources.never") : t(stale ? "resources.stale" : "resources.fresh", { seconds: age })}
    </p>
    {jobs.length > 0 && <div className="overflow-x-auto"><table className="w-full text-left">
      <caption className="sr-only">{t("resources.queue")}</caption>
      <thead className="text-ink-2"><tr>{["ticket", "project", "commit", "groups", "waiting", "start"].map((key) => <th key={key} className="p-2 font-medium">{t(`resources.${key}`)}</th>)}</tr></thead>
      <tbody>{jobs.map((job, index) => <tr key={job.ticket || job.run || `${job.slot ?? "q"}-${job.position ?? index}`} className="border-t border-line">
        <td className="p-2">{job.ticket || job.run || t("resources.unknown")}{job.duplicate_of && <span className="block text-attention">{t("resources.duplicate", { ticket: job.duplicate_of })}</span>}</td>
        <td className="p-2">{job.project}</td><td className="p-2 font-mono">{job.commit || t("resources.unknown")}</td>
        <td className="p-2">{job.groups.join(", ")}</td>
        <td className="p-2">{jobAgeSeconds(job, now) === null ? t("resources.unknown") : t("resources.seconds", { seconds: jobAgeSeconds(job, now)! })}</td>
        <td className="p-2">{job.position ? t("resources.position", { position: job.position }) : t("resources.running")}</td>
      </tr>)}</tbody>
    </table></div>}
    {!queue && <p className="text-ink-2">{t("resources.unknown")}</p>}
    {resource.leases.filter((lease) => lease.state === "queued" || lease.state === "granted").map((lease) => <p key={lease.id} className="text-ink-2">
      {lease.holder.label || lease.holder.machine} · {t(`resources.${lease.state}`)}
      {!!lease.joiners?.length && <> · {t("resources.joined", { count: lease.joiners.length })}</>}
    </p>)}
    {mirror.raw && <Disclosure kind="raw"><ErrorDetailsText text={mirror.raw} /></Disclosure>}
  </article>;
}
