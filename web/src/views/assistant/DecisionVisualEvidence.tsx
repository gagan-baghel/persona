import { Suspense, useEffect, useRef, useState } from "react";
import { ApiError, apiBlob, credentialOwner } from "../../lib/api";
import { safeWebURL } from "../../lib/format";
import { defaultManager, MANAGER_HEADER } from "../../lib/manager-choice";
import { t } from "../../i18n";
import { lazyPage } from "../../lib/lazy-page";
import type { Todo, TodoAsk } from "../../lib/todos";

const ImageViewer = lazyPage(() => import("../chat/ImageViewer").then((m) => m.ImageViewer));

/** Visual evidence shared by the Needs you tray and overview decision rows. */
export function DecisionVisualEvidence({ ask, todo }: { ask: TodoAsk; todo: Pick<Todo, "id" | "manager"> }) {
  const [open, setOpen] = useState<string>();
  const [files, setFiles] = useState<Record<string, string>>({});
  // Image URLs the hub could not serve (deterministic rejection or a transient read failure).
  const [failed, setFailed] = useState<Record<string, boolean>>({});
  const manager = todo.manager ?? defaultManager();
  const owner = credentialOwner();
  const prefix = `/api/v1/todos/${encodeURIComponent(todo.id)}/images/decision-`;
  const shots = ask.visual_evidence?.screenshots;
  // Per-path blob registry: a loaded image stays mounted across polling refreshes (which re-parse
  // the JSON into fresh array/object references) instead of being revoked and refetched. Failed
  // paths are not in this map, so the next refresh retries them and recovers from transient errors.
  const blobUrlsRef = useRef(new Map<string, string>());
  const inflightRef = useRef(new Set<string>());
  const controllersRef = useRef(new Map<string, AbortController>());
  // Deterministic failures (400/401/403/404/410, e.g. a rejected or deleted image) never recover,
  // so they are not refetched on every polling refresh. Transient failures stay absent and retry.
  const terminalFailedRef = useRef(new Set<string>());

  function isLoadablePath(path: string | undefined): path is string {
    return Boolean(path?.startsWith(prefix) && /^[-0-9T:.Z]+$/.test(path.slice(prefix.length)));
  }

  function isTerminalBlobError(error: unknown): boolean {
    if (!(error instanceof ApiError)) return false;
    return error.status === 400 || error.status === 401 || error.status === 403 || error.status === 404 || error.status === 410;
  }

  // A change of todo scope, manager or owner invalidates every cached blob and in-flight request.
  const firstScopeRef = useRef(true);
  useEffect(() => {
    if (firstScopeRef.current) {
      firstScopeRef.current = false;
      return;
    }
    controllersRef.current.forEach((controller) => controller.abort());
    controllersRef.current.clear();
    inflightRef.current.clear();
    terminalFailedRef.current.clear();
    blobUrlsRef.current.forEach((url) => URL.revokeObjectURL(url));
    blobUrlsRef.current.clear();
    setFiles({});
    setFailed({});
  }, [prefix, manager, owner]);

  // Revoke every blob on unmount.
  useEffect(() => {
    const controllers = controllersRef.current;
    const blobUrls = blobUrlsRef.current;
    return () => {
      controllers.forEach((controller) => controller.abort());
      blobUrls.forEach((url) => URL.revokeObjectURL(url));
      controllers.clear();
      blobUrls.clear();
      inflightRef.current.clear();
      terminalFailedRef.current.clear();
    };
  }, []);

  // Reconcile the latest screenshot list. Depending on the (fresh-per-refresh) `shots` reference is
  // intentional: it is the retry trigger for previously failed paths, while paths already loaded or
  // in flight are skipped, so successful images never churn or flash.
  useEffect(() => {
    const wanted = new Set<string>();
    for (const shot of shots?.slice(0, 4) ?? []) {
      const path = shot.image_url;
      // The server marks deterministically rejected images unavailable and sends no URL for them.
      if (shot.unavailable || !isLoadablePath(path)) continue;
      wanted.add(path);
      if (blobUrlsRef.current.has(path) || inflightRef.current.has(path) || terminalFailedRef.current.has(path)) continue;

      const controller = new AbortController();
      controllersRef.current.set(path, controller);
      inflightRef.current.add(path);
      void apiBlob(path.slice("/api/v1".length), {
        signal: controller.signal,
        tokenOwner: owner,
        headers: { [MANAGER_HEADER]: manager },
      })
        .then((blob) => {
          if (controller.signal.aborted || credentialOwner() !== owner) return;
          if (controllersRef.current.get(path) === controller) {
            controllersRef.current.delete(path);
            inflightRef.current.delete(path);
          }
          const url = URL.createObjectURL(blob);
          blobUrlsRef.current.set(path, url);
          terminalFailedRef.current.delete(path);
          setFiles((previous) => ({ ...previous, [path]: url }));
          setFailed((previous) => {
            if (!previous[path]) return previous;
            const next = { ...previous };
            delete next[path];
            return next;
          });
        })
        .catch((error: unknown) => {
          if (controller.signal.aborted || credentialOwner() !== owner) return;
          if (controllersRef.current.get(path) === controller) {
            controllersRef.current.delete(path);
            inflightRef.current.delete(path);
          }
          // A rejected path or a vanished file must leave an explicit marker, not just a bare label (#28548).
          setFailed((previous) => (previous[path] ? previous : { ...previous, [path]: true }));
          // Deterministic statuses never recover on their own: stop refetching them every poll.
          if (isTerminalBlobError(error)) terminalFailedRef.current.add(path);
        });
    }

    // Reclaim every path that left the list (image_url changed, the shot became unavailable, or the
    // list shrank): revoke loaded blobs and abort requests still in flight.
    for (const path of new Set([...blobUrlsRef.current.keys(), ...controllersRef.current.keys(), ...terminalFailedRef.current])) {
      if (wanted.has(path)) continue;
      const url = blobUrlsRef.current.get(path);
      if (url) URL.revokeObjectURL(url);
      blobUrlsRef.current.delete(path);
      controllersRef.current.get(path)?.abort();
      controllersRef.current.delete(path);
      inflightRef.current.delete(path);
      terminalFailedRef.current.delete(path);
      setFiles((previous) => {
        if (!(path in previous)) return previous;
        const next = { ...previous };
        delete next[path];
        return next;
      });
      setFailed((previous) => {
        if (!(path in previous)) return previous;
        const next = { ...previous };
        delete next[path];
        return next;
      });
    }
    // `isLoadablePath` and the refs are stable; `shots` is the per-refresh retry trigger.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shots, prefix, manager, owner]);
  const screenshots = (ask.visual_evidence?.screenshots ?? []).slice(0, 4);
  const images = screenshots.flatMap((shot, index) => {
    const url = files[shot.image_url ?? ""] || safeWebURL(shot.preview_url);
    if (!url) return [];
    const name = shot.label?.trim() || t("todos.image_label", { n: index + 1 });
    return [{ id: `decision-visual-${index}`, name, url, caption: shot.caption?.trim() }];
  });
  if (!screenshots.length) return null;
  const start = images.findIndex((image) => image.id === open);
  const isUnavailable = (shot: (typeof screenshots)[number]) =>
    shot.unavailable === true || (!!shot.image_url && failed[shot.image_url] === true);
  return (
    <section data-decision-visual-evidence aria-label={t("todos.images_section", { count: screenshots.length })} className="flex min-w-0 flex-col gap-1.5 pt-1">
      <span className="text-submeta font-medium text-ink-3">{t("todos.images_section", { count: screenshots.length })}</span>
      <div className="flex min-w-0 flex-wrap gap-2">
        {images.map((image) => (
          <button key={image.id} type="button" onClick={() => setOpen(image.id)} className="group flex w-40 min-w-0 flex-col gap-1 text-left" aria-label={t("todos.image_open", { name: image.name })}>
            <img src={image.url} alt={image.name} className="h-24 w-40 rounded-control object-cover ring-1 ring-inset ring-line transition-shadow group-hover:ring-2 group-hover:ring-accent" />
            <span className="truncate text-label font-medium text-ink-2">{image.name}</span>
            {image.caption && <span className="truncate text-submeta text-ink-3">{image.caption}</span>}
          </button>
        ))}
      </div>
      {screenshots.map((shot, index) => {
        if (images.some((image) => image.id === `decision-visual-${index}`)) return null;
        const name = shot.label?.trim() || t("todos.image_label", { n: index + 1 });
        return (
          <span
            key={`missing-${index}`}
            data-image-unavailable={isUnavailable(shot) ? "true" : undefined}
            className="flex min-w-0 flex-wrap items-baseline gap-x-1.5 text-submeta text-ink-3"
          >
            <span className="truncate">{name}</span>
            {isUnavailable(shot) && (
              <span className="shrink-0 font-medium text-ink-3">{t("todos.image_unavailable")}</span>
            )}
          </span>
        );
      })}
      {start >= 0 && (
        <Suspense fallback={null}>
          <ImageViewer images={images.map((image) => ({ id: image.id, src: image.url, label: image.name, name: image.name }))} start={start} onClose={() => setOpen(undefined)} />
        </Suspense>
      )}
    </section>
  );
}
