// @vitest-environment jsdom
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setPairedToken } from "../../lib/api";
import { getComposerFiles, removeFile } from "../../lib/composer-files";
import { getComposerImages, getComposerPreparingImages, setComposerImages } from "../../lib/composer-images";
import { clearConversationDeletions, rememberConversationDeleted } from "../../lib/conversation-deleted";
import { uploadAttachment } from "../../lib/file-ops";
import { setPublishedImageLimits } from "../../lib/image-limits";
import { t } from "../../i18n";
import { toast } from "../../ui/atoms";
import { Composer, type Outgoing } from "../shell/chat/Composer";

type ScaleResult = { mime: string; data: string } | null;
const pendingReads: { file: File; resolve: (result: ScaleResult) => void; reject: (error: Error) => void }[] = [];

vi.mock("../../lib/image-scale", () => ({
  fitPicture: (file: File) =>
    new Promise<ScaleResult>((resolve, reject) => {
      pendingReads.push({ file, resolve, reject });
    }),
}));

vi.mock("../../lib/file-ops", () => ({
  uploadAttachment: vi.fn(async (_mid: string, file: File) => ({
    path: `/uploads/${file.name}`,
    name: file.name,
    size: file.size,
  })),
}));

vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let urlSeq = 0;
const createObjectURL = vi.fn(() => `blob:placeholder/${++urlSeq}`);
const revokeObjectURL = vi.fn();

