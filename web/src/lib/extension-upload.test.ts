// Files from the user (#29546): checked against the page's declaration before anything goes up, then uploaded in the
// chunks the hub asks for and dropped again when one fails.
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { actUI } from "./extension-ui";
import { readAction } from "./extension-ui-read";
import { sizeText, uploadFiles, uploadProblem, type UploadSpec } from "./extension-upload";

const spec: UploadSpec = { accept: [".epub", ".txt"], max_bytes: 10, max_files: 2 };

beforeAll(async () => {
  await initI18n("en");
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("checking the files first", () => {
  it("says why files cannot go, and nothing when they can", () => {
    expect(uploadProblem(spec, [{ name: "a.EPUB", size: 10 }, { name: "b.txt", size: 0 }])).toBeNull();
    expect(uploadProblem(spec, [{ name: "a.pdf", size: 1 }])).toBe("a.pdf isn't one of the types this page takes (.epub, .txt)");
    expect(uploadProblem(spec, [{ name: "a.txt", size: 11 }])).toBe("a.txt is larger than 10 B");
    expect(uploadProblem(spec, [{ name: "a.txt", size: 1 }, { name: "b.txt", size: 1 }, { name: "c.txt", size: 1 }])).toBe("Choose at most 2 files");
    expect(uploadProblem({ accept: [".txt"], max_bytes: 10 }, [{ name: "a.txt", size: 1 }, { name: "b.txt", size: 1 }])).toBe("Choose at most 1 file");
    expect(uploadProblem(spec, [{ name: "txt", size: 1 }])).not.toBeNull();
  });

  it("writes a limit in its largest whole unit", () => {
    expect([12, 2048, 200 << 20, 1 << 30].map(sizeText)).toEqual(["12 B", "2 KB", "200 MB", "1 GB"]);
  });

  it("reads a button's upload", () => {
    expect(readAction({ id: "import", upload: true })).toEqual({ id: "import", upload: true });
    expect(readAction({ id: "import", upload: "yes" })).toEqual({ id: "import" });
  });
});

describe("uploading", () => {
  function hub(fail?: (url: string) => boolean) {
    const calls: { method: string; url: string; body: string }[] = [];
    vi.stubGlobal("localStorage", { getItem: () => "t", setItem: () => {}, removeItem: () => {} });
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const body = init.body instanceof Blob ? await init.body.text() : String(init.body ?? "");
      calls.push({ method: init.method ?? "GET", url, body });
      if (fail?.(url)) return new Response(JSON.stringify({ error: "disk full", code: "internal" }), { status: 500 });
      if (url.endsWith("/uploads")) return new Response(JSON.stringify({ id: `up_${calls.length}`, chunk_bytes: 1 }));
      return new Response(JSON.stringify({ received: 0, toast: "ok" }));
    });
    return calls;
  }

  it("sends each file in the hub's chunks, then the action with the uploads", async () => {
    const calls = hub();
    const progress: number[] = [];
    // chunk_bytes 1 is raised to 64 KiB: a 70 KiB file goes in two chunks
    const big = new File(["x".repeat(70 << 10)], "big.txt");
    const ids = await uploadFiles("bookshelf", "shelf", [new File(["hi"], "a.txt"), big], { onProgress: (p) => progress.push(p.sent) });
    expect(ids).toEqual(["up_1", "up_3"]);
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "POST /api/v1/extensions/bookshelf/-/ui/shelf/uploads",
      "PUT /api/v1/extensions/bookshelf/-/uploads/up_1?offset=0",
      "POST /api/v1/extensions/bookshelf/-/ui/shelf/uploads",
      "PUT /api/v1/extensions/bookshelf/-/uploads/up_3?offset=0",
      `PUT /api/v1/extensions/bookshelf/-/uploads/up_3?offset=${64 << 10}`,
    ]);
    expect(JSON.parse(calls[0].body)).toEqual({ name: "a.txt", size: 2 });
    expect(calls[1].body).toBe("hi");
    expect(progress.at(-1)).toBe(2 + (70 << 10));
    await actUI("bookshelf", "shelf", "import", { uploads: ids });
    expect(JSON.parse(calls.at(-1)!.body)).toMatchObject({ action: "import", uploads: ["up_1", "up_3"] });
  });

  it("drops what went up when a chunk fails", async () => {
    const calls = hub((url) => url.includes("up_3?"));
    await expect(uploadFiles("bookshelf", "shelf", [new File(["a"], "a.txt"), new File(["b"], "b.txt")])).rejects.toThrow();
    await new Promise((r) => setTimeout(r, 0));
    expect(calls.filter((c) => c.method === "DELETE").map((c) => c.url).sort()).toEqual([
      "/api/v1/extensions/bookshelf/-/uploads/up_1",
      "/api/v1/extensions/bookshelf/-/uploads/up_3",
    ]);
  });
});
