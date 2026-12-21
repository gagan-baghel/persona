import { Component, useMemo, useState, type RefObject } from "react";
import { fieldValues, type UIItem, type UIView } from "../../lib/extension-ui";
import { wideView } from "../../lib/code-view";
import type { ControlBarComponent } from "../../lib/extension-wire";
import { applySetAction, isForbiddenProtoKey, resolveItemBindings, validateDataModel, type DataModelMap } from "../../lib/view-expr";

/** True when a view is a single-column/multi-column form stack that benefits from a restrained reading width. */
export function isFormStackView(view: UIView | null | undefined): boolean {
  if (!view || view.layout === "split" || view.layout === "columns" || wideView(view)) return false;
  return view.sections.some((s) => s.items.some((it) => it.type === "field"));
}

/** Resolves any `$expr` bindings on display items against `model` outside the idle-tier renderer chunk. */
export function resolveViewBindings(view: UIView, model?: DataModelMap): UIView {
  if (!model) return view;
  return {
    ...view,
    sections: view.sections.map((section) => ({
      ...section,
      items: section.items.map((item) => resolveItemBindings(item as unknown as Record<string, unknown>, model) as unknown as UIItem),
    })),
  };
}

function validBindKey(bind: unknown): bind is string {
  return typeof bind === "string" && bind.length >= 1 && Array.from(bind).length <= 64 && !isForbiddenProtoKey(bind);
}

/** Converts a field's string draft value into the corresponding local DataModel scalar/array value. */
export function boundFieldModelValue(item: Pick<UIItem, "type" | "kind" | "bind">, raw: string, snapshotValue?: unknown): unknown {
  if (item.type !== "field" || item.kind === "secret") return undefined;
  switch (item.kind) {
    case "toggle":
      return typeof snapshotValue === "string" ? (raw === "true" ? "true" : "false") : raw === "true";
    case "number": {
      if (typeof snapshotValue === "string") return raw;
      const trimmed = raw.trim();
      if (!trimmed) return null;
      const num = Number(trimmed);
      return Number.isFinite(num) ? num : raw;
    }
    case "multichoice": {
      if (typeof snapshotValue === "string") return raw;
      try {
        const parsed: unknown = JSON.parse(raw || "[]");
        if (Array.isArray(parsed) && parsed.every((v) => typeof v === "string")) return parsed;
      } catch {
        // Keep raw string when not valid JSON.
      }
      return raw;
    }
    default:
      return raw;
  }
}

/** Collects all non-secret bound fields in a view. */
export function boundFieldsOf(view: UIView | null | undefined): UIItem[] {
  if (!view) return [];
  const out: UIItem[] = [];
  for (const section of view.sections) {
    for (const item of section.items) {
      if (item.type === "field" && item.kind !== "secret" && item.name && validBindKey(item.bind)) {
        out.push(item);
      }
    }
  }
  return out;
}

/**
 * Computes the base local model from the server snapshot + bound fields' initial/draft values:
 * 1. Starts from `view.model` (server snapshot).
 * 2. Seeds missing `field.bind` keys from initial field values (`fieldValues(view)`).
 * 3. Overlays any unsubmitted form draft edits (`fieldEdits[field.name]`) for bound non-secret fields.
 */
export function mergeBoundModel(view: UIView | null | undefined, fieldEdits?: Record<string, string>): DataModelMap | undefined {
  if (!view) return undefined;
  const bound = boundFieldsOf(view);
  if (!view.model && bound.length === 0) return undefined;
  const base: DataModelMap = view.model ? { ...view.model } : {};
  const defaults = bound.length > 0 ? fieldValues(view) : undefined;
  for (const field of bound) {
    const bindKey = field.bind!;
    const name = field.name!;
    const snapshotValue = view.model && Object.hasOwn(view.model, bindKey) ? view.model[bindKey] : undefined;
    if (fieldEdits && Object.hasOwn(fieldEdits, name)) {
      base[bindKey] = boundFieldModelValue(field, fieldEdits[name], snapshotValue);
    } else if (!Object.hasOwn(base, bindKey)) {
      base[bindKey] = boundFieldModelValue(field, defaults?.[name] ?? "", snapshotValue);
    }
  }
  return base;
}

function compatibleOverrides(view: UIView, edits: DataModelMap, baseModel: DataModelMap) {
  const kept = Object.fromEntries(Object.entries(edits).filter(([key, value]) =>
    Object.hasOwn(baseModel, key) && (baseModel[key] === null || value === null || typeof baseModel[key] === typeof value) && Array.isArray(baseModel[key]) === Array.isArray(value)));
  for (const section of view.sections) for (const item of section.items) {
    if (item.type !== "control_bar") continue;
    const { bind, options, min, max } = item as ControlBarComponent;
    const value = kept[bind];
    if (Array.isArray(options) && !options.some((option) => option.value === value)
      || typeof value === "number" && (min !== undefined && value < min || max !== undefined && value > max)) delete kept[bind];
  }
  return kept;
}

