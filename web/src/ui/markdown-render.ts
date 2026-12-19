// Lightweight pure rendering of the compiled render IR (ui/markdown-ir.ts) to React elements: the main thread's only
// Markdown work for a finished block. It mirrors what react-markdown 10's post()/hast-util-to-jsx-runtime does with a
// parsed tree (component lookup, node prop, key per tag, URL transform, property/class/style mapping, table
// whitespace), so streaming chunks drawn through react-markdown and finished blocks drawn from the worker/cache have
// the same markup.
import { createElement, Fragment, type ReactElement, type ReactNode } from "react";
import type { Components, UrlTransform } from "react-markdown";
import type { RenderElement, RenderNode, RenderProperty, RenderRoot } from "./markdown-ir";

const own = Object.prototype.hasOwnProperty;

// html-url-attributes: the properties react-markdown passes through urlTransform, and the elements each applies to.
const URL_ATTRIBUTES = new Map<string, readonly string[] | null>([
  ["action", ["form"]],
  ["cite", ["blockquote", "del", "ins", "q"]],
  ["data", ["object"]],
  ["formAction", ["button", "input"]],
  ["href", ["a", "area", "base", "link"]],
  ["icon", ["menuitem"]],
  ["itemId", null],
  ["manifest", ["html"]],
  ["ping", ["a", "area"]],
  ["poster", ["video"]],
  ["src", ["audio", "embed", "iframe", "img", "input", "script", "source", "track", "video"]],
]);

const TABLE_ELEMENTS = new Set(["table", "tbody", "thead", "tfoot", "tr"]);
const WHITESPACE = /^[\t\n\f\r ]+$/;

// HTML attribute names that React expects in camelCase (property-information's html/hastToReact mappings).
const REACT_PROPS: Record<string, string> = {
  class: "className",
  for: "htmlFor",
  tabindex: "tabIndex",
  colspan: "colSpan",
  rowspan: "rowSpan",
  crossorigin: "crossOrigin",
  srcset: "srcSet",
  maxlength: "maxLength",
  minlength: "minLength",
  readonly: "readOnly",
  autocomplete: "autoComplete",
  autofocus: "autoFocus",
  spellcheck: "spellCheck",
  contenteditable: "contentEditable",
  inputmode: "inputMode",
  referrerpolicy: "referrerPolicy",
  "http-equiv": "httpEquiv",
  "accept-charset": "acceptCharset",
  datetime: "dateTime",
  usemap: "useMap",
  ismap: "isMap",
  nomodule: "noModule",
  playsinline: "playsInline",
  srcdoc: "srcDoc",
  allowfullscreen: "allowFullScreen",
  frameborder: "frameBorder",
  marginheight: "marginHeight",
  marginwidth: "marginWidth",
  cellpadding: "cellPadding",
  cellspacing: "cellSpacing",
  itemid: "itemId",
  itemprop: "itemProp",
  itemref: "itemRef",
  itemscope: "itemScope",
  itemtype: "itemType",
};

function reactPropName(property: string): string {
  if (property === "className" || property === "class") return "className";
  if (property === "htmlFor" || property === "for") return "htmlFor";
  if (property === "style" || property === "children") return property;
  if (property.startsWith("data-")) return property;
  if (/^data[A-Z]/.test(property)) {
    return "data" + property.slice(4).replace(/[A-Z]/g, (letter) => "-" + letter.toLowerCase());
  }
  if (property.startsWith("aria-")) return property;
  if (/^aria[A-Z]/.test(property)) return "aria-" + property.slice(4).toLowerCase();
  return REACT_PROPS[property.toLowerCase()] ?? property;
}

function styleObject(value: RenderProperty): Record<string, string> | undefined {
  if (!value) return undefined;
  if (typeof value === "object") return value as unknown as Record<string, string>;
  if (typeof value !== "string") return undefined;
  const out: Record<string, string> = {};
  for (const declaration of value.split(";")) {
    const colon = declaration.indexOf(":");
    if (colon < 0) continue;
    let name = declaration.slice(0, colon).trim();
    const text = declaration.slice(colon + 1).trim();
    if (!name || !text) continue;
    if (!name.startsWith("--")) {
      if (name.startsWith("-ms-")) name = name.slice(1);
      name = name.replace(/-([a-z])/g, (_, letter: string) => letter.toUpperCase());
    }
    out[name] = text;
  }
  return out;
}

/** The props react-markdown would give an element: transformed URLs, React prop casing, joined token arrays, style as
 *  an object, and a table cell's align folded into textAlign. */
function elementProps(node: RenderElement, urlTransform: UrlTransform): Record<string, unknown> {
  const props: Record<string, unknown> = {};
  let align: string | undefined;
  for (const [property, raw] of Object.entries(node.properties)) {
    if (property === "children") continue;
    let value: RenderProperty = raw;
    if (URL_ATTRIBUTES.has(property)) {
      const applies = URL_ATTRIBUTES.get(property);
      if (applies === null || (applies && applies.includes(node.tagName))) value = urlTransform(String(value || ""), property, node as never);
    }
    if (value === null || value === undefined) continue;
    if (typeof value === "number" && Number.isNaN(value)) continue;
    if (Array.isArray(value)) value = value.join(" ");
    const key = reactPropName(property);
    if (key === "style") {
      const parsed = styleObject(value);
      if (parsed) props.style = parsed;
      continue;
    }
    if (key === "align" && typeof value === "string" && (node.tagName === "td" || node.tagName === "th")) {
      align = value;
      continue;
    }
    props[key] = value;
  }
  if (align) {
    const style = (props.style as Record<string, string> | undefined) ?? {};
    style.textAlign = align;
    props.style = style;
  }
  return props;
}

function renderChildren(children: RenderNode[], components: Components, urlTransform: UrlTransform, table: boolean): ReactNode[] {
  const counts = new Map<string, number>();
  const rendered: ReactNode[] = [];
  for (const child of children) {
    if (child.type === "element") {
      const count = counts.get(child.tagName) ?? 0;
      counts.set(child.tagName, count + 1);
      rendered.push(renderElement(child, components, urlTransform, `${child.tagName}-${count}`));
    } else if (child.type === "root") {
      rendered.push(...renderChildren(child.children, components, urlTransform, table));
    } else {
      rendered.push(child.value);
    }
  }
  return table ? rendered.filter((child) => (typeof child === "string" ? !WHITESPACE.test(child) : true)) : rendered;
}

function renderElement(node: RenderElement, components: Components, urlTransform: UrlTransform, key: string): ReactElement {
  const component = own.call(components, node.tagName) ? (components as Record<string, unknown>)[node.tagName] : undefined;
  const type = (component ?? node.tagName) as ReactElement["type"];
  const props = elementProps(node, urlTransform);
  const children = renderChildren(node.children, components, urlTransform, TABLE_ELEMENTS.has(node.tagName));
  if (children.length > 0) {
    const value = children.length > 1 ? children : children[0];
    if (value) props.children = value;
  }
  if (typeof type !== "string") props.node = node;
  return createElement(type, { ...props, key });
}

/** Renders a compiled root with the given components and URL transform (the same options react-markdown takes). */
export function renderMarkdown(root: RenderRoot, components: Components, urlTransform: UrlTransform): ReactElement {
  const children = renderChildren(root.children, components, urlTransform, false);
  const props: { children?: ReactNode } = {};
  if (children.length > 0) {
    const value = children.length > 1 ? children : children[0];
    if (value) props.children = value;
  }
  return createElement(Fragment, props);
}
