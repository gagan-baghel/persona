import { t } from "../i18n";
import { toast } from "./atoms";

export interface RichClipboardContent {
  text: string;
  html: string;
}

type ClipboardSource = RichClipboardContent | Promise<RichClipboardContent>;

/** Remove app controls and keep only markup that can travel to a document editor. */
export function clipboardHtml(source: Node | string): string {
  const template = document.createElement("template");
  if (typeof source === "string") template.innerHTML = source;
  else template.content.append(source.cloneNode(true));
  template.content.querySelectorAll(
    "button, [aria-hidden='true'], [hidden], [data-code-bar], [data-code-notice], [data-mermaid-actions], " +
    "script, style, template, iframe, object, embed, svg, link, meta, base, form, textarea, select",
  ).forEach((el) => el.remove());

  for (const el of template.content.querySelectorAll("*")) {
    const tag = el.localName;
    if (tag === "input") {
      if (el.getAttribute("type") === "checkbox") el.replaceWith(el.hasAttribute("checked") ? "☑ " : "☐ ");
      else el.remove();
      continue;
    }
    if (!semanticTags.has(tag)) {
      el.replaceWith(...el.childNodes);
      continue;
    }
    const allowed = semanticAttributes[tag] ?? [];
    for (const { name, value } of [...el.attributes]) {
      if (!allowed.includes(name)) el.removeAttribute(name);
      else if (name === "href" || name === "src") {
        const safe = clipboardUrl(value, name === "href");
        if (!safe) el.removeAttribute(name);
        else {
          el.setAttribute(name, safe);
          if (name === "href" && safe !== value && el.textContent === value) el.textContent = safe;
        }
      }
    }
  }
  return template.innerHTML;
}

const semanticTags = new Set(
  "a abbr audio b blockquote br caption code dd del dl dt em h1 h2 h3 h4 h5 h6 hr i img ins kbd li ol p pre s samp small source strong sub sup table tbody td tfoot th thead tr u ul video".split(" "),
);
const cellAttributes = ["colspan", "rowspan"];
const semanticAttributes: Readonly<Record<string, readonly string[]>> = {
  a: ["href", "title"],
  abbr: ["title"],
  audio: ["src", "controls"],
  img: ["src", "alt", "title"],
  li: ["value"],
  ol: ["start", "reversed"],
  source: ["src", "type"],
  td: cellAttributes,
  th: [...cellAttributes, "scope"],
  video: ["src", "controls"],
};

function clipboardUrl(value: string, link: boolean): string | undefined {
  if (!value.trim()) return undefined;
  try {
    const { protocol, username, password } = new URL(value, document.baseURI);
    if (username || password) return undefined;
    if (protocol === "http:" || protocol === "https:" || (link && /^(mailto|tel):$/.test(protocol))) {
      return withoutToken(value);
    }
  } catch {
    // Invalid addresses have no place in a paste target.
  }
}

/** Drop query credentials while retaining the parameters that name the resource. */
export function withoutToken(url: string): string {
  let parsed: URL;
  try {
    parsed = new URL(url, "https://clipboard.invalid");
  } catch {
    return url;
  }
  const secrets = [...parsed.searchParams.keys()].filter((key) => /^(token|sig)$/i.test(key));
  if (!secrets.length) return url;
  for (const key of secrets) parsed.searchParams.delete(key);
  return url.slice(0, url.indexOf("?")) + parsed.search + parsed.hash;
}

/** Start the async write during the click, even when a full message has to load before its blobs are ready. */
export async function writeRichClipboard(content: ClipboardSource): Promise<boolean> {
  const clip = navigator.clipboard;
  if (typeof clip?.write === "function" && typeof ClipboardItem === "function") {
    const blob = (key: keyof RichClipboardContent, type: string) =>
      "text" in content ? new Blob([content[key]], { type }) : content.then((value) => new Blob([value[key]], { type }));
    const formats = { "text/plain": blob("text", "text/plain"), "text/html": blob("html", "text/html") };
    try {
      await clip.write([new ClipboardItem(formats)]);
      return true;
    } catch {
      await Promise.allSettled(Object.values(formats));
    }
  }
  const { text, html } = "text" in content ? content : await content;
  if (typeof clip?.writeText === "function") {
    try {
      await clip.writeText(text);
      return true;
    } catch {
      // Use the copy event if both async writes are unavailable.
    }
  }
  return legacyCopy(text, html);
}

/** Copy both formats with the usual success and failure feedback. */
export async function copyRichClipboard(content: ClipboardSource, quiet = false): Promise<boolean> {
  const ok = await writeRichClipboard(content);
  if (!ok) toast(t("ui-atoms.copy_failed"), "error");
  else if (!quiet) toast(t("ui-atoms.copied"), "ok");
  return ok;
}

function legacyCopy(text: string, html: string): boolean {
  const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.readOnly = true;
  ta.setAttribute("aria-hidden", "true");
  ta.tabIndex = -1;
  ta.style.cssText = "position:fixed;top:0;left:0;width:1px;height:1px;opacity:0";
  document.body.appendChild(ta);
  const onCopy = (event: ClipboardEvent) => {
    const data = event.clipboardData;
    if (!data) return;
    event.preventDefault();
    data.setData("text/plain", text);
    data.setData("text/html", html);
  };
  document.addEventListener("copy", onCopy);
  try {
    ta.select();
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    document.removeEventListener("copy", onCopy);
    ta.remove();
    if (previous?.isConnected) previous.focus({ preventScroll: true });
  }
}
