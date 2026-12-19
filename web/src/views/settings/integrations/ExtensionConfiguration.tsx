import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { t } from "../../../i18n";
import { errorText, isAbort } from "../../../lib/api";
import { hubHasExt } from "../../../lib/extension-api";
import {
  asksFirst, choiceLabel, clearExtensionSecret, entryID, entryItems, entryKey, fieldLabel, fieldPath, fieldTitle, isEntryList, isObjectList, listItems,
  machineStatus, nodeProgramStatus, objectListItems, pickerChoices, placeholder, removeHandoffRule, same, secretState,
  setExtensionSecret, setExtensionSecretReference, valueAt,
  type ExtensionField, type ExtensionNodeState, type ExtensionSecret, type HandoffRule, type Json, type JsonObject, type PickerLauncher, type SecretUser,
} from "../../../lib/extensions";
import {
  cascadeAfterLauncherChange, cascadeAfterModelChange, effortFieldState, modelCatalogKey, modelFieldState,
  referencedModelCatalogs, siblingPath, siblingStringValue, type ModelCatalogEntry,
} from "../../../lib/extension-model-fields";
import { loadLaunchers } from "../../../lib/launcher-list";
import { launcherModels, providerModels } from "../../../lib/launcher-models";
import { effortTitle } from "../../../lib/session-actions";
import { composing } from "../../../lib/send-history";
import { useStore } from "../../../lib/store";
import { Button, cx, Dialog, IconButton, toast } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { SEARCHABLE_SELECT_THRESHOLD, SearchableSelect } from "../../../ui/SearchableSelect";
import { TriageRuleField } from "../../../ui/TriageRuleField";
import { Row, SettingsHint, Switch } from "../SettingsParts";
import type { ExtensionMutation, Typed } from "./extensionDrafts";

const inputClass = "h-8 w-full rounded-control bg-field px-2.5 text-tree-row text-ink outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

export interface FieldProps {
  field: ExtensionField;
  path: string[];
  draft: JsonObject;
  typed: Typed;
  errors: Record<string, string>;
  problems: Record<string, string>;
  onEdit: (path: string[], value: Json | undefined) => void;
  onType: (path: string[], text: string, integer: boolean) => void;
  /** Saves one field at once (a machine's switch). */
  onSaveNow: (path: string[], value: Json | undefined) => void;
  /** The extension operates computers: machine rows say how Cua Driver is there. */
  computers: boolean;
  /** The plugin's program on computers: the field that picks them, and how it is on each (their rows say). */
  nodes?: { field: string; states: ExtensionNodeState[] };
  /** The hub's launchers, for a field of format launcher. */
  launchers: FormLaunchers;
  /** Shared cached launcher model catalogs for format model / format effort pickers. */
  modelCatalogs?: FormModelCatalogs;
  /** Sibling fields in the current object/row scope for cross-field launcher -> model -> effort bindings. */
  scopeFields?: ExtensionField[];
  /** Optional atomic multi-field update in the current scope (used inside plain object-list rows). */
  onEditScope?: (updates: Record<string, Json | undefined>) => void;
  /** Live entry-secret views; no values. */
  secrets?: ExtensionSecret[];
  onSecret?: (secret: ExtensionSecret) => void;
}

interface FormLaunchers {
  list: PickerLauncher[] | null;
  loading: boolean;
}

export interface FormModelCatalogs {
  entries: Record<string, ModelCatalogEntry>;
  ensure: (launcher: string, machine?: string) => void;
  scheduleLauncherCascade: (args: {
    scopePath: string[];
    scopeFields: ExtensionField[];
    launcherField: string;
    newLauncher: string;
    machine: string;
    listField?: ExtensionField;
  }) => void;
}

/** One field of the form, by its type; its title above (or beside a switch), its description and error below. */
export function FieldRow(props: FieldProps) {
  const { field: f, path, draft, errors, problems, onEdit } = props;
  const key = fieldPath(path);
  const err = errors[key] ?? problems[key];
  const title = fieldTitle(f);
  const id = `extension-field-${key}`;
  const below = (
    <>
      {f.description && <p className="mt-1 text-submeta leading-snug text-ink-3">{f.description}</p>}
      {err && (
        <p role="alert" className="mt-1 text-submeta text-red">
          {err}
        </p>
      )}
    </>
  );

  if (f.type === "boolean") return <BooleanField field={f} path={path} draft={draft} onEdit={onEdit} title={title} below={below} />;

  return (
    <div className="px-4 py-2.5" data-field={key}>
      <label htmlFor={id} className="mb-1.5 block text-label font-medium text-ink-2">
        {title}
      </label>
      <Control {...props} id={id} invalid={!!err} />
      {below}
    </div>
  );
}

/** A boolean's switch, beside its title; with x-confirm, turning it on asks the field's sentence first (turning off is not asked). */
function BooleanField({ field: f, path, draft, onEdit, title, below }: Pick<FieldProps, "field" | "path" | "draft" | "onEdit"> & { title: string; below: React.ReactNode }) {
  const [asking, setAsking] = useState(false);
  const v = valueAt(draft, path);
  const on = typeof v === "boolean" ? v : f.default === true;
  return (
    <div className="px-4 py-2.5" data-field={path.join(".")}>
      <div className="flex items-center gap-3">
        <span className="min-w-0 flex-1 text-meta text-ink">{title}</span>
        <Switch on={on} onChange={(x) => (asksFirst(f, x) ? setAsking(true) : onEdit(path, x))} label={fieldLabel(f)} />
      </div>
      {below}
      <TurnOnDialog name={asking ? fieldLabel(f) : null} sentence={f.confirm} onCancel={() => setAsking(false)} onConfirm={() => { onEdit(path, true); setAsking(false); }} />
    </div>
  );
}

/** x-confirm's dialog before something named is turned on: the field's sentence, Cancel and Turn On. Closed while name is null. */
function TurnOnDialog({ name, sentence, onCancel, onConfirm }: { name: string | null; sentence?: string; onCancel: () => void; onConfirm: () => void }) {
  return (
    <Dialog
      open={name !== null}
      onClose={onCancel}
      title={name !== null ? t("settings-extensions.turn_on_title", { name }) : undefined}
      footer={
        <>
          <Button tone="quiet" onClick={onCancel}>{t("common.cancel")}</Button>
          <Button tone="primary" onClick={onConfirm}>{t("settings-extensions.turn_on")}</Button>
        </>
      }
    >
      <p className="text-meta leading-relaxed text-ink-2">{sentence}</p>
    </Dialog>
  );
}