export function useExtensionModel(view: UIView | null, fieldEdits?: Record<string, string>) {
  const [local, setLocal] = useState<{ view: UIView; edits: DataModelMap }>();
  const base = useMemo(() => mergeBoundModel(view, fieldEdits), [view, fieldEdits]);
  let edits = local?.edits;
  if (local && local.view !== view) {
    edits = view && base ? compatibleOverrides(view, local.edits, base) : undefined;
    setLocal(view && edits && Object.keys(edits).length > 0 ? { view, edits } : undefined);
  }
  const model = useMemo(() => {
    if (!view) return undefined;
    if (!base && !edits) return undefined;
    return edits ? { ...(base ?? {}), ...edits } : base;
  }, [view, base, edits]);

  const apply = (changes: DataModelMap) => {
    if (!view) return false;
    const current = model ?? {};
    const next = applySetAction(current, changes);
    if (!next.ok) return false;
    const changed = Object.fromEntries(Object.keys(changes).map((key) => [key, next.model[key]]));
    setLocal((previous) => ({ view, edits: { ...previous?.edits, ...changed } }));
    return true;
  };
  const change = (key: string, value: string | number | boolean) => {
    if (!view || !validBindKey(key)) return;
    if (model && Object.hasOwn(model, key)) {
      apply({ [key]: value });
      return;
    }
    const candidate: DataModelMap = { ...(model ?? {}), [key]: value };
    if (!validateDataModel(candidate).ok) return;
    setLocal((previous) => ({ view, edits: { ...previous?.edits, [key]: value } }));
  };
  const clearKey = (key: string) => {
    setLocal((previous) => {
      if (!previous || !Object.hasOwn(previous.edits, key)) return previous;
      const next = { ...previous.edits };
      delete next[key];
      return Object.keys(next).length > 0 ? { ...previous, edits: next } : undefined;
    });
  };
  return { model, change, apply, clearKey };
}

export const composerKey = (item: UIItem) => JSON.stringify(["composer", item.key, item.name]);

export function refreshedEdits(before: UIView | null, view: UIView, old: Record<string, string>) {
  const values: Record<string, string> = {};
  if (!before) return values;
  const fields = new Map(before.sections.flatMap((section) => section.items).filter((item) => item.name).map((item) => [item.name, item]));
  for (const section of view.sections) for (const item of section.items) {
    if (item.type === "composer") {
      const key = composerKey(item);
      if (Object.hasOwn(old, key)) values[key] = old[key];
    } else if ((item.type === "field" || item.type === "segmented") && item.name && Object.hasOwn(old, item.name)) {
      const prior = fields.get(item.name);
      if (prior?.type === item.type && prior.kind === item.kind && prior.key === item.key) {
        values[item.name] = old[item.name];
      }
    }
  }
  if (view.tabs && before.tabs?.name === view.tabs.name) {
    const tab = old[view.tabs.name] ?? before.tabs.value;
    if (view.tabs.items.some((item) => item.value === tab)) values[view.tabs.name] = tab;
  }
  if (view.filter && before.filter?.name === view.filter.name) {
    const filter = old[view.filter.name] ?? before.filter.value ?? before.filter.choices[0]?.value;
    if (view.filter.choices.some((item) => item.value === filter)) values[view.filter.name] = filter;
  }
  return values;
}

type AnchorProps = { root: RefObject<HTMLElement | null>; view: UIView | null };
type Anchor = { scroller: HTMLElement; key: string; top: number };

export class RefreshAnchor extends Component<AnchorProps, unknown, Anchor | null> {
  getSnapshotBeforeUpdate(previous: AnchorProps): Anchor | null {
    const root = this.props.root.current;
    if (!root || !previous.view || !this.props.view || previous.view === this.props.view) return null;
    let scroller: HTMLElement | null = root;
    while (scroller && !scroller.scrollTop) scroller = scroller.parentElement;
    if (!scroller) return null;
    const bounds = scroller.getBoundingClientRect();
    for (const node of root.querySelectorAll<HTMLElement>("[data-extension-anchor]")) {
      const rect = node.getBoundingClientRect();
      if (rect.bottom > bounds.top && rect.top < bounds.bottom) return { scroller, key: node.dataset.extensionAnchor!, top: rect.top };
    }
    return null;
  }

  componentDidUpdate(_previous: AnchorProps, _state: unknown, anchor: Anchor | null) {
    if (!anchor) return;
    const nodes = this.props.root.current?.querySelectorAll<HTMLElement>("[data-extension-anchor]");
    const node = nodes && [...nodes].find((item) => item.dataset.extensionAnchor === anchor.key);
    if (node) anchor.scroller.scrollTop += node.getBoundingClientRect().top - anchor.top;
  }

  render() { return null; }
}
