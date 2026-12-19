// Office documents in the web's file viewer (docs/web/web.md "Office", #1345): docx through docx-preview, pptx through our
// own reader (lib/pptx.ts), and anything else, or either when it fails, as a PDF the machine's LibreOffice writes
// (file/convert). The rendered pages go into a frame with no scripts and no network (srcdoc, empty sandbox, CSP):
// a document is someone else's content, and nothing in it may run as this page or call out.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, ApiError, enc, errorText, fileDownloadURL, isAbort, pastHub } from "../../lib/api";
import { signURL } from "../../lib/url-sign";
import { extOf, OFFICE_RENDERED } from "../../lib/files";
import { SANS, withFallback } from "../../lib/fonts";
import { bytes, safeWebURL } from "../../lib/format";
import { IWORK_PREVIEWS, readZipEntry } from "../../lib/zip-range";
import { Button, Loading } from "../../ui/atoms";
import { fileBytes } from "../../views/session/files/file-data";
import { prepareDocumentArchive, readDocumentZip } from "../../lib/document-archive";
import { DOCUMENT_BYTES, OFFICE_INPUT_BYTES, DocumentPreviewLimit } from "../../lib/document-preview-limits";
import { rangeReader } from "../../views/session/files/file-range";
import { Empty } from "../../views/session/files/parts";
import { t } from "../../i18n";
import type { ModuleFilePreviewProps } from "../../core/module-host";
import { tRich } from "../../i18n/rich";

const PAD = 24; // the frame's margin around the pages

type Rendered = { html: string; css: string; width: number; count: number; unit: "pages" | "slides"; partial?: boolean };
const IWORK = ["pages", "key", "numbers"];

type State =
  | { kind: "loading"; label: string }
  | { kind: "preview"; url: string; pdf: boolean }
  | { kind: "rendered"; doc: Rendered }
  | { kind: "pdf"; url: string }
  | { kind: "error"; title: string; detail: string; convertible: boolean; missing?: boolean };

