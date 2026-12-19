// Photos of a meeting recorded in this browser (docs/web/web.md "Meetings", Photos): shown at once from this computer's
// copy, sent with the recording's second as a JPEG, said when they could not go up and sent again under their own id,
// and started again for another recording.
import { beforeEach, describe, expect, it, vi } from "vitest";

function harness() {
  const posts: { recording: string; body: Record<string, unknown> }[] = [];
  let n = 0;
  const deps = {
    encode: vi.fn(async (image: ImageBitmap | Blob) => (image instanceof Blob && image.type === "text/plain" ? Promise.reject(new Error("not an image")) : new Blob([new Uint8Array([0xff, 0xd8, 0xff])], { type: "image/jpeg" }))),
    post: vi.fn(async (recording: string, body: Record<string, unknown>) => void posts.push({ recording, body })),
    uuid: () => `0d3c2b1a-0000-4000-8000-00000000000${++n}`,
    objectURL: vi.fn(() => `blob:photo-${n}`),
    revoke: vi.fn(),
  };
  return { deps, posts };
}

beforeEach(() => vi.resetModules());

describe("a meeting's photos", () => {
  it("are shown at once, then sent as a JPEG at the recording's second", async () => {
    const h = harness();
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);
    let shown: string[] = [];
    p.subscribePhotos(() => (shown = p.livePhotos().map((x) => x.state)));
    const sent = p.addPhoto("rec-1", 12.34, new Blob(["png"], { type: "image/png" }));
    expect(await sent).toBe(true);
    expect(shown).toEqual(["sent"]);
    expect(h.posts).toEqual([{ recording: "rec-1", body: { id: "0d3c2b1a-0000-4000-8000-000000000001", at: 12.3, mime: "image/jpeg", data: "/9j/" } }]);
    expect(p.photosRecording()).toBe("rec-1");
  });

  it("say when one could not go up, and send it again under its own id", async () => {
    const h = harness();
    h.deps.post.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);
    await p.addPhoto("rec-1", 3, new Blob(["png"], { type: "image/png" }));
    const [photo] = p.livePhotos();
    expect(photo.state).toBe("failed");
    await p.retryPhoto(photo.id);
    expect(p.livePhotos()[0].state).toBe("sent");
    expect(h.posts.map((x) => x.body.id)).toEqual([photo.id]);
  });

  it("leave out what isn't an image, and say so until dismissed", async () => {
    const h = harness();
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);
    expect(await p.addPhoto("rec-1", 3, new Blob(["hello"], { type: "text/plain" }))).toBe(false);
    expect(p.livePhotos()).toEqual([]);
    expect(p.unusableImages()).toBe(1);
    expect(h.deps.post).not.toHaveBeenCalled();
    p.dismissUnusable();
    expect(p.unusableImages()).toBe(0);
  });

  it("send a photo made while another meeting began to its own meeting, shown in neither strip", async () => {
    const h = harness();
    let finish: (b: Blob) => void = () => {};
    h.deps.encode.mockImplementationOnce(() => new Promise<Blob>((r) => (finish = r)));
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);
    const old = p.addPhoto("rec-1", 3, new Blob(["png"], { type: "image/png" }));
    await p.addPhoto("rec-2", 1, new Blob(["png"], { type: "image/png" }));
    finish(new Blob([new Uint8Array([0xff, 0xd8, 0xff])], { type: "image/jpeg" }));
    expect(await old).toBe(true);
    await new Promise((r) => setTimeout(r, 0));
    expect(p.livePhotos().map((x) => x.state)).toEqual(["sent"]);
    expect(h.posts.map((x) => x.recording).sort()).toEqual(["rec-1", "rec-2"]);
  });

  it("start again for another recording, letting this computer's copies go", async () => {
    const h = harness();
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);
    await p.addPhoto("rec-1", 3, new Blob(["png"], { type: "image/png" }));
    const first = p.livePhotos()[0].url;
    await p.addPhoto("rec-2", 1, new Blob(["png"], { type: "image/png" }));
    expect(h.deps.revoke).toHaveBeenCalledWith(first);
    expect(p.livePhotos()).toHaveLength(1);
    expect(p.photosRecording()).toBe("rec-2");
  });

  it("notifies subscribers immediately when switching recordings revokes previous object URLs", async () => {
    const h = harness();
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);
    await p.addPhoto("rec-1", 3, new Blob(["png"], { type: "image/png" }));
    await p.addPhoto("rec-1", 4, new Blob(["bad"], { type: "text/plain" }));
    const revokedUrl = p.livePhotos()[0].url;
    expect(p.unusableImages()).toBe(1);

    let snapshot = { recording: p.photosRecording(), urls: p.livePhotos().map((x) => x.url), unusable: p.unusableImages() };
    p.subscribePhotos(() => {
      snapshot = { recording: p.photosRecording(), urls: p.livePhotos().map((x) => x.url), unusable: p.unusableImages() };
    });

    let finishEncode!: (b: Blob) => void;
    h.deps.encode.mockImplementationOnce(() => new Promise<Blob>((r) => { finishEncode = r; }));
    const next = p.addPhoto("rec-2", 1, new Blob(["png"], { type: "image/png" }));

    // As soon as rec-2 revokes rec-1's object URLs, subscribers must observe the cleared state rather than revoked URLs.
    expect(h.deps.revoke).toHaveBeenCalledWith(revokedUrl);
    expect(snapshot).toEqual({ recording: "rec-2", urls: [], unusable: 0 });

    finishEncode(new Blob([new Uint8Array([0xff, 0xd8, 0xff])], { type: "image/jpeg" }));
    await expect(next).resolves.toBe(true);
  });

  it("settles without rejecting if reading a superseded recording's encoded JPEG fails", async () => {
    const h = harness();
    let finishEncode!: (b: Blob) => void;
    h.deps.encode.mockImplementationOnce(() => new Promise<Blob>((r) => { finishEncode = r; }));
    const p = await import("./meeting-photos");
    p.setPhotoDeps(h.deps);

    const old = p.addPhoto("rec-1", 3, new Blob(["png"], { type: "image/png" }));
    await p.addPhoto("rec-2", 1, new Blob(["png"], { type: "image/png" }));

    const unreadable = new Blob([new Uint8Array([0xff, 0xd8, 0xff])], { type: "image/jpeg" });
    unreadable.arrayBuffer = () => Promise.reject(new Error("blob read failed"));
    finishEncode(unreadable);

    await expect(old).resolves.toBe(true);
    expect(p.photosRecording()).toBe("rec-2");
    expect(p.unusableImages()).toBe(0);
  });
});
