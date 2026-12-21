// Two versions of a changed file side by side in the Git panel (docs/web/web.md "Compare", #1437; iOS / Mac: #1299): pictures
// next to each other or under a slider, documents (PDF / docx / pptx / xlsx) as a diff of their text by page, slide or
// sheet. A version comes from git/blob (written into the node's cache) or the working tree.
import { useEffect, useState } from "react";
import { api, enc, errorText, fileDownloadURL, isAbort } from "../../../lib/api";
import { fetchWithAuth } from "../../../lib/url-sign";
import { SignedImg } from "../../../ui/SignedImg";
import { compareDocumentLines, docxUnits, hunks, pairRows, pdfUnits, pptxUnits, ROW_SEP, shownText, workbookTextUnits, type Hunk, type Unit } from "../../../lib/compare";
import type { WorkbookText } from "../../../lib/workbook-text";
import { readDocumentZip, prepareWorkbookBytes } from "../../../lib/document-archive";
import { DOCUMENT_BYTES, DocumentPreviewLimit } from "../../../lib/document-preview-limits";
import { workerSheets } from "../../../lib/sheet-worker";
import { previewResponseBytes } from "./file-data";
import { extOf } from "../../../lib/files";
import { openPanel } from "../../../lib/panel";
import { Button, cx, Loading } from "../../../ui/atoms";
import { Empty, Segmented } from "./parts";
import { t } from "../../../i18n";
import { tRich } from "../../../i18n/rich";

const IMAGE_EXTS = ["png", "jpg", "jpeg", "gif", "webp", "bmp", "avif", "svg", "ico", "heic"];
const DOC_EXTS = ["pdf", "docx", "pptx", "xlsx", "xlsm", "xls", "ods"];

/** Whether the Git panel compares this file itself (instead of a text diff). */
export function compareKind(path: string): "image" | "doc" | null {
  const ext = extOf(path);
  return IMAGE_EXTS.includes(ext) ? "image" : DOC_EXTS.includes(ext) ? "doc" : null;
}

/** HEAD, INDEX, a commit or "<commit>^"; WORKTREE is the file as it is on disk. */
export type Rev = string;

interface Side {
  label: string;
  path?: string; // on the machine; missing: the file does not exist in that version
}

async function resolve(mid: string, cwd: string, root: string, path: string, rev: Rev, signal: AbortSignal): Promise<Side> {
  if (rev === "WORKTREE") return { label: t("session-files-compareview.worktree"), path: `${root.replace(/\/$/, "")}/${path}` };
  const b = await api<{ path?: string; missing?: boolean }>(`/machines/${enc(mid)}/git/blob?cwd=${enc(cwd)}&path=${enc(path)}&rev=${enc(rev)}`, { signal });
  const label = rev === "HEAD" ? "HEAD" : rev === "INDEX" ? t("session-files-compareview.index") : rev.endsWith("^") ? t("session-files-compareview.before_commit", { hash: rev.slice(0, 7) }) : rev.slice(0, 7);
  return { label, path: b.missing ? undefined : b.path };
}

export function CompareView({ mid, cwd, root, path, before, after, deleted }: { mid: string; cwd: string; root: string; path: string; before: Rev; after: Rev; deleted?: boolean }) {
  const [sides, setSides] = useState<[Side, Side] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const ac = new AbortController();
    setSides(null);
    setError("");
    Promise.all([resolve(mid, cwd, root, path, before, ac.signal), deleted && after === "WORKTREE" ? Promise.resolve({ label: t("session-files-compareview.worktree") }) : resolve(mid, cwd, root, path, after, ac.signal)])
      .then((s) => !ac.signal.aborted && setSides(s))
      .catch((e) => !isAbort(e) && setError(errorText(e)));
    return () => ac.abort();
  }, [mid, cwd, root, path, before, after, deleted]);
  if (error) return <Empty icon="info" title={t("session-files-compareview.versions_failed")} detail={error} />;
  if (!sides)
    return (
      <div className="flex flex-1 items-center justify-center">
        <Loading label={t("session-files-compareview.loading_versions")} />
      </div>
    );
  return compareKind(path) === "image" ? <ImageCompare mid={mid} sides={sides} /> : <DocCompare mid={mid} sides={sides} ext={extOf(path)} />;
}

function OpenButtons({ mid, sides }: { mid: string; sides: [Side, Side] }) {
  return (
    <div className="flex shrink-0 gap-1.5">
      {sides.map((s, i) =>
        s.path ? (
          <Button key={i} tone="quiet" onClick={() => openPanel({ kind: "file", mid, path: s.path! })}>
            {i === 0 ? t("session-files-compareview.open_old") : t("session-files-compareview.open_new")}
          </Button>
        ) : null,
      )}
    </div>
  );
}

