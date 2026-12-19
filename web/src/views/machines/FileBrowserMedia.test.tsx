// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Machine } from "../../lib/types";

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

import { setToken } from "../../lib/api";
import { FileBrowserPanel, machineFileDownloadURL } from "./FileBrowserPanel";
import { fileOpenRoutePath } from "../../lib/url-sign";
import { mockUrlSignResponse } from "../../test/url-sign-fixture";
import { LARGE_IMAGE_PREVIEW_BYTES, LARGE_PDF_PREVIEW_BYTES } from "./fileMedia";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

const ROOT_DIR = "/srv/media";
const MACHINE: Machine = { id: "m1", name: "MediaBox", online: true };

interface FixtureFile {
  name: string;
  size: number;
  mime: string;
  binary?: boolean;
  listBinary?: boolean;
  text?: string;
}

const FIXTURES: FixtureFile[] = [
  { name: "photo.png", size: 64 * 1024, mime: "image/png", binary: true, listBinary: true },
  { name: "huge.png", size: LARGE_IMAGE_PREVIEW_BYTES + 1024, mime: "image/png", binary: true, listBinary: true },
  { name: "huge2.webp", size: LARGE_IMAGE_PREVIEW_BYTES + 2048, mime: "image/webp", binary: true, listBinary: true },
  { name: "clip.mp4", size: 25 * 1024 * 1024, mime: "video/mp4", binary: true, listBinary: true },
  { name: "movie.m4v", size: 40 * 1024 * 1024, mime: "video/x-m4v", binary: true, listBinary: false },
  { name: "voice.m4a", size: 3 * 1024 * 1024, mime: "audio/mp4", binary: true, listBinary: true },
  { name: "guide.pdf", size: 512 * 1024, mime: "application/pdf", binary: true, listBinary: true },
  { name: "big.pdf", size: LARGE_PDF_PREVIEW_BYTES + 1024, mime: "application/pdf", binary: true, listBinary: true },
  { name: "archive.bin", size: 4096, mime: "application/octet-stream", binary: true, listBinary: true },
  { name: "notes.txt", size: 12, mime: "text/plain; charset=utf-8", binary: false, listBinary: false, text: "hello media\n" },
];

let host: HTMLDivElement;
let root: Root;
let requestedURLs: string[];

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function stubHub(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const url = String(input);
  if (url.includes("/api/v1/auth/url-sign")) {
    return Promise.resolve(json(mockUrlSignResponse(init)));
  }
  requestedURLs.push(url);
  if (url.includes("/files/roots")) {
    return Promise.resolve(json({
      home: ROOT_DIR,
      os: "linux",
      roots: [{ id: "home", label: "$HOME", path: ROOT_DIR, kind: "home", exists: true }],
    }));
  }
  if (url.includes("/files/list")) {
    return Promise.resolve(json({
      path: ROOT_DIR,
      canonical_path: ROOT_DIR,
      parent: "/srv",
      total: FIXTURES.length,
      entries: FIXTURES.map((f) => ({
        name: f.name,
        path: `${ROOT_DIR}/${f.name}`,
        kind: "file",
        size: f.size,
        mode: "-rw-r--r--",
        perm: 0o644,
        mtime: "2026-11-20T00:00:00Z",
        binary: f.listBinary,
      })),
    }));
  }
  if (url.includes("/files/preview")) {
    const reqPath = new URL(url, "http://localhost").searchParams.get("path") ?? "";
    const found = FIXTURES.find((f) => `${ROOT_DIR}/${f.name}` === reqPath);
    if (found) {
      return Promise.resolve(json({
        path: reqPath,
        canonical_path: reqPath,
        name: found.name,
        size: found.size,
        mode: "-rw-r--r--",
        perm: 0o644,
        mtime: "2026-11-20T00:00:00Z",
        mime: found.mime,
        revision: `rev-${found.name}`,
        binary: found.binary,
        text: found.text,
        bytes_read: found.text ? found.text.length : 512,
        max_bytes: 262144,
      }));
    }
  }
  return Promise.resolve(json({ error: "not found" }, 404));
}

async function openFile(name: string) {
  const btn = host.querySelector<HTMLButtonElement>(`[data-testid="file-entry-${name}"]`);
  expect(btn, `row ${name}`).not.toBeNull();
  await act(async () => {
    btn!.click();
  });
  await flush();
}

