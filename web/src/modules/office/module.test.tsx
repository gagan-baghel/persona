// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { Blob as NodeBlob } from "node:buffer";
import JSZip from "jszip";
import { expect, it, vi } from "vitest";
import { office } from "./module";
import * as XLSX from "xlsx";
import numbersTemplate from "xlsx/dist/xlsx.zahl";
import { workbookSheets } from "../../lib/sheets";
import { t } from "../../i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

it("opens a text and photo Word document above 16 MiB and marks omitted media", async () => {
  const zip = new JSZip();
  const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
  const relationships = (id: string, type: string, target: string) => `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="${id}" Type="${rel}/${type}" Target="${target}"/></Relationships>`;
  zip.file("[Content_Types].xml", '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>');
  zip.file("_rels/.rels", relationships("doc", "officeDocument", "word/document.xml"));
  zip.file("word/_rels/document.xml.rels", relationships("photo", "image", "media/photo.jpg"));
  zip.file("word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="${rel}" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><w:body><w:p><w:r><w:t>Quarterly summary</w:t></w:r><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="photo"/></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p><w:sectPr><w:pgSz w:w="12240" w:h="15840"/></w:sectPr></w:body></w:document>`);
  zip.file("word/media/photo.jpg", new Uint8Array(9 << 20));
  zip.file("word/embeddings/attachment.bin", new Uint8Array(12 << 20));
  const data = await zip.generateAsync({ type: "uint8array" });
  const { FilePreview } = await office.load();
  if (!FilePreview) throw new Error("missing file preview");
  const host = document.createElement("div");
  const root = createRoot(host);
  vi.stubGlobal("fetch", () => Promise.resolve(new Response(data as Uint8Array<ArrayBuffer>)));
  vi.stubGlobal("Blob", NodeBlob);
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  try {
    const file = { name: "Review.docx", path: "/Review.docx", size: data.length, stream: true, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={file} onDownload={() => {}} />));
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(host.querySelector("iframe")?.getAttribute("srcdoc"), host.textContent ?? "").toContain("Quarterly summary");
    });
    expect(host.textContent).toContain(t("office.partial_preview"));
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});

it("opens a two-row Numbers workbook in the interactive grid", async () => {
  const book = XLSX.utils.book_new();
  XLSX.utils.book_append_sheet(book, XLSX.utils.aoa_to_sheet([["Month", "Sales"], ["June", 12]]), "Summary");
  const data = XLSX.write(book, { type: "base64", bookType: "numbers", numbers: numbersTemplate });
  const { FilePreview } = await office.load();
  if (!FilePreview) throw new Error("missing file preview");
  const host = document.createElement("div");
  const root = createRoot(host);
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  const parsed = vi.fn();
  vi.stubGlobal("Worker", class {
    onmessage!: (event: { data: { sheets: ReturnType<typeof workbookSheets> } }) => void;
    postMessage({ bytes }: { bytes: ArrayBuffer }) {
      this.onmessage({ data: { sheets: workbookSheets(XLSX, XLSX.read(new Uint8Array(bytes), { type: "array", dense: true })) } });
      parsed();
    }
    terminate() {}
  });
  try {
    const file = { name: "Sales.numbers", path: "/Sales.numbers", size: atob(data).length, data, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={file} onDownload={() => {}} />));
    await act(async () => { await vi.waitFor(() => expect(parsed).toHaveBeenCalledOnce()); });
    const grid = host.querySelector('[role="grid"]');
    expect(grid?.textContent).toContain("June");
    expect(grid?.textContent).toContain("12");
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});

it("opens the embedded Numbers preview without starting a workbook parser", async () => {
  const zip = new JSZip();
  zip.file("QuickLook/Preview.pdf", "%PDF-1.4");
  const data = await zip.generateAsync({ type: "base64" });
  const { FilePreview } = await office.load();
  if (!FilePreview) throw new Error("missing file preview");
  const host = document.createElement("div");
  const root = createRoot(host);
  const worker = vi.fn();
  vi.stubGlobal("Worker", worker);
  const create = vi.fn(() => "blob:numbers-preview");
  const revoke = vi.fn();
  vi.stubGlobal("URL", class extends URL { static createObjectURL = create; static revokeObjectURL = revoke; });
  try {
    const file = { name: "Budget.numbers", path: "/Budget.numbers", size: atob(data).length, data, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={file} onDownload={() => {}} />));
    expect(host.querySelector("iframe")?.getAttribute("src")).toBe("blob:numbers-preview");
    expect(create).toHaveBeenCalledOnce();
    expect(worker).not.toHaveBeenCalled();
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
  expect(revoke).toHaveBeenCalledWith("blob:numbers-preview");
});

it("checks repeated header images before serializing a Word preview", async () => {
  const { checkDocxDomBudget } = await import("./OfficeView");
  const body = document.createElement("section");
  const header = document.createElement("img");
  header.setAttribute("src", "data:image/png;base64,iVBORw0KGgo=");
  body.append(header);
  expect(() => checkDocxDomBudget([body], 64)).not.toThrow();
  body.append(header.cloneNode());
  expect(() => checkDocxDomBudget([body], 64)).toThrow();
});

