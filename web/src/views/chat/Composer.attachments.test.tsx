// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { MAX_FILE, MAX_IMAGE } from "../../lib/attachments";
import { getComposerFiles, removeFile } from "../../lib/composer-files";
import { uploadAttachment } from "../../lib/file-ops";
import { DEFAULT_IMAGE_LIMITS, MAX_PICTURE_SOURCE } from "../../lib/image-limits";
import { toast } from "../../ui/atoms";
import { Composer } from "../shell/chat/Composer";

vi.mock("../../lib/file-ops", () => ({ uploadAttachment: vi.fn() }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const draftKey = "gif-attachment";
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  vi.stubGlobal("createImageBitmap", vi.fn());
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
  vi.mocked(uploadAttachment).mockImplementation(async (_, file) => ({ path: "/uploads/recording.gif", name: file.name, size: file.size }));
});

afterEach(() => {
  act(() => root.unmount());
  for (const { id } of getComposerFiles(draftKey)) removeFile(draftKey, id);
  host.remove();
  vi.clearAllMocks();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function gif(size: number, width: number) {
  const file = new File(["Synthetic GIF"], "recording.gif", { type: "image/gif" });
  Object.defineProperty(file, "size", { value: size });
  vi.mocked(createImageBitmap).mockResolvedValue({ width, height: 600, close: vi.fn() });
  return file;
}

async function attach(entry: "picker" | "paste" | "drop", file: File) {
  await act(async () => {
    if (entry === "picker") {
      const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
      Object.defineProperty(input, "files", { value: [file] });
      input.dispatchEvent(new Event("change", { bubbles: true }));
    } else {
      const event = new Event(entry, { bubbles: true, cancelable: true });
      Object.defineProperty(event, entry === "paste" ? "clipboardData" : "dataTransfer", { value: { files: [file], getData: () => "" } });
      host.querySelector("textarea")!.dispatchEvent(event);
      expect(event.defaultPrevented).toBe(true);
    }
    await vi.dynamicImportSettled();
  });
}

it.each([
  { entry: "picker", size: 2000, width: DEFAULT_IMAGE_LIMITS.max_side + 1 },
  { entry: "paste", size: MAX_IMAGE + 1, width: 800 },
  { entry: "drop", size: MAX_FILE, width: 800 },
] as const)("uploads the original oversized GIF from $entry as a file", async ({ entry, size, width }) => {
  act(() => root.render(<Composer draftKey={draftKey} machineId="computer" placeholder="" onSend={async () => true} />));
  const file = gif(size, width);
  await attach(entry, file);

  expect(uploadAttachment).toHaveBeenCalledTimes(1);
  const [machine, uploaded] = vi.mocked(uploadAttachment).mock.calls[0];
  expect(machine).toBe("computer");
  expect(uploaded).toBe(file);
  expect(getComposerFiles(draftKey)).toMatchObject([{ name: file.name, state: "ready" }]);
  expect(host.querySelector("[data-composer-attachments] img")).toBeNull();
  expect(HTMLCanvasElement.prototype.getContext).not.toHaveBeenCalled();
  if (size > MAX_PICTURE_SOURCE) expect(createImageBitmap).not.toHaveBeenCalled();
});

it("explains that an oversized GIF cannot be attached without a file upload destination", async () => {
  act(() => root.render(<Composer draftKey={draftKey} placeholder="" onSend={async () => true} />));
  const file = gif(MAX_IMAGE + 1, 800);
  await attach("paste", file);

  expect(toast).toHaveBeenCalledWith(t("chat-composeroverlays.gif_needs_file", { name: file.name }), "error");
  expect(uploadAttachment).not.toHaveBeenCalled();
});