function Control(props: FieldProps & { id: string; invalid: boolean }) {
  const { field: f, path, draft, typed, errors, problems, onEdit, onType, onSaveNow, computers, nodes, launchers, modelCatalogs, scopeFields, onEditScope, secrets, onSecret, id, invalid } = props;
  const ring = invalid ? "shadow-[inset_0_0_0_1px_var(--red)]" : "shadow-inset-field";
  const v = valueAt(draft, path);

  if (f.type === "string" && f.name === "triage_rules") return <TriageRuleField id={id} value={typeof v === "string" ? v : ""} placeholder={placeholder(f)} maxLength={f.max_length} invalid={invalid} onChange={(text) => onEdit(path, text || undefined)} />;

  if (isEntryList(f)) {
    return <EntryListControl field={f} path={path} draft={draft} typed={typed} errors={errors} problems={problems} onEdit={onEdit} onType={onType} onSaveNow={onSaveNow} computers={computers} nodes={nodes} launchers={launchers} modelCatalogs={modelCatalogs} secrets={secrets} onSecret={onSecret} id={id} ring={ring} />;
  }
  if (isObjectList(f)) {
    return <ObjectListControl field={f} path={path} draft={draft} typed={typed} errors={errors} problems={problems} onEdit={onEdit} onType={onType} onSaveNow={onSaveNow} computers={computers} nodes={nodes} launchers={launchers} modelCatalogs={modelCatalogs} secrets={secrets} onSecret={onSecret} id={id} ring={ring} />;
  }

  if (f.type === "array" && f.items?.format === "machine") {
    return <MachineSwitches field={f} path={path} draft={draft} onSaveNow={onSaveNow} computers={computers} nodes={nodes?.field === f.name ? nodes.states : undefined} id={id} />;
  }
  if (f.type === "array") return <ListControl field={f} path={path} draft={draft} onEdit={onEdit} id={id} ring={ring} />;
  if (f.type === "string" && f.format === "model" && !f.enum?.length && f.launcher_field) {
    return <ModelFieldControl field={f} path={path} draft={draft} onEdit={onEdit} onEditScope={onEditScope} launchers={launchers} modelCatalogs={modelCatalogs} scopeFields={scopeFields} id={id} ring={ring} />;
  }
  if (f.type === "string" && f.format === "effort" && !f.enum?.length && f.model_field) {
    return <EffortFieldControl field={f} path={path} draft={draft} onEdit={onEdit} modelCatalogs={modelCatalogs} scopeFields={scopeFields} id={id} ring={ring} />;
  }
  if (f.type === "string" && (f.format === "machine" || f.format === "launcher") && !f.enum?.length) {
    return <PickerControl field={f} path={path} draft={draft} onEdit={onEdit} onEditScope={onEditScope} launchers={launchers} modelCatalogs={modelCatalogs} scopeFields={scopeFields} id={id} ring={ring} />;
  }

  if (f.enum?.length) {
    if (f.enum.length > SEARCHABLE_SELECT_THRESHOLD) {
      return (
        <SearchableSelect
          id={id}
          title={fieldLabel(f)}
          value={v}
          options={f.enum.map((c) => ({
            value: c.value,
            label: choiceLabel(c),
            rawValue: c.value === null || c.value === undefined ? "" : typeof c.value === "string" ? c.value : typeof c.value === "object" ? JSON.stringify(c.value) : String(c.value),
          }))}
          placeholder={placeholder(f)}
          invalid={invalid}
          equals={same}
          onChange={(next) => onEdit(path, next)}
          className="max-w-[320px]"
        />
      );
    }
    const at = f.enum.findIndex((c) => v !== undefined && same(c.value, v));
    return (
      <select id={id} value={at < 0 ? "" : String(at)} onChange={(e) => onEdit(path, e.target.value === "" ? undefined : f.enum![Number(e.target.value)].value)} className={cx(inputClass, ring, "max-w-[320px]")}>
        <option value="">{placeholder(f)}</option>
        {f.enum.map((c, i) => (
          <option key={i} value={String(i)}>
            {choiceLabel(c)}
          </option>
        ))}
      </select>
    );
  }

  if (f.type === "integer" || f.type === "number") {
    const key = fieldPath(path);
    const text = typed[key]?.text ?? (typeof v === "number" ? String(v) : "");
    const range = [f.minimum !== undefined ? t("settings-extensions.min", { value: f.minimum }) : "", f.maximum !== undefined ? t("settings-extensions.max", { value: f.maximum }) : ""].filter(Boolean).join(t("settings-extensions.range_separator"));
    return (
      <div className="flex items-center gap-2">
        <input
          id={id}
          value={text}
          inputMode={f.type === "integer" ? "numeric" : "decimal"}
          onChange={(e) => onType(path, e.target.value, f.type === "integer")}
          placeholder={placeholder(f)}
          spellCheck={false}
          autoComplete="off"
          className={cx(inputClass, ring, "max-w-[200px] font-mono")}
        />
        {range && <span className="text-[11px] whitespace-nowrap text-ink-3">{range}</span>}
      </div>
    );
  }

  return (
    <input
      id={id}
      value={typeof v === "string" ? v : ""}
      onChange={(e) => onEdit(path, e.target.value === "" ? undefined : e.target.value)}
      type={f.format === "email" ? "email" : f.format === "uri" ? "url" : "text"}
      placeholder={placeholder(f)}
      maxLength={f.max_length}
      spellCheck={false}
      autoComplete="off"
      autoCapitalize="off"
      className={cx(inputClass, ring, f.format && "font-mono")}
    />
  );
}

export function hasLauncherField(fields?: ExtensionField[]): boolean {
  return !!fields?.some((f) => f.format === "launcher" || f.format === "model" || hasLauncherField(f.fields) || hasLauncherField(f.items?.fields));
}

export function hasModelField(fields?: ExtensionField[]): boolean {
  return !!fields?.some((f) => f.format === "model" || f.format === "effort" || hasModelField(f.fields) || hasModelField(f.items?.fields));
}

/** The hub's launchers for the form's launcher pickers, read once while the page is open (GET /launchers asks every
 *  machine): null while they load, or when they could not be read. */
