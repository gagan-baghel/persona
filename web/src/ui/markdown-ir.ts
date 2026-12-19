// The lightweight, structured-clone-safe tree the Markdown worker sends back and markdown-cache.ts keeps: only what
// the main-thread renderer reads (tags, properties, text and children). Positions, data and comments are dropped, so
// a compiled tree is plain data the main thread renders without parsing anything.

export type RenderProperty = string | number | boolean | Array<string | number> | null | undefined;

export type RenderText = { type: "text" | "raw"; value: string };
export type RenderElement = {
  type: "element";
  tagName: string;
  properties: Record<string, RenderProperty>;
  children: RenderNode[];
};
export type RenderRoot = { type: "root"; children: RenderNode[] };
export type RenderNode = RenderRoot | RenderElement | RenderText;

/** The little of hast the compacting walk reads: a parsed tree (with position and data fields). */
type HastLike = {
  type: string;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: HastLike[];
};

function cleanProperties(properties: Record<string, unknown> | undefined): Record<string, RenderProperty> {
  const out: Record<string, RenderProperty> = {};
  if (!properties) return out;
  for (const [key, value] of Object.entries(properties)) {
    if (value === undefined) continue;
    if (typeof value === "string" || typeof value === "number" || typeof value === "boolean" || value === null) out[key] = value;
    else if (Array.isArray(value)) out[key] = value.map((item) => (typeof item === "number" ? item : String(item)));
  }
  return out;
}

/** A HAST (or render) tree reduced to the serializable render IR. Comments, doctypes and positions are dropped; a raw
 *  node stays raw and the renderer shows its text, as react-markdown does. */
export function compactHast(tree: HastLike): RenderRoot {
  const walk = (node: HastLike): RenderNode | null => {
    if (node.type === "root") {
      return { type: "root", children: (node.children ?? []).map(walk).filter((child): child is RenderNode => child !== null) };
    }
    if (node.type === "element" && node.tagName) {
      return {
        type: "element",
        tagName: node.tagName,
        properties: cleanProperties(node.properties),
        children: (node.children ?? []).map(walk).filter((child): child is RenderNode => child !== null),
      };
    }
    if (node.type === "text" || node.type === "raw") return { type: node.type, value: node.value ?? "" };
    return null;
  };
  return (walk(tree) as RenderRoot | null) ?? { type: "root", children: [] };
}
