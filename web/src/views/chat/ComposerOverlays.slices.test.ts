// @vitest-environment jsdom
// A long picture picked into the chat's composer (#35106): its slices are fitted to the room the message has left, the
// user is told when only the first ones go, and one with no room at all goes the way a picture past the limits does.
import { beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { withSliceNotes } from "../../lib/composer-images";
import { DEFAULT_IMAGE_LIMITS } from "../../lib/image-limits";
import type { SliceRoom } from "../../lib/image-slices";

const toast = vi.fn();
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: (...a: unknown[]) => toast(...a) }));
const addFiles = vi.fn((_key: string, _mid: string, files: File[]) => ({ tooMany: 0, tooBig: [], added: files.length }));
vi.mock("../../lib/composer-files", async (original) => ({
  ...(await original<typeof import("../../lib/composer-files")>()),
  addFiles: (key: string, mid: string, files: File[]) => addFiles(key, mid, files),
}));

const { addPickedFiles } = await import("./ComposerOverlays");

const slice = (data: string) => ({ mime: "image/jpeg", data });
type Fit = Awaited<ReturnType<typeof import("../../lib/image-scale").fitPicture>>;

function harness(fit: (room: SliceRoom | undefined) => Fit, rooms: SliceRoom[]) {
  const attached: unknown[] = [];
  const cancelled: string[] = [];
  const seen: (SliceRoom | undefined)[] = [];
  const fitPicture = vi.fn(async (_f: Blob, _l: unknown, _s: unknown, room?: SliceRoom) => {
    seen.push(room);
    return fit(room);
  });
  let next = 0;
  const run = (machineId?: string) =>
    addPickedFiles([{ file: new File(["x"], "capture.png", { type: "image/png" }), preparingId: "p1" }], {
      draftKey: "hub/chat",
      machineId,
      limits: () => DEFAULT_IMAGE_LIMITS,
    }, {
      current: () => true,
      roomForImage: () => "ok",
      startPreparing: () => ({ id: "p1" }),
      attachPreparing: (_id, image) => { attached.push(image); return true; },
      cancelPreparing: (id) => { cancelled.push(id); },
      preparingKey: () => "hub/chat",
      imageScale: Promise.resolve({ fitPicture } as unknown as typeof import("../../lib/image-scale")),
      sliceRoom: () => rooms[Math.min(next++, rooms.length - 1)],
    });
  return { run, attached, cancelled, seen };
}

describe("addPickedFiles with a long picture (#35106)", () => {
  beforeEach(() => {
    toast.mockReset();
    addFiles.mockClear();
  });

  it("attaches every slice as one picture, the room taken once the preparing tile is set aside", async () => {
    const slices = ["a", "b", "c"].map(slice);
    const room = { count: 20, bytes: 1000 };
    const h = harness(() => ({ ...slices[0], slices, sliceTotal: 3 }), [room]);
    await h.run();
    expect(h.seen).toEqual([room]);
    expect(h.attached).toEqual([{ ...slices[0], name: "capture.png", slices, sliceTotal: 3 }]);
    expect(toast).not.toHaveBeenCalled();
  });

  it("tells the user when only the first slices fit", async () => {
    const slices = ["a", "b"].map(slice);
    const h = harness(() => ({ ...slices[0], slices, sliceTotal: 7 }), [{ count: 2, bytes: 1000 }]);
    await h.run();
    expect(h.attached).toMatchObject([{ slices, sliceTotal: 7 }]);
    expect(toast).toHaveBeenCalledExactlyOnceWith(t("chat-composeroverlays.long_image_partial", { count: 2, total: 7 }));
  });

  it("keeps only the slices that still fit when a picture took room meanwhile", async () => {
    const slices = ["a", "b", "c"].map(slice);
    const h = harness(() => ({ ...slices[0], slices, sliceTotal: 3 }), [{ count: 20, bytes: 1000 }, { count: 1, bytes: 1000 }]);
    await h.run();
    expect(h.attached).toMatchObject([{ data: "a", slices: [slices[0]], sliceTotal: 3 }]);
    expect(toast).toHaveBeenCalledExactlyOnceWith(t("chat-composeroverlays.long_image_partial", { count: 1, total: 3 }));
  });

  it("sends a long picture with no room as a file when there is a computer, and refuses it as before without one", async () => {
    const h = harness(() => ({ overflow: "count", sliceTotal: 6 }), [{ count: 0, bytes: 1000 }]);
    await h.run("mac");
    expect(h.cancelled).toEqual(["p1"]);
    expect(h.attached).toEqual([]);
    expect(addFiles).toHaveBeenCalledOnce();
    expect(toast).toHaveBeenCalledWith(t("chat-composeroverlays.images_as_files", { max: DEFAULT_IMAGE_LIMITS.per_message, count: 1 }));

    toast.mockReset();
    const bare = harness(() => ({ overflow: "bytes", sliceTotal: 6 }), [{ count: 3, bytes: 0 }]);
    await bare.run();
    expect(toast).toHaveBeenCalledExactlyOnceWith(t("chat-composeroverlays.images_too_large"), "error");
  });

  it("keeps an ordinary picture on its own path", async () => {
    const h = harness(() => ({ mime: "image/jpeg", data: "plain" }), [{ count: 20, bytes: 1000 }]);
    await h.run();
    expect(h.attached).toEqual([{ mime: "image/jpeg", data: "plain", name: "capture.png" }]);
    expect(toast).not.toHaveBeenCalled();
  });
});

describe("withSliceNotes (#35106)", () => {
  it("notes each long picture after the words, in the pictures' order", () => {
    const whole = { name: "a.png", mime: "image/jpeg", data: "a", slices: [slice("a"), slice("b")], sliceTotal: 2 };
    const cut = { ...whole, slices: [slice("a")], sliceTotal: 5 };
    const plain = { name: "b.png", mime: "image/png", data: "c" };
    const split = t("chat-composer.long_image_split", { count: 2 });
    const partial = t("chat-composer.long_image_partial", { count: 1, total: 5 });
    expect(split).not.toBe("chat-composer.long_image_split");
    expect(split).toContain("2");
    expect(partial).toMatch(/5[^]*1/);
    expect(withSliceNotes("Look", [whole, plain, cut])).toBe(`Look\n\n${split}\n${partial}`);
    expect(withSliceNotes("", [cut])).toBe(partial);
    expect(withSliceNotes("Look", [plain])).toBe("Look");
  });
});
