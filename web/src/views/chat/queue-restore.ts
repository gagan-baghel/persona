// Restoring a queued message's draft and photos is needed only by the intent-loaded QueuePanel and ForwardDialog, and by
// ChatView when Claude Code took a message of this tab's back (#24231), which loads it then. Keep it out of the eager
// QueueStrip wrapper so this code and its chat-queuestrip words stay off the first screen.
import { fileDownloadURL, imageURL } from "../../lib/api";
import { fetchWithAuth } from "../../lib/url-sign";
import { imagePayload, MAX_IMAGE, quotePath } from "../../lib/attachments";
import { restoreFiles } from "../../lib/composer-files";
import { getQuotes, sendDraft, setQuotes, withQuoteBlock, type DraftImage } from "../../lib/drafts";
import { addContext, newContext, type ContextRef } from "../../lib/links";
import { parseQueued, queuedDraft, queuedQuotes, type QueuedParts } from "../../lib/queue";
import { joinInline, writeInlineDraft } from "../../lib/inline-mentions";
import { readInlineBody } from "../../lib/inline-message";
import type { Withdrawn } from "../../lib/own-sends";
import type { Item, Session } from "../../lib/types";
import { dropToastsSaying, toast } from "../../ui/atoms";
import { t } from "../../i18n";

/** A photo of a queued message, read back from the session's machine for the composer's tray; null when it can't be. */
export async function readPhoto(mid: string, path: string, cwd?: string): Promise<DraftImage | null> {
  try {
    const r = await fetchWithAuth(fileDownloadURL(mid, path, cwd, { inline: true }));
    const blob = r.ok ? await r.blob() : null;
    if (!blob || !blob.type.startsWith("image/") || blob.size > MAX_IMAGE) return null;
    const name = path.split("/").pop() || "image.png";
    return { name, ...(await imagePayload(new File([blob], name, { type: blob.type }))) };
  } catch {
    return null;
  }
}

/** A photo a Persona chat's queue gave back with its message (#4342), as the composer's tray holds it. */
export interface QueuedImage {
  mime: string;
  data: string; // base64
}

/** Puts a pulled-back message in the composer of `draftKey`, read apart. Photos the machine no longer gives back go in
 *  as their paths, so nothing that was sent is lost; `images` are photos that came back with it (a Persona chat's). */
export async function restoreQueued(draftKey: string, session: Session, queued: QueuedParts, images: QueuedImage[] = []) {
  // its leading quote and comments back above the box as they were composed (#29430), not as `> ` lines in the words
  const p = { ...queued, text: restoreLeadingQuotes(draftKey, queued.text) };
  // its files back to their tiles over the box (#8361); only ones past the limit go in as paths
  const overflow = restoreFiles(draftKey, p.files);
  const inline = p.inlineTrailer && readInlineBody(p.text + p.inlineTrailer, p.contexts);
  const paths = queuedDraft({ text: "", files: overflow });
  const text = inline ? writeInlineDraft(joinInline(inline.document, [paths ? ` ${paths}` : ""])) : queuedDraft({ text: p.text, files: overflow });
  if (text) sendDraft(draftKey, { type: "append", text });
  else if (!images.length && !p.photos.length) sendDraft(draftKey, { type: "focus" });
  // a kind this composer has no chip of its own for is shown as a quote and sent back as it came
  for (const c of p.contexts) if (!inline || !inline.used.has(c)) {
    addContext(draftKey, { ...newContext(c.kind as ContextRef["kind"], c.title, c.url, c.text), ...(c.attrs ? { attrs: c.attrs } : {}) });
  }
  images.forEach((img, i) => sendDraft(draftKey, { type: "image", image: { name: `photo-${i + 1}.${img.mime.split("/")[1] || "png"}`, ...img } }));
  if (!p.photos.length) return;
  const read = await Promise.all(p.photos.map((path) => readPhoto(session.machine_id, path, session.cwd)));
  const lost: string[] = [];
  read.forEach((img, i) => {
    if (!img || !sendDraft(draftKey, { type: "image", image: img })) lost.push(p.photos[i]);
  });
  if (lost.length) {
    sendDraft(draftKey, { type: "append", text: lost.map(quotePath).join(" ") });
    toast(t("chat-queuestrip.photos_as_paths", { count: lost.length }), "error");
  }
}

/** Takes a pulled-back message's leading quote and comment blocks (lib/queue.ts queuedQuotes) back to the box's quote
 *  list, after the comments already there, and returns the words left. A box holds one message quote: when it has its
 *  own, the pulled-back one stays in the words as its `> ` block, so nothing is lost. */
function restoreLeadingQuotes(draftKey: string, text: string): string {
  const { quotes, rest } = queuedQuotes(text);
  if (!quotes.length) return text;
  const now = getQuotes(draftKey).list;
  const own = now.find((q) => !q.comment);
  const quote = quotes.find((q) => !q.comment);
  const kept = own && quote ? [quote] : [];
  setQuotes(draftKey, [
    ...(own ? [own] : quote ? [quote] : []),
    ...now.filter((q) => q.comment),
    ...quotes.filter((q) => q.comment),
  ]);
  return kept.length ? withQuoteBlock(kept, rest) : rest;
}

/**
 * Puts a message of this tab's that Claude Code took back before answering it (#24231, lib/own-sends.ts) into the
 * composer of `draftKey` the way a pulled-back queued message goes in: after whatever the box holds, its files on their
 * tiles, its pictures in the tray; and says so. The words are the ones this tab sent, not the transcript's copy (which
 * carries what the node added). The pictures are this page's while it lives; after a reload they come from the withdrawn
 * message itself: the photos the node saved on the computer (its `<attached_images>` paths, read back as a queued
 * message's are), else its picture items.
 */
export async function restoreWithdrawn(draftKey: string, session: Session, { send, items }: Withdrawn) {
  let images: QueuedImage[] = send.pictures ?? [];
  let parts = parseQueued(send.text, images.length || send.images);
  if (send.images > 0 && !images.length) {
    const photos = [...new Set(items.flatMap((it) => (it.kind === "text" ? parseQueued(it.text ?? "").photos : [])))];
    if (photos.length) parts = { ...parts, photos };
    else images = await pictureItems(session, items);
  }
  // It says "interrupted" too: it takes the place of the Interrupt button's toast rather than showing under it.
  dropToastsSaying(t("chat-chatview.interrupted"));
  toast(t("chat-queuestrip.withdrawn_restored"));
  await restoreQueued(draftKey, session, parts, images);
}

/** A withdrawn message's picture items, as the tray holds them: inline, else read from the hub; one it can't read is left out. */
async function pictureItems(session: Session, items: Item[]): Promise<QueuedImage[]> {
  const read = await Promise.all(items.filter((it) => it.kind === "image").map(async (it): Promise<QueuedImage | null> => {
    if (it.image?.data) return { mime: it.image.mime || "image/png", data: it.image.data };
    try {
      const r = await fetchWithAuth(imageURL(session.machine_id, session.session_id, it.id));
      const blob = r.ok ? await r.blob() : null;
      if (!blob || !blob.type.startsWith("image/") || blob.size > MAX_IMAGE) return null;
      return await imagePayload(blob);
    } catch {
      return null;
    }
  }));
  return read.filter((img): img is QueuedImage => img !== null);
}