it("tameLinks keeps canonical credential-free http(s) URLs and strips unsafe or userinfo links", async () => {
  const { tameLinks } = await import("./OfficeView");
  const root = document.createElement("div");
  root.innerHTML =
    '<a id="ok" href="https://example.com/doc?x=1">ok</a>' +
    '<a id="cred" href="https://user:pass@evil.example/doc">cred</a>' +
    '<a id="bs" href="https://evil.example\\@trusted.example/doc">bs</a>' +
    '<a id="js" href="javascript:alert(1)" target="_top" rel="opener">js</a>';
  tameLinks(root);
  const ok = root.querySelector("#ok")!;
  expect(ok.getAttribute("href")).toBe("https://example.com/doc?x=1");
  expect(ok.getAttribute("target")).toBe("_blank");
  expect(ok.getAttribute("rel")).toBe("noopener noreferrer");
  for (const id of ["#cred", "#bs", "#js"]) {
    const el = root.querySelector(id)!;
    expect(el.hasAttribute("href"), id).toBe(false);
    expect(el.hasAttribute("target"), id).toBe(false);
    expect(el.hasAttribute("rel"), id).toBe(false);
  }
});

it("keeps finite positive iframe dimensions when DocFrame measures a zero-width container", async () => {
  const zip = new JSZip();
  const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
  zip.file("[Content_Types].xml", '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>');
  zip.file("_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="doc" Type="${rel}/officeDocument" Target="word/document.xml"/></Relationships>`);
  zip.file("word/document.xml", '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Scaled doc</w:t></w:r></w:p><w:sectPr><w:pgSz w:w="12240" w:h="15840"/></w:sectPr></w:body></w:document>');
  const data = await zip.generateAsync({ type: "uint8array" });
  const { FilePreview } = await office.load();
  if (!FilePreview) throw new Error("missing file preview");
  const host = document.createElement("div");
  const root = createRoot(host);
  let resizeCb: (() => void) | null = null;
  vi.stubGlobal("fetch", () => Promise.resolve(new Response(data as Uint8Array<ArrayBuffer>)));
  vi.stubGlobal("Blob", NodeBlob);
  vi.stubGlobal("ResizeObserver", class {
    constructor(cb: () => void) { resizeCb = cb; }
    observe() {}
    disconnect() {}
  });
  try {
    const file = { name: "Small.docx", path: "/Small.docx", size: data.length, stream: true, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={file} onDownload={() => {}} />));
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(host.querySelector("iframe")?.getAttribute("srcdoc")).toContain("Scaled doc");
    });
    const iframe = host.querySelector("iframe")!;
    // jsdom clientWidth/clientHeight are 0; ResizeObserver firing at 0x0 must not produce scale(0) or empty/NaN dimensions.
    await act(async () => { resizeCb?.(); });
    expect(iframe.style.width).toMatch(/^\d+(\.\d+)?px$/);
    expect(iframe.style.height).toMatch(/^\d+(\.\d+)?px$/);
    expect(parseFloat(iframe.style.width)).toBeGreaterThan(0);
    expect(parseFloat(iframe.style.height)).toBeGreaterThan(0);
    expect(iframe.style.transform).not.toBe("scale(0)");
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});

it("shows convert error instead of spinning forever when PDF URL signing returns empty", async () => {
  const { FilePreview } = await office.load();
  if (!FilePreview) throw new Error("missing file preview");
  const host = document.createElement("div");
  const root = createRoot(host);
  vi.stubGlobal("fetch", vi.fn(async (input: string | URL | Request) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url.includes("/file/convert")) {
      return new Response(JSON.stringify({ path: "/tmp/legacy.pdf" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response("not found", { status: 404 });
  }));
  try {
    // No auth token is set in jsdom, so signURL resolves to "" after /file/convert succeeds.
    const file = { name: "Legacy.doc", path: "/Legacy.doc", size: 2048, stream: true, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={file} onDownload={() => {}} />));
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(host.textContent).toContain(t("office.convert_failed"));
    });
    expect(host.textContent).not.toContain(t("office.converting"));
    expect(host.textContent).toContain(t("office.download"));
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});

it("resets preview mode when file changes from renderable docx to legacy doc without remounting", async () => {
  const zip = new JSZip();
  const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
  zip.file("[Content_Types].xml", '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>');
  zip.file("_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="doc" Type="${rel}/officeDocument" Target="word/document.xml"/></Relationships>`);
  zip.file("word/document.xml", '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>First doc</w:t></w:r></w:p></w:body></w:document>');
  const data = await zip.generateAsync({ type: "uint8array" });
  const { FilePreview } = await office.load();
  if (!FilePreview) throw new Error("missing file preview");
  const host = document.createElement("div");
  const root = createRoot(host);
  const seenUrls: string[] = [];
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("Blob", NodeBlob);
  vi.stubGlobal("fetch", vi.fn(async (input: string | URL | Request) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    seenUrls.push(url);
    if (url.includes("/file/convert")) {
      return new Response(JSON.stringify({ error: "no converter", code: "no_converter" }), {
        status: 501,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response(data as Uint8Array<ArrayBuffer>);
  }));
  try {
    const docx = { name: "First.docx", path: "/First.docx", size: data.length, stream: true, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={docx} onDownload={() => {}} />));
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(host.querySelector("iframe")?.getAttribute("srcdoc")).toContain("First doc");
    });

    const doc = { name: "Second.doc", path: "/Second.doc", size: 4096, stream: true, is_dir: false, truncated: false };
    await act(async () => root.render(<FilePreview mid="demo" file={doc} onDownload={() => {}} />));
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(seenUrls.some((u) => u.includes("/file/convert") && u.includes("Second.doc"))).toBe(true);
    });
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});