beforeEach(() => {
  requestedURLs = [];
  setToken("tok-media");
  vi.stubGlobal("fetch", vi.fn(stubHub));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("FileBrowserPanel media previews", () => {
  it("renders inline image, video, audio, PDF, other binary refusal, and text previews according to type", async () => {
    act(() => root.render(<FileBrowserPanel machines={[MACHINE]} />));
    await flush();

    // 1. Image renders directly via signed inline streaming URL.
    await openFile("photo.png");
    const img = host.querySelector<HTMLImageElement>('[data-testid="machine-file-image"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe(`${machineFileDownloadURL("m1", `${ROOT_DIR}/photo.png`, { inline: true })}&sig=v1.test`);
    expect(host.querySelector('[data-testid="binary-refusal"]')).toBeNull();
    // Header download button uses tokenless /file route.
    expect(host.querySelector<HTMLAnchorElement>('[data-testid="machine-file-download"]')?.getAttribute("href")).toBe(
      fileOpenRoutePath(machineFileDownloadURL("m1", `${ROOT_DIR}/photo.png`), { download: true, name: "photo.png" }),
    );

    // 2. Video renders <video controls preload="metadata" playsinline> via MediaPlayer.
    await openFile("clip.mp4");
    const video = host.querySelector<HTMLVideoElement>("video");
    expect(video).not.toBeNull();
    expect(video?.getAttribute("src")).toBe(`${machineFileDownloadURL("m1", `${ROOT_DIR}/clip.mp4`, { inline: true })}&sig=v1.test`);
    expect(video?.getAttribute("preload")).toBe("metadata");
    expect(video?.hasAttribute("controls")).toBe(true);
    expect(video?.hasAttribute("playsinline")).toBe(true);

    // Video playback error retries once with a fresh signature, then falls back to MediaPlayer notice.
    await act(async () => {
      video!.dispatchEvent(new Event("error"));
    });
    await flush();
    await act(async () => {
      host.querySelector<HTMLVideoElement>("video")?.dispatchEvent(new Event("error"));
    });
    expect(host.querySelector("video")).toBeNull();
    const fallbackDownload = host.querySelector<HTMLAnchorElement>('[data-testid="machine-file-media-video"] a[download]');
    expect(fallbackDownload?.getAttribute("href")).toBe(fileOpenRoutePath(machineFileDownloadURL("m1", `${ROOT_DIR}/clip.mp4`), { download: true }));

    // 3. Large media file without listing binary hint (.m4v) opens preview mode rather than /files/tail.
    await openFile("movie.m4v");
    expect(requestedURLs.some((u) => u.includes("/files/tail") && u.includes("movie.m4v"))).toBe(false);
    expect(host.querySelector<HTMLVideoElement>("video")?.getAttribute("src")).toBe(
      `${machineFileDownloadURL("m1", `${ROOT_DIR}/movie.m4v`, { inline: true })}&sig=v1.test`,
    );

    // 4. Audio renders <audio controls preload="metadata"> with signed inline streaming URL.
    await openFile("voice.m4a");
    const audio = host.querySelector<HTMLAudioElement>("audio");
    expect(audio).not.toBeNull();
    expect(audio?.getAttribute("src")).toBe(`${machineFileDownloadURL("m1", `${ROOT_DIR}/voice.m4a`, { inline: true })}&sig=v1.test`);
    expect(audio?.getAttribute("preload")).toBe("metadata");
    expect(audio?.hasAttribute("controls")).toBe(true);

    // 5. PDF renders in an iframe with signed inline URL and offers a tokenless open-in-new-tab link.
    await openFile("guide.pdf");
    const iframe = host.querySelector<HTMLIFrameElement>('[data-testid="machine-file-pdf"]');
    expect(iframe).not.toBeNull();
    expect(iframe?.getAttribute("src")).toBe(`${machineFileDownloadURL("m1", `${ROOT_DIR}/guide.pdf`, { inline: true })}&sig=v1.test`);
    expect(host.querySelector<HTMLAnchorElement>('[data-testid="machine-file-pdf-open"]')?.getAttribute("href")).toBe(
      fileOpenRoutePath(machineFileDownloadURL("m1", `${ROOT_DIR}/guide.pdf`, { inline: true }), { name: "guide.pdf" }),
    );

    // 6. Other binary files keep the binary refusal notice + download button.
    await openFile("archive.bin");
    expect(host.querySelector('[data-testid="binary-refusal"]')).not.toBeNull();
    expect(host.querySelector("img, video, audio, iframe")).toBeNull();

    // 7. Plain text files keep the text preview.
    await openFile("notes.txt");
    expect(host.querySelector('[data-testid="machine-file-content"]')?.textContent).toContain("hello media");
  });

  it("gates large images and large PDFs behind an explicit click and resets state across file switches", async () => {
    act(() => root.render(<FileBrowserPanel machines={[MACHINE]} />));
    await flush();

    // Large image (> 10 MiB) does not render <img> automatically.
    await openFile("huge.png");
    expect(host.querySelector('[data-testid="media-image-gate"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="machine-file-image"]')).toBeNull();

    // Clicking Load image mounts <img> with signed inline streaming URL.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="media-image-gate"] button')!.click();
    });
    await flush();
    const loadedImg = host.querySelector<HTMLImageElement>('[data-testid="machine-file-image"]');
    expect(loadedImg).not.toBeNull();
    expect(loadedImg?.getAttribute("src")).toBe(`${machineFileDownloadURL("m1", `${ROOT_DIR}/huge.png`, { inline: true })}&sig=v1.test`);

    // Image error renders retryable fallback with tokenless download link.
    await act(async () => {
      loadedImg!.dispatchEvent(new Event("error"));
    });
    const imgErr = host.querySelector('[data-testid="media-image-error"]');
    expect(imgErr).not.toBeNull();
    expect(imgErr?.querySelector<HTMLAnchorElement>("a[download]")?.getAttribute("href")).toBe(
      fileOpenRoutePath(machineFileDownloadURL("m1", `${ROOT_DIR}/huge.png`), { download: true, name: "huge.png" }),
    );

    // Clicking Retry clears the error and mounts <img> again.
    await act(async () => {
      imgErr?.querySelector<HTMLButtonElement>("button")!.click();
    });
    await flush();
    expect(host.querySelector('[data-testid="media-image-error"]')).toBeNull();
    expect(host.querySelector('[data-testid="machine-file-image"]')).not.toBeNull();

    // Switching to another large image resets back to the confirmation gate.
    await openFile("huge2.webp");
    expect(host.querySelector('[data-testid="media-image-gate"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="machine-file-image"]')).toBeNull();

    // Large PDF (> 20 MiB) also requires explicit click before mounting <iframe>.
    await openFile("big.pdf");
    const pdfGate = host.querySelector('[data-testid="media-pdf-gate"]');
    expect(pdfGate).not.toBeNull();
    expect(host.querySelector('[data-testid="machine-file-pdf"]')).toBeNull();

    // Large PDF gate Download anchor uses tokenless /file route and triggers signed download on click.
    const pdfDownload = pdfGate?.querySelector<HTMLAnchorElement>("a[download]");
    const expectedDownload = machineFileDownloadURL("m1", `${ROOT_DIR}/big.pdf`);
    expect(pdfDownload?.getAttribute("href")).toBe(fileOpenRoutePath(expectedDownload, { download: true, name: "big.pdf" }));
    expect(pdfDownload?.getAttribute("href")).not.toContain("token=");
    expect(pdfDownload?.getAttribute("href")).not.toContain("tok-media");

    const signedClicks: { href: string; download: string }[] = [];
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function clickSpy(this: HTMLAnchorElement) {
      const h = this.getAttribute("href") ?? "";
      if (h.includes("sig=")) signedClicks.push({ href: h, download: this.download });
      else origClick.call(this);
    };
    try {
      await act(async () => {
        pdfDownload!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
      });
      await flush();
    } finally {
      HTMLAnchorElement.prototype.click = origClick;
    }
    expect(signedClicks).toEqual([{ href: `${expectedDownload}&sig=v1.test`, download: "big.pdf" }]);

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="media-pdf-gate"] button')!.click();
    });
    await flush();
    expect(host.querySelector<HTMLIFrameElement>('[data-testid="machine-file-pdf"]')?.getAttribute("src")).toBe(
      `${machineFileDownloadURL("m1", `${ROOT_DIR}/big.pdf`, { inline: true })}&sig=v1.test`,
    );
  });
});
