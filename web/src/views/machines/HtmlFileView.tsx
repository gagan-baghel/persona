import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { apiBlob, enc, errorText, fileDownloadURL, isAbort } from "../../lib/api";
import { fileOpenRoutePath, onDownloadLinkClick } from "../../lib/url-sign";
import { dirName, fileName } from "../../lib/files";
import { machineFileViewPath } from "../../lib/machine-route";
import { rewriteHtmlTabLinks, sandboxForTab } from "../../lib/html-tab-preview";
import { href, onLinkClick, type Route } from "../../lib/router";
import { useStore } from "../../lib/store";
import { Button, IconButton, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { HtmlPreview } from "../session/files/HtmlPreview";

type Preview = { status: "loading" } | { status: "ready"; html: string; title: string } | { status: "error"; message: string };

const actionClass = "inline-flex h-8 items-center gap-1.5 whitespace-nowrap rounded-control border border-line bg-field px-2.5 text-label font-medium text-ink-2 hover:bg-hover hover:text-ink";

export function HtmlFileView({ mid, path, onToggleSidebar }: { mid: string; path: string; onToggleSidebar: () => void }) {
  const machine = useStore((s) => s.machines.find((m) => m.id === mid)?.name || mid);
  const [preview, setPreview] = useState<Preview>({ status: "loading" });
  const [attempt, setAttempt] = useState(0);
  const name = fileName(path);
  const title = (preview.status === "ready" && preview.title) || name;
  const files: Route = { name: "machine", mid, subview: "files", path: dirName(path) || "/" };

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    void apiBlob(`/machines/${enc(mid)}/file/download?path=${enc(path)}`, { allowHtmlResponse: true, signal })
      .then((blob) => blob.text())
      .then((html) => {
        if (signal.aborted) return;
        const prepared = rewriteHtmlTabLinks(html, mid, path, (target) => machineFileViewPath(mid, target));
        setPreview({ status: "ready", ...prepared });
      })
      .catch((error: unknown) => {
        if (!signal.aborted && !isAbort(error)) setPreview({ status: "error", message: errorText(error) });
      });
    return () => controller.abort();
  }, [mid, path, attempt]);

  useEffect(() => {
    const previous = document.title;
    document.title = `${title} · ${machine}`;
    return () => { document.title = previous; };
  }, [title, machine]);

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line bg-surface px-3">
        <IconButton icon="sidebar" label={t("machines-machinedetail.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-meta font-semibold text-ink">{title}</h1>
          <div className="truncate font-mono text-submeta text-ink-3" title={`${machine} · ${path}`}>{machine} · {path}</div>
        </div>
        <a
          href={href(files)} onClick={(event) => onLinkClick(event, files)} className={actionClass}
          aria-label={t("sidepanel.files")} title={t("sidepanel.files")}
        >
          <Icon name="folder" size={14} />
          <span className="hidden sm:inline">{t("sidepanel.files")}</span>
        </a>
        <a
          href={fileOpenRoutePath(fileDownloadURL(mid, path), { download: true, name })} download={name}
          onClick={(e) => onDownloadLinkClick(e, fileDownloadURL(mid, path), name)} className={actionClass}
          aria-label={t("machines-files.download")} title={t("machines-files.download")}
        >
          <Icon name="download" size={14} />
          <span className="hidden sm:inline">{t("machines-files.download")}</span>
        </a>
      </header>
      {preview.status === "loading" && (
        <div className="flex flex-1 items-center justify-center"><Loading label={name} /></div>
      )}
      {preview.status === "error" && (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
          <p className="max-w-lg text-meta text-red" role="alert">{t("machines-files.load_error", { error: preview.message })}</p>
          <Button tone="secondary" onClick={() => { setPreview({ status: "loading" }); setAttempt((n) => n + 1); }}>
            {t("machines-files.retry")}
          </Button>
        </div>
      )}
      {preview.status === "ready" && (
        <HtmlPreview
          html={preview.html}
          title={title}
          mid={mid}
          path={path}
          sandbox={sandboxForTab}
          referrerPolicy="no-referrer"
          onReload={() => setAttempt((n) => n + 1)}
        />
      )}
    </div>
  );
}
