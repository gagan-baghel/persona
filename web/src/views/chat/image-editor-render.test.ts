// @vitest-environment jsdom
import { Blob as NodeBlob, File as NodeFile } from "node:buffer";
import { afterEach, expect, it, vi } from "vitest";
import { MAX_IMAGE } from "../../lib/attachments";
import { noEdits, turnLeft } from "../../lib/image-edit";
import { renderEditedImage } from "./image-editor-shared";

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it.each([
  { png: 8, jpeg: 8, mime: "image/png", name: "example.png" },
  { png: MAX_IMAGE + 1, jpeg: 8, mime: "image/jpeg", name: "example.jpg" },
  { png: MAX_IMAGE + 1, jpeg: MAX_IMAGE + 1, mime: undefined, name: undefined },
])("keeps export size and format policy after deferred loading: $mime", async ({ png, jpeg, mime, name }) => {
  vi.stubGlobal("File", NodeFile);
  const context = { fillRect: vi.fn(), setTransform: vi.fn(), drawImage: vi.fn() };
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(context as unknown as CanvasRenderingContext2D);
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation((done, type) => {
    const bytes = new Uint8Array(type === "image/png" ? png : jpeg);
    done(new NodeBlob([bytes], { type }) as unknown as Blob);
  });
  const result = await renderEditedImage(document.createElement("img"), "unused", turnLeft(noEdits()), { width: 50, height: 100 }, "example.png");
  expect(context.drawImage).toHaveBeenCalledOnce();
  if (mime) {
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.image.mime).toBe(mime);
      expect(result.image.name).toBe(name);
      expect(result.image.data).not.toBe("");
    }
  } else expect(result).toEqual({ ok: false, reason: "too_large" });
});