export function useFormLaunchers(on: boolean, page: string | undefined): FormLaunchers {
  const [state, setState] = useState<FormLaunchers>({ list: null, loading: false });
  useEffect(() => {
    if (!on) return;
    let live = true;
    setState({ list: null, loading: true });
    loadLaunchers<PickerLauncher>().then(
      (r) => live && setState({ list: r.launchers, loading: false }),
      () => live && setState({ list: null, loading: false }),
    );
    return () => {
      live = false;
    };
  }, [on, page]);
  return state;
}

type PendingLauncherCascade = {
  scopePath: string[];
  scopeFields: ExtensionField[];
  launcherField: string;
  newLauncher: string;
  machine: string;
  listField?: ExtensionField;
};

/** Shared cached catalog loader for extension fields with format "model" and "effort". Deduplicates fetches per
 *  (launcher, machine) across object-list rows and applies deferred cascading clears when a user switches launcher. */
export function useFormModelCatalogs(
  fields: ExtensionField[] | undefined,
  draft: JsonObject,
  onEdit: (path: string[], value: Json | undefined) => void,
  manager?: string,
): FormModelCatalogs {
  const [entries, setEntries] = useState<Record<string, ModelCatalogEntry>>({});
  const entriesRef = useRef(entries);
  entriesRef.current = entries;
  const inflightRef = useRef<Set<string>>(new Set());
  const pendingRef = useRef<Map<string, PendingLauncherCascade>>(new Map());
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const editRef = useRef(onEdit);
  editRef.current = onEdit;
  const fieldsRef = useRef(fields);
  fieldsRef.current = fields;
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // Reset cache when switching to a different manager.
  useEffect(() => {
    inflightRef.current.clear();
    pendingRef.current.clear();
    setEntries({});
  }, [manager]);

  const ensure = useCallback((launcher: string, machine?: string) => {
    const l = launcher.trim();
    const m = machine?.trim() ?? "";
    if (!l) return;
    const key = modelCatalogKey(l, m);
    if (inflightRef.current.has(key) || (key in entriesRef.current && !entriesRef.current[key].error)) return;
    inflightRef.current.add(key);
    setEntries((prev) => ({ ...prev, [key]: { catalog: prev[key]?.catalog ?? null, loading: true } }));
    const req = m
      ? launcherModels(m, l, { manager })
      : providerModels(`launcher.${l}`, { manager });
    req.then(
      (catalog) => {
        inflightRef.current.delete(key);
        if (!mountedRef.current) return;
        setEntries((prev) => ({ ...prev, [key]: { catalog, loading: false } }));
      },
      (err) => {
        inflightRef.current.delete(key);
        if (!mountedRef.current || isAbort(err)) return;
        setEntries((prev) => ({ ...prev, [key]: { catalog: null, loading: false, error: errorText(err) } }));
      },
    );
  }, [manager]);

  const refs = useMemo(() => referencedModelCatalogs(fields, draft), [fields, draft]);
  const refSignature = refs.map((r) => r.key).join("\n");
  useEffect(() => {
    for (const r of refs) ensure(r.launcher, r.machine);
  }, [refSignature, ensure]);

  const scheduleLauncherCascade = useCallback((args: PendingLauncherCascade) => {
    const scopeKey = args.scopePath.join(".");
    pendingRef.current.set(scopeKey, args);
    ensure(args.newLauncher, args.machine);
  }, [ensure]);

  // Apply deferred clears once a newly chosen launcher's catalog finishes loading (never touches untouched saved rows).
  useEffect(() => {
    if (!pendingRef.current.size) return;
    for (const [scopeKey, pending] of [...pendingRef.current.entries()]) {
      const catKey = modelCatalogKey(pending.newLauncher, pending.machine);
      const entry = entries[catKey];
      if (!entry || entry.loading) continue;
      pendingRef.current.delete(scopeKey);
      if (!entry.catalog) continue;

      const curDraft = draftRef.current;
      const scopeVal = pending.scopePath.length ? valueAt(curDraft, pending.scopePath) : curDraft;
      const row = scopeVal && typeof scopeVal === "object" && !Array.isArray(scopeVal) ? scopeVal : {};
      const rawLauncher = row[pending.launcherField];
      const curLauncher = typeof rawLauncher === "string" ? rawLauncher.trim() : "";
      if (curLauncher !== pending.newLauncher) continue;

      const clears = cascadeAfterLauncherChange(pending.scopeFields, row, pending.launcherField, pending.newLauncher, entry.catalog);
      const keys = Object.keys(clears);
      if (!keys.length) continue;

      if (pending.listField && pending.scopePath.length >= 2) {
        const listPath = pending.scopePath.slice(0, -1);
        const index = Number(pending.scopePath[pending.scopePath.length - 1]);
        const list = objectListItems(curDraft, listPath, pending.listField);
        if (Number.isInteger(index) && index >= 0 && index < list.length) {
          const nextList = list.map((item, i) => {
            if (i !== index) return item;
            const copy = { ...item };
            for (const k of keys) delete copy[k];
            return copy;
          });
          editRef.current(listPath, nextList);
        }
      } else {
        for (const k of keys) {
          editRef.current([...pending.scopePath, k], undefined);
        }
      }
    }
  }, [entries]);

  return useMemo(() => ({ entries, ensure, scheduleLauncherCascade }), [entries, ensure, scheduleLauncherCascade]);
}

function applyScopeUpdates(
  path: string[],
  updates: Record<string, Json | undefined>,
  onEdit: (path: string[], value: Json | undefined) => void,
  onEditScope?: (updates: Record<string, Json | undefined>) => void,
) {
  if (onEditScope) {
    onEditScope(updates);
    return;
  }
  for (const [key, value] of Object.entries(updates)) {
    onEdit(siblingPath(path, key), value);
  }
}

/** One of the hub's machines (format machine, of the systems x-os names) or launchers (format launcher) by name, "Not set"
 *  first; a value naming none of them still shows. Launchers that are not in yet, or could not be read, are typed. */
