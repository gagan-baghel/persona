// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setToken } from "../../lib/api";
import type { Machine } from "../../lib/types";
import { FileBrowserPanel } from "./FileBrowserPanel";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  const kept = new Map<string, string>();
  g.localStorage = {
    getItem: (k: string) => kept.get(k) ?? null,
    setItem: (k: string, v: string) => void kept.set(k, v),
    removeItem: (k: string) => void kept.delete(k),
  };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function setNativeValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
  setter?.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

class FakeXHR {
  static instances: FakeXHR[] = [];
  static deferAbort = false;
  method = "";
  url = "";
  headers: Record<string, string> = {};
  status = 0;
  responseText = "";
  aborted = false;
  upload: { onprogress: ((e: ProgressEvent) => void) | null } = { onprogress: null };
  onload: (() => void) | null = null;
  onabort: (() => void) | null = null;
  onerror: (() => void) | null = null;

  open(method: string, url: string) {
    this.method = method;
    this.url = url;
    FakeXHR.instances.push(this);
  }
  setRequestHeader(k: string, v: string) {
    this.headers[k] = v;
  }
  send(_body: unknown) {}
  abort() {
    this.aborted = true;
    if (FakeXHR.deferAbort) {
      queueMicrotask(() => this.onabort?.());
    } else {
      this.onabort?.();
    }
  }
}

let host: HTMLDivElement;
let root: Root;

const machineA: Machine = { id: "m1", name: "Alpha", online: true };

