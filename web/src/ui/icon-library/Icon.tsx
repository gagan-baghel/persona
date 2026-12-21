// The web's icon library: Hugeicons' free icons (MIT, huge-mapping.json), converted by build-huge.mjs on the 24-unit
// grid; svg/ holds the few Hugeicons does not have. Canonical names are Lucide-style kebab-case; the web's earlier names
// are aliases (icons.json), so `<Icon name="gear" />` and `<Icon name="settings" />` draw the same.
// nodes.ts holds the icons the first screen draws (first-screen-icons.json); the others are in nodes-rest.ts, which
// loads once the first screen has painted, or as soon as an icon from it is drawn. Until then such an icon is an empty
// frame of its size, so nothing moves when it arrives.
import { createElement, useEffect, useReducer, type CSSProperties } from "react";
import { ICON_ALIASES, ICON_FILLED, ICON_NODES, LATER_ICONS, type CanonicalIconName, type IconNode } from "./nodes";

export type { CanonicalIconName } from "./nodes";
export type IconAlias = keyof typeof ICON_ALIASES;
/** A canonical name or an earlier name for one. */
export type IconName = CanonicalIconName | IconAlias;

const has = (o: object, k: string) => Object.prototype.hasOwnProperty.call(o, k);
const LATER = new Set<string>(LATER_ICONS);

/** The canonical icon a name draws, or undefined. */
export function canonicalIcon(name: string): CanonicalIconName | undefined {
  if (has(ICON_NODES, name) || LATER.has(name)) return name as CanonicalIconName;
  if (has(ICON_ALIASES, name)) return ICON_ALIASES[name as IconAlias];
  return undefined;
}

/** Capability checks must not confuse an empty SVG with a supported native icon. */
export const supportsIcon = (name: string): boolean => canonicalIcon(name) !== undefined;

let later: Record<string, IconNode> | undefined;
let loading: Promise<void> | undefined;
const waiting = new Set<() => void>();
/** nodes-rest.ts, loaded once; resolves when every icon can draw. */
export function loadLaterIcons(): Promise<void> {
  return (loading ??= import("./nodes-rest").then((m) => {
    later = m.ICON_NODES_LATER;
    for (const redraw of waiting) redraw();
    waiting.clear();
  }));
}
// after the first screen has painted (the frame after the first one), not with it
if (typeof window !== "undefined" && typeof requestAnimationFrame === "function") requestAnimationFrame(() => setTimeout(() => void loadLaterIcons(), 0));

/** The drawing of a canonical icon, or undefined while nodes-rest.ts is loading. */
export function iconNodes(icon: CanonicalIconName): IconNode | undefined {
  return has(ICON_NODES, icon) ? ICON_NODES[icon as keyof typeof ICON_NODES] : later?.[icon];
}

/** An icon from nodes-rest.ts: drawn once it has loaded. */
function LaterNodes({ icon }: { icon: CanonicalIconName }) {
  const [, redraw] = useReducer((n: number) => n + 1, 0);
  const nodes = later?.[icon];
  useEffect(() => {
    if (later) return;
    waiting.add(redraw);
    void loadLaterIcons();
    return () => void waiting.delete(redraw);
  }, []);
  return nodes ? <>{nodes.map(([tag, attrs], i) => createElement(tag, { key: i, ...attrs }))}</> : null;
}

/** The stroke the icon is drawn with, in grid units: 2 at every size (Hugeicons' strokeWidth={2}; 1 px at 12 px). */
export function iconStroke(_size: number): number {
  return 2;
}

export function Icon({
  name,
  size = 15,
  filled,
  title,
  className,
  style,
}: {
  name: IconName;
  size?: number;
  /** Kept so callers type-check; ignored: every icon has the library's one stroke. */
  stroke?: number;
  /** Fill the shape in the text color. Only the icons icons.json marks `state` or `always` fill; others ignore it. */
  filled?: boolean;
  /** Says what a lone meaningful icon means (role="img"); without it the icon is decorative and hidden. */
  title?: string;
  className?: string;
  style?: CSSProperties;
}) {
  const icon = canonicalIcon(name);
  const kind = icon ? ICON_FILLED[icon] : undefined;
  const fill = kind === "always" || (kind === "state" && filled === true);
  const a11y = title ? { role: "img", "aria-label": title } : { "aria-hidden": true as const };
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill={fill ? "currentColor" : "none"}
      stroke="currentColor"
      strokeWidth={iconStroke(size)}
      strokeLinecap="round"
      strokeLinejoin="round"
      focusable="false"
      className={className}
      style={style}
      {...a11y}
    >
      {icon && (has(ICON_NODES, icon) ? ICON_NODES[icon as keyof typeof ICON_NODES].map(([tag, attrs], i) => createElement(tag, { key: i, ...attrs })) : later ? later[icon]?.map(([tag, attrs], i) => createElement(tag, { key: i, ...attrs })) : <LaterNodes icon={icon} />)}
    </svg>
  );
}