function PickerControl({ field: f, path, draft, onEdit, onEditScope, launchers, modelCatalogs, scopeFields, id, ring }: Pick<FieldProps, "field" | "path" | "draft" | "onEdit" | "onEditScope" | "launchers" | "modelCatalogs" | "scopeFields"> & { id: string; ring: string }) {
  const machines = useStore((s) => s.machines);
  const v = valueAt(draft, path);
  const choices = pickerChoices(f, v, machines, launchers.list);

  const handleChange = (nextVal: string) => {
    const cleaned = nextVal || undefined;
    if (f.format === "launcher" && scopeFields?.some((s) => s.format === "model" && s.launcher_field === f.name)) {
      const parentPath = path.slice(0, -1);
      const rawScope = parentPath.length ? valueAt(draft, parentPath) : draft;
      const rowValues: JsonObject = rawScope && typeof rawScope === "object" && !Array.isArray(rawScope) ? rawScope : {};
      const depModelField = scopeFields.find((s) => s.format === "model" && s.launcher_field === f.name);
      const machine = siblingStringValue(draft, path, depModelField?.machine_field, scopeFields);
      const entry = nextVal ? modelCatalogs?.entries[modelCatalogKey(nextVal, machine)] : undefined;
      const updates: Record<string, Json | undefined> = { [f.name]: cleaned };
      if (!nextVal || entry?.catalog) {
        Object.assign(updates, cascadeAfterLauncherChange(scopeFields, rowValues, f.name, nextVal, entry?.catalog));
      } else if (nextVal && modelCatalogs) {
        modelCatalogs.scheduleLauncherCascade({
          scopePath: parentPath,
          scopeFields,
          launcherField: f.name,
          newLauncher: nextVal,
          machine,
        });
      }
      applyScopeUpdates(path, updates, onEdit, onEditScope);
      return;
    }
    if (f.format === "machine" && scopeFields?.some((s) => s.format === "model" && s.machine_field === f.name)) {
      const depModelField = scopeFields.find((s) => s.format === "model" && s.machine_field === f.name);
      const launcher = siblingStringValue(draft, path, depModelField?.launcher_field, scopeFields);
      if (launcher) modelCatalogs?.ensure(launcher, nextVal);
    }
    onEdit(path, cleaned);
  };

  if (!choices) {
    return (
      <div className="flex items-center gap-2">
        <input
          id={id}
          value={typeof v === "string" ? v : ""}
          onChange={(e) => handleChange(e.target.value)}
          placeholder={placeholder(f)}
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="off"
          className={cx(inputClass, ring, "max-w-[320px] font-mono")}
        />
        {launchers.loading && <span className="text-submeta whitespace-nowrap text-ink-3">{t("lib-extensions.launchers_loading")}</span>}
      </div>
    );
  }
  const missingChoice = typeof v === "string" && v ? choices.find((c) => c.value === v && c.missing) : undefined;
  return (
    <div>
      <select id={id} value={typeof v === "string" ? v : ""} onChange={(e) => handleChange(e.target.value)} className={cx(inputClass, ring, "max-w-[320px]")}>
        <option value="">{placeholder(f)}</option>
        {choices.map((c) => (
          <option key={c.value} value={c.value}>
            {c.label}
          </option>
        ))}
      </select>
      {missingChoice && f.format === "launcher" && (
        <p role="status" data-warning className="mt-1 text-submeta text-orange">
          {t("settings-extensions.model_launcher_missing_warning", { launcher: missingChoice.value })}
        </p>
      )}
    </div>
  );
}

const CUSTOM_MODEL_SENTINEL = "__custom__";

/** Model picker (format "model"): bound to sibling launcher_field (and optional machine_field).
 *  Fixed channels restrict selection to listed models; passthrough channels offer suggestions plus custom ID entry.
 *  Saved values not in the catalog are preserved and surfaced with a warning rather than silently dropped. */
function ModelFieldControl({
  field: f, path, draft, onEdit, onEditScope, launchers, modelCatalogs, scopeFields, id, ring,
}: Pick<FieldProps, "field" | "path" | "draft" | "onEdit" | "onEditScope" | "launchers" | "modelCatalogs" | "scopeFields"> & { id: string; ring: string }) {
  const raw = valueAt(draft, path);
  const current = typeof raw === "string" ? raw : "";
  const launcher = siblingStringValue(draft, path, f.launcher_field, scopeFields);
  const machine = siblingStringValue(draft, path, f.machine_field, scopeFields);
  const key = launcher ? modelCatalogKey(launcher, machine) : "";
  const entry = key ? modelCatalogs?.entries[key] : undefined;

  useEffect(() => {
    if (launcher) modelCatalogs?.ensure(launcher, machine);
  }, [launcher, machine, modelCatalogs]);

  const { policy, choices, matched, warning } = modelFieldState({
    launcher,
    model: current,
    launchers: launchers.list,
    entry,
  });

  const [customOpen, setCustomOpen] = useState(false);
  useEffect(() => {
    if (matched || policy === "fixed") setCustomOpen(false);
  }, [matched, policy]);
  useEffect(() => {
    setCustomOpen(false);
  }, [launcher]);

  const updateModel = (nextModel: string) => {
    const cleaned = nextModel || undefined;
    if (scopeFields?.some((s) => s.format === "effort" && s.model_field === f.name)) {
      const parentPath = path.slice(0, -1);
      const rawScope = parentPath.length ? valueAt(draft, parentPath) : draft;
      const rowValues: JsonObject = rawScope && typeof rawScope === "object" && !Array.isArray(rawScope) ? rawScope : {};
      const clears = cascadeAfterModelChange(scopeFields, rowValues, f.name, launcher, nextModel, entry?.catalog);
      applyScopeUpdates(path, { [f.name]: cleaned, ...clears }, onEdit, onEditScope);
      return;
    }
    onEdit(path, cleaned);
  };

  if (!launcher) {
    return (
      <div>
        {current ? (
          <input
            id={id}
            value={current}
            onChange={(e) => updateModel(e.target.value)}
            placeholder={t("settings-extensions.model_use_launcher_default")}
            spellCheck={false}
            autoComplete="off"
            autoCapitalize="off"
            className={cx(inputClass, ring, "max-w-[320px] font-mono")}
          />
        ) : (
          <select id={id} value="" disabled className={cx(inputClass, ring, "max-w-[320px]")}>
            <option value="">{t("settings-extensions.model_pick_launcher_first")}</option>
          </select>
        )}
        {warning && <p role="status" data-warning className="mt-1 text-submeta text-orange">{warning}</p>}
      </div>
    );
  }

  const showCustomInput = policy === "passthrough" && (customOpen || (Boolean(current) && !matched) || (!choices.length && !entry?.loading));
  const selectValue = matched ? matched.id : current ? (policy === "passthrough" ? CUSTOM_MODEL_SENTINEL : current) : customOpen ? CUSTOM_MODEL_SENTINEL : "";

  return (
    <div className="flex flex-col gap-1.5">
      {(choices.length > 0 || policy === "fixed") && (
        <select
          id={id}
          value={selectValue}
          onChange={(e) => {
            const next = e.target.value;
            if (next === CUSTOM_MODEL_SENTINEL) {
              setCustomOpen(true);
              return;
            }
            setCustomOpen(false);
            updateModel(next);
          }}
          className={cx(inputClass, ring, "max-w-[320px]")}
        >
          <option value="">{t("settings-extensions.model_use_launcher_default")}</option>
          {policy === "fixed" && current && !matched && (
            <option value={current}>{t("settings-extensions.model_unavailable_option", { model: current })}</option>
          )}
          {choices.map((c) => (
            <option key={c.id} value={c.id}>{c.label}</option>
          ))}
          {policy === "passthrough" && (
            <option value={CUSTOM_MODEL_SENTINEL}>{t("settings-extensions.model_custom_option")}</option>
          )}
        </select>
      )}
      {showCustomInput && (
        <input
          id={choices.length > 0 ? undefined : id}
          aria-label={choices.length > 0 ? t("settings-extensions.model_custom_placeholder") : undefined}
          value={current}
          onChange={(e) => updateModel(e.target.value)}
          placeholder={choices.length > 0 ? t("settings-extensions.model_custom_placeholder") : t("settings-extensions.model_use_launcher_default")}
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="off"
          className={cx(inputClass, ring, "max-w-[320px] font-mono")}
        />
      )}
      {entry?.loading && <span className="text-submeta text-ink-3">{t("settings-extensions.model_loading")}</span>}
      {warning && <p role="status" data-warning className="text-submeta text-orange">{warning}</p>}
    </div>
  );
}

