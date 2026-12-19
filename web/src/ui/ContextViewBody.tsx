import { Component, useMemo, type ReactNode } from "react";
import { readView, type UIView } from "../lib/extension-ui";
import { isObject } from "../lib/extension-ui-read";
import { INERT, ViewSections } from "../views/extensions/view-sections-lazy";
import { Disclosure } from "./Disclosure";

// Mirror the manager's display-only component boundary. Media and code are projected onto static text, and
// Markdown is shown as text so evidence cannot launch links or embed diagrams with their own interactions.
const DISPLAY_TYPES = new Set([
  "text", "metric", "progress", "row", "chart", "stat_grid", "markdown", "table", "empty", "loading",
  "header", "breadcrumb", "code", "image", "grid", "carousel", "graph", "cell_strip", "matrix_grid", "diagram", "formula",
]);

const ACTIVE_KEYS = new Set([
  "__proto__", "constructor", "prototype", "$expr", "action", "actions", "model", "pages", "push", "pop", "set",
  "button", "buttons", "control", "expand", "load", "comment", "reply", "context", "mark_viewed", "draft", "navigate", "line_url",
]);

const MEDIA_KEYS = new Set(["avatar", "thumbnail", "image", "src"]);

function isDisplayData(value: unknown, depth = 0): boolean {
  if (depth > 32) return false;
  if (value === null || typeof value === "string" || typeof value === "boolean") return true;
  if (typeof value === "number") return Number.isFinite(value);
  if (Array.isArray(value)) return value.every((entry) => isDisplayData(entry, depth + 1));
  return isObject(value) && Object.entries(value).every(([key, entry]) => !ACTIVE_KEYS.has(key.toLowerCase()) && isDisplayData(entry, depth + 1));
}

function displayItem(item: Record<string, unknown>): Record<string, unknown> {
  const { type, text, alt, caption, visible } = item;
  if (type === "image") {
    const description = [alt, caption].filter((entry): entry is string => typeof entry === "string");
    return { type: "text", text: description.join("\n"), visible };
  }
  if (type === "code" || type === "markdown") {
    return { type: "text", text: typeof text === "string" ? text : "", style: type === "code" ? "code" : undefined, visible };
  }
  const display = Object.fromEntries(Object.entries(item).filter(([key]) => !MEDIA_KEYS.has(key)));
  if (type === "carousel") display.type = "grid";
  if (Array.isArray(display.tiles)) {
    display.tiles = display.tiles.filter(isObject).map((tile) => Object.fromEntries(Object.entries(tile).filter(([key]) => !MEDIA_KEYS.has(key))));
  }
  if (type === "table") delete display.sortable;
  if (type === "graph") {
    delete display.key;
    delete display.steps;
    if (Array.isArray(display.nodes)) {
      display.nodes = display.nodes.filter(isObject).map(({ links: _links, ...node }) => node);
    }
  }
  return display;
}

function readContextView(raw: Record<string, unknown>): UIView | undefined {
  if (!Array.isArray(raw.sections) || !isDisplayData(raw)) return undefined;
  const sections = raw.sections.map((section) => {
    if (!isObject(section) || !Array.isArray(section.items)) return undefined;
    const { title, footer, visible, items } = section;
    if (visible === false) return undefined;
    return { title, footer, visible, items: items
      .filter((item): item is Record<string, unknown> => isObject(item) && typeof item.type === "string" && DISPLAY_TYPES.has(item.type) && item.visible !== false)
      .map(displayItem) };
  }).filter(Boolean);
  try {
    const view = readView({ title: raw.title, sections });
    return view.sections.some((section) => section.items.length) ? view : undefined;
  } catch {
    return undefined;
  }
}

type BoundaryProps = { fallback: ReactNode; view: UIView; children: ReactNode };
type BoundaryState = { view: UIView; failed: boolean };

/** Some extension visuals defer validation until rendering. Keep any malformed evidence inside its own boundary. */
class EvidenceBoundary extends Component<BoundaryProps, BoundaryState> {
  state = { view: this.props.view, failed: false };

  static getDerivedStateFromProps(props: BoundaryProps, previous: BoundaryState): BoundaryState | null {
    return props.view !== previous.view ? { view: props.view, failed: false } : null;
  }

  static getDerivedStateFromError(): Partial<BoundaryState> {
    return { failed: true };
  }

  render() {
    return this.state.failed ? this.props.fallback : this.props.children;
  }
}

const rejectAction = () => false;

export function ContextViewBody({ raw, fallback, compact }: { raw: Record<string, unknown>; fallback: ReactNode; compact: boolean }) {
  const view = useMemo(() => readContextView(raw), [raw]);
  if (!view) return fallback;
  const visual = (
    <EvidenceBoundary fallback={compact ? null : fallback} view={view}>
      <div data-context-view-visual className="min-w-0 rounded-control bg-inset shadow-hairline">
        {view.title && <p className="px-4 pt-2 text-meta font-semibold break-words text-ink">{view.title}</p>}
        <ViewSections view={view} {...INERT} canPress={rejectAction} readOnly locked compact={compact} embedded />
      </div>
    </EvidenceBoundary>
  );
  return compact ? <>{fallback}<Disclosure>{visual}</Disclosure></> : visual;
}