beforeEach(() => {
  urlSeq = 0;
  pendingReads.length = 0;
  createObjectURL.mockClear();
  revokeObjectURL.mockClear();
  vi.mocked(toast).mockClear();
  vi.mocked(uploadAttachment).mockClear();
  URL.createObjectURL = createObjectURL;
  URL.revokeObjectURL = revokeObjectURL;
  localStorage.clear();
  setPairedToken("placeholder-owner");
  setPublishedImageLimits(undefined);
  vi.stubGlobal("matchMedia", (query: string) => ({
    media: query,
    matches: query.includes("fine"),
    addEventListener() {},
    removeEventListener() {},
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  for (const key of ["chat-a", "chat-b", "cached/main", "current/main", "m1/del", "order-remove", "promote-overflow"]) {
    setComposerImages(key, []);
    for (const file of getComposerFiles(key)) removeFile(key, file.id);
  }
  setPairedToken("");
  clearConversationDeletions();
  setPublishedImageLimits(undefined);
  host.remove();
  vi.unstubAllGlobals();
});

const mount = (props: Partial<ComponentProps<typeof Composer>> = {}) =>
  act(() => root.render(<Composer draftKey="chat-a" placeholder="Ask anything" onSend={async () => true} {...props} />));

const textarea = () => host.querySelector<HTMLTextAreaElement>("textarea")!;
const sendButton = () => host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!;
const preparingTiles = () => Array.from(host.querySelectorAll<HTMLElement>("[data-preparing]"));
const allTiles = () => Array.from(host.querySelectorAll<HTMLElement>("[data-attachment-id]"));
const readyButton = (name: string) =>
  host.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-attachmenttray.edit", { name })}"]`);
const cancelButton = (name: string) =>
  host.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-attachmenttray.cancel", { name })}"]`);

const imageFile = (name = "retina.png", type = "image/png", body = "pixels") => new File([body], name, { type });

function triggerEntry(entry: "paste" | "pick" | "drop", files: File[]) {
  act(() => {
    if (entry === "pick") {
      const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
      Object.defineProperty(input, "files", { value: files, configurable: true });
      input.dispatchEvent(new Event("change", { bubbles: true }));
    } else if (entry === "paste") {
      const event = new Event("paste", { bubbles: true, cancelable: true });
      Object.defineProperty(event, "clipboardData", { value: { files, getData: () => "" } });
      textarea().dispatchEvent(event);
      expect(event.defaultPrevented).toBe(true);
    } else {
      const event = new Event("drop", { bubbles: true, cancelable: true });
      Object.defineProperty(event, "dataTransfer", { value: { types: ["Files"], files, getData: () => "" } });
      textarea().dispatchEvent(event);
      expect(event.defaultPrevented).toBe(true);
    }
  });
}

async function waitForRead(index: number) {
  await vi.waitFor(async () => {
    await act(async () => { await Promise.resolve(); });
    expect(pendingReads[index]).toBeDefined();
  });
}

async function settleRead(index: number, result: ScaleResult = { mime: "image/jpeg", data: btoa("scaled") }) {
  await waitForRead(index);
  await act(async () => {
    pendingReads[index].resolve(result);
    await Promise.resolve();
    await Promise.resolve();
  });
}

function typeText(text: string) {
  act(() => {
    const el = textarea();
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, text);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

describe("Composer immediate image placeholder", () => {
  it.each(["paste", "pick", "drop"] as const)(
    "renders a 52x52 preparing placeholder immediately on %s and transitions in-place on completion",
    async (entry) => {
      mount();
      triggerEntry(entry, [imageFile("screen.png")]);

      // 0 ms local feedback: placeholder tile is rendered synchronously before fitPicture settles.
      const [prep] = preparingTiles();
      expect(prep).toBeDefined();
      expect(prep.getAttribute("aria-busy")).toBe("true");
      expect(prep.classList.contains("size-[52px]")).toBe(true);
      expect(prep.querySelector(".attachment-shimmer")).not.toBeNull();
      expect(prep.querySelector(".attachment-progress-fill")).not.toBeNull();
      expect(readyButton("screen.png")).toBeNull();
      expect(cancelButton("screen.png")).not.toBeNull();
      const id = prep.getAttribute("data-attachment-id")!;
      expect(prep.querySelector("img")?.getAttribute("src")).toBe("blob:placeholder/1");

      // Clicking the preparing tile never opens the image editor.
      act(() => prep.querySelector<HTMLElement>('[role="status"]')!.click());
      expect(host.querySelector("[data-composer-image-stage]")).toBeNull();

      // When scaling completes, the same tile transitions in-place, reusing the id and blob URL.
      await settleRead(0, { mime: "image/jpeg", data: btoa("ready-bytes") });
      expect(preparingTiles()).toHaveLength(0);
      const ready = readyButton("screen.png");
      expect(ready).not.toBeNull();
      expect(ready!.closest("[data-attachment-id]")?.getAttribute("data-attachment-id")).toBe(id);
      expect(ready!.querySelector("img")?.getAttribute("src")).toBe("blob:placeholder/1");
      expect(createObjectURL).toHaveBeenCalledTimes(1);
      expect(revokeObjectURL).not.toHaveBeenCalled();
    },
  );

  it("preserves paste order in-place even when a later concurrent paste finishes first", async () => {
    mount();
    triggerEntry("paste", [imageFile("first.png")]);
    await waitForRead(0);
    triggerEntry("paste", [imageFile("second.png")]);
    await waitForRead(1);

    const idsBefore = allTiles().map((el) => el.getAttribute("data-attachment-id"));
    expect(idsBefore).toHaveLength(2);
    expect(preparingTiles()).toHaveLength(2);

    // Second finishes before first: second stays at index 1 while first remains preparing at index 0.
    await settleRead(1, { mime: "image/png", data: btoa("two") });
    expect(allTiles().map((el) => el.getAttribute("data-attachment-id"))).toEqual(idsBefore);
    expect(allTiles()[0].hasAttribute("data-preparing")).toBe(true);
    expect(allTiles()[1].hasAttribute("data-preparing")).toBe(false);

    // First finishes: order stays [first, second] in both DOM and outgoing payload.
    await settleRead(0, { mime: "image/png", data: btoa("one") });
    expect(allTiles().map((el) => el.getAttribute("data-attachment-id"))).toEqual(idsBefore);
    expect(getComposerImages("chat-a").map((img) => img.name)).toEqual(["first.png", "second.png"]);
  });

  it("cancels an in-flight image immediately via x, revokes its URL once, and ignores late completion", async () => {
    mount();
    triggerEntry("paste", [imageFile("cancel-me.png")]);
    await waitForRead(0);
    expect(preparingTiles()).toHaveLength(1);

    act(() => cancelButton("cancel-me.png")!.click());
    expect(preparingTiles()).toHaveLength(0);
    expect(getComposerPreparingImages("chat-a")).toHaveLength(0);
    expect(revokeObjectURL).toHaveBeenCalledExactlyOnceWith("blob:placeholder/1");

    // Late resolution must never ghost back or double-revoke.
    await settleRead(0, { mime: "image/jpeg", data: btoa("late") });
    expect(allTiles()).toHaveLength(0);
    expect(getComposerImages("chat-a")).toEqual([]);
    expect(revokeObjectURL).toHaveBeenCalledTimes(1);
  });

  it("removes the preparing tile and hands off to FileTiles when decoding fails or fitted bytes overflow", async () => {
    const MiB = 1024 * 1024;
    setPublishedImageLimits({ image_bytes: 100, request_bytes: MiB + 6, per_message: 4, max_side: 1600 });
    mount({ machineId: "m1" });

    // 1. Decode returns null -> preparing tile is removed and replaced by FileTiles upload.
    triggerEntry("paste", [imageFile("anim.gif", "image/gif")]);
    expect(preparingTiles()).toHaveLength(1);
    await settleRead(0, null);
    await vi.waitFor(() => expect(uploadAttachment).toHaveBeenCalledTimes(1));
    expect(preparingTiles()).toHaveLength(0);
    expect(getComposerImages("chat-a")).toEqual([]);
    expect(getComposerFiles("chat-a")).toMatchObject([{ name: "anim.gif", state: "ready" }]);
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:placeholder/1");

    // 2. Fitted payload exceeds request_bytes (6 chars) -> preparing tile is removed and spills to FileTiles.
    triggerEntry("paste", [imageFile("huge.png")]);
    expect(preparingTiles()).toHaveLength(1);
    await settleRead(1, { mime: "image/jpeg", data: "0123456789" });
    await vi.waitFor(() => expect(uploadAttachment).toHaveBeenCalledTimes(2));
    expect(preparingTiles()).toHaveLength(0);
    expect(getComposerImages("chat-a")).toEqual([]);
    expect(getComposerFiles("chat-a")).toHaveLength(2);
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:placeholder/2");
    expect(toast).toHaveBeenCalledWith(t("chat-composeroverlays.images_bytes_as_files", { count: 1 }));
  });

  it("spills excess images beyond per_message straight to FileTiles without creating extra preparing tiles", async () => {
    setPublishedImageLimits({ image_bytes: 1024, request_bytes: 10 * 1024 * 1024, per_message: 1, max_side: 1600 });
    mount({ machineId: "m1" });

    triggerEntry("paste", [imageFile("keep.png"), imageFile("spill.png")]);
    expect(preparingTiles()).toHaveLength(1);
    expect(preparingTiles()[0].querySelector('[role="status"]')?.getAttribute("aria-label")).toBe(
      t("ui-attachmenttray.preparing", { name: "keep.png" }),
    );

    await settleRead(0, { mime: "image/png", data: btoa("ok") });
    await vi.waitFor(() => expect(uploadAttachment).toHaveBeenCalledTimes(1));
    expect(pendingReads).toHaveLength(1);
    expect(getComposerImages("chat-a").map((img) => img.name)).toEqual(["keep.png"]);
    expect(getComposerFiles("chat-a")).toMatchObject([{ name: "spill.png", state: "ready" }]);
  });

  it("cleans up the preparing tile and shows an error toast on decode failure without a machineId", async () => {
    mount();
    triggerEntry("paste", [imageFile("broken.png")]);
    expect(preparingTiles()).toHaveLength(1);

    await waitForRead(0);
    await act(async () => {
      pendingReads[0].reject(new Error("decode failed"));
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(preparingTiles()).toHaveLength(0);
    expect(getComposerImages("chat-a")).toEqual([]);
    expect(revokeObjectURL).toHaveBeenCalledExactlyOnceWith("blob:placeholder/1");
    expect(toast).toHaveBeenCalledWith(t("chat-composeroverlays.image_unreadable", { name: "broken.png" }), "error");
  });

  it("blocks submission while images are preparing and allows send once ready", async () => {
    const sent: Outgoing[] = [];
    mount({ onSend: async (m) => { sent.push(m); return true; } });
    typeText("Look at this");
    expect(sendButton().disabled).toBe(false);

    triggerEntry("paste", [imageFile("pending.png")]);
    expect(sendButton().disabled).toBe(true);

    // Pressing Enter while preparing shows the preparing_images toast and keeps the draft unsent.
    await act(async () => {
      textarea().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(sent).toHaveLength(0);
    expect(toast).toHaveBeenCalledWith(t("chat-comments.preparing_images"));
    expect(textarea().value).toBe("Look at this");

    // Once ready, send succeeds with both text and the image.
    await settleRead(0, { mime: "image/jpeg", data: btoa("img") });
    expect(sendButton().disabled).toBe(false);
    await act(async () => { sendButton().click(); });
    expect(sent).toEqual([{ text: "Look at this", images: [{ mime: "image/jpeg", data: btoa("img") }] }]);
  });

  it("isolates preparing tiles across conversation switches, carryDraft moves, deletion, and credential changes", async () => {
    const onSend = vi.fn(async () => true);
    mount({ draftKey: "chat-a", onSend });
    triggerEntry("paste", [imageFile("a.png")]);
    await waitForRead(0);
    expect(preparingTiles()).toHaveLength(1);

    // Switching to chat-b hides chat-a's preparing tile and does not block chat-b.
    mount({ draftKey: "chat-b", onSend });
    expect(preparingTiles()).toHaveLength(0);
    typeText("Hello B");
    expect(sendButton().disabled).toBe(false);

    // Settling chat-a's image puts it only into chat-a.
    await settleRead(0, { mime: "image/png", data: btoa("from-a") });
    expect(getComposerImages("chat-b")).toEqual([]);
    expect(getComposerImages("chat-a")).toHaveLength(1);

    // carryDraft carries an in-flight preparing image to the re-addressed key.
    mount({ draftKey: "cached/main", carryDraft: true, onSend });
    triggerEntry("paste", [imageFile("carried.png")]);
    await waitForRead(1);
    mount({ draftKey: "current/main", carryDraft: true, onSend });
    expect(preparingTiles()).toHaveLength(1);
    await settleRead(1, { mime: "image/png", data: btoa("carried") });
    expect(getComposerImages("cached/main")).toEqual([]);
    expect(getComposerImages("current/main").map((img) => img.name)).toEqual(["carried.png"]);

    // Conversation deletion immediately revokes the preparing URL and ignores late completion.
    mount({ draftKey: "m1/del", onSend });
    triggerEntry("paste", [imageFile("deleted.png")]);
    await waitForRead(2);
    const delUrl = preparingTiles()[0].querySelector("img")!.getAttribute("src")!;
    act(() => rememberConversationDeleted("m1", "del"));
    expect(preparingTiles()).toHaveLength(0);
    expect(revokeObjectURL).toHaveBeenCalledWith(delUrl);
    await settleRead(2, { mime: "image/png", data: btoa("late-del") });
    expect(getComposerImages("m1/del")).toEqual([]);

    // Credential change immediately revokes the preparing URL and ignores late completion.
    mount({ draftKey: "chat-b", onSend });
    triggerEntry("paste", [imageFile("cred.png")]);
    await waitForRead(3);
    const credUrl = preparingTiles()[0].querySelector("img")!.getAttribute("src")!;
    act(() => setPairedToken("replacement-owner"));
    expect(preparingTiles()).toHaveLength(0);
    expect(revokeObjectURL).toHaveBeenCalledWith(credUrl);
    await settleRead(3, { mime: "image/png", data: btoa("late-cred") });
    expect(getComposerImages("chat-b")).toEqual([]);
  });

  it("preserves existing ready order when removing a tile while a new image is preparing", async () => {
    mount({ draftKey: "order-remove" });
    triggerEntry("paste", [imageFile("first.png"), imageFile("second.png")]);
    await waitForRead(0);
    await settleRead(0, { mime: "image/png", data: btoa("1") });
    await waitForRead(1);
    await settleRead(1, { mime: "image/png", data: btoa("2") });
    expect(allTiles().map((tile) => tile.querySelector("img")?.getAttribute("alt"))).toEqual(["first.png", "second.png"]);

    // Paste a third image while removing the first ready tile.
    triggerEntry("paste", [imageFile("third.png")]);
    await waitForRead(2);
    const removeFirst = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-attachmenttray.remove", { name: "first.png" })}"]`)!;
    act(() => { removeFirst.click(); });
    expect(allTiles().map((tile) => (tile.hasAttribute("data-preparing") ? "preparing" : tile.querySelector("img")?.getAttribute("alt")))).toEqual([
      "second.png",
      "preparing",
    ]);
    await settleRead(2, { mime: "image/png", data: btoa("3") });
    expect(allTiles().map((tile) => tile.querySelector("img")?.getAttribute("alt"))).toEqual(["second.png", "third.png"]);
  });

  it("tracks an overflow image as preparing when an earlier preparing tile is cancelled mid-batch", async () => {
    setPublishedImageLimits({ image_bytes: 512 * 1024, request_bytes: 2 * 1024 * 1024, per_message: 1, max_side: 1568 });
    mount({ draftKey: "promote-overflow", machineId: "m1" });
    triggerEntry("paste", [imageFile("first.png"), imageFile("second.png")]);
    await waitForRead(0);
    expect(preparingTiles()).toHaveLength(1);
    expect(sendButton().disabled).toBe(true);

    // Cancel the first tile while it is decoding; the second image claims the freed slot and enters preparing state.
    act(() => { cancelButton("first.png")!.click(); });
    await settleRead(0, { mime: "image/png", data: btoa("late-first") });
    await waitForRead(1);
    expect(preparingTiles()).toHaveLength(1);
    expect(cancelButton("second.png")).toBeTruthy();
    expect(sendButton().disabled).toBe(true);

    await settleRead(1, { mime: "image/png", data: btoa("second-ok") });
    expect(preparingTiles()).toHaveLength(0);
    expect(getComposerImages("promote-overflow").map((img) => img.name)).toEqual(["second.png"]);
    expect(sendButton().disabled).toBe(false);
  });
});

describe("Composer image pipeline preloading", () => {
  it("preloads both ComposerOverlays and image-scale on composer focus", async () => {
    let overlayLoads = 0;
    let scaleLoads = 0;
    vi.resetModules();
    vi.doMock("./ComposerOverlays", () => {
      overlayLoads++;
      return { ComposerOverlay: () => null };
    });
    vi.doMock("../../lib/image-scale", () => {
      scaleLoads++;
      return { fitPicture: vi.fn(async () => ({ mime: "image/png", data: btoa("ok") })) };
    });
    try {
      const { initI18n } = await import("../../i18n");
      await initI18n("zh-Hans");
      const { Composer: FreshComposer } = await import("../shell/chat/Composer");
      await act(async () => { root.render(<FreshComposer draftKey="preload-focus" placeholder="" onSend={async () => true} />); });
      expect(overlayLoads).toBe(0);
      expect(scaleLoads).toBe(0);

      await act(async () => { textarea().focus(); });
      await vi.waitFor(async () => {
        await act(async () => { await Promise.resolve(); });
        expect(overlayLoads).toBe(1);
        expect(scaleLoads).toBe(1);
      }, { timeout: 10_000 });
    } finally {
      vi.doUnmock("./ComposerOverlays");
      vi.doUnmock("../../lib/image-scale");
    }
  }, 20_000);

  it("preloads both ComposerOverlays and image-scale on dragover with files", async () => {
    let overlayLoads = 0;
    let scaleLoads = 0;
    vi.resetModules();
    vi.doMock("./ComposerOverlays", () => {
      overlayLoads++;
      return { ComposerOverlay: () => null };
    });
    vi.doMock("../../lib/image-scale", () => {
      scaleLoads++;
      return { fitPicture: vi.fn(async () => ({ mime: "image/png", data: btoa("ok") })) };
    });
    try {
      const { initI18n } = await import("../../i18n");
      await initI18n("zh-Hans");
      const { Composer: FreshComposer } = await import("../shell/chat/Composer");
      await act(async () => { root.render(<FreshComposer draftKey="preload-drag" placeholder="" onSend={async () => true} />); });
      expect(overlayLoads).toBe(0);
      expect(scaleLoads).toBe(0);

      await act(async () => {
        const event = new Event("dragover", { bubbles: true, cancelable: true });
        Object.defineProperty(event, "dataTransfer", { value: { types: ["Files"] } });
        textarea().dispatchEvent(event);
      });
      await vi.waitFor(async () => {
        await act(async () => { await Promise.resolve(); });
        expect(overlayLoads).toBe(1);
        expect(scaleLoads).toBe(1);
      }, { timeout: 10_000 });
    } finally {
      vi.doUnmock("./ComposerOverlays");
      vi.doUnmock("../../lib/image-scale");
    }
  }, 20_000);

  it("shows preparing tile synchronously and loads ComposerOverlays and image-scale in parallel on cold paste", async () => {
    let overlayLoads = 0;
    let scaleLoads = 0;
    let releaseOverlays!: () => void;
    const overlaysGate = new Promise<void>((resolve) => { releaseOverlays = resolve; });
    vi.resetModules();
    vi.doMock("./ComposerOverlays", async () => {
      overlayLoads++;
      await overlaysGate;
      return vi.importActual<typeof import("./ComposerOverlays")>("./ComposerOverlays");
    });
    vi.doMock("../../lib/image-scale", async () => {
      scaleLoads++;
      return { fitPicture: vi.fn(async () => ({ mime: "image/jpeg", data: btoa("cold") })) };
    });
    try {
      const { initI18n } = await import("../../i18n");
      await initI18n("zh-Hans");
      const { Composer: FreshComposer } = await import("../shell/chat/Composer");
      await act(async () => { root.render(<FreshComposer draftKey="preload-cold" placeholder="" onSend={async () => true} />); });

      triggerEntry("paste", [imageFile("cold.png")]);

      // Preparing placeholder appears at 0 ms even while ComposerOverlays is still pending.
      expect(preparingTiles()).toHaveLength(1);
      // Both dynamic imports start in parallel instead of waiting serially for ComposerOverlays first.
      await vi.waitFor(async () => {
        await act(async () => { await Promise.resolve(); });
        expect(overlayLoads).toBe(1);
        expect(scaleLoads).toBe(1);
      }, { timeout: 10_000 });

      await act(async () => {
        releaseOverlays();
        await Promise.resolve();
      });
      await vi.waitFor(async () => {
        await act(async () => { await Promise.resolve(); });
        expect(preparingTiles()).toHaveLength(0);
        expect(readyButton("cold.png")).not.toBeNull();
      }, { timeout: 10_000 });
    } finally {
      releaseOverlays?.();
      vi.doUnmock("./ComposerOverlays");
      vi.doUnmock("../../lib/image-scale");
    }
  }, 20_000);
});
