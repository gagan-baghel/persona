// An HTML file shown as a page (docs/web/web.md "HTML preview", #1413): in a sandboxed frame with scripts and the network
// off; each can be turned on for this file while it is open. lib/html-preview.ts has the policy.
import { useEffect, useMemo, useState, type HTMLAttributeReferrerPolicy } from "react";
import { errorText, fileDownloadURL, READ_TIMEOUT_MS } from "../../../lib/api";
import { fetchWithAuth } from "../../../lib/url-sign";
import { useArtifactsEnabled } from "../../../lib/artifacts-availability";
import { boundedBlobReader } from "../../../lib/bounded-blob";
import { inlineSiblings } from "../../../lib/html-inline";
import { hasScripts, previewDocument, relativeRefs, sandboxFor, type PreviewPolicy } from "../../../lib/html-preview";
import { navigate } from "../../../lib/router";
import { cx, IconButton, Loading, toast } from "../../../ui/atoms";
import { t } from "../../../i18n";

export function HtmlPreview({
  html,
  title,
  mid,
  path,
  sandbox = sandboxFor,
  referrerPolicy,
  onReload,
}: {
  html: string;
  title: string;
  mid: string;
  path: string;
  sandbox?: (policy: PreviewPolicy) => string;
  referrerPolicy?: HTMLAttributeReferrerPolicy;
  onReload?: () => void;
}) {
  const [scripts, setScripts] = useState(false);
  const [network, setNetwork] = useState(false);
  const [reloads, setReloads] = useState(0);
  const [publishing, setPublishing] = useState(false);
  const artifactsEnabled = useArtifactsEnabled() === true;
  const policy = { scripts, network };
  // Changing the sandbox policy requires a new browsing context before any scripts can run.
  const frameKey = `${reloads}:${scripts}:${network}`;
  const hasPageScripts = useMemo(() => hasScripts(html), [html]);
  const local = useMemo(() => relativeRefs(html), [html]);
  // files beside the page, read from the machine and put into it: the frame has no address to load them from
  const [inlined, setInlined] = useState<{ html: string; loaded: number; missing: number } | null>(null);
  useEffect(() => {
    let live = true;
    setInlined(null);
    if (!local) {
      setInlined({ html, loaded: 0, missing: 0 });
      return;
    }
    const closed = new AbortController();
    void inlineSiblings(html, path, async (p, maxBytes) => {
      closed.signal.throwIfAborted();
      const timeout = new AbortController();
      const timer = setTimeout(() => timeout.abort(), READ_TIMEOUT_MS);
      const signal = AbortSignal.any([closed.signal, timeout.signal]);
      try {
        const res = await fetchWithAuth(fileDownloadURL(mid, p, ""), { signal });
        if (!res.ok) {
          await res.body?.cancel();
          return null;
        }
        const mime = res.headers.get("Content-Type")?.split(";")[0].trim() ?? "";
        return await boundedBlobReader({ maxBytes, mimeTypes: [mime] })(res, signal);
      } finally {
        clearTimeout(timer);
      }
    }, closed.signal)
      .catch(() => ({ html, loaded: 0, missing: local }))
      .then((r) => live && setInlined(r));
    return () => {
      live = false;
      closed.abort();
    };
  }, [html, path, mid, local, reloads]);
  const srcDoc = useMemo(() => (inlined ? previewDocument(inlined.html, { scripts, network }) : ""), [inlined, scripts, network]);
  const state = scripts && network ? t("session-files-htmlpreview.state_both") : scripts ? t("session-files-htmlpreview.state_scripts") : network ? t("session-files-htmlpreview.state_network") : t("session-files-htmlpreview.state_none");
  const chip = (on: boolean) => cx("h-6 shrink-0 rounded-[6px] px-2 text-label font-medium whitespace-nowrap transition-colors", on ? "bg-orange-tint text-orange" : "text-ink-3 hover:bg-hover hover:text-ink");
  const handlePublish = async () => {
    if (!inlined || publishing) return;
    setPublishing(true);
    try {
      const { createArtifactDraftJSON } = await import("../../../lib/artifacts");
      const res = await createArtifactDraftJSON({ title: title || path.split("/").pop() || "index.html", html: inlined.html });
      navigate({ name: "published", draft: res.draft.draft_id });
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setPublishing(false);
    }
  };
  return (
    <>
      <div className="flex min-h-9 shrink-0 items-center gap-2 border-b border-line px-3 py-1 text-submeta whitespace-nowrap text-ink-3">
        <span className="min-w-0 flex-1 truncate" title={local ? t("session-files-htmlpreview.local_hint") : undefined}>
          {state}
          {inlined && inlined.loaded > 0 && ` · ${t("session-files-htmlpreview.loaded", { count: inlined.loaded })}`}
          {inlined && inlined.missing > 0 && ` · ${t("session-files-htmlpreview.missing", { count: inlined.missing })}`}
        </span>
        {artifactsEnabled && (
          <button type="button" disabled={!inlined || publishing} onClick={() => void handlePublish()} className={chip(false)}>
            {t("session-files-htmlpreview.publish")}
          </button>
        )}
        <button type="button" aria-pressed={scripts} onClick={() => setScripts(!scripts)} className={chip(scripts)}>
          {t("session-files-htmlpreview.scripts")}
        </button>
        <button type="button" aria-pressed={network} onClick={() => setNetwork(!network)} className={chip(network)}>
          {t("session-files-htmlpreview.network")}
        </button>
        <IconButton
          icon="retry"
          label={t("session-files-htmlpreview.reload")}
          onClick={() => {
            setReloads((n) => n + 1);
            onReload?.();
          }}
        />
      </div>
      {!scripts && hasPageScripts && (
        <div
          role="status"
          data-testid="html-scripts-blocked-banner"
          className="flex min-h-9 shrink-0 flex-wrap items-center justify-between gap-2 border-b border-line bg-inset px-3 py-1.5 text-label text-ink-2"
        >
          <span className="min-w-0">{t("session-files-htmlpreview.scripts_blocked_hint")}</span>
          <button
            type="button"
            onClick={() => setScripts(true)}
            className="h-6 shrink-0 rounded-chip bg-orange-tint px-2.5 text-label font-medium whitespace-nowrap text-orange transition-colors hover:opacity-90"
          >
            {t("session-files-htmlpreview.enable_scripts")}
          </button>
        </div>
      )}
      {!inlined ? (
        <div className="flex flex-1 items-center justify-center bg-inset">
          <Loading label={t("session-files-htmlpreview.loading_local", { count: local })} />
        </div>
      ) : (
        <iframe
          key={frameKey}
          title={title}
          sandbox={sandbox(policy)}
          referrerPolicy={referrerPolicy}
          srcDoc={srcDoc}
          className="min-h-0 w-full flex-1 border-0 bg-white"
        />
      )}
    </>
  );
}