/** Reasoning effort picker (format "effort"): bound to sibling model_field, listing only the levels that model supports. */
function EffortFieldControl({
  field: f, path, draft, onEdit, modelCatalogs, scopeFields, id, ring,
}: Pick<FieldProps, "field" | "path" | "draft" | "onEdit" | "modelCatalogs" | "scopeFields"> & { id: string; ring: string }) {
  const raw = valueAt(draft, path);
  const current = typeof raw === "string" ? raw : "";
  const modelField = scopeFields?.find((s) => s.name === f.model_field);
  const model = siblingStringValue(draft, path, f.model_field, scopeFields);
  const launcher = siblingStringValue(draft, path, modelField?.launcher_field, scopeFields);
  const machine = siblingStringValue(draft, path, modelField?.machine_field, scopeFields);
  const key = launcher ? modelCatalogKey(launcher, machine) : "";
  const entry = key ? modelCatalogs?.entries[key] : undefined;

  useEffect(() => {
    if (launcher) modelCatalogs?.ensure(launcher, machine);
  }, [launcher, machine, modelCatalogs]);

  const { supported, defaultEffort, warning, knownModel } = effortFieldState({
    launcher,
    model,
    effort: current,
    entry,
  });

  const defaultLabel = defaultEffort
    ? `${t("settings-extensions.effort_default")} · ${effortTitle(defaultEffort)}`
    : t("settings-extensions.effort_default");
  const disabled = !launcher || (!supported.length && !current && (knownModel || !entry?.loading));

  return (
    <div>
      <select
        id={id}
        value={current}
        disabled={disabled}
        onChange={(e) => onEdit(path, e.target.value || undefined)}
        className={cx(inputClass, ring, "max-w-[240px]")}
      >
        <option value="">{defaultLabel}</option>
        {current && !supported.includes(current) && (
          <option value={current}>{t("settings-extensions.effort_unsupported_option", { effort: effortTitle(current) })}</option>
        )}
        {supported.map((level) => (
          <option key={level} value={level}>{effortTitle(level)}</option>
        ))}
      </select>
      {!current && knownModel && supported.length === 0 && (
        <p className="mt-1 text-submeta text-ink-3">{t("settings-extensions.effort_model_no_levels")}</p>
      )}
      {warning && <p role="status" data-warning className="mt-1 text-submeta text-orange">{warning}</p>}
    </div>
  );
}

/** A list of texts (each removable, more added), or of choices (each one pressed in or out). */
/** A list of the hub's machines (format machine): a switch per machine of the systems the field names, by name and how
 *  it is, in effect at once; a value naming no machine still shows, to be turned off. */
function MachineSwitches({ field: f, path, draft, onSaveNow, computers, nodes, id }: Pick<FieldProps, "field" | "path" | "draft" | "onSaveNow" | "computers"> & { nodes?: ExtensionNodeState[]; id: string }) {
  const all = useStore((s) => s.machines);
  const items = listItems(draft, path, f);
  const os = f.items?.os ?? [];
  const machines = all.filter((m) => !os.length || os.includes(m.os ?? ""));
  const unknown = items.filter((x) => !all.some((m) => m.id === x));
  // x-confirm: a machine waiting on it before it is turned on (turning one off is not asked).
  const [asking, setAsking] = useState<{ id: string; name: string } | null>(null);
  const save = (mid: string, on: boolean) => {
    const next = items.filter((x) => x !== mid);
    if (on) next.push(mid);
    onSaveNow(path, next.length ? next : undefined);
  };
  const flip = (mid: string, name: string, on: boolean) => (asksFirst(f, on) ? setAsking({ id: mid, name }) : save(mid, on));
  // The field picking where the plugin's program runs: a machine switched on says how the program is there.
  const status = (m: (typeof machines)[number]) =>
    nodes && items.includes(m.id) ? `${m.online ? t("settings-extensions.online") : t("settings-extensions.offline")} · ${nodeProgramStatus(nodes.find((n) => n.machine_id === m.id))}` : machineStatus(m, computers);
  const rows = [...machines.map((m) => ({ id: m.id, name: m.name, status: status(m) })), ...unknown.map((x) => ({ id: x, name: x, status: t("settings-extensions.machine_not_found") }))];
  if (!rows.length) return <p className="text-tree-row text-ink-3">{os.join() === "darwin" ? t("settings-extensions.no_mac") : t("settings-extensions.no_machine")}</p>;
  return (
    <div id={id} role="group" className="flex flex-col divide-y divide-line rounded-control shadow-hairline">
      {rows.map((r) => (
        <div key={r.id} className="flex items-center gap-3 px-3 py-2">
          <div className="min-w-0 flex-1">
            <p className="truncate text-meta text-ink">{r.name}</p>
            <p className="truncate text-submeta text-ink-3">{r.status}</p>
          </div>
          <Switch on={items.includes(r.id)} onChange={(on) => flip(r.id, r.name, on)} label={r.name} />
        </div>
      ))}
      <TurnOnDialog name={asking?.name ?? null} sentence={f.confirm} onCancel={() => setAsking(null)} onConfirm={() => { if (asking) save(asking.id, true); setAsking(null); }} />
    </div>
  );
}