// ── pictures ──────────────────────────────────────────────

function ImageCompare({ mid, sides }: { mid: string; sides: [Side, Side] }) {
  const [mode, setMode] = useState<"side" | "slide">("side");
  const [at, setAt] = useState(50);
  const src = (s: Side) => (s.path ? fileDownloadURL(mid, s.path, "", { inline: true }) : "");
  const both = sides.every((s) => s.path);
  const checker = { backgroundImage: "conic-gradient(var(--field) 25%, var(--inset) 0 50%, var(--field) 0 75%, var(--inset) 0)", backgroundSize: "20px 20px" };
  return (
    <>
      <div className="flex min-h-10 shrink-0 items-center gap-2 border-b border-line px-3 py-1.5">
        {both && <Segmented label={t("session-files-compareview.mode")} value={mode} onChange={setMode} options={[["side", t("session-files-compareview.side_by_side")], ["slide", t("session-files-compareview.slider")]]} />}
        <span className="min-w-0 flex-1 truncate text-submeta text-ink-3">
          {sides[0].label} → {sides[1].label}
        </span>
        <OpenButtons mid={mid} sides={sides} />
      </div>
      {mode === "side" || !both ? (
        <div className="grid min-h-0 flex-1 grid-cols-2 gap-px bg-line">
          {sides.map((s, i) => (
            <div key={i} className="flex min-h-0 flex-col bg-surface">
              <div className={cx("shrink-0 px-3 py-1.5 text-submeta font-medium", i === 0 ? "text-red" : "text-green")}>
                {i === 0 ? t("session-files-compareview.old") : t("session-files-compareview.new")} · {s.label}
              </div>
              <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-4" style={checker}>
                {s.path ? <SignedImg src={src(s)} alt="" className="max-h-full max-w-full shadow-hairline" /> : <span className="text-tree-row text-ink-3">{t("session-files-compareview.not_in_version")}</span>}
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden p-4" style={checker}>
            <div className="relative max-h-full max-w-full">
              <SignedImg src={src(sides[1])} alt={t("session-files-compareview.new")} className="block max-h-[70vh] max-w-full" />
              <SignedImg src={src(sides[0])} alt={t("session-files-compareview.old")} className="absolute inset-0 block h-full w-full object-contain" style={{ clipPath: `inset(0 ${100 - at}% 0 0)` }} />
              <div className="pointer-events-none absolute top-0 bottom-0 w-[2px] bg-accent" style={{ left: `${at}%` }} />
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-3 border-t border-line px-4 py-2 text-submeta whitespace-nowrap">
            <span className="text-red">{t("session-files-compareview.old")}</span>
            <input type="range" min={0} max={100} value={at} onChange={(e) => setAt(Number(e.target.value))} aria-label={t("session-files-compareview.divider")} className="flex-1 accent-[var(--accent)]" />
            <span className="text-green">{t("session-files-compareview.new")}</span>
          </div>
        </div>
      )}
    </>
  );
}

// ── documents ─────────────────────────────────────────────

async function unitsOf(mid: string, side: Side, ext: string, signal: AbortSignal): Promise<Unit[]> {
  if (!side.path) return [];
  const res = await fetchWithAuth(fileDownloadURL(mid, side.path, ""), { signal });
  if (!res.ok) {
    await res.body?.cancel();
    throw new Error(t("session-files-compareview.read_failed", { label: side.label, status: res.status }));
  }
  const data = await previewResponseBytes(res, signal, DOCUMENT_BYTES);
  signal.throwIfAborted();
  if (ext === "pdf") return pdfUnits(data, signal);
  const parse = (s: string) => new DOMParser().parseFromString(s, "application/xml");
  if (ext === "docx" || ext === "pptx") {
    const zip = await readDocumentZip(data, signal);
    signal.throwIfAborted();
    return ext === "docx" ? docxUnits(zip, parse) : pptxUnits(zip, parse, signal);
  }
  const prepared = await prepareWorkbookBytes(data, ext, signal);
  signal.throwIfAborted();
  const sheets = await workerSheets<WorkbookText>(new Worker(new URL("../../../lib/compare-workbook.worker.ts", import.meta.url), { type: "module" }), { bytes: prepared }, signal);
  return workbookTextUnits(sheets);
}

function DocCompare({ mid, sides, ext }: { mid: string; sides: [Side, Side]; ext: string }) {
  const [state, setState] = useState<{ hunks?: Hunk[]; added?: number; removed?: number; error?: string; tooBig?: boolean }>({});
  useEffect(() => {
    const ac = new AbortController();
    setState({});
    Promise.all(sides.map((s) => unitsOf(mid, s, ext, ac.signal)))
      .then(([a, b]) => {
        if (ac.signal.aborted) return;
        const ops = compareDocumentLines(a, b);
        if (!ops) return setState({ tooBig: true });
        setState({ hunks: hunks(ops), added: ops.filter((o) => o.kind === "add").length, removed: ops.filter((o) => o.kind === "del").length });
      })
      .catch((e) => {
        if (ac.signal.aborted || isAbort(e)) return;
        ac.abort();
        setState(e instanceof DocumentPreviewLimit ? { tooBig: true } : { error: errorText(e) });
      });
    return () => ac.abort();
  }, [mid, sides, ext]);
  const bar = (
    <div className="flex min-h-10 shrink-0 items-center gap-2 border-b border-line px-3 py-1.5 text-submeta whitespace-nowrap text-ink-3 tabular-nums">
      <span className="min-w-0 flex-1 truncate">
        {sides[0].label} → {sides[1].label}
        {state.hunks && (
          <>
            {" · "}
            {tRich("session-files-compareview.summary", {
              added: <span className="text-green">+{state.added}</span>,
              removed: <span className="text-red">−{state.removed}</span>,
              count: state.hunks.length,
            })}
          </>
        )}
      </span>
      <OpenButtons mid={mid} sides={sides} />
    </div>
  );
  if (state.error)
    return (
      <>
        {bar}
        <Empty icon="info" title={t("session-files-compareview.compare_failed")} detail={state.error} />
      </>
    );
  if (state.tooBig)
    return (
      <>
        {bar}
        <Empty icon="info" title={t("session-files-compareview.too_big")} detail={t("session-files-compareview.open_both")} />
      </>
    );
  if (!state.hunks)
    return (
      <>
        {bar}
        <div className="flex flex-1 items-center justify-center">
          <Loading label={t("session-files-compareview.loading_text")} />
        </div>
      </>
    );
  return (
    <>
      {bar}
      {state.hunks.length === 0 ? (
        <Empty icon="check" title={t("session-files-compareview.no_text_change")} detail={t("session-files-compareview.no_text_change_detail")} />
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto py-2">
          {state.hunks.map((h, i) => (
            <section key={i} className="mb-2">
              {h.skippedBefore > 0 && <div className="px-4 py-1 text-submeta text-ink-3">{t("session-files-compareview.skipped", { count: h.skippedBefore })}</div>}
              <div className="sticky top-0 z-10 bg-surface/95 px-4 py-1 text-label font-semibold text-ink-2 backdrop-blur">{h.unit}</div>
              {pairRows(h.ops).map((o, j) =>
                o.kind === "row" ? (
                  <div key={j} className="flex gap-2 bg-orange-tint/60 px-4 py-[3px] text-meta leading-[1.55] [overflow-wrap:anywhere]">
                    <span className="w-3 shrink-0 font-mono text-orange select-none">~</span>
                    <span className="min-w-0 text-ink-2">
                      {o.cells.map((c, k) => (
                        <span key={k}>
                          {k > 0 && <span className="text-ink-3">{ROW_SEP}</span>}
                          {c.old === c.new ? (
                            c.new
                          ) : (
                            <span className="text-ink">
                              <del className="text-red decoration-red/50">{c.old}</del>
                              <span className="px-0.5 text-ink-3">→</span>
                              <ins className="text-green no-underline">{c.new}</ins>
                            </span>
                          )}
                        </span>
                      ))}
                    </span>
                  </div>
                ) : (
                  <div
                    key={j}
                    className={cx(
                      "flex gap-2 px-4 py-[3px] text-meta leading-[1.55] whitespace-pre-wrap [overflow-wrap:anywhere]",
                      o.kind === "add" ? "bg-diff-add-bg text-ink" : o.kind === "del" ? "bg-diff-del-bg text-ink line-through decoration-red/40" : "text-ink-2",
                    )}
                  >
                    <span className={cx("w-3 shrink-0 font-mono select-none", o.kind === "add" ? "text-green" : o.kind === "del" ? "text-red" : "text-ink-3")}>{o.kind === "add" ? "+" : o.kind === "del" ? "−" : ""}</span>
                    <span className="min-w-0">{shownText(o.text)}</span>
                  </div>
                ),
              )}
            </section>
          ))}
        </div>
      )}
    </>
  );
}