export function OfficeView({ mid, cwd, file, onDownload }: ModuleFilePreviewProps) {
  const ext = extOf(file.name);
  const renderable = OFFICE_RENDERED.includes(ext) && typeof file.text !== "string";
  const iwork = IWORK.includes(ext) && typeof file.text !== "string";
  const defaultWant = renderable ? "render" : iwork ? "preview" : "pdf";
  const fileKey = `${mid}\0${cwd ?? ""}\0${file.path}\0${file.name}\0${defaultWant}`;
  const [state, setState] = useState<State>({ kind: "loading", label: t("office.opening") });
  const [wantState, setWantState] = useState<{ key: string; want: "render" | "preview" | "pdf" }>({ key: fileKey, want: defaultWant });
  const want = wantState.key === fileKey ? wantState.want : defaultWant;
  const setWant = (next: "render" | "preview" | "pdf") => setWantState({ key: fileKey, want: next });

  useEffect(() => {
    const ac = new AbortController();
    const fail = (title: string, e: unknown, convertible: boolean) =>
      !isAbort(e) && !ac.signal.aborted && setState({ kind: "error", title, detail: errorText(e), convertible, missing: e instanceof ApiError && e.code === "no_converter" });
    if (want === "preview") {
      // iWork documents carry a preview Apple's apps wrote: a PDF of every page, or a picture of the first
      let url = "";
      setState({ kind: "loading", label: t("office.reading_preview") });
      readZipEntry(rangeReader(mid, file, cwd, ac.signal), file.size, IWORK_PREVIEWS, DOCUMENT_BYTES, ac.signal)
        .then((got) => {
          if (ac.signal.aborted) return;
          if (!got) return setWantState({ key: fileKey, want: "pdf" });
          const pdf = got.name.toLowerCase().endsWith(".pdf");
          url = URL.createObjectURL(new Blob([got.data as Uint8Array<ArrayBuffer>], { type: pdf ? "application/pdf" : got.name.toLowerCase().endsWith(".png") ? "image/png" : "image/jpeg" }));
          setState({ kind: "preview", url, pdf });
        })
        .catch((e) => (isAbort(e) || ac.signal.aborted ? undefined : setWantState({ key: fileKey, want: "pdf" })));
      return () => {
        ac.abort();
        if (url) URL.revokeObjectURL(url);
      };
    }
    if (want === "render") {
      setState({ kind: "loading", label: t("office.opening_size", { size: bytes(file.size) }) });
      (async () => {
        if (file.size > OFFICE_INPUT_BYTES) throw new Error(t("office.too_large", { size: bytes(file.size) }));
        const data = await fileBytes(mid, file, cwd, ac.signal, OFFICE_INPUT_BYTES);
        ac.signal.throwIfAborted();
        let partial = false;
        const onPartial = () => { partial = true; };
        const doc = ext.startsWith("ppt") || ext === "potx" ? await renderPptx(data, ac.signal, onPartial) : await renderDocx(await prepareDocumentArchive(data, ac.signal, onPartial), ac.signal, onPartial);
        doc.partial = partial;
        if (!ac.signal.aborted) setState({ kind: "rendered", doc });
      })().catch((e) => fail(t("office.render_failed"), e instanceof DocumentPreviewLimit ? t("office.preview_limit") : e, true));
    } else {
      setState({ kind: "loading", label: t("office.converting") });
      // the hub gives the machine's LibreOffice 2 minutes (hub/download.go)
      api<{ path: string }>(`/machines/${enc(mid)}/file/convert?path=${enc(file.path)}&cwd=${enc(cwd ?? "")}&to=pdf`, { signal: ac.signal, timeout: pastHub(120_000) })
        .then(async (r) => {
          const signed = await signURL(fileDownloadURL(mid, r.path, "", { inline: true }), { signal: ac.signal });
          if (ac.signal.aborted) return;
          if (!signed) throw new Error(t("office.convert_failed"));
          setState({ kind: "pdf", url: signed });
        })
        .catch((e) => fail(t("office.convert_failed"), e, false));
    }
    return () => ac.abort();
  }, [mid, cwd, file, ext, want, fileKey]);

  const bar = (left: React.ReactNode, right?: React.ReactNode) => (
    <div className="flex min-h-9 shrink-0 items-center gap-2 border-b border-line px-3 py-1 text-submeta whitespace-nowrap text-ink-3 tabular-nums">
      <span className="min-w-0 flex-1 truncate">{left}</span>
      {right}
    </div>
  );

  if (state.kind === "loading")
    return (
      <div className="flex flex-1 items-center justify-center">
        <Loading label={state.label} />
      </div>
    );
  if (state.kind === "error") {
    const detail = state.missing ? (
      <>
        {t("office.no_libreoffice")}
        <br />
        {tRich("office.install_macos", { command: <code className="whitespace-nowrap">brew install --cask libreoffice</code> })}
        <br />
        {tRich("office.install_linux", { command: <code className="whitespace-nowrap">apt install libreoffice</code> })}
      </>
    ) : (
      state.detail
    );
    return (
      <Empty
        icon="info"
        title={state.missing ? t("office.needs_libreoffice") : state.title}
        detail={detail}
        action={
          <div className="flex gap-2">
            {state.convertible && (
              <Button icon="retry" onClick={() => setWant("pdf")}>
                {t("office.to_pdf")}
              </Button>
            )}
            <Button icon="arrowDown" onClick={onDownload}>
              {t("office.download")}
            </Button>
          </div>
        }
      />
    );
  }
  if (state.kind === "preview")
    return (
      <>
        {bar(
          state.pdf ? t("office.own_preview") : t("office.own_preview_image"),
          <Button tone="quiet" onClick={() => setWant("pdf")}>
            {t("office.to_pdf")}
          </Button>,
        )}
        {state.pdf ? (
          <iframe src={state.url} title={file.name} className="min-h-0 w-full flex-1 border-0 bg-inset" />
        ) : (
          <div className="flex min-h-0 flex-1 items-start justify-center overflow-auto bg-inset p-6">
            <img src={state.url} alt={file.name} className="max-w-full rounded-[6px] shadow-[0_1px_3px_rgba(0,0,0,.18),0_8px_24px_rgba(0,0,0,.12)]" />
          </div>
        )}
      </>
    );
  if (state.kind === "pdf")
    return (
      <>
        {bar(
          t("office.libreoffice_pdf"),
          (renderable || iwork) && (
            <Button tone="quiet" onClick={() => setWant(renderable ? "render" : "preview")}>
              {renderable ? t("office.render_preview") : t("office.builtin_preview")}
            </Button>
          ),
        )}
        <iframe src={state.url} title={file.name} className="min-h-0 w-full flex-1 border-0 bg-inset" />
      </>
    );
  return (
    <>
      {bar(
        state.doc.partial ? t("office.partial_preview") : `${t(state.doc.unit === "slides" ? "office.slides" : "office.pages", { count: state.doc.count })} · ${bytes(file.size)}`,
        <Button tone="quiet" onClick={() => setWant("pdf")}>
          {t("office.to_pdf")}
        </Button>,
      )}
      <DocFrame doc={state.doc} title={file.name} />
    </>
  );
}