function entryDisplayTitle(list: ExtensionField, entry: JsonObject, index: number): string {
  const fields = list.items?.fields ?? [];
  for (const preferred of [true, false]) {
    for (const field of fields) {
      if (preferred && field.name !== "prefix" && field.name !== "name") continue;
      const value = entry[field.name];
      if (typeof value === "string" && value.trim()) return value.trim();
    }
  }
  return t("settings-extensions.entry_untitled", { count: index + 1 });
}

function objectEntrySummary(entry: JsonObject): string {
  const parts = [entry.target, entry.launcher, entry.model, typeof entry.effort === "string" && entry.effort ? effortTitle(entry.effort) : ""]
    .filter((v): v is string => typeof v === "string" && v.trim() !== "");
  return parts.join(" · ");
}

/** A plain structured list of objects (no x-secret, no host-minted _id). Supports schema defaults, explicit [] to
 *  disable defaults, and atomic row-level edits with launcher -> model -> effort cascading. */
function ObjectListControl(props: FieldProps & { id: string; ring: string }) {
  const { field: f, path, draft, onEdit, id, ring } = props;
  const entries = objectListItems(draft, path, f);
  const itemFields = f.items?.fields ?? [];
  const hasNonEmptyDefault = Array.isArray(f.default) && f.default.length > 0;
  const isClearedToEmpty = hasNonEmptyDefault && Array.isArray(valueAt(draft, path)) && entries.length === 0;
  const max = f.max_items ?? 64;
  const store = (next: JsonObject[]) => onEdit(path, next.length || f.required || hasNonEmptyDefault ? next : undefined);

  const editRowUpdates = (index: number, updates: Record<string, Json | undefined>) => {
    const next = entries.map((item, i) => {
      if (i !== index) return item;
      const copy: JsonObject = { ...item };
      for (const [k, v] of Object.entries(updates)) {
        if (v === undefined) delete copy[k];
        else copy[k] = v;
      }
      return copy;
    });
    store(next);
  };

  // Wrap modelCatalogs so deferred launcher cascades materialize default rows via listField.
  const listCatalogs = useMemo<FormModelCatalogs | undefined>(() => {
    if (!props.modelCatalogs) return undefined;
    return {
      ...props.modelCatalogs,
      scheduleLauncherCascade: (args) => props.modelCatalogs!.scheduleLauncherCascade({ ...args, listField: f }),
    };
  }, [props.modelCatalogs, f]);

  return (
    <div id={id} role="group" aria-label={fieldLabel(f)} data-object-list={f.name} className={cx("flex flex-col gap-2 rounded-control", ring)}>
      {entries.map((entry, index) => {
        const key = entryKey(entry);
        const title = entryDisplayTitle(f, entry, index);
        const summary = objectEntrySummary(entry);
        const rowDraft: JsonObject = Array.isArray(valueAt(draft, path)) ? draft : { ...draft, [f.name]: entries };
        return (
          <section key={key} data-object-entry={index} className="overflow-hidden rounded-control bg-surface shadow-hairline">
            <div className="flex items-center gap-2 border-b border-line px-3 py-2">
              <div className="min-w-0 flex-1">
                <p className="truncate text-meta font-medium text-ink">{title}</p>
                {summary && <p className="mt-0.5 truncate text-submeta text-ink-3">{summary}</p>}
              </div>
              <IconButton
                icon="x"
                label={t("settings-extensions.entry_remove", { entry: title })}
                disabled={!!f.required && entries.length <= (f.min_items ?? 0)}
                onClick={() => store(entries.filter((_, i) => i !== index))}
              />
            </div>
            <div className="divide-y divide-line">
              {itemFields.map((field) => (
                <FieldRow
                  key={field.name}
                  {...props}
                  draft={rowDraft}
                  modelCatalogs={listCatalogs}
                  scopeFields={itemFields}
                  field={field}
                  path={[...path, String(index), field.name]}
                  onEdit={(childPath, nextVal) => editRowUpdates(index, { [childPath[childPath.length - 1]]: nextVal })}
                  onEditScope={(updates) => editRowUpdates(index, updates)}
                />
              ))}
            </div>
          </section>
        );
      })}
      <div className="flex items-center gap-2 px-1 pt-1">
        <Button tone="secondary" icon="plus" disabled={entries.length >= max} onClick={() => store([...entries, {}])}>
          {t("settings-extensions.entry_add")}
        </Button>
        {isClearedToEmpty && (
          <Button tone="quiet" onClick={() => onEdit(path, undefined)}>
            {t("settings-extensions.list_restore_defaults")}
          </Button>
        )}
      </div>
    </div>
  );
}

