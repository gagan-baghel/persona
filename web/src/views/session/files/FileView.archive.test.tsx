// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../i18n";
import { setToken } from "../../../lib/api";
import { getState } from "../../../lib/store";
import { mockUrlSignResponse } from "../../../test/url-sign-fixture";
import { FileView } from "./FileView";
import { CODE_WRAP_KEY } from "./code-wrap";

vi.hoisted(() => {
  window.matchMedia ??= ((media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia;
  globalThis.ResizeObserver ??= class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;

beforeEach(async () => {
  localStorage.clear();
  setToken("tok-archive");
  await initI18n("en");
  Object.assign(getState(), {
    features: ["file_stream", "file_download", "file_archive"],
    machines: [{ id: "m1", name: "Work computer", online: true, home: "/home/me", os: "linux" }],
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const SAMPLE_LISTING = {
  path: "/work/release.tar.gz",
  name: "release.tar.gz",
  format: "tar.gz",
  size: 2048,
  revision: "rev-1",
  max_entry_bytes: 50 << 20,
  total_entries: 5,
  entries: [
    { path: "pkg", name: "pkg", is_dir: true, size: 0, size_known: true, mtime: "2026-06-15T10:00:00Z" },
    { path: "pkg/README.md", name: "README.md", is_dir: false, size: 22, size_known: true, mtime: "2026-06-15T10:00:00Z", mime: "text/markdown" },
    { path: "pkg/shot.png", name: "shot.png", is_dir: false, size: 64, size_known: true, mtime: "2026-06-15T10:00:00Z", mime: "image/png" },
    { path: "pkg/link", name: "link", is_dir: false, size: 0, size_known: true, symlink: true, link_target: "/etc/passwd" },
    { path: "pkg/secret.txt", name: "secret.txt", is_dir: false, size: 12, size_known: true, encrypted: true },
  ],
};

function stubArchiveFetch(opts: {
  archiveStatus?: number;
  archiveBody?: unknown;
  entryBodies?: Record<string, { body: string; contentType: string }>;
} = {}) {
  const calls: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://localhost");
    if (url.pathname === "/api/v1/auth/url-sign") {
      return Response.json(mockUrlSignResponse(init));
    }
    calls.push(url.pathname + url.search);
    if (url.pathname.endsWith("/file")) {
      return Response.json({
        path: "/work/release.tar.gz",
        name: "release.tar.gz",
        size: 2048,
        mime: "application/gzip",
        stream: true,
        revision: "rev-1",
        truncated: false,
        is_dir: false,
      });
    }
    if (url.pathname.endsWith("/file/archive")) {
      const status = opts.archiveStatus ?? 200;
      return new Response(JSON.stringify(opts.archiveBody ?? SAMPLE_LISTING), {
        status,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (url.pathname.endsWith("/file/archive/entry")) {
      const entry = url.searchParams.get("entry") ?? "";
      const found = opts.entryBodies?.[entry];
      if (!found) return new Response(JSON.stringify({ code: "not_found", error: "missing" }), { status: 404, headers: { "Content-Type": "application/json" } });
      return new Response(found.body, { status: 200, headers: { "Content-Type": found.contentType } });
    }
    return new Response("{}", { status: 404 });
  }));
  return calls;
}

describe("FileView archive preview", () => {
  it("renders a collapsible directory tree, previews an entry, and downloads individual entries or the whole archive", async () => {
    const calls = stubArchiveFetch({
      entryBodies: {
        "pkg/README.md": { body: "# Release Notes\nHello archive!", contentType: "text/markdown" },
      },
    });
    const downloads: { download: string; href: string }[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      downloads.push({ download: this.download, href: this.href });
    });

    await act(async () => {
      root.render(<FileView mid="m1" path="/work/release.tar.gz" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await vi.waitFor(async () => {
      await act(async () => { await vi.dynamicImportSettled(); });
      expect(host.querySelector('[data-testid="archive-view"]')).toBeTruthy();
    });

    // Single root folder is expanded automatically; all child items and badges render.
    expect(host.textContent).toContain("README.md");
    expect(host.textContent).toContain("shot.png");
    expect(host.textContent).toContain(t("session-files-archiveview.badge_symlink"));
    expect(host.textContent).toContain(t("session-files-archiveview.badge_encrypted"));

    // Collapsing the root folder hides its children; expanding brings them back.
    const folderBtn = host.querySelector<HTMLButtonElement>('[data-archive-row="pkg"] button')!;
    await act(async () => { folderBtn.click(); });
    expect(host.querySelector('[data-archive-row="pkg/README.md"]')).toBeNull();
    await act(async () => { folderBtn.click(); });
    expect(host.querySelector('[data-archive-row="pkg/README.md"]')).toBeTruthy();

    // Per-file download button downloads just that entry.
    const entryDownloadBtn = host.querySelector<HTMLButtonElement>(`[data-archive-row="pkg/README.md"] button[aria-label="${t("session-files-archiveview.download_entry")}"]`)!;
    await act(async () => { entryDownloadBtn.click(); });
    await vi.waitFor(() => {
      expect(downloads.at(-1)?.download).toBe("README.md");
    });
    expect(downloads.at(-1)?.href).toContain("/file/archive/entry?");
    expect(downloads.at(-1)?.href).toContain("entry=pkg%2FREADME.md");

    // Clicking README.md opens it in the Markdown preview with Back button.
    const readmeBtn = host.querySelector<HTMLButtonElement>('[data-archive-row="pkg/README.md"] button')!;
    await act(async () => { readmeBtn.click(); });
    await vi.waitFor(() => {
      expect(host.querySelector('[data-testid="archive-entry-markdown"]')).toBeTruthy();
    });
    expect(host.textContent).toContain("Release Notes");

    // Going back returns to the directory tree with folder state preserved.
    const backBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("session-files-archiveview.back_to_archive")))!;
    await act(async () => { backBtn.click(); });
    expect(host.querySelector('[data-testid="archive-tree"]')).toBeTruthy();

    // Clicking an image entry opens ImageView inline.
    const imgBtn = host.querySelector<HTMLButtonElement>('[data-archive-row="pkg/shot.png"] button')!;
    await act(async () => { imgBtn.click(); });
    await vi.waitFor(() => {
      const img = host.querySelector("img");
      expect(img?.getAttribute("src")).toContain("/file/archive/entry?");
      expect(img?.getAttribute("src")).toContain("inline=1");
    });

    // Whole-archive download button in FileView header still works.
    const headerDownload = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("session-files-fileview.download")}"]`)!;
    await act(async () => { headerDownload.click(); });
    expect(downloads.at(-1)?.download).toBe("release.tar.gz");
    expect(downloads.at(-1)?.href).toContain("/file/download?");
    expect(calls.some((c) => c.includes("/file/archive?"))).toBe(true);
  });

  it("keeps the existing download-only view when the hub lacks file_archive", async () => {
    Object.assign(getState(), { features: ["file_stream", "file_download"] });
    const calls = stubArchiveFetch();

    await act(async () => {
      root.render(<FileView mid="m1" path="/work/release.tar.gz" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await vi.waitFor(() => {
      expect(host.textContent).toContain(t("session-files-fileview.no_preview"));
    });
    expect(calls.some((c) => c.includes("/file/archive"))).toBe(false);
    expect(host.querySelector('[data-testid="archive-view"]')).toBeNull();
  });

  it("falls back to the existing download-only view when an older node returns node_outdated", async () => {
    stubArchiveFetch({
      archiveStatus: 409,
      archiveBody: { code: "node_outdated", error: "too old" },
    });

    await act(async () => {
      root.render(<FileView mid="m1" path="/work/release.tar.gz" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await vi.waitFor(async () => {
      await act(async () => { await vi.dynamicImportSettled(); });
      expect(host.textContent).toContain(t("session-files-fileview.no_preview"));
    });
    expect(host.textContent).not.toContain("node_outdated");
    expect(host.textContent).not.toContain("file.archive_list");
  });

  it("shows plain-language errors without raw error codes for encrypted archives across locales", async () => {
    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      await initI18n(lang);
      stubArchiveFetch({
        archiveStatus: 422,
        archiveBody: { code: "archive_encrypted", error: "archive_encrypted" },
      });
      await act(async () => {
        root.render(<FileView key={lang} mid="m1" path="/work/release.tar.gz" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
      });
      await vi.waitFor(async () => {
        await act(async () => { await vi.dynamicImportSettled(); });
        expect(host.textContent).toContain(t("session-files-archiveview.encrypted_title"));
      });
      expect(host.textContent).not.toContain("archive_encrypted");
      expect(host.textContent).not.toContain("file.archive_list");
    }
  });

  it("shares the code word-wrap toggle and local preference when previewing code entries in an archive", async () => {
    localStorage.setItem(CODE_WRAP_KEY, "1");
    stubArchiveFetch({
      archiveBody: {
        ...SAMPLE_LISTING,
        entries: [
          { path: "pkg/model.py", name: "model.py", is_dir: false, size: 120, size_known: true, mtime: "2026-06-15T10:00:00Z", mime: "text/x-python" },
        ],
      },
      entryBodies: {
        "pkg/model.py": { body: `x = "${"long_token_".repeat(20)}"\n`, contentType: "text/x-python" },
      },
    });

    await act(async () => {
      root.render(<FileView mid="m1" path="/work/release.tar.gz" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await vi.waitFor(async () => {
      await act(async () => { await vi.dynamicImportSettled(); });
      expect(host.querySelector('[data-archive-row="pkg/model.py"]')).toBeTruthy();
    });

    const pyBtn = host.querySelector<HTMLButtonElement>('[data-archive-row="pkg/model.py"] button')!;
    await act(async () => { pyBtn.click(); });
    await vi.waitFor(() => {
      expect(host.querySelector('[data-testid="archive-entry-code"]')).toBeTruthy();
    });

    const wrapBtn = host.querySelector<HTMLButtonElement>("[data-code-wrap]")!;
    const code = host.querySelector<HTMLDivElement>('[data-testid="archive-entry-code"]')!;
    expect(wrapBtn.getAttribute("aria-pressed")).toBe("true");
    expect(code.getAttribute("data-wrap")).toBe("true");

    await act(async () => { wrapBtn.click(); });
    expect(wrapBtn.getAttribute("aria-pressed")).toBe("false");
    expect(code.getAttribute("data-wrap")).toBeNull();
    expect(localStorage.getItem(CODE_WRAP_KEY)).toBe("0");
  });
});
