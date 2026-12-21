// @vitest-environment jsdom
import { Blob as NativeBlob, File as NativeFile } from "node:buffer";
import { IDBFactory, IDBObjectStore } from "fake-indexeddb";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Attachment } from "./composer-images";
import { hasImageDraft, imageDraftPrefix } from "./composer-images-index";
import { noEdits, type EditState } from "./image-edit";

const key = "hub/chat";
const other = "hub/other";
const edits = { ...noEdits(), turns: 1 };
const state: EditState = { edits, history: { past: [noEdits()], future: [{ ...edits, turns: 2 }] } };
let images: typeof import("./composer-images");
let api: typeof import("./api");
let deletions: typeof import("./conversation-deleted");
let factory: IDBFactory;
let urls: Map<string, Blob>;
let serial: number;
const revoke = vi.fn((url: string) => urls.delete(url));

async function reload() {
  vi.resetModules();
  images = await import("./composer-images");
  api = await import("./api");
  deletions = await import("./conversation-deleted");
}

beforeEach(async () => {
  localStorage.clear();
  factory = new IDBFactory();
  urls = new Map();
  serial = 0;
  revoke.mockClear();
  vi.stubGlobal("indexedDB", factory);
  // Node's blobs support structured clone, like browser blobs. jsdom's do not.
  vi.stubGlobal("Blob", NativeBlob);
  vi.stubGlobal("File", NativeFile);
  URL.createObjectURL = (blob) => {
    const url = `blob:draft/${++serial}`;
    if (blob instanceof Blob) urls.set(url, blob);
    return url;
  };
  URL.revokeObjectURL = revoke;
  await reload();
  api.setToken("draft-owner");
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function picture(name = "draft.png", data = "pixels", edited?: Attachment["edited"], original?: Blob) {
  return images.fromDraftImage({ name, mime: "image/png", data: btoa(data) }, undefined, edited, original);
}

async function saved(draftKey = key) {
  await vi.waitFor(() => expect(hasImageDraft(draftKey)).toBe(true));
}

async function records(): Promise<{ draftKey: string; images: { data: string; edited?: { source: Blob } }[] }[]> {
  return new Promise((resolve, reject) => {
    const open = factory.open(imageDraftPrefix + "db");
    open.onerror = () => reject(open.error);
    open.onsuccess = () => {
      const db = open.result;
      const request = db.transaction("drafts").objectStore("drafts").getAll();
      request.onerror = () => { db.close(); reject(request.error); };
      request.onsuccess = () => { db.close(); resolve(request.result); };
    };
  });
}

function pause() {
  let resume!: () => void;
  const ready = new Promise<void>((resolve) => { resume = resolve; });
  return { ready, resume };
}

describe("composer image draft persistence", () => {
  it("does no IndexedDB work when opening a chat with no saved images", async () => {
    const open = vi.spyOn(factory, "open");
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key)).toEqual([]);
    expect(open).not.toHaveBeenCalled();
  });

  it("round-trips the preview, original bytes, edits, and undo and redo history after reload", async () => {
    const source = picture("before.png", "unedited pixels");
    const fetchBlob = vi.fn(async (url: string) => new Response(urls.get(url)));
    vi.stubGlobal("fetch", fetchBlob);
    const edited = picture("cropped.png", "cropped pixels", { source: source.url, ...state });
    const original = new Blob(["full-size pixels"], { type: "image/png" });
    const picked = picture("picked.png", "resized pixels", undefined, original);
    images.setComposerImages(key, [edited, picked]);
    await saved();
    expect(fetchBlob).toHaveBeenCalledExactlyOnceWith(source.url);
    const [stored] = await records();
    expect(JSON.stringify(stored)).not.toContain("blob:");
    expect(JSON.stringify(stored)).not.toContain("draft-owner");
    expect(await stored.images[0].edited?.source.text()).toBe("unedited pixels");

    await reload();
    expect(images.getComposerImages(key)).toEqual([]);
    await images.hydrateComposerImages(other);
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(other)).toEqual([]);
    const [restored, restoredPick] = images.getComposerImages(key);
    expect(restored).toMatchObject({ id: edited.id, name: edited.name, data: edited.data, edited: state });
    expect(restored.url).not.toBe(edited.url);
    expect(restored.edited?.source).not.toBe(source.url);
    expect(await urls.get(restored.url)?.text()).toBe("cropped pixels");
    expect(await urls.get(restored.edited!.source)?.text()).toBe("unedited pixels");
    expect(await urls.get(restoredPick.url)?.text()).toBe("full-size pixels");
    expect(restoredPick.data).toBe(picked.data);
  });

  it("keeps a long picture's slices with its one tile across a reload, and drops them all with it (#35106)", async () => {
    const slices = ["top", "middle", "bottom"].map((part) => ({ mime: "image/jpeg", data: btoa(part) }));
    const original = new Blob(["the whole capture"], { type: "image/png" });
    const long: Attachment = { ...picture("capture.png", "top", undefined, original), mime: "image/jpeg", slices, sliceTotal: 4 };
    images.setComposerImages(key, [long, picture()]);
    await saved();
    await reload();
    await images.hydrateComposerImages(key);
    const [restored, plain] = images.getComposerImages(key);
    expect(restored).toMatchObject({ id: long.id, data: slices[0].data, slices, sliceTotal: 4 });
    expect(await urls.get(restored.url)?.text()).toBe("the whole capture");
    expect(images.attachmentPictures(restored)).toEqual(slices);
    expect(images.attachmentPictures(plain)).toEqual([{ mime: "image/png", data: plain.data }]);
    expect(plain.slices).toBeUndefined();

    images.setComposerImages(key, [plain]);
    await vi.waitFor(async () => expect((await records())[0]?.images).toHaveLength(1));
    expect(JSON.stringify(await records())).not.toContain(slices[1].data);
  });

  it("numbers a comment's picture after every slice sent before it (#35218)", async () => {
    const { withQuoteBlock } = await import("./drafts");
    const slices = ["1", "2", "3", "4", "5", "6"].map((part) => ({ mime: "image/jpeg", data: btoa(part) }));
    const long: Attachment = { ...picture("capture.png", "1"), mime: "image/jpeg", slices, sliceTotal: 6 };
    const sent = [long];
    expect(images.sentPictureCount(sent)).toBe(6);
    expect(images.sentPictureCount([long, picture()])).toBe(7);
    const comment = { text: "the chart", comment: { body: "Why does it dip?" }, images: [{ id: "c1", name: "drawn.png", mime: "image/png", data: btoa("drawn") }] };
    const body = withQuoteBlock([comment], "Look at these", images.sentPictureCount(sent));
    expect(body).toContain("Attached images for this comment (positions in this message): 7");
    expect(body).not.toContain("positions in this message): 2");
  });

  it("never replaces a long picture with a markup edit, so its slices stay (#35218)", () => {
    const slices = ["top", "bottom"].map((part) => ({ mime: "image/jpeg", data: btoa(part) }));
    const long: Attachment = { ...picture("capture.png", "top"), mime: "image/jpeg", slices, sliceTotal: 2 };
    const plain = picture("photo.png", "photo");
    expect(images.canMarkUp(long)).toBe(false);
    expect(images.canMarkUp(plain)).toBe(true);
    const edit = images.fromDraftImage({ name: "capture.png", mime: "image/png", data: btoa("marked up") }, long.id);
    const kept = images.withMarkedUp([long, plain], long.id, edit);
    expect(kept[0]).toBe(long);
    expect(kept[0].slices).toEqual(slices);
    expect(kept[0].sliceTotal).toBe(2);
    expect(images.attachmentPictures(kept[0])).toEqual(slices);
    const editedPlain = images.fromDraftImage({ name: "photo.png", mime: "image/png", data: btoa("marked") }, plain.id);
    expect(images.withMarkedUp([long, plain], plain.id, editedPlain)[1]).toBe(editedPlain);
  });

  it("moves the markup stage among the pictures it shows when one is removed (#35244)", () => {
    const sliced = (name: string): Attachment => ({ ...picture(name, name), mime: "image/jpeg", slices: [{ mime: "image/jpeg", data: btoa(name) }, { mime: "image/jpeg", data: btoa(name + "2") }], sliceTotal: 2 });
    const [long1, long2, p0, p1, p2] = [sliced("long1"), sliced("long2"), picture("p0", "p0"), picture("p1", "p1"), picture("p2", "p2")];
    const tray = [long1, long2, p0, p1, p2];
    expect(images.stageAfterRemove(tray, p0.id)).toBe(p1.id);
    expect(images.stageAfterRemove(tray, p2.id)).toBe(p1.id);
    expect(images.stageAfterRemove(tray, long1.id)).toBe(p0.id);
    expect(images.stageAfterRemove([long1, p0], p0.id)).toBeUndefined();
    // the current picture stays when another goes, and the stage never lands on a long one
    for (const gone of tray) {
      const after = images.stageAfterRemove(tray, gone.id);
      expect([long1.id, long2.id]).not.toContain(after);
    }
    expect(images.stageOnAdd(long1)).toBeUndefined();
    expect(images.stageOnAdd(p0)).toBe(p0.id);
  });

  it("keeps the synchronous marker when only the saved draft survives a reload", async () => {
    images.setComposerImages(key, [picture()]);
    await saved();
    await reload();
    expect(images.getComposerImages(key)).toEqual([]);
    expect(hasImageDraft(key)).toBe(true);
  });

  it.each(["remove", "send"] as const)("deletes the saved record after %s and releases the preview", async (action) => {
    const draft = picture();
    images.setComposerImages(key, [draft]);
    await saved();
    if (action === "remove") images.setComposerImages(key, []);
    else images.takeComposerImages(key, [draft])(false);

    expect(revoke).toHaveBeenCalledExactlyOnceWith(draft.url);
    expect(images.getComposerImages(key)).toEqual([]);
    await vi.waitFor(async () => expect(await records()).toEqual([]));
    expect(hasImageDraft(key)).toBe(false);
    await reload();
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key)).toEqual([]);
  });

  it("deletes a conversation's saved images even if its composer has never mounted since reload", async () => {
    images.setComposerImages(key, [picture()]);
    images.setComposerImages(other, [picture()]);
    await Promise.all([saved(), saved(other)]);
    await reload();
    deletions.rememberConversationDeleted("hub", "chat");
    await vi.waitFor(async () => expect((await records()).map((draft) => draft.draftKey)).toEqual([other]));
    expect(hasImageDraft(key)).toBe(false);
    expect(hasImageDraft(other)).toBe(true);
  });

  it("retires stored images before the replacement account hydrates a draft with the same key", async () => {
    images.setComposerImages(key, [picture("previous.png")]);
    await saved();
    await reload();
    api.setToken("replacement");
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key)).toEqual([]);
    await vi.waitFor(async () => expect(await records()).toEqual([]));
    expect(hasImageDraft(key)).toBe(false);
    api.setToken("draft-owner");
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key)).toEqual([]);
  });

  it("clears live and in-flight images on a new sign-in with the same credential", async () => {
    const inFlight = picture();
    const visible = picture("visible.png");
    images.setComposerImages(key, [inFlight]);
    await saved();
    const settle = images.takeComposerImages(key, [inFlight]);
    images.setComposerImages(other, [visible]);
    await saved(other);
    api.setPairedToken("draft-owner");
    settle(true);
    expect(images.getComposerImages(key)).toEqual([]);
    expect(images.getComposerImages(other)).toEqual([]);
    expect(revoke.mock.calls.flat()).toEqual(expect.arrayContaining([inFlight.url, visible.url]));
    await vi.waitFor(async () => expect(await records()).toEqual([]));
  });

  it.each(["add", "clear", "send", "delete", "credential", "scope"] as const)(
    "discards a hydration result when %s supersedes it, including URLs already allocated",
    async (action) => {
      images.setComposerImages(key, [picture()]);
      await saved();
      await reload();
      const disk = await import("./composer-images-idb");
      const read = disk.readImageDraft;
      const allocated = pause(), finish = pause();
      let hydrated: Attachment[] = [];
      vi.spyOn(disk, "readImageDraft").mockImplementationOnce(async (...args) => {
        hydrated = await read(...args);
        allocated.resume();
        await finish.ready;
        return hydrated;
      });
      const loading = images.hydrateComposerImages(key);
      await allocated.ready;
      const fresh = action === "add" ? [picture("new.png")] : [];
      switch (action) {
        case "add": case "clear": images.setComposerImages(key, fresh); break;
        case "send": images.takeComposerImages(key, [])(false); break;
        case "delete": deletions.rememberConversationDeleted("hub", "chat"); break;
        case "credential": api.setToken("replacement"); break;
        case "scope": deletions.clearConversationDeletions(); break;
      }
      finish.resume();
      await loading;
      expect(hydrated).toHaveLength(1);
      expect(revoke).toHaveBeenCalledWith(hydrated[0].url);
      expect(images.getComposerImages(key)).toEqual(fresh);
      if (action === "add") {
        await vi.waitFor(async () => expect((await records())[0].images[0].data).toBe(fresh[0].data));
      } else if (action !== "scope") {
        await vi.waitFor(async () => expect(await records()).toEqual([]));
      }
    },
  );

  it("evicts the oldest live copy as well as its disk record under the memory draft bound", async () => {
    images.setComposerImageMemoryLimitsForTests({ maxDrafts: 1 });
    const blob = new Blob([new Uint8Array(26 * 1024 * 1024)], { type: "image/png" });
    const first = picture("old.png", "old", undefined, blob);
    images.setComposerImages(key, [first]);
    await saved();
    const fresh = [picture("new.png", "new", undefined, blob)];
    images.setComposerImages(other, fresh);
    await saved(other);
    expect((await records()).map((draft) => draft.draftKey)).toEqual([other]);
    expect(hasImageDraft(key)).toBe(false);
    expect(images.getComposerImages(key)).toEqual([]);
    expect(images.getComposerImages(other)).toEqual(fresh);
    expect(revoke).toHaveBeenCalledWith(first.url);
  });

  it("keeps a newer write when an earlier edit is still fetching its original", async () => {
    const disk = await import("./composer-images-idb");
    const write = disk.writeImageDraft;
    const fetching = pause(), finishFetch = pause(), written = pause();
    vi.spyOn(disk, "writeImageDraft").mockImplementationOnce(async (...args) => {
      await write(...args);
      written.resume();
    });
    vi.stubGlobal("fetch", vi.fn(async () => {
      fetching.resume();
      await finishFetch.ready;
      return new Response(new Blob(["original"]));
    }));
    images.setComposerImages(key, [picture("edited.png", "old", { source: picture().url, ...state })]);
    await fetching.ready;
    const next = picture("new.png", "new");
    images.setComposerImages(key, [next]);
    await saved();
    finishFetch.resume();
    await written.ready;
    expect((await records())[0].images[0].data).toBe(next.data);
    expect(images.getComposerImages(key)).toEqual([next]);
  });

  it("keeps the latest images in memory when a write exceeds quota", async () => {
    images.setComposerImages(key, [picture("old.png")]);
    await saved();
    const put = vi.spyOn(IDBObjectStore.prototype, "put").mockImplementationOnce(() => {
      throw new DOMException("Quota exceeded", "QuotaExceededError");
    });
    const next = picture("new.png");
    images.setComposerImages(key, [next]);
    await vi.waitFor(async () => expect(await records()).toEqual([]));
    expect(put).toHaveBeenCalledOnce();
    expect(hasImageDraft(key)).toBe(false);
    expect(images.getComposerImages(key)).toEqual([next]);
  });

  it("keeps an image in memory even when IndexedDB access is unavailable", async () => {
    const open = vi.spyOn(factory, "open").mockImplementation(() => {
      throw new DOMException("Storage unavailable", "SecurityError");
    });
    const draft = picture();
    images.setComposerImages(key, [draft]);
    await vi.waitFor(() => expect(open).toHaveBeenCalled());
    expect(images.getComposerImages(key)).toEqual([draft]);
    expect(hasImageDraft(key)).toBe(false);
    vi.stubGlobal("indexedDB", undefined);
    const next = picture("new.png");
    images.setComposerImages(key, [next]);
    await vi.dynamicImportSettled();
    expect(images.getComposerImages(key)).toEqual([next]);
  });

  it.each(["clear", "send"] as const)("clears the localStorage marker synchronously on %s so immediate reload never resurrects the image", async (action) => {
    const draft = picture("ephemeral.png");
    images.setComposerImages(key, [draft]);
    await saved();
    expect(hasImageDraft(key)).toBe(true);

    // Clear or send optimistically: marker must disappear synchronously before any async IDB transaction runs.
    if (action === "clear") images.setComposerImages(key, []);
    else images.takeComposerImages(key, [draft]);
    expect(hasImageDraft(key)).toBe(false);

    // Simulating an immediate page reload before IDB delete finishes must not resurrect the cleared image.
    await reload();
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key)).toEqual([]);
  });

  it("moves disk-backed unhydrated image drafts across carryDraft key changes", async () => {
    images.setComposerImages("cached/main", [picture("disk-carried.png", "carried-bytes")]);
    await saved("cached/main");

    // Simulate reload where cached/main has not hydrated into memory yet, then carryDraft re-addresses it.
    await reload();
    expect(images.getComposerImages("cached/main")).toEqual([]);
    expect(hasImageDraft("cached/main")).toBe(true);

    images.moveComposerImages("cached/main", "current/main");
    await vi.waitFor(() => expect(images.getComposerImages("current/main").map((img) => img.name)).toEqual(["disk-carried.png"]));
    await vi.waitFor(() => expect(hasImageDraft("current/main")).toBe(true));
    expect(hasImageDraft("cached/main")).toBe(false);
    expect((await records()).map((r) => r.draftKey)).toEqual(["current/main"]);
  });

  it("preserves the target's disk-backed images when a carry starts before target hydration", async () => {
    images.setComposerImages("cached/main", [picture("from-cached.png", "cached")]);
    images.setComposerImages("current/main", [picture("already-current.png", "current")]);
    await Promise.all([saved("cached/main"), saved("current/main")]);
    await reload();

    images.moveComposerImages("cached/main", "current/main");

    await vi.waitFor(() => expect(images.getComposerImages("current/main").some((img) => img.name === "from-cached.png")).toBe(true));
    expect(images.getComposerImages("current/main").map((img) => img.name).sort()).toEqual(["already-current.png", "from-cached.png"]);
    await vi.waitFor(async () => {
      const current = (await records()).find((record) => record.draftKey === "current/main");
      expect(current?.images.map((image) => image.data).sort()).toEqual([btoa("cached"), btoa("current")].sort());
    });
    expect(hasImageDraft("cached/main")).toBe(false);
  });

  it("re-hydrates cleanly after deletion scope changes leave a stale in-memory entry", async () => {
    images.setComposerImages(key, [picture("survives.png")]);
    await saved();
    deletions.clearConversationDeletions();
    expect(images.getComposerImages(key)).toEqual([]);

    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key).map((img) => img.name)).toEqual(["survives.png"]);
  });

  it("drops cached images when another tab removes the presence marker via storage event", async () => {
    const draft = picture("shared.png");
    images.setComposerImages(key, [draft]);
    await saved();
    expect(images.getComposerImages(key)).toHaveLength(1);

    const marker = `${imageDraftPrefix}${key}`;
    localStorage.removeItem(marker);
    window.dispatchEvent(new StorageEvent("storage", { key: marker, oldValue: "owner", newValue: null }));

    expect(images.getComposerImages(key)).toEqual([]);
    expect(revoke).toHaveBeenCalledWith(draft.url);
  });

  it("honors another tab's removal while a replacement disk write is pending", async () => {
    images.setComposerImages(key, [picture("before-pending.png")]);
    await saved();
    const disk = await import("./composer-images-idb");
    const write = disk.writeImageDraft;
    const started = pause();
    const held = pause();
    const finished = pause();
    vi.spyOn(disk, "writeImageDraft").mockImplementationOnce(async (...args) => {
      started.resume();
      await held.ready;
      try { return await write(...args); }
      finally { finished.resume(); }
    });
    const next = picture("pending-replacement.png");
    images.setComposerImages(key, [next]);
    await started.ready;

    const marker = `${imageDraftPrefix}${key}`;
    localStorage.removeItem(marker);
    window.dispatchEvent(new StorageEvent("storage", { key: marker, oldValue: "owner", newValue: null }));

    expect(images.getComposerImages(key)).toEqual([]);
    expect(revoke).toHaveBeenCalledWith(next.url);
    held.resume();
    await finished.ready;
    expect(hasImageDraft(key)).toBe(false);

    await reload();
    await images.hydrateComposerImages(key);
    expect(images.getComposerImages(key)).toEqual([]);
  });
});
