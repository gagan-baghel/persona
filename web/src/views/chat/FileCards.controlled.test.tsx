// @vitest-environment jsdom
// Controlled file, document and reply-file cards supply their own opener, URL resolvers and path stats;
// default callers still fall back to openPanel, fileThumbURL, fileDownloadURL and usePathLinks.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import type { PathStat } from "../../lib/path-presence";
import type { AttachedFile } from "../../lib/turns";
import type { DocumentCardsProps, FileCardsProps, ReplyFilesProps } from "./FileCards";
import { ImageViewer } from "./LazyImageViewer";

const mocks = vi.hoisted(() => ({
  fileThumbURL: vi.fn(),
  fileDownloadURL: vi.fn(),
  openPanel: vi.fn(),
  usePathLinks: vi.fn(),
}));

vi.mock("../../lib/api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/api")>(),
  fileThumbURL: mocks.fileThumbURL,
  fileDownloadURL: mocks.fileDownloadURL,
}));
vi.mock("../../lib/panel", () => ({ openPanel: mocks.openPanel, useReadOnlyFile: () => false }));
vi.mock("../../lib/path-presence", () => ({ usePathLinks: mocks.usePathLinks }));
vi.mock("../../ui/icons", () => ({ Icon: ({ name }: { name: string }) => <span data-icon={name} /> }));

const { DocumentCards, FileCards, ReplyFiles } = await import("./FileCards");
const { t } = await import("../../i18n");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const stats: Record<string, PathStat> = {
  "/w/report.docx": { kind: "file", size: 2048 },
  "/w/video.mp4": { kind: "file", size: 4096 },
  "/w/log.txt": { kind: "file", size: 10 },
  "/w/gone.pdf": { kind: "missing" },
};

let host: HTMLDivElement;
let root: Root;
let onOpenFile: Mock<(file: AttachedFile) => void>;
let resolveThumbURL: Mock<(path: string, size: number) => string>;
let resolveDownloadURL: Mock<(path: string, options: { inline?: boolean }) => string>;

const mountFileCards = async (props: FileCardsProps) => {
  await act(async () => root.render(<FileCards {...props} />));
};
const mountDocumentCards = async (props: DocumentCardsProps) => {
  await act(async () => root.render(<DocumentCards {...props} />));
};
const mountReplyFiles = async (props: ReplyFilesProps) => {
  await act(async () => root.render(<ReplyFiles {...props} />));
};

const mount = async (node: React.ReactNode) => {
  await act(async () => root.render(node));
};

/** Two or more files other than pictures fold into one row under the answer (#25541): open it to reach their cards. */
const unfold = () => {
  const fold = host.querySelector<HTMLButtonElement>('[data-testid="reply-files-fold"]');
  if (!fold) throw new Error("no fold row");
  act(() => fold.click());
};

const button = (title: string) => {
  const found = [...host.querySelectorAll<HTMLButtonElement>("button")].find((item) => item.title === title);
  if (!found) throw new Error(`button not found: ${title}`);
  return found;
};