/** The pages in a script-less frame, scaled down to the panel's width (never up). */
function DocFrame({ doc, title }: { doc: Rendered; title: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 600, h: 600 });
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => {
      if (el.clientWidth > 0 && el.clientHeight > 0) {
        setSize((prev) => (prev.w === el.clientWidth && prev.h === el.clientHeight ? prev : { w: el.clientWidth, h: el.clientHeight }));
      }
    };
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    measure();
    return () => ro.disconnect();
  }, []);
  const dark = document.documentElement.classList.contains("dark");
  const natural = Math.max(1, doc.width + PAD * 2);
  const scale = size.w > 0 ? Math.min(1, size.w / natural) : 1;
  const srcDoc = `<!doctype html><html><head><meta charset="utf-8"><meta name="referrer" content="no-referrer">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src data:; base-uri 'none'; form-action 'none'">
<style>:root{--muted:${dark ? "#9aa0a6" : "#5f6368"};color-scheme:${dark ? "dark" : "light"}}html,body{margin:0;background:${dark ? "#161719" : "#eceef1"}}body{padding:${PAD}px}${doc.css}</style>
</head><body>${doc.html}</body></html>`;
  return (
    <div ref={box} className="relative min-h-0 flex-1 overflow-hidden bg-inset">
      <iframe
        title={title}
        referrerPolicy="no-referrer"
        // no allow-scripts, no allow-same-origin: links may open a new tab, nothing else
        sandbox="allow-popups allow-popups-to-escape-sandbox"
        srcDoc={srcDoc}
        className="absolute top-0 left-0 border-0"
        style={{ width: size.w / scale, height: size.h / scale, transform: `scale(${scale})`, transformOrigin: "0 0" }}
      />
    </div>
  );
}

/** Web links open in a new tab; any other kind of link (javascript:, file:, userinfo URLs, anchors) is dropped. */
export function tameLinks(root: Element) {
  for (const a of root.querySelectorAll("a[href]")) {
    const safe = safeWebURL(a.getAttribute("href") ?? undefined);
    if (safe) {
      a.setAttribute("href", safe);
      a.setAttribute("target", "_blank");
      a.setAttribute("rel", "noopener noreferrer");
    } else {
      a.removeAttribute("href");
      a.removeAttribute("target");
      a.removeAttribute("rel");
    }
  }
}

/** A length in a style (pt / px / in / cm) in px. */
function lengthPx(v: string): number {
  const n = parseFloat(v);
  if (!Number.isFinite(n)) return 0;
  if (v.endsWith("pt")) return (n * 4) / 3;
  if (v.endsWith("in")) return n * 96;
  if (v.endsWith("cm")) return (n * 96) / 2.54;
  if (v.endsWith("mm")) return (n * 96) / 25.4;
  return n;
}

const DOCX_CSS = `
.docx-wrapper{background:transparent!important;padding:0!important;display:flex;flex-direction:column;align-items:center;font-family:${SANS}}
.docx-wrapper>section.docx{box-shadow:0 1px 3px rgba(0,0,0,.18),0 8px 24px rgba(0,0,0,.12)!important;margin-bottom:${PAD}px!important}
a{color:#0563c1}
`;