/** A user-managed list of flat entries. IDs and secrets never become editable text fields. */
function EntryListControl(props: FieldProps & { id: string; ring: string }) {
  const { field: f, path, draft, errors, onEdit, secrets, onSecret, id, ring } = props;
  const entries = entryItems(draft, path);
  const [removing, setRemoving] = useState<{ key: string; title: string } | null>(null);
  const store = (next: JsonObject[]) => onEdit(path, next.length || f.required ? next : undefined);
  const max = f.max_items ?? 32;
  const clearsOnRebind = !!f.items?.fields?.some((field) => field.clears_secret);
  return (
    <div id={id} role="group" aria-label={fieldLabel(f)} data-entry-list={f.name} className={cx("flex flex-col gap-2 rounded-control", ring)}>
      {entries.map((entry, index) => {
        const key = entryKey(entry);
        const savedID = entryID(entry);
        const secret = savedID ? secrets?.find((s) => s.name === savedID && s.list === f.name) : undefined;
        const title = entryDisplayTitle(f, entry, index);
        return (
          <section key={key} data-entry-key={key} className="overflow-hidden rounded-control bg-surface shadow-hairline">
            <div className="flex items-center gap-2 border-b border-line px-3 py-2">
              <div className="min-w-0 flex-1">
                <p className="truncate text-meta font-medium text-ink">{title}</p>
                <p className={cx("mt-0.5 text-submeta", secret && !secret.set && secret.required ? "text-orange" : "text-ink-3")}>
                  {secret ? secretState(secret) : t("settings-extensions.entry_save_before_secret")}
                </p>
              </div>
              <Button tone="quiet" icon="key" disabled={!secret || !onSecret} onClick={() => secret && onSecret?.(secret)}>
                {t("settings-extensions.entry_secret")}
              </Button>
              <IconButton icon="x" label={t("settings-extensions.entry_remove", { entry: title })} disabled={!!f.required && entries.length <= (f.min_items ?? 0)} onClick={() => setRemoving({ key, title })} />
            </div>
            {errors[`${f.name}[${index}]._id`] && <p role="alert" className="px-4 pt-2 text-submeta text-red">{errors[`${f.name}[${index}]._id`]}</p>}
            {(f.items?.fields ?? []).map((field) => (
              <FieldRow key={field.name} {...props} scopeFields={f.items?.fields} field={field} path={[...path, String(index), field.name]} />
            ))}
          </section>
        );
      })}
      <div className="px-1 pt-1">
        <Button tone="secondary" icon="plus" disabled={entries.length >= max} onClick={() => store([...entries, {}])}>
          {t("settings-extensions.entry_add")}
        </Button>
        <p className="mt-2 text-submeta leading-relaxed text-ink-3">
          {t("settings-extensions.entry_editor_hint")}
          {clearsOnRebind ? ` ${t("settings-extensions.entry_rebind_hint")}` : ""}
        </p>
      </div>
      <Dialog
        open={!!removing}
        title={removing ? t("settings-extensions.entry_remove_title", { entry: removing.title }) : undefined}
        onClose={() => setRemoving(null)}
        footer={<><Button tone="quiet" onClick={() => setRemoving(null)}>{t("common.cancel")}</Button><Button tone="danger" onClick={() => {
          if (removing) store(entries.filter((entry) => entryKey(entry) !== removing.key));
          setRemoving(null);
        }}>{t("settings-extensions.entry_remove_confirm")}</Button></>}
      >
        <p className="text-meta leading-relaxed text-ink-2">{t("settings-extensions.entry_remove_body")}</p>
      </Dialog>
    </div>
  );
}

function ListControl({ field: f, path, draft, onEdit, id, ring }: Pick<FieldProps, "field" | "path" | "draft" | "onEdit"> & { id: string; ring: string }) {
  const [adding, setAdding] = useState("");
  const items = listItems(draft, path, f);
  const store = (list: string[]) => onEdit(path, list.length ? list : undefined);
  const choices = f.items?.enum;

  if (choices?.length) {
    return (
      <div id={id} role="group" className="flex flex-wrap gap-1.5">
        {choices.map((c) => {
          const value = typeof c.value === "string" ? c.value : String(c.value);
          const on = items.includes(value);
          return (
            <button
              key={value}
              type="button"
              aria-pressed={on}
              onClick={() => store(on ? items.filter((x) => x !== value) : [...items, value])}
              className={cx(
                "flex h-7 items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 text-label transition-[background-color,box-shadow,color] duration-150",
                on ? "bg-accent-tint font-medium text-accent-ink shadow-[inset_0_0_0_1px_var(--accent)]" : "text-ink-2 shadow-hairline hover:bg-hover",
              )}
            >
              {on && <Icon name="check" size={12} stroke={2.2} />}
              {choiceLabel(c)}
            </button>
          );
        })}
      </div>
    );
  }

  const add = () => {
    const v = adding.trim();
    if (!v) return;
    store([...items, v]);
    setAdding("");
  };
  return (
    <div className="flex flex-col gap-1.5">
      {items.length > 0 && (
        <ul className="flex flex-wrap gap-1.5">
          {items.map((item, i) => (
            <li key={`${i}-${item}`} className="flex h-7 items-center gap-1 rounded-full bg-inset pr-1 pl-2.5 text-label text-ink shadow-hairline">
              <span className="max-w-[240px] truncate">{item}</span>
              <IconButton icon="x" label={t("settings-extensions.remove_item", { item })} size={20} iconSize={11} onClick={() => store(items.filter((_, j) => j !== i))} />
            </li>
          ))}
        </ul>
      )}
      <div className="flex max-w-[360px] items-center gap-1.5">
        <input
          id={id}
          value={adding}
          onChange={(e) => setAdding(e.target.value)}
          onKeyDown={(e) => {
            if (composing(e.nativeEvent)) return;
            if (e.key === "Enter") {
              e.preventDefault();
              add();
            }
          }}
          placeholder={t("settings-extensions.add_placeholder")}
          spellCheck={false}
          autoComplete="off"
          className={cx(inputClass, ring)}
        />
        <Button tone="secondary" icon="plus" onClick={add} disabled={!adding.trim()}>
          {t("settings-extensions.add")}
        </Button>
      </div>
    </div>
  );
}

