// A message of this tab's that Claude Code took back before answering it (#24231) goes back into the composer as a
// pulled-back queued message does: after what the box already holds, with its pictures, and with a short notice.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DraftEvent } from "../../lib/drafts";
import type { OwnSend } from "../../lib/own-sends";
import type { Item, Session } from "../../lib/types";

const toast = vi.hoisted(() => vi.fn());
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast }));

const { onDraftEvent, storeDraft, withAppended } = await import("../../lib/drafts");
const { storedValue } = await import("../../lib/compatibility");
const { restoreWithdrawn } = await import("./queue-restore");
const { t } = await import("../../i18n");

const KEY = "mac/s1";
const session = { machine_id: "mac", session_id: "s1", cwd: "/code" } as Session;
const picture = { mime: "image/png", data: "iVBORw0KGgo=" };
const words = "Tidy the README";
const send = (extra: Partial<OwnSend> = {}): OwnSend => ({ id: "send-2", text: words, images: 0, at: 1000, ...extra });
const textItem = (text = words): Item => ({ id: "u3#0", seq: 3, role: "user", kind: "text", text, client_msg_id: "send-2", withdrawn: true });
const imageItem = (image: Item["image"]): Item => ({ id: "u3#1", seq: 3, role: "user", kind: "image", image, client_msg_id: "send-2", withdrawn: true });

let events: DraftEvent[];
let stop: (() => void) | undefined;
const listen = () => {
  stop = onDraftEvent(KEY, (e) => void events.push(e));
};
const images = () => events.flatMap((e) => (e.type === "image" ? [e.image] : []));

// Node's own Blob, File and fetch Response (jsdom's File cannot take a fetched Blob); the draft store's storage stubbed
const storage = new Map<string, string>();
beforeEach(() => {
  storage.clear();
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => void storage.set(k, v),
    removeItem: (k: string) => void storage.delete(k), key: (i: number) => [...storage.keys()][i] ?? null,
    get length() { return storage.size; },
  });
  events = [];
  toast.mockClear();
});
afterEach(() => {
  stop?.();
  stop = undefined;
  vi.unstubAllGlobals();
});

describe("restoreWithdrawn (#24231)", () => {
  it("appends the words under what the box already holds, as a pulled-back queued message, and says so", async () => {
    storeDraft(KEY, "half typed");
    await restoreWithdrawn(KEY, session, { send: send(), items: [textItem()] });
    expect(storedValue(`draft:${KEY}`)).toBe(withAppended("half typed", words));
    expect(toast).toHaveBeenCalledExactlyOnceWith(t("chat-queuestrip.withdrawn_restored"));
  });

  it("puts back the words this tab sent, not the transcript's copy with what the node added", async () => {
    listen();
    const copy = `[Image #1] ${words}\n<attached_images>\npath:/Users/me/.persona/uploads/a.png\n</attached_images>`;
    await restoreWithdrawn(KEY, session, { send: send({ images: 1, pictures: [picture] }), items: [textItem(copy), imageItem({ mime: "image/png", lazy: true })] });
    expect(events.filter((e) => e.type === "append")).toEqual([{ type: "append", text: words }]);
    expect(images()).toEqual([expect.objectContaining(picture)]);
  });

  it("after a reload, reads the pictures back from the computer by the paths the node saved", async () => {
    listen();
    const fetcher = vi.fn(async (_url: string) => new Response(new Uint8Array([137, 80, 78, 71]), { headers: { "Content-Type": "image/png" } }));
    vi.stubGlobal("fetch", fetcher);
    const copy = `${words}\n<attached_images>\npath:/Users/me/.persona/uploads/a.png\n</attached_images>`;
    await restoreWithdrawn(KEY, session, { send: send({ images: 1 }), items: [textItem(copy), imageItem({ mime: "image/png", lazy: true })] });
    expect(fetcher).toHaveBeenCalledOnce();
    expect(String(fetcher.mock.calls[0][0])).toContain("/machines/mac/file/download");
    expect(images()).toHaveLength(1);
    expect(events.filter((e) => e.type === "append")).toEqual([{ type: "append", text: words }]);
  });

  it("after a reload with no saved paths, takes the message's picture items", async () => {
    listen();
    await restoreWithdrawn(KEY, session, { send: send({ images: 1 }), items: [textItem(), imageItem({ mime: "image/png", data: picture.data })] });
    expect(images()).toEqual([expect.objectContaining(picture)]);
  });

  it("drops the stand-in words a picture-only message was sent with", async () => {
    listen();
    await restoreWithdrawn(KEY, session, { send: send({ text: "Please look at the image", images: 1, pictures: [picture] }), items: [textItem("Please look at the image")] });
    expect(events.filter((e) => e.type === "append")).toEqual([]);
    expect(images()).toHaveLength(1);
  });
});