beforeEach(() => {
  FakeXHR.instances = [];
  FakeXHR.deferAbort = false;
  setToken("tok-test");
  vi.stubGlobal("XMLHttpRequest", FakeXHR);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("FileBrowserPanel async races and scope isolation", () => {
  it("aborts in-flight preview fetch when entering a subfolder so stale content cannot repopulate", async () => {
    let previewSignal: AbortSignal | undefined;
    let resolvePreview: ((res: Response) => void) | null = null;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/files/roots")) {
          return Promise.resolve(json({ home: "/home/dev", os: "linux", roots: [] }));
        }
        if (url.includes("/files/list")) {
          const reqPath = new URL(url, "http://localhost").searchParams.get("path") ?? "~";
          if (reqPath === "/home/dev/sub") {
            return Promise.resolve(json({
              path: "/home/dev/sub",
              canonical_path: "/home/dev/sub",
              parent: "/home/dev",
              total: 0,
              entries: [],
            }));
          }
          return Promise.resolve(json({
            path: "/home/dev",
            canonical_path: "/home/dev",
            parent: "/home",
            total: 2,
            entries: [
              { name: "sub", path: "/home/dev/sub", kind: "dir", size: 4096, mode: "drwxr-xr-x", perm: 0o755 },
              { name: "slow.txt", path: "/home/dev/slow.txt", kind: "file", size: 12, mode: "-rw-r--r--", perm: 0o644 },
            ],
          }));
        }
        if (url.includes("/files/preview")) {
          previewSignal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolvePreview = resolve;
          });
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<FileBrowserPanel machines={[machineA]} />));
    await flush();

    // Start slow file preview, then navigate into subfolder before preview responds.
    const fileRow = host.querySelector<HTMLButtonElement>('[data-testid="file-entry-slow.txt"]');
    const dirRow = host.querySelector<HTMLButtonElement>('[data-testid="file-entry-sub"]');
    expect(fileRow).not.toBeNull();
    expect(dirRow).not.toBeNull();

    await act(async () => fileRow!.click());
    expect(previewSignal).toBeDefined();
    expect(previewSignal?.aborted).toBe(false);

    await act(async () => dirRow!.click());
    await flush();
    expect(previewSignal?.aborted).toBe(true);

    // Even if the transport resolves late, stale preview must not appear.
    await act(async () => {
      resolvePreview?.(json({
        path: "/home/dev/slow.txt",
        canonical_path: "/home/dev/slow.txt",
        name: "slow.txt",
        size: 12,
        mode: "-rw-r--r--",
        perm: 0o644,
        mtime: "2026-11-20T00:00:00Z",
        mime: "text/plain",
        revision: "r1",
        text: "STALE_PREVIEW_TEXT\n",
        bytes_read: 19,
        max_bytes: 262144,
      }));
    });
    await flush();
    expect(host.querySelector('[data-testid="machine-file-content"]')).toBeNull();
    expect(host.textContent).not.toContain("STALE_PREVIEW_TEXT");
  });

  it("does not overwrite a newly opened file's preview when an earlier confirmSave resolves late", async () => {
    let resolveSave: ((res: Response) => void) | null = null;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = (init?.method ?? "GET").toUpperCase();
        if (url.includes("/files/roots")) {
          return Promise.resolve(json({ home: "/home/dev", os: "linux", roots: [] }));
        }
        if (url.includes("/files/list")) {
          return Promise.resolve(json({
            path: "/home/dev",
            canonical_path: "/home/dev",
            parent: "/home",
            total: 2,
            entries: [
              { name: "a.txt", path: "/home/dev/a.txt", kind: "file", size: 9, mode: "-rw-r--r--", perm: 0o644 },
              { name: "b.txt", path: "/home/dev/b.txt", kind: "file", size: 9, mode: "-rw-r--r--", perm: 0o644 },
            ],
          }));
        }
        if (url.includes("/files/preview") && url.includes("a.txt")) {
          return Promise.resolve(json({
            path: "/home/dev/a.txt",
            canonical_path: "/home/dev/a.txt",
            name: "a.txt",
            size: 9,
            mode: "-rw-r--r--",
            perm: 0o644,
            mtime: "2026-11-20T00:00:00Z",
            mime: "text/plain",
            revision: "r-a1",
            sha256: "sha-a1",
            editable: true,
            edit_max_bytes: 1048576,
            text: "alpha-v1\n",
            bytes_read: 9,
            max_bytes: 262144,
          }));
        }
        if (url.includes("/files/preview") && url.includes("b.txt")) {
          return Promise.resolve(json({
            path: "/home/dev/b.txt",
            canonical_path: "/home/dev/b.txt",
            name: "b.txt",
            size: 9,
            mode: "-rw-r--r--",
            perm: 0o644,
            mtime: "2026-11-20T00:00:00Z",
            mime: "text/plain",
            revision: "r-b1",
            sha256: "sha-b1",
            editable: true,
            edit_max_bytes: 1048576,
            text: "bravo-content\n",
            bytes_read: 14,
            max_bytes: 262144,
          }));
        }
        if (url.includes("/files/content") && method === "PUT") {
          return new Promise<Response>((resolve) => {
            resolveSave = resolve;
          });
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<FileBrowserPanel machines={[machineA]} />));
    await flush();

    const byText = (label: string) =>
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === label) as HTMLButtonElement | undefined;

    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="file-entry-a.txt"]')!.click());
    await flush();
    await act(async () => byText(t("machines-files.edit"))!.click());
    await flush();
    await act(async () => setNativeValue(host.querySelector<HTMLTextAreaElement>('[data-testid="machine-file-editor"]')!, "alpha-v2\n"));
    await flush();
    await act(async () => byText(t("machines-files.review_diff"))!.click());
    await flush();
    await act(async () => byText(t("machines-files.confirm_save"))!.click());
    expect(resolveSave).not.toBeNull();

    // User opens b.txt while a.txt's save is still in flight.
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="file-entry-b.txt"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="machine-file-content"]')?.textContent).toContain("bravo-content");

    // Late resolution of a.txt's PUT must NOT overwrite b.txt's preview!
    await act(async () => {
      resolveSave!(json({
        path: "/home/dev/a.txt",
        canonical_path: "/home/dev/a.txt",
        name: "a.txt",
        size: 9,
        mode: "-rw-r--r--",
        perm: 0o644,
        mtime: "2026-11-20T00:05:00Z",
        revision: "r-a2",
        sha256: "sha-a2",
      }));
    });
    await flush();

    expect(host.querySelector('[data-testid="machine-file-content"]')?.textContent).toContain("bravo-content");
    expect(host.querySelector('[data-testid="machine-file-content"]')?.textContent).not.toContain("alpha-v2");
  });

  it("ignores superseded/retired XHR abort events when replacing an upload or changing path", async () => {
    FakeXHR.deferAbort = true;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes("/files/roots")) {
          return Promise.resolve(json({ home: "/home/dev", os: "linux", roots: [] }));
        }
        const reqPath = new URL(url, "http://localhost").searchParams.get("path") ?? "/home/a";
        return Promise.resolve(json({
          path: reqPath,
          canonical_path: reqPath,
          parent: "/home",
          total: 0,
          entries: [],
        }));
      }),
    );

    act(() => root.render(<FileBrowserPanel machines={[machineA]} path="/home/a" />));
    await flush();

    const input = host.querySelector<HTMLInputElement>('[data-testid="machine-file-upload-input"]');
    expect(input).not.toBeNull();

    // Start upload #1
    const file1 = new File(["hello"], "first.txt", { type: "text/plain" });
    Object.defineProperty(input!, "files", { configurable: true, value: [file1] });
    await act(async () => input!.dispatchEvent(new Event("change", { bubbles: true })));
    await flush();
    expect(FakeXHR.instances).toHaveLength(1);
    expect(host.querySelector('[data-testid="upload-progress-panel"]')?.textContent).toContain("first.txt");

    // Start upload #2 while #1 is in flight -> aborting #1 must NOT clear #2's progress or show "Upload cancelled".
    const file2 = new File(["world!"], "second.txt", { type: "text/plain" });
    Object.defineProperty(input!, "files", { configurable: true, value: [file2] });
    await act(async () => input!.dispatchEvent(new Event("change", { bubbles: true })));
    await flush();
    expect(FakeXHR.instances).toHaveLength(2);
    expect(FakeXHR.instances[0].aborted).toBe(true);
    expect(host.querySelector('[data-testid="upload-progress-panel"]')?.textContent).toContain("second.txt");
    expect(host.textContent).not.toContain(t("machines-files.upload_cancelled"));

    // Navigating to a new path prop while upload #2 is in flight -> aborting #2 must NOT post "Upload cancelled" on the new folder.
    await act(async () => root.render(<FileBrowserPanel machines={[machineA]} path="/home/b" />));
    await flush();
    expect(FakeXHR.instances[1].aborted).toBe(true);
    expect(host.querySelector('[data-testid="upload-progress-panel"]')).toBeNull();
    expect(host.textContent).not.toContain(t("machines-files.upload_cancelled"));
  });

  it("clears loading spinner when a machine goes offline mid-load", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise<Response>(() => {})),
    );

    act(() => root.render(<FileBrowserPanel machines={[machineA]} />));
    await flush();
    expect(host.textContent).toContain(t("common.loading"));

    await act(async () => root.render(<FileBrowserPanel machines={[{ ...machineA, online: false }]} />));
    await flush();
    expect(host.textContent).not.toContain(t("common.loading"));
  });
});