/** Puts fallbacks on every font-family docx-preview wrote, in its style sheets and on its elements. */
function fontFallbacks(css: string, body: Element): string {
  for (const el of body.querySelectorAll<HTMLElement>("[style*=font-family]")) el.style.fontFamily = withFallback(el.style.fontFamily);
  return css.replace(/font-family:\s*([^;}]+)/g, (_, f: string) => `font-family: ${withFallback(f.replace(/\s*!important\s*$/, ""))}${/!important\s*$/.test(f) ? " !important" : ""}`);
}

export function checkDocxDomBudget(roots: Element[], maxChars = DOCUMENT_BYTES) {
  let nodes = 0;
  let chars = 0;
  for (const root of roots) {
    const walker = document.createTreeWalker(root);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (++nodes > 50_000) throw new DocumentPreviewLimit();
      chars += node.nodeValue?.length ?? 0;
      if (node instanceof Element) {
        chars += 2 * node.tagName.length + 5;
        for (const attr of node.attributes) chars += attr.name.length + attr.value.length + 4;
      }
      if (chars > maxChars) throw new DocumentPreviewLimit();
    }
  }
}

async function renderDocx(data: ArrayBuffer, signal: AbortSignal, onPartial: () => void): Promise<Rendered> {
  const { renderAsync } = await import("docx-preview");
  signal.throwIfAborted();
  // detached containers: the pages are serialized into the frame, never shown in this page
  const body = document.createElement("div");
  const styles = document.createElement("div");
  await renderAsync(data, body, styles, {
    className: "docx",
    inWrapper: true,
    breakPages: true,
    ignoreLastRenderedPageBreak: true,
    useBase64URL: true, // the frame cannot read this page's blob: URLs
    renderHeaders: true,
    renderFooters: true,
    renderFootnotes: true,
    renderEndnotes: true,
    renderComments: false,
    experimental: true,
  });
  signal.throwIfAborted();
  try { checkDocxDomBudget([body, styles]); }
  catch (error) {
    if (!(error instanceof DocumentPreviewLimit)) throw error;
    onPartial();
    const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
    const prefix = document.createElement("pre");
    let remaining = 250_000;
    for (let node = walker.nextNode(); node && remaining > 0; node = walker.nextNode()) {
      const text = node.nodeValue?.slice(0, remaining);
      if (text) { prefix.append(text, "\n"); remaining -= text.length + 1; }
    }
    return { html: prefix.outerHTML, css: "pre{white-space:pre-wrap;overflow-wrap:anywhere}", count: 1, width: 600, unit: "pages" };
  }
  tameLinks(body);
  const css = fontFallbacks([...styles.querySelectorAll("style")].map((st) => st.textContent ?? "").join("\n"), body).replace(/</g, "\\3c ");
  const pages = [...body.querySelectorAll("section.docx")] as HTMLElement[];
  const width = Math.max(600, ...pages.map((p) => lengthPx(p.style.width)));
  const html = body.innerHTML;
  if (html.length + css.length > DOCUMENT_BYTES) throw new DocumentPreviewLimit();
  return { html, css: css + DOCX_CSS, width: Math.round(width), count: pages.length, unit: "pages" };
}

async function renderPptx(data: ArrayBuffer, signal: AbortSignal, onPartial: () => void): Promise<Rendered> {
  const [zip, { readPptx, deckHTML, DECK_CSS }] = await Promise.all([readDocumentZip(data, signal), import("../../lib/pptx")]);
  const deck = await readPptx(zip, (s) => new DOMParser().parseFromString(s, "application/xml"), { signal, onPartial });
  signal.throwIfAborted();
  if (!deck.slides.length) throw new Error(t("office.no_slides"));
  return { html: deckHTML(deck, DOCUMENT_BYTES, onPartial), css: DECK_CSS, width: deck.width, count: deck.slides.length, unit: "slides" };
}