/** Sets one secret: typed in hidden, saved to the hub, never shown again; one that is set can be cleared. */
export function SecretDialog({ extension, secret, onClose, mutate }: { extension: string; secret: ExtensionSecret; onClose: () => void; mutate: ExtensionMutation }) {
  // a provider's reference in place of the value (docs/extensions/secret-providers.md), where the hub takes one
  const references = useStore((s) => hubHasExt(s.features, "secret_references"));
  const [byRef, setByRef] = useState(!!secret.reference);
  const [value, setValue] = useState(secret.reference?.reference ?? "");
  // shown while typing, to check what was pasted (a token cut short is a common mistake); a saved one is never shown
  const [shown, setShown] = useState(false);
  const [busy, setBusy] = useState<"" | "save" | "clear">("");
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const errorId = useId();
  // The field is disabled while the hub answers; a refused value stays typed in it, with the focus back to change it.
  useEffect(() => {
    if (!busy && error) input.current?.focus();
  }, [busy, error]);
  const run = async (kind: "save" | "clear") => {
    const v = value.trim();
    if (kind === "save" && !v) return;
    setBusy(kind);
    setError("");
    try {
      await mutate("secret", (client) => kind === "clear" ? clearExtensionSecret(extension, secret.name, client)
        : byRef ? setExtensionSecretReference(extension, secret.name, v, client) : setExtensionSecret(extension, secret.name, v, client));
      // A saved value leaves the page.
      setValue("");
      toast(t(kind === "clear" ? "settings-extensions.secret_cleared" : byRef ? "settings-extensions.secret_reference_saved" : "settings-extensions.secret_saved", { title: secret.title }), "ok");
      onClose();
    } catch (e) {
      if (!isAbort(e)) setError(errorText(e));
    } finally {
      setBusy("");
    }
  };
  return (
    <Dialog
      open
      onClose={() => !busy && onClose()}
      width={440}
      title={secret.title}
      footer={
        <>
          {secret.set && (
            <span className="mr-auto">
              {confirm ? (
                <Button tone="danger" busy={busy === "clear"} disabled={!!busy} onClick={() => void run("clear")}>
                  {t("settings-extensions.confirm_clear")}
                </Button>
              ) : (
                <Button tone="quiet" icon="trash" disabled={!!busy} onClick={() => setConfirm(true)} className="text-red enabled:hover:text-red">
                  {t("settings-extensions.clear")}
                </Button>
              )}
            </span>
          )}
          <Button tone="quiet" onClick={onClose} disabled={!!busy}>
            {t("common.cancel")}
          </Button>
          <Button tone="primary" busy={busy === "save"} disabled={!value.trim() || !!busy} onClick={() => void run("save")}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form
        className="flex flex-col gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          void run("save");
        }}
      >
        <div className="flex items-center gap-2 text-label text-ink-3">
          <Icon name="lock" size={13} className="shrink-0" />
          {secretState(secret)}
        </div>
        {references && (
          <div className="flex items-center justify-between gap-2 text-meta text-ink-2">
            <span>{t("settings-extensions.use_reference")}</span>
            <Switch
              label={t("settings-extensions.use_reference")}
              on={byRef}
              disabled={!!busy}
              onChange={(on) => {
                setByRef(on);
                setValue(on ? (secret.reference?.reference ?? "") : "");
                setError("");
              }}
            />
          </div>
        )}
        <div className="flex items-center gap-1.5">
          <input
            ref={input}
            type={byRef || shown ? "text" : "password"}
            value={value}
            onChange={(e) => (setValue(e.target.value), setError(""))}
            autoFocus
            autoComplete={byRef ? "off" : "new-password"}
            spellCheck={false}
            placeholder={byRef ? t("settings-extensions.reference_placeholder") : secret.set ? t("settings-extensions.secret_replace_placeholder") : t("settings-extensions.secret_placeholder")}
            aria-label={secret.title}
            aria-invalid={!!error || undefined}
            aria-describedby={error ? errorId : undefined}
            disabled={!!busy}
            className={cx(inputClass, "h-9 min-w-0 flex-1 font-mono shadow-inset-field")}
          />
          {!byRef && (
            <IconButton
              icon={shown ? "eyeOff" : "eye"}
              label={shown ? t("settings-extensions.secret_hide") : t("settings-extensions.secret_show")}
              onClick={() => setShown((x) => !x)}
              disabled={!!busy}
            />
          )}
        </div>
        {error && (
          <p id={errorId} role="alert" className="rounded-[8px] bg-red-tint px-2.5 py-1.5 text-label break-words text-red select-text">
            {t("settings-extensions.not_saved", { error })}
          </p>
        )}
        <p className="text-submeta leading-relaxed text-ink-3">{byRef ? t("settings-extensions.reference_hint") : secret.description || t("settings-extensions.secret_hint")}</p>
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}

/**
 * A secret provider's page (docs/extensions/secret-providers.md): the settings that hold its references, each the
 * user's standing approval, and the Always rules of hand-offs to Agents, each removable (the next hand-off asks again).
 */
export function SecretProviderGroups({ extension, users, rules, editable, mutate }: {
  extension: string;
  users?: SecretUser[];
  rules?: HandoffRule[];
  editable: boolean;
  mutate: ExtensionMutation;
}) {
  const machines = useStore((s) => s.machines);
  const [removing, setRemoving] = useState<HandoffRule | null>(null);
  const [busy, setBusy] = useState(false);
  const machineName = (id: string) => machines.find((m) => m.id === id)?.name || id;
  const remove = async (rule: HandoffRule) => {
    setBusy(true);
    try {
      await mutate("secret", (client) => removeHandoffRule(extension, rule.id, client));
      toast(t("settings-extensions.rule_removed"), "ok");
      setRemoving(null);
    } catch (e) {
      if (!isAbort(e)) toast(errorText(e), "error");
    } finally {
      setBusy(false);
    }
  };
  const userLabel = (u: SecretUser) =>
    u.kind === "launcher"
      ? u.machine
        ? t("settings-extensions.user_launcher_machine", { name: u.launcher_name || u.launcher || "", machine: machineName(u.machine) })
        : t("settings-extensions.user_launcher", { name: u.launcher_name || u.launcher || "" })
      : `${u.extension_name || u.extension || ""} › ${u.secret_title || u.secret || ""}${u.entry_title ? ` (${u.entry_title})` : ""}`;
  const usersRows = users?.map((u, i) => (
    <Row key={`${u.kind}/${u.extension ?? u.launcher}/${u.secret ?? u.machine ?? ""}/${i}`} label={userLabel(u)} hint={u.entry_title ? `${u.entry_title} · ${u.reference}` : u.reference} wrapHint={!!u.entry_title} />
  ));
  const rulesRows = rules?.map((r) => (
    <Row key={r.id} label={t("settings-extensions.rule_label", { launcher: r.launcher, machine: machineName(r.machine) })} hint={r.reference}>
      {editable && (
        <Button tone="quiet" disabled={busy} onClick={() => setRemoving(r)}>
          {t("settings-extensions.rule_remove")}
        </Button>
      )}
    </Row>
  ));
  const dialog = removing && (
    <Dialog
      open
      title={t("settings-extensions.rule_remove_title")}
      onClose={() => !busy && setRemoving(null)}
      footer={
        <>
          <Button tone="quiet" disabled={busy} onClick={() => setRemoving(null)}>
            {t("common.cancel")}
          </Button>
          <Button tone="danger" busy={busy} onClick={() => void remove(removing)}>
            {t("settings-extensions.rule_remove")}
          </Button>
        </>
      }
    >
      <p className="text-ink-2">{t("settings-extensions.rule_remove_body", { launcher: removing.launcher, machine: machineName(removing.machine) })}</p>
    </Dialog>
  );
  return (
    <div className="divide-y divide-line">
      {!!users?.length && (
        <div data-secret-users className="divide-y divide-line">
          {usersRows}
          <SettingsHint>{t("settings-extensions.users_footer")}</SettingsHint>
        </div>
      )}
      {!!rules?.length && (
        <div data-handoff-rules className="divide-y divide-line">
          {rulesRows}
          <SettingsHint>{t("settings-extensions.rules_footer")}</SettingsHint>
        </div>
      )}
      {dialog}
    </div>
  );
}
