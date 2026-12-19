// Saving an edit loads encoding only on demand; the idle editor keeps its canvas and controls ready.
import { imagePayload, MAX_IMAGE } from "../../lib/attachments";
import { fetchWithAuth } from "../../lib/url-sign";
import { isEmpty, renderPlan, type ImageEdits, type Size } from "../../lib/image-edit";
import { inkColors, strokeMark, type RenderEditedResult } from "./image-editor-shared";

export function encodeCanvas(c: HTMLCanvasElement, type: string, quality?: number): Promise<Blob | null> {
  return new Promise((ok) => c.toBlob(ok, type, quality));
}

/** Keeps an attachment's own name when edited inline, switching only the extension when PNG falls back to JPEG. */
export function editedFileName(originalName: string | undefined, mime: string): string {
  if (!originalName) return mime === "image/jpeg" ? "image.jpg" : "image.png";
  if (mime === "image/jpeg" && /\.(png|webp|gif|bmp)$/i.test(originalName)) {
    return originalName.replace(/\.(png|webp|gif|bmp)$/i, ".jpg");
  }
  return originalName;
}

/** Renders `edits` over `img` at `natural` resolution into a DraftImage under MAX_IMAGE (PNG, falling back to JPEG). */
export async function renderEditedImage(
  img: HTMLImageElement,
  src: string,
  edits: ImageEdits,
  natural: Size,
  originalName?: string,
): Promise<RenderEditedResult> {
  try {
    if (isEmpty(edits)) {
      // nothing done (or all of it undone): the picture as it is
      const blob = await (await fetchWithAuth(src)).blob();
      const name = originalName || "image.png";
      return { ok: true, image: { name, ...(await imagePayload(new File([blob], name, { type: blob.type || "image/png" }))) } };
    }
    const plan = renderPlan(edits, natural);
    if (!plan) return { ok: false, reason: "failed" };
    const out = document.createElement("canvas");
    out.width = plan.width;
    out.height = plan.height;
    const ctx = out.getContext("2d");
    if (!ctx) return { ok: false, reason: "failed" };
    // a transparent picture sent as JPEG would go black where it is clear: white under it, as iOS and Android do
    const colors = inkColors();
    ctx.fillStyle = colors.white;
    ctx.fillRect(0, 0, plan.width, plan.height);
    ctx.setTransform(...plan.matrix);
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(img, 0, 0, natural.width, natural.height);
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    for (const m of edits.marks) strokeMark(ctx, m, colors);
    const blob = (await encodeCanvas(out, "image/png")) ?? null;
    // a big screenshot as PNG can pass the 8 MB a message takes: JPEG then
    const fitting = blob && blob.size <= MAX_IMAGE ? blob : await encodeCanvas(out, "image/jpeg", 0.9);
    if (!fitting || fitting.size > MAX_IMAGE) return { ok: false, reason: "too_large" };
    const name = editedFileName(originalName, fitting.type);
    return { ok: true, image: { name, ...(await imagePayload(new File([fitting], name, { type: fitting.type }))) } };
  } catch {
    return { ok: false, reason: "failed" };
  }
}