beforeEach(() => {
  vi.clearAllMocks();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  onOpenFile = vi.fn();
  resolveThumbURL = vi.fn((path, size) => `thumb:${path}:${size}`);
  resolveDownloadURL = vi.fn((path, options) => `download:${path}:${options.inline ? "inline" : "attachment"}`);
  mocks.fileThumbURL.mockImplementation((mid, path, cwd, size) => `default-thumb:${mid}:${path}:${cwd ?? ""}:${size}`);
  mocks.fileDownloadURL.mockImplementation((mid, path, cwd, opts?: { inline?: boolean }) =>
    `default-download:${mid}:${path}:${cwd ?? ""}:${opts?.inline ? "inline" : "attachment"}`);
  mocks.usePathLinks.mockReturnValue({ stat: () => undefined, key: "" });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("controlled file cards", () => {
  it("renders explicit reply files without usePathLinks or any default file resource", async () => {
    const files: AttachedFile[] = [
      { kind: "file", path: "/w/log.txt", name: "log.txt", size: 10 },
      { kind: "video", path: "/w/video.mp4", name: "video.mp4", size: 4096 },
      { kind: "file", path: "/w/report.docx", name: "report.docx", size: 2048 },
    ];
    const resolvePathStat = vi.fn((path: string) => stats[path]);

    await mount(
      <ReplyFiles
        text=""
        mid="m1"
        cwd="/w"
        files={files}
        resolvePathStat={resolvePathStat}
        onOpenFile={onOpenFile}
        resolveThumbURL={resolveThumbURL}
        resolveDownloadURL={resolveDownloadURL}
      />,
    );

    expect(mocks.usePathLinks).not.toHaveBeenCalled();
    expect(resolvePathStat).not.toHaveBeenCalled();
    unfold();
    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe("thumb:/w/report.docx:128");
    expect(host.querySelector("video")?.getAttribute("src")).toBe("download:/w/video.mp4:inline");
    expect(mocks.fileThumbURL).not.toHaveBeenCalled();
    expect(mocks.fileDownloadURL).not.toHaveBeenCalled();

    act(() => button("/w/log.txt").click());
    act(() => button("/w/report.docx").click());
    expect(onOpenFile.mock.calls.map(([file]) => file.path)).toEqual(["/w/log.txt", "/w/report.docx"]);
    expect(onOpenFile).toHaveBeenNthCalledWith(1, files[0]);
    expect(onOpenFile).toHaveBeenNthCalledWith(2, files[2]);
    expect(mocks.openPanel).not.toHaveBeenCalled();

    act(() => host.querySelector("video")!.dispatchEvent(new Event("error")));
    const download = host.querySelector<HTMLAnchorElement>("a[download]");
    expect(download?.getAttribute("href")).toBe("download:/w/video.mp4:attachment");
    expect(resolveDownloadURL).toHaveBeenCalledWith("/w/video.mp4", { inline: false });
  });

  it("uses controlled path stats without mounting usePathLinks", async () => {
    const resolvePathStat = vi.fn((path: string) => stats[path]);
    await mount(
      <ReplyFiles
        text={"Wrote `/w/report.docx` and `/w/video.mp4`; `/w/gone.pdf` is missing."}
        mid="m1"
        cwd="/w"
        resolvePathStat={resolvePathStat}
        onOpenFile={() => {}}
        resolveThumbURL={resolveThumbURL}
        resolveDownloadURL={resolveDownloadURL}
      />,
    );

    expect(mocks.usePathLinks).not.toHaveBeenCalled();
    expect(resolvePathStat.mock.calls.map(([path]) => path)).toEqual(["/w/report.docx", "/w/video.mp4", "/w/gone.pdf"]);
    unfold();
    expect(host.textContent).toContain("video.mp4");
    expect(host.textContent).not.toContain("gone.pdf");
    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe("thumb:/w/report.docx:128");
    expect(host.querySelector("video")?.getAttribute("src")).toBe("download:/w/video.mp4:inline");
    expect(mocks.fileThumbURL).not.toHaveBeenCalled();
    expect(mocks.fileDownloadURL).not.toHaveBeenCalled();
    expect(mocks.openPanel).not.toHaveBeenCalled();
  });

  it("uses the supplied cwd with default resources when no resolver is supplied", async () => {
    await mount(<FileCards files={[{ kind: "video", path: "/w/video.mp4", name: "video.mp4" }]} mid="m1" cwd="/panel" />);
    expect(host.querySelector("video")?.getAttribute("src")).toBe("default-download:m1:/w/video.mp4:/panel:inline");
    expect(mocks.fileDownloadURL).toHaveBeenCalledWith("m1", "/w/video.mp4", "/panel", { inline: true });

    await mount(<FileCards files={[{ kind: "file", path: "/w/log.txt", name: "log.txt" }]} mid="m1" cwd="/panel" />);
    act(() => button("/w/log.txt").click());
    expect(mocks.openPanel).toHaveBeenCalledWith({ kind: "file", mid: "m1", path: "/w/log.txt", cwd: "/panel" });
  });

  it("previews an image card before handing it to the controlled file opener", async () => {
    const file: AttachedFile = { kind: "file", path: "/w/preview.AVIF", name: "preview.AVIF" };
    vi.stubGlobal("matchMedia", vi.fn(() => ({ matches: false, addEventListener() {}, removeEventListener() {} })));
    try {
      await ImageViewer.preload();
      await mount(<FileCards files={[file]} mid="m1" cwd="/w" onOpenFile={onOpenFile} resolveDownloadURL={resolveDownloadURL} />);
      await act(async () => button(file.path).click());
      const viewer = document.querySelector('[role="dialog"]')!;
      expect(viewer.getAttribute("aria-label")).toBe(file.name);
      expect(viewer.querySelector("img")?.getAttribute("src")).toBe("download:/w/preview.AVIF:inline");
      expect(onOpenFile).not.toHaveBeenCalled();

      const openInFiles = [...viewer.querySelectorAll("button")].find((b) => b.textContent === t("chat-turnimages.open_in_files"))!;
      await act(async () => openInFiles.click());
      expect(document.querySelector('[role="dialog"]')).toBeNull();
      expect(onOpenFile).toHaveBeenCalledExactlyOnceWith(file);
      expect(mocks.openPanel).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("retries a document thumbnail after its manager, cwd or resolver changes", async () => {
    const file: AttachedFile = { kind: "file", path: "/w/report.docx", name: "report.docx" };
    const first = vi.fn(() => "thumb:first");
    const second = vi.fn(() => "thumb:second");
    await mount(<DocumentCards files={[file]} mid="m1" cwd="/one" resolveThumbURL={first} />);
    act(() => host.querySelector("img")!.dispatchEvent(new Event("error")));
    expect(host.querySelector("img")).toBeNull();

    await mount(<DocumentCards files={[file]} mid="m1" cwd="/one" resolveThumbURL={second} />);
    expect(host.querySelector<HTMLImageElement>("img")?.getAttribute("src")).toBe("thumb:second");

    const third = vi.fn(() => "thumb:third");
    await mount(<DocumentCards files={[file]} mid="m2" cwd="/two" resolveThumbURL={third} />);
    expect(host.querySelector<HTMLImageElement>("img")?.getAttribute("src")).toBe("thumb:third");
  });

  it("retries failed media and clears the previous duration when the resource scope changes", async () => {
    const file: AttachedFile = { kind: "video", path: "/w/video.mp4", name: "video.mp4", duration: 10 };
    const first = vi.fn((path: string, options: { inline?: boolean }) => `download:first:${path}:${options.inline ? "inline" : "attachment"}`);
    const second = vi.fn((path: string, options: { inline?: boolean }) => `download:second:${path}:${options.inline ? "inline" : "attachment"}`);
    await mount(<FileCards files={[file]} mid="m1" cwd="/one" resolveDownloadURL={first} />);
    const video = host.querySelector("video")!;
    Object.defineProperty(video, "duration", { configurable: true, value: 65 });
    act(() => video.dispatchEvent(new Event("loadedmetadata")));
    expect(host.textContent).toContain("1:05");

    act(() => host.querySelector("video")!.dispatchEvent(new Event("error")));
    expect(host.querySelector("video")).toBeNull();
    expect(host.querySelector("a[download]")?.getAttribute("href")).toContain("attachment");

    await mount(<FileCards files={[file]} mid="m1" cwd="/one" resolveDownloadURL={second} />);
    expect(host.querySelector("video")?.getAttribute("src")).toBe("download:second:/w/video.mp4:inline");
    expect(host.textContent).toContain("0:10");
    expect(host.textContent).not.toContain("1:05");
  });

  it("draws a controlled reply file when its path stat arrives after the first render", async () => {
    const text = "Wrote `/w/报告.docx`.";
    let stat: PathStat | undefined;
    const resolvePathStat = vi.fn(() => stat);
    const thumb = vi.fn(() => "thumb:report");
    await mount(<ReplyFiles text={text} mid="m1" cwd="/w" resolvePathStat={resolvePathStat} resolveThumbURL={thumb} />);
    expect(host.querySelector('[data-testid="document-card"]')).toBeNull();

    stat = { kind: "file", size: 2048 };
    await mount(<ReplyFiles text={text} mid="m1" cwd="/w" resolvePathStat={resolvePathStat} resolveThumbURL={thumb} />);
    expect(host.querySelector('[data-testid="document-card"]')).not.toBeNull();
  });
});

describe("default file card compatibility", () => {
  it("keeps the default thumbnail, open panel and path-presence behavior", async () => {
    await mount(<DocumentCards files={[{ kind: "file", path: "/w/report.docx", name: "report.docx" }]} mid="m1" cwd="/w" />);
    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe("default-thumb:m1:/w/report.docx:/w:128");
    act(() => button("/w/report.docx").click());
    expect(mocks.openPanel).toHaveBeenCalledWith({ kind: "file", mid: "m1", path: "/w/report.docx", cwd: "/w" });

    mocks.usePathLinks.mockReturnValue({ stat: (path: string) => stats[path], key: "/w/report.docx" });
    await mount(<ReplyFiles text={"Wrote `/w/report.docx`."} mid="m1" cwd="/w" />);
    expect(mocks.usePathLinks).toHaveBeenCalledWith("m1", "/w", ["/w/report.docx"]);
    expect(host.textContent).toContain("report.docx");
    expect(mocks.fileThumbURL).toHaveBeenCalledWith("m1", "/w/report.docx", "/w", 128);
  });

  it("keeps the default panel object for a file card without cwd", async () => {
    await mount(<FileCards files={[{ kind: "file", path: "/w/log.txt", name: "log.txt" }]} mid="m1" />);
    act(() => button("/w/log.txt").click());
    expect(mocks.openPanel).toHaveBeenCalledWith({ kind: "file", mid: "m1", path: "/w/log.txt" });
  });
});

describe("FileCards with controlled opener and download URLs", () => {
  it("routes plain file clicks to onOpenFile and toggles folded rows without calling openPanel", async () => {
    const files: AttachedFile[] = Array.from({ length: 5 }, (_, i) => ({
      kind: "file",
      path: `/workspace/file-${i + 1}.txt`,
      name: `file-${i + 1}.txt`,
      size: 128,
    }));
    await mountFileCards({ files, mid: "example-machine", onOpenFile });

    expect(host.querySelectorAll("button[title]")).toHaveLength(3);
    const toggle = host.querySelector<HTMLButtonElement>('[data-testid="file-cards-more"]')!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(toggle.textContent).toContain(t("chat-attachedphotos.files_more", { count: 2 }));

    act(() => toggle.click());
    expect(host.querySelectorAll("button[title]")).toHaveLength(5);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    const fifth = host.querySelector<HTMLButtonElement>('button[title="/workspace/file-5.txt"]')!;
    act(() => fifth.click());
    expect(onOpenFile).toHaveBeenCalledWith(files[4]);
    expect(mocks.openPanel).not.toHaveBeenCalled();
    expect(mocks.fileDownloadURL).not.toHaveBeenCalled();
  });

  it("resolves inline and fallback download URLs for media cards without calling fileDownloadURL", async () => {
    const media: AttachedFile[] = [
      { kind: "video", path: "/workspace/demo.mp4", name: "demo.mp4", size: 2048, duration: 12 },
      { kind: "audio", path: "/workspace/clip.mp3", name: "clip.mp3", size: 512 },
    ];
    await mountFileCards({ files: media, mid: "example-machine", resolveDownloadURL, onOpenFile });

    const video = host.querySelector("video")!;
    const audio = host.querySelector("audio")!;
    expect(video.getAttribute("src")).toBe("download:/workspace/demo.mp4:inline");
    expect(audio.getAttribute("src")).toBe("download:/workspace/clip.mp3:inline");
    expect(resolveDownloadURL).toHaveBeenCalledWith("/workspace/demo.mp4", { inline: true });
    expect(resolveDownloadURL).toHaveBeenCalledWith("/workspace/clip.mp3", { inline: true });

    act(() => video.dispatchEvent(new Event("error")));
    const link = host.querySelector<HTMLAnchorElement>("a[download]")!;
    expect(link.getAttribute("href")).toBe("download:/workspace/demo.mp4:attachment");
    expect(resolveDownloadURL).toHaveBeenCalledWith("/workspace/demo.mp4", { inline: false });
    expect(mocks.fileDownloadURL).not.toHaveBeenCalled();
    expect(mocks.openPanel).not.toHaveBeenCalled();
  });
});

describe("DocumentCards with controlled opener and thumbnail URLs", () => {
  it("renders controlled thumbnails, falls back to the glyph on error, and opens via onOpenFile", async () => {
    const doc: AttachedFile = { kind: "file", path: "/workspace/report.pdf", name: "report.pdf", size: 4096 };
    await mountDocumentCards({ files: [doc], mid: "example-machine", cwd: "/workspace", onOpenFile, resolveThumbURL });

    const img = host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')!;
    expect(img.getAttribute("src")).toBe("thumb:/workspace/report.pdf:128");
    expect(resolveThumbURL).toHaveBeenCalledWith("/workspace/report.pdf", 128);

    act(() => img.dispatchEvent(new Event("error")));
    expect(host.querySelector('[data-testid="document-card"] img')).toBeNull();

    const card = host.querySelector<HTMLButtonElement>('[data-testid="document-card"]')!;
    act(() => card.click());
    expect(onOpenFile).toHaveBeenCalledWith(doc);
    expect(mocks.fileThumbURL).not.toHaveBeenCalled();
    expect(mocks.openPanel).not.toHaveBeenCalled();
  });
});

describe("ReplyFiles with controlled path stats and explicit files", () => {
  it("resolves reply paths with resolvePathStat without touching usePathLinks or default singletons", async () => {
    const pathStats: Record<string, PathStat> = {
      "/workspace/report.docx": { kind: "file", size: 2048 },
      "/workspace/run.csv": { kind: "file", size: 64 },
      "/workspace/demo.mp4": { kind: "file", size: 4096 },
      "/workspace/missing.pdf": { kind: "missing" },
    };
    const resolvePathStat = vi.fn((path: string) => pathStats[path]);
    await mountReplyFiles({
      text: "Check `/workspace/report.docx`, `/workspace/run.csv`, `/workspace/demo.mp4` and `/workspace/missing.pdf`.",
      mid: "example-machine",
      cwd: "/workspace",
      resolvePathStat,
      onOpenFile,
      resolveThumbURL,
      resolveDownloadURL,
    });

    expect(mocks.usePathLinks).not.toHaveBeenCalled();
    unfold();
    expect(host.querySelectorAll('[data-testid="document-card"]')).toHaveLength(1);
    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe(
      "thumb:/workspace/report.docx:128",
    );
    expect(host.querySelector("video")?.getAttribute("src")).toBe("download:/workspace/demo.mp4:inline");
    expect(host.textContent).toContain("run.csv");
    expect(host.textContent).not.toContain("missing.pdf");

    act(() => host.querySelector<HTMLButtonElement>('button[title="/workspace/run.csv"]')!.click());
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="document-card"]')!.click());
    expect(onOpenFile).toHaveBeenNthCalledWith(1, { kind: "file", path: "/workspace/run.csv", name: "run.csv", size: 64 });
    expect(onOpenFile).toHaveBeenNthCalledWith(2, { kind: "file", path: "/workspace/report.docx", name: "report.docx", size: 2048 });
    expect(mocks.openPanel).not.toHaveBeenCalled();
    expect(mocks.fileThumbURL).not.toHaveBeenCalled();
    expect(mocks.fileDownloadURL).not.toHaveBeenCalled();
  });

  it("renders explicit files directly without calling usePathLinks or parsing reply text", async () => {
    const files: AttachedFile[] = [
      ...Array.from({ length: 7 }, (_, i) => ({ kind: "file" as const, path: `/workspace/doc-${i + 1}.pdf`, name: `doc-${i + 1}.pdf` })),
      { kind: "file", path: "/workspace/notes.txt", name: "notes.txt", size: 42 },
    ];
    await mountReplyFiles({
      text: "no paths in text",
      mid: "example-machine",
      cwd: "/workspace",
      files,
      onOpenFile,
      resolveThumbURL,
    });

    expect(mocks.usePathLinks).not.toHaveBeenCalled();
    // the fold counts what it opens: the plain file and the six document cards drawn
    expect(host.querySelector('[data-testid="reply-files-fold"]')?.textContent).toBe(t("chat-attachedphotos.files_count", { count: 7 }));
    unfold();
    expect(host.querySelectorAll('[data-testid="document-card"]')).toHaveLength(6);
    expect(host.querySelector('button[title="/workspace/notes.txt"]')).not.toBeNull();
    expect(mocks.fileThumbURL).not.toHaveBeenCalled();
    expect(mocks.openPanel).not.toHaveBeenCalled();
  });
});

describe("FileCards default compatibility", () => {
  it("keeps openPanel and fileDownloadURL defaults in FileCards when cwd is omitted", async () => {
    const files: AttachedFile[] = [
      { kind: "file", path: "/workspace/readme.md", name: "readme.md", size: 100 },
      { kind: "video", path: "/workspace/clip.mp4", name: "clip.mp4", size: 1000 },
    ];
    await mountFileCards({ files, mid: "example-machine" });

    act(() => host.querySelector<HTMLButtonElement>('button[title="/workspace/readme.md"]')!.click());
    expect(mocks.openPanel).toHaveBeenCalledWith({ kind: "file", mid: "example-machine", path: "/workspace/readme.md" });
    expect(Object.hasOwn(mocks.openPanel.mock.calls[0][0], "cwd")).toBe(false);

    const video = host.querySelector("video")!;
    expect(video.getAttribute("src")).toBe("default-download:example-machine:/workspace/clip.mp4::inline");
    act(() => video.dispatchEvent(new Event("error")));
    expect(host.querySelector<HTMLAnchorElement>("a[download]")?.getAttribute("href")).toBe(
      "default-download:example-machine:/workspace/clip.mp4::attachment",
    );
  });

  it("forwards cwd to default openPanel and MediaPlayer for relative paths in FileCards", async () => {
    const files: AttachedFile[] = [
      { kind: "file", path: "notes/plan.md", name: "plan.md", size: 64 },
      { kind: "video", path: "clips/demo.mp4", name: "demo.mp4", size: 1024 },
      { kind: "audio", path: "audio/clip.mp3", name: "clip.mp3", size: 256 },
    ];
    await mountFileCards({ files, mid: "example-machine", cwd: "/workspace/project" });

    act(() => host.querySelector<HTMLButtonElement>('button[title="notes/plan.md"]')!.click());
    expect(mocks.openPanel).toHaveBeenCalledWith({
      kind: "file",
      mid: "example-machine",
      path: "notes/plan.md",
      cwd: "/workspace/project",
    });

    const video = host.querySelector("video")!;
    const audio = host.querySelector("audio")!;
    expect(video.getAttribute("src")).toBe("default-download:example-machine:clips/demo.mp4:/workspace/project:inline");
    expect(audio.getAttribute("src")).toBe("default-download:example-machine:audio/clip.mp3:/workspace/project:inline");
    act(() => video.dispatchEvent(new Event("error")));
    expect(host.querySelector<HTMLAnchorElement>("a[download]")?.getAttribute("href")).toBe(
      "default-download:example-machine:clips/demo.mp4:/workspace/project:attachment",
    );
  });

  it("forwards cwd for explicit ReplyFiles relative media, plain files, and documents", async () => {
    const files: AttachedFile[] = [
      { kind: "video", path: "clips/demo.mp4", name: "demo.mp4", size: 2048 },
      { kind: "audio", path: "audio/voice.mp3", name: "voice.mp3", size: 512 },
      { kind: "file", path: "notes/run.csv", name: "run.csv", size: 32 },
      { kind: "file", path: "docs/report.pdf", name: "report.pdf", size: 4096 },
    ];
    await mountReplyFiles({
      text: "",
      mid: "example-machine",
      cwd: "/workspace/project",
      files,
    });

    expect(mocks.usePathLinks).not.toHaveBeenCalled();
    unfold();

    const video = host.querySelector("video")!;
    const audio = host.querySelector("audio")!;
    expect(video.getAttribute("src")).toBe("default-download:example-machine:clips/demo.mp4:/workspace/project:inline");
    expect(audio.getAttribute("src")).toBe("default-download:example-machine:audio/voice.mp3:/workspace/project:inline");
    act(() => video.dispatchEvent(new Event("error")));
    expect(host.querySelector<HTMLAnchorElement>("a[download]")?.getAttribute("href")).toBe(
      "default-download:example-machine:clips/demo.mp4:/workspace/project:attachment",
    );

    act(() => host.querySelector<HTMLButtonElement>('button[title="notes/run.csv"]')!.click());
    expect(mocks.openPanel).toHaveBeenNthCalledWith(1, {
      kind: "file",
      mid: "example-machine",
      path: "notes/run.csv",
      cwd: "/workspace/project",
    });

    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe(
      "default-thumb:example-machine:docs/report.pdf:/workspace/project:128",
    );
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="document-card"]')!.click());
    expect(mocks.openPanel).toHaveBeenNthCalledWith(2, {
      kind: "file",
      mid: "example-machine",
      path: "docs/report.pdf",
      cwd: "/workspace/project",
    });
  });

  it("keeps fileThumbURL and openPanel defaults in DocumentCards consistent for absolute and relative paths", async () => {
    const relativeDoc: AttachedFile = { kind: "file", path: "docs/slides.pptx", name: "slides.pptx" };
    await mountDocumentCards({ files: [relativeDoc], mid: "example-machine", cwd: "/workspace/project" });

    expect(mocks.fileThumbURL).toHaveBeenCalledWith("example-machine", "docs/slides.pptx", "/workspace/project", 128);
    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe(
      "default-thumb:example-machine:docs/slides.pptx:/workspace/project:128",
    );
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="document-card"]')!.click());
    expect(mocks.openPanel).toHaveBeenCalledWith({
      kind: "file",
      mid: "example-machine",
      path: "docs/slides.pptx",
      cwd: "/workspace/project",
    });

    mocks.openPanel.mockClear();
    const absoluteDoc: AttachedFile = { kind: "file", path: "/workspace/slides.pptx", name: "slides.pptx" };
    await mountDocumentCards({ files: [absoluteDoc], mid: "example-machine" });
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="document-card"]')!.click());
    expect(mocks.openPanel).toHaveBeenCalledWith({
      kind: "file",
      mid: "example-machine",
      path: "/workspace/slides.pptx",
    });
    expect(Object.hasOwn(mocks.openPanel.mock.calls[0][0], "cwd")).toBe(false);
  });

  it("keeps usePathLinks and default card wiring in ReplyFiles", async () => {
    const pathStats: Record<string, PathStat> = {
      "/workspace/spec.pdf": { kind: "file", size: 1024 },
      "/workspace/run.csv": { kind: "file", size: 20 },
    };
    mocks.usePathLinks.mockReturnValue({ stat: (p: string) => pathStats[p], key: "/workspace/spec.pdf\n/workspace/run.csv" });

    await mountReplyFiles({
      text: "See `/workspace/spec.pdf` and `/workspace/run.csv`.",
      mid: "example-machine",
      cwd: "/workspace",
    });

    expect(mocks.usePathLinks).toHaveBeenCalledWith("example-machine", "/workspace", ["/workspace/spec.pdf", "/workspace/run.csv"]);
    unfold();
    expect(host.querySelector<HTMLImageElement>('[data-testid="document-card"] img')?.getAttribute("src")).toBe(
      "default-thumb:example-machine:/workspace/spec.pdf:/workspace:128",
    );
    act(() => host.querySelector<HTMLButtonElement>('button[title="/workspace/run.csv"]')!.click());
    expect(mocks.openPanel).toHaveBeenCalledWith({
      kind: "file",
      mid: "example-machine",
      path: "/workspace/run.csv",
      cwd: "/workspace",
    });
  });
});

describe("a reply's pictures and its other files (#25541)", () => {
  const picture = (name: string): AttachedFile => ({ kind: "image", path: `/w/${name}`, name, size: 1000 });
  const tiles = () => [...host.querySelectorAll<HTMLElement>("[data-attachment-id]")];
  const fold = () => host.querySelector<HTMLButtonElement>('[data-testid="reply-files-fold"]');

  it("draws pictures as the composer's tiles and opens the viewer on all of them at the one clicked", async () => {
    const files = [picture("home.png"), picture("settings.png"), picture("chart.png")];
    vi.stubGlobal("matchMedia", vi.fn(() => ({ matches: false, addEventListener() {}, removeEventListener() {} })));
    try {
      await ImageViewer.preload();
      await mount(<ReplyFiles text="" mid="m1" cwd="/w" files={files} onOpenFile={onOpenFile} resolveThumbURL={resolveThumbURL} resolveDownloadURL={resolveDownloadURL} />);
      expect(tiles().map((tile) => tile.dataset.attachmentId)).toEqual(files.map((f) => f.path));
      expect(tiles().map((tile) => tile.querySelector("img")?.getAttribute("src"))).toEqual(files.map((f) => `thumb:${f.path}:256`));
      expect(fold()).toBeNull();
      expect(host.querySelector('button[title="/w/home.png"]')).toBeNull(); // no card for a picture that has its tile

      const second = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-attachedphotos.picture_open", { name: "settings.png" })}"]`)!;
      await act(async () => second.click());
      const viewer = document.querySelector('[role="dialog"]')!;
      // the clicked picture, the second of the reply's three
      expect(viewer.getAttribute("aria-label")).toContain("settings.png");
      expect(viewer.getAttribute("aria-label")).toContain("2 / 3");
      expect(viewer.querySelector("img")?.getAttribute("src")).toBe("download:/w/settings.png:inline");

      const openInFiles = [...viewer.querySelectorAll("button")].find((b) => b.textContent === t("chat-turnimages.open_in_files"))!;
      await act(async () => openInFiles.click());
      expect(document.querySelector('[role="dialog"]')).toBeNull();
      expect(onOpenFile).toHaveBeenCalledExactlyOnceWith(files[1]);
      expect(mocks.fileThumbURL).not.toHaveBeenCalled();
      expect(mocks.fileDownloadURL).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("asks the machine for the thumbnails with the default resources", async () => {
    await mount(<ReplyFiles text="" mid="m1" cwd="/w" files={[picture("home.png")]} />);
    expect(tiles()[0]?.querySelector("img")?.getAttribute("src")).toBe("default-thumb:m1:/w/home.png:/w:256");
  });

  it("shows one other file as its card, and folds two or more into one row that opens them in place", async () => {
    const csv: AttachedFile = { kind: "file", path: "/w/run.csv", name: "run.csv", size: 64 };
    const pdf: AttachedFile = { kind: "file", path: "/w/report.pdf", name: "report.pdf", size: 4096 };
    await mount(<ReplyFiles text="" mid="m1" cwd="/w" files={[picture("chart.png"), csv]} onOpenFile={onOpenFile} resolveThumbURL={resolveThumbURL} />);
    expect(tiles()).toHaveLength(1);
    expect(fold()).toBeNull();
    expect(host.querySelector('button[title="/w/run.csv"]')).not.toBeNull();

    await mount(<ReplyFiles text="" mid="m1" cwd="/w" files={[picture("chart.png"), csv, pdf]} onOpenFile={onOpenFile} resolveThumbURL={resolveThumbURL} />);
    expect(tiles()).toHaveLength(1);
    expect(fold()?.textContent).toBe(t("chat-attachedphotos.files_count", { count: 2 }));
    expect(fold()?.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('button[title="/w/run.csv"]')).toBeNull();
    expect(host.querySelector('[data-testid="document-card"]')).toBeNull();

    act(() => fold()!.click());
    expect(fold()?.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('button[title="/w/run.csv"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="document-card"]')).not.toBeNull();
    act(() => button("/w/run.csv").click());
    expect(onOpenFile).toHaveBeenCalledExactlyOnceWith(csv);

    act(() => fold()!.click());
    expect(fold()?.getAttribute("aria-expanded")).toBe("false");
  });

  it("keeps a lone video playing in place beside the pictures", async () => {
    const video: AttachedFile = { kind: "video", path: "/w/demo.mp4", name: "demo.mp4", size: 4096 };
    await mount(<ReplyFiles text="" mid="m1" cwd="/w" files={[picture("chart.png"), video]} resolveThumbURL={resolveThumbURL} resolveDownloadURL={resolveDownloadURL} />);
    expect(fold()).toBeNull();
    expect(host.querySelector("video")?.getAttribute("src")).toBe("download:/w/demo.mp4:inline");
  });

  it("turns a picture whose thumbnail does not load into a card among the other files", async () => {
    const csv: AttachedFile = { kind: "file", path: "/w/run.csv", name: "run.csv", size: 64 };
    await mount(<ReplyFiles text="" mid="m1" cwd="/w" files={[picture("home.png"), picture("broken.png"), csv]} onOpenFile={onOpenFile} resolveThumbURL={resolveThumbURL} />);
    expect(tiles()).toHaveLength(2);
    expect(fold()).toBeNull();

    act(() => tiles()[1].querySelector("img")!.dispatchEvent(new Event("error")));
    expect(tiles().map((tile) => tile.dataset.attachmentId)).toEqual(["/w/home.png"]);
    expect(fold()?.textContent).toBe(t("chat-attachedphotos.files_count", { count: 2 }));
    act(() => fold()!.click());
    expect(host.querySelector('button[title="/w/broken.png"]')).not.toBeNull();
    expect(host.querySelector('button[title="/w/run.csv"]')).not.toBeNull();
  });
});
