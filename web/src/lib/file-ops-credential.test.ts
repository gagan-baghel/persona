// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { credentialOwner, setToken } from "./api";
import { uploadToDir } from "./file-ops";

class FakeXHR {
  static last: FakeXHR;
  headers: Record<string, string> = {};
  status = 0;
  responseText = "";
  upload: { onprogress?: (e: { loaded: number; total: number; lengthComputable: boolean }) => void } = {};
  onload?: () => void;
  onerror?: () => void;
  onabort?: () => void;
  aborted = false;
  constructor() {
    FakeXHR.last = this;
  }
  open() {}
  setRequestHeader(k: string, v: string) {
    this.headers[k] = v;
  }
  getResponseHeader() {
    return null;
  }
  send() {}
  abort() {
    this.aborted = true;
    this.onabort?.();
  }
  answer(status: number, body: unknown) {
    this.status = status;
    this.responseText = JSON.stringify(body);
    this.onload?.();
  }
}

const file = (name: string, size = 10) => new File([new Uint8Array(size)], name);

afterEach(() => {
  setToken("");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("uploadToDir explicit FileCredential enforcement", () => {
  it("aborts before dispatch when an explicit credential has an empty token or retired auth context", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXHR);
    const send = vi.spyOn(FakeXHR.prototype, "send");

    setToken("");
    const emptyCred = uploadToDir("m", file("a.txt"), {
      dir: "/d",
      credential: { owner: credentialOwner(), token: "" },
    });
    const emptyCaught = emptyCred.catch((e: unknown) => e);
    expect(send).not.toHaveBeenCalled();
    await expect(emptyCaught).resolves.toMatchObject({ name: "AbortError" });

    setToken("active-token");
    const retiredCred = uploadToDir("m", file("b.txt"), {
      dir: "/d",
      credential: { owner: credentialOwner(), token: "active-token", isAuthContextCurrent: () => false },
    });
    const retiredCaught = retiredCred.catch((e: unknown) => e);
    expect(send).not.toHaveBeenCalled();
    await expect(retiredCaught).resolves.toMatchObject({ name: "AbortError" });
  });

  it("aborts an in-flight upload and suppresses progress/load when isAuthContextCurrent becomes false", async () => {
    vi.stubGlobal("XMLHttpRequest", FakeXHR);
    setToken("active-token");

    let progressCurrent = true;
    const seen: number[] = [];
    const p1 = uploadToDir("m", file("a.txt"), {
      dir: "/d",
      credential: { owner: credentialOwner(), token: "active-token", isAuthContextCurrent: () => progressCurrent },
      onProgress: (sent) => seen.push(sent),
    });
    const p1Caught = p1.catch((e: unknown) => e);
    const x1 = FakeXHR.last;
    x1.upload.onprogress?.({ loaded: 3, total: 10, lengthComputable: true });
    expect(seen).toEqual([3]);

    progressCurrent = false;
    x1.upload.onprogress?.({ loaded: 7, total: 10, lengthComputable: true });
    expect(seen).toEqual([3]);
    expect(x1.aborted).toBe(true);
    await expect(p1Caught).resolves.toMatchObject({ name: "AbortError" });

    let loadCurrent = true;
    const p2 = uploadToDir("m", file("b.txt"), {
      dir: "/d",
      credential: { owner: credentialOwner(), token: "active-token", isAuthContextCurrent: () => loadCurrent },
    });
    const p2Caught = p2.catch((e: unknown) => e);
    const x2 = FakeXHR.last;
    loadCurrent = false;
    x2.answer(200, { path: "/d/b.txt", name: "b.txt", size: 10 });
    expect(x2.aborted).toBe(true);
    await expect(p2Caught).resolves.toMatchObject({ name: "AbortError" });
  });
});
