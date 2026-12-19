// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("../../lib/use-fs-live", () => ({ useFsLive: () => {} }));
import { setToken } from "../../lib/api";
import { getState } from "../../lib/store";
import { t } from "../../i18n";
import { FilesPanel } from "./FilesPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
window.matchMedia = ((media: string) => ({
  matches: media.includes("max-width"),
  media,
  addEventListener() {},
  removeEventListener() {},
})) as unknown as typeof window.matchMedia;
HTMLElement.prototype.scrollTo ??= () => {};
HTMLElement.prototype.scrollIntoView ??= () => {};

type Deferred<T> = { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void };
const deferred = <T,>(): Deferred<T> => {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

let host: HTMLDivElement;
let root: Root;
const original = { features: getState().features, machines: getState().machines };

const flush = async () => {
  for (let i = 0; i < 12; i++) await act(async () => { await Promise.resolve(); });
};

const button = (label: string) =>
  [...document.querySelectorAll<HTMLButtonElement>("button")].find(
    (b) => b.textContent?.trim() === label || b.getAttribute("aria-label") === label,
  );

const setInput = async (input: HTMLInputElement, value: string) => {
  await act(async () => {
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    set.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await flush();
};

beforeEach(() => {
  localStorage.clear();
  setToken("synthetic-A");
  Object.assign(getState(), {
    features: ["file_edit", "file_write", "file_info"],
    machines: [
      { id: "m1", name: "Machine One", online: true, home: "/work", os: "linux" },
      { id: "m2", name: "Machine Two", online: true, home: "/work", os: "linux" },
      { id: "m3", name: "Machine Three", online: true, home: "/work", os: "linux" },
    ],
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  Object.assign(getState(), original);
  setToken("");
  vi.unstubAllGlobals();
});

describe("FilesPanel scope, FindResults, and retry state", () => {
  it("isolates cached listings and Git status when mid changes to another machine with the same cwd", async () => {
    const m2Fs = deferred<Response>();
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const u = new URL(String(input), "http://local.invalid");
      if (u.pathname.startsWith("/api/v1/machines/m1/fs")) {
        return Response.json({ path: "/work/repo", entries: [{ name: "m1-secret.txt", dir: false, size: 10 }], truncated: false });
      }
      if (u.pathname.startsWith("/api/v1/machines/m1/git/status")) {
        return Response.json({
          is_repo: true,
          ahead: 2,
          behind: 0,
          files: [{ path: "m1-secret.txt", status: "M", staged: false }],
          commits: [],
        });
      }
      if (u.pathname.startsWith("/api/v1/machines/m2/fs")) {
        return m2Fs.promise;
      }
      if (u.pathname.startsWith("/api/v1/machines/m2/git/status")) {
        return Response.json({ error: "not a git repository" }, { status: 500 });
      }
      return Response.json({});
    }));

    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/repo" onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain("m1-secret.txt");
    expect(host.textContent).toContain("↑2");

    // Switch mid to m2 with the identical cwd="/work/repo".
    await act(async () => root.render(<FilesPanel mid="m2" sid="s2" cwd="/work/repo" onClose={() => {}} />));
    await flush();

    // Before m2's /fs resolves, m1's listing and Git marks must NOT bleed into m2.
    expect(host.textContent).not.toContain("m1-secret.txt");
    expect(host.textContent).not.toContain("↑2");
    expect(host.textContent).toContain(t("session-filespanel.reading"));

    m2Fs.resolve(Response.json({ path: "/work/repo", entries: [{ name: "m2-only.txt", dir: false, size: 12 }], truncated: false }));
    await flush();
    expect(host.textContent).toContain("m2-only.txt");
    expect(host.textContent).not.toContain("m1-secret.txt");
    expect(host.textContent).not.toContain("↑2");
  });

  it("clears drill-in error to show loading while a Retry fetch is in flight", async () => {
    let calls = 0;
    const second = deferred<Response>();
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const u = new URL(String(input), "http://local.invalid");
      if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
      if (u.pathname.endsWith("/fs")) {
        calls++;
        if (calls === 1) return Response.json({ error: "temporary timeout" }, { status: 500 });
        return second.promise;
      }
      return Response.json({});
    }));

    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/retry-dir" onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain(t("session-filespanel.open_failed"));

    const retry = button(t("session-filespanel.retry"))!;
    expect(retry).toBeTruthy();
    await act(async () => retry.click());
    await flush();

    expect(host.textContent).not.toContain(t("session-filespanel.open_failed"));
    expect(host.textContent).toContain(t("session-filespanel.reading"));

    second.resolve(Response.json({ path: "/work/retry-dir", entries: [{ name: "recovered.txt", dir: false, size: 4 }], truncated: false }));
    await flush();
    expect(host.textContent).toContain("recovered.txt");
  });

  it("clears stale FindResults on scope change, clears prior error on cache hit, refreshes on reload, and supports retry", async () => {
    let m1FindCalls = 0;
    let m2FindCalls = 0;
    const m2Second = deferred<Response>();
    const m3Pending = deferred<Response>();

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const u = new URL(String(input), "http://local.invalid");
      if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
      if (u.pathname.endsWith("/fs")) {
        const dir = u.searchParams.get("path")!;
        return Response.json({ path: dir, entries: [{ name: "alpha.ts", dir: false, size: 5 }], truncated: false });
      }
      if (u.pathname.startsWith("/api/v1/machines/m1/fs/find")) {
        m1FindCalls++;
        const files = m1FindCalls === 1 ? ["alpha-m1.ts"] : ["alpha-m1.ts", "alpha-added.ts"];
        return Response.json({ cwd: u.searchParams.get("cwd"), files, truncated: false });
      }
      if (u.pathname.startsWith("/api/v1/machines/m2/fs/find")) {
        m2FindCalls++;
        if (m2FindCalls === 1) return Response.json({ error: "find failed on m2" }, { status: 500 });
        return m2Second.promise;
      }
      if (u.pathname.startsWith("/api/v1/machines/m3/fs/find")) {
        return m3Pending.promise;
      }
      return Response.json({});
    }));

    // 1. Search on m1 -> caches m1 results.
    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/find-scope" onClose={() => {}} />));
    await flush();
    const input = host.querySelector<HTMLInputElement>("input[type='search'], input")!;
    await setInput(input, "alpha");
    expect(host.querySelector('[data-testid="files-find"]')?.textContent).toContain("alpha-m1.ts");

    // 2. Click Reload while Find is open -> must bypass 60s cache and show newly added file.
    await act(async () => button(t("session-filespanel.more"))!.click());
    await flush();
    await act(async () => button(t("session-filespanel.reload"))!.click());
    await flush();
    expect(m1FindCalls).toBe(2);
    expect(host.querySelector('[data-testid="files-find"]')?.textContent).toContain("alpha-added.ts");

    // 3. Switch to m3 (uncached, pending) -> must NOT keep rendering m1's stale hits while loading.
    await act(async () => root.render(<FilesPanel mid="m3" sid="s3" cwd="/work/find-scope" onClose={() => {}} />));
    await flush();
    expect(host.textContent).not.toContain("alpha-m1.ts");
    expect(host.textContent).toContain(t("files-nav.finding"));

    // 4. Switch to m2 -> first fs/find fails -> Retry clears error and loads results.
    await act(async () => root.render(<FilesPanel mid="m2" sid="s2" cwd="/work/find-scope" onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain(t("files-nav.find_failed"));

    // 5. Switch from failed m2 back to cached m1 -> must clear m2's error and show m1's cached hits.
    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/find-scope" onClose={() => {}} />));
    await flush();
    expect(host.textContent).not.toContain(t("files-nav.find_failed"));
    expect(host.querySelector('[data-testid="files-find"]')?.textContent).toContain("alpha-added.ts");

    // 6. Switch back to m2 -> fails or retries cleanly via Retry button.
    m2FindCalls = 0;
    await act(async () => root.render(<FilesPanel mid="m2" sid="s2" cwd="/work/find-scope" onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain(t("files-nav.find_failed"));
    const retryBtn = button(t("session-filespanel.retry"))!;
    expect(retryBtn).toBeTruthy();
    await act(async () => retryBtn.click());
    await flush();
    expect(host.textContent).not.toContain(t("files-nav.find_failed"));
    expect(host.textContent).toContain(t("files-nav.finding"));
    m2Second.resolve(Response.json({ cwd: "/work/find-scope", files: ["alpha-m2.ts"], truncated: false }));
    await flush();
    expect(host.querySelector('[data-testid="files-find"]')?.textContent).toContain("alpha-m2.ts");
  });

  it("resets open file and navigated history immediately on mid change without fetching m1 files on m2", async () => {
    const requested: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const u = new URL(String(input), "http://local.invalid");
      requested.push(u.pathname + u.search);
      if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
      if (u.pathname.endsWith("/fs")) {
        const dir = u.searchParams.get("path")!;
        if (u.pathname.startsWith("/api/v1/machines/m1/fs") && dir === "/work/repo") {
          return Response.json({ path: dir, entries: [{ name: "sub", dir: true, size: 0 }, { name: "only-m1.txt", dir: false, size: 4 }], truncated: false });
        }
        return Response.json({ path: dir, entries: [{ name: "only-m2.txt", dir: false, size: 4 }], truncated: false });
      }
      if (u.pathname.endsWith("/file")) {
        const p = u.searchParams.get("path")!;
        return Response.json({ path: p, name: "only-m1.txt", size: 5, mime: "text/plain", text: "hello", next: 0, revision: "r1", truncated: false, is_dir: false });
      }
      return Response.json({});
    }));

    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/repo" onClose={() => {}} />));
    await flush();
    // Open only-m1.txt on m1.
    const fileBtn = host.querySelector<HTMLButtonElement>('button[title="/work/repo/only-m1.txt"]')!;
    expect(fileBtn).toBeTruthy();
    await act(async () => fileBtn.click());
    await flush();
    expect(host.querySelector('[data-testid="file-workbench"]')).toBeTruthy();

    requested.length = 0;
    await act(async () => root.render(<FilesPanel mid="m2" sid="s2" cwd="/work/repo" onClose={() => {}} />));
    await flush();

    expect(host.querySelector('[data-testid="file-workbench"]')).toBeNull();
    expect(requested.some((r) => r.startsWith("/api/v1/machines/m2/file"))).toBe(false);
    expect(host.textContent).toContain("only-m2.txt");
  });

  it("opens files from FindResults and FilesTree after switching mid on a mounted panel", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const u = new URL(String(input), "http://local.invalid");
      if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
      if (u.pathname.endsWith("/fs")) {
        const dir = u.searchParams.get("path")!;
        if (u.pathname.startsWith("/api/v1/machines/m1/fs")) {
          return Response.json({ path: dir, entries: [{ name: "m1-doc.txt", dir: false, size: 4 }], truncated: false });
        }
        return Response.json({ path: dir, entries: [{ name: "m2-doc.txt", dir: false, size: 4 }], truncated: false });
      }
      if (u.pathname.startsWith("/api/v1/machines/m2/fs/find")) {
        return Response.json({ cwd: u.searchParams.get("cwd"), files: ["m2-doc.txt"], truncated: false });
      }
      if (u.pathname.startsWith("/api/v1/machines/m2/file")) {
        const p = u.searchParams.get("path")!;
        return Response.json({ path: p, name: "m2-doc.txt", size: 7, mime: "text/plain", text: "m2 body", next: 0, revision: "r1", truncated: false, is_dir: false });
      }
      return Response.json({});
    }));

    // Mount in tree mode on m1, then switch mid to m2 on the same mounted FilesPanel.
    localStorage.setItem("persona.files.view", "tree");
    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/repo" onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain("m1-doc.txt");

    await act(async () => root.render(<FilesPanel mid="m2" sid="s2" cwd="/work/repo" onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain("m2-doc.txt");

    // 1. Clicking a file in FilesTree on m2 must open it (not write to m1's openState).
    const treeItem = host.querySelector<HTMLButtonElement>('button[title="/work/repo/m2-doc.txt"]')!;
    expect(treeItem).toBeTruthy();
    await act(async () => treeItem.click());
    await flush();
    expect(host.querySelector('[data-testid="file-workbench"]')).toBeTruthy();
    expect(host.textContent).toContain("m2 body");

    // Return to browser, search in FindResults on m2, and click the Find hit to open it.
    await act(async () => button(t("session-files-parts.back"))!.click());
    await flush();
    expect(host.querySelector('[data-testid="file-workbench"]')).toBeNull();
    const input = host.querySelector<HTMLInputElement>("input[type='search'], input")!;
    await setInput(input, "m2-doc");
    const hitBtn = host.querySelector<HTMLButtonElement>('[data-testid="files-find"] button')!;
    expect(hitBtn).toBeTruthy();
    await act(async () => hitBtn.click());
    await flush();
    expect(host.querySelector('[data-testid="file-workbench"]')).toBeTruthy();
    expect(host.textContent).toContain("m2 body");
  });

  it("falls back to cwd via startGone when kept path is 404 after mid change", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const u = new URL(String(input), "http://local.invalid");
      if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
      if (u.pathname.endsWith("/fs")) {
        const dir = u.searchParams.get("path")!;
        if (u.pathname.startsWith("/api/v1/machines/m2/fs") && dir === "/work/repo/gone-dir") {
          return Response.json({ error: "not found", code: "not_found" }, { status: 404 });
        }
        return Response.json({ path: dir, entries: [{ name: dir === "/work/repo" ? "cwd-root.txt" : "sub.txt", dir: false, size: 4 }], truncated: false });
      }
      return Response.json({});
    }));

    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/repo" path="/work/repo/gone-dir" kept onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain("sub.txt");

    // Switch mid to m2 where the kept path no longer exists (404 not_found).
    await act(async () => root.render(<FilesPanel mid="m2" sid="s2" cwd="/work/repo" path="/work/repo/gone-dir" kept onClose={() => {}} />));
    await flush();
    expect(host.textContent).toContain("cwd-root.txt");
    expect(host.textContent).not.toContain(t("session-filespanel.open_failed"));
  });
});
