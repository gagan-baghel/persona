import { useEffect, useRef, useState } from "react";
import { apiBlob } from "../../lib/api";
import { mediaURL, type ThreadMedia } from "../../lib/connectors";
import { itemHeaders, useItemManager } from "../../lib/manager-choice";
import { t } from "../../i18n";
import { ImageViewer } from "../chat/ImageViewer";

/** Header-authenticated media: DOM URLs contain only a local blob, never credentials. */
export function ConnectorPicture({ id, media, compact = false, manager: explicitManager }: { id: string; media: ThreadMedia; compact?: boolean; manager?: string }) {
  const tile = useRef<HTMLDivElement>(null);
  const shownManager = useItemManager();
  const manager = explicitManager ?? shownManager;
  const [attempt, setAttempt] = useState(0);
  const [src, setSrc] = useState("");
  const [failed, setFailed] = useState(false);
  const [viewing, setViewing] = useState(false);
  const ref = media.ref || media.thumb || "";
  useEffect(() => {
    const controller = new AbortController();
    let objectURL = "";
    setSrc(""); setFailed(false); setViewing(false);
    let started = false;
    const start = () => {
      if (started || controller.signal.aborted) return;
      started = true;
      const path = mediaURL(id, ref).replace(/^.*\/api\/v1/, "");
      void apiBlob(path, { signal: controller.signal, headers: itemHeaders(manager) }).then(blob => {
        if (controller.signal.aborted) return;
        objectURL = URL.createObjectURL(blob); setSrc(objectURL);
      }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    };
    // Defer the authenticated blob fetch itself, including rows clipped by collapsed sections.
    let observer: IntersectionObserver | undefined;
    if (typeof IntersectionObserver !== "undefined" && tile.current) {
      observer = new IntersectionObserver(entries => {
        if (entries.some(entry => entry.isIntersecting)) { observer?.disconnect(); start(); }
      });
      observer.observe(tile.current);
    } else start();
    return () => { observer?.disconnect(); controller.abort(); if (objectURL) URL.revokeObjectURL(objectURL); };
  }, [id, ref, manager, attempt]);
  return <div ref={tile} data-connector-picture onClick={e => e.stopPropagation()} className={compact ? "mt-1 w-20" : "w-64 max-w-full"}>
    {failed ? <button type="button" className="min-h-11 w-full rounded-control bg-inset p-2 text-xs text-ink-2" onClick={() => setAttempt(n => n + 1)} aria-label={t("inbox-connectorthread.retry_image")}>
      {t("inbox-connectorthread.image_failed")} · {t("inbox-connectorthread.retry_image")}
    </button> : <button type="button" disabled={!src} onClick={() => setViewing(true)} aria-label={t("inbox-connectorthread.view_image")} className="block min-h-11 w-full overflow-hidden rounded-control bg-inset focus-visible:outline-2 focus-visible:outline-accent">
      {src ? <img src={src} alt={media.name || t("inbox-connectorthread.view_image")} loading="lazy" onError={() => setFailed(true)} className={compact ? "h-16 w-20 object-cover" : "max-h-72 w-full object-contain"} /> : <span role="status" className="text-xs text-ink-3">{t("inbox-connectorthread.image_loading")}</span>}
    </button>}
    {viewing && src && !failed && <ImageViewer images={[{ id: src, src, mime: media.mime }]} start={0} onClose={() => setViewing(false)} />}
  </div>;
}
