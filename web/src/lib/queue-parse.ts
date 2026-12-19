// First-screen queued-message parser split out of queue.ts so queue reordering and draft restoration stay in lazy chunks.
import { t } from "../i18n";
import { replaceContextBlocks } from "./compatibility";
import { unescapeContextBody } from "./context-body";
import { parseUserText, tagAttrs, type AttachedFile } from "./turns";

function normalize(s: string): string {
  return s.replace(/\s+/g, " ").trim();
}

/** A queued message read apart (#3032): Claude Code's queue holds only text, so what a message carried rides in it. */
export interface QueuedParts {
  text: string;
  inlineTrailer?: string;
  photos: string[];
  files: AttachedFile[];
  contexts: QueuedContext[];
}

export interface QueuedContext {
  kind: string;
  title: string;
  url: string;
  text: string;
  attrs?: Record<string, string>;
}

const STAND_INS = [
  "Please look at the image",
  "Please look at the images",
  "Please look at the photos",
  "See the images",
  "See the context above.",
  "Refer to the content above.",
  "请看图片", // i18n-ignore
  "请看视频", // i18n-ignore
  "参考上面的内容。", // i18n-ignore
  "画像を見てください", // i18n-ignore
  "上の内容を参照してください。", // i18n-ignore
  "上の内容を参考にしてください。", // i18n-ignore
];

const IMAGES_BLOCK = /<attached_images>([\s\S]*?)<\/attached_images>/g;

export function parseQueued(raw: string, photosBeside = 0): QueuedParts {
  const contexts: QueuedContext[] = [];
  let rest = replaceContextBlocks(raw, (block) => {
    const { kind = "context", title = "", url = "", ...extra } = tagAttrs(block.attrs);
    if (kind === "skill-instructions") return "";
    contexts.push({ kind, title, url, text: unescapeContextBody(block.body).trim(), ...(Object.keys(extra).length ? { attrs: extra } : {}) });
    return "";
  });
  rest = rest.replace(IMAGES_BLOCK, (_, body: string) => `<attached_images>${body.replace(/^\s*path: ?/gm, "")}</attached_images>`);
  const { text, files, photos, inlineTrailer } = parseUserText(rest);
  const carried = photosBeside + photos.length + files.length + contexts.length > 0;
  return { text: carried && isStandIn(text) ? "" : text, photos, files, contexts, ...(inlineTrailer ? { inlineTrailer } : {}) };
}

function isStandIn(text: string): boolean {
  const s = normalize(text);
  return STAND_INS.includes(s) || s === t("lib-links.see_images") || s === t("lib-links.see_context");
}
