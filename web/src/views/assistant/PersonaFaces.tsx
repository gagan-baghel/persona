// Package faces without the current-look store: lazy upload/picker chunks use these explicit-persona views without
// importing Persona.ts's module-lifetime hub subscriptions (and its store import cycle).
import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { credentialOwner, getToken, subscribeCredentialOwner } from "../../lib/api";
import { avatarFile, dotFile, personaFileURL, type PersonaInfo, type PersonaState } from "../../lib/persona";
import { isHubApiURL, signURL } from "../../lib/url-sign-reads";
import { cx } from "../../ui/atoms";
import { SignedImg } from "../../ui/SignedImg";
import { canCacheFaceBlob, evictFaceBlob, loadFaceBlob, peekFaceBlob } from "./face-cache";
import { MochiFace } from "./MochiFace";
import { useReducedMotion } from "./face-motion";

/** Whether the page is dark now (the theme's class on <html>), for the dark avatar. */
function useDarkPage(): boolean {
  const read = () => typeof document !== "undefined" && document.documentElement.classList.contains("dark");
  const [dark, setDark] = useState(read);
  useEffect(() => {
    if (typeof MutationObserver === "undefined") return;
    const o = new MutationObserver(() => setDark(read()));
    o.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    return () => o.disconnect();
  }, []);
  return dark;
}

interface FaceProps {
  size: number;
  persona: PersonaInfo | null;
  fallback?: ReactNode;
  className?: string;
  /** False for a card with no package: its own fallback, not the current built-in look. */
  current?: boolean;
}

/**
 * A face file's src backed by an in-memory Blob URL cache (#31673) with a second try (#29512): hub persona files are
 * fetched with `Authorization: Bearer` and kept as rev-keyed `blob:` URLs so state switches and view remounts render
 * synchronously without refetching under the signed-URL `no-store` header. If blob caching is unavailable or fails,
 * it falls back to `<SignedImg>` with one fresh-sign retry before handing the slot to the stand-in.
 */
function useFaceSource(url: string): { src: string | undefined; failed: boolean; onError: () => void } {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "");
  const key = url ? `${owner}\0${url}` : "";
  const cached = peekFaceBlob(url);
  const wantBlob = Boolean(url && isHubApiURL(url) && canCacheFaceBlob() && getToken());
  const [at, setAt] = useState<{
    key: string;
    blob?: string;
    blobFailed?: boolean;
    retry?: string;
    trying?: boolean;
    failed?: boolean;
  }>({ key });
  const cur = at.key === key ? at : { key };
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => { live.current = false; };
  }, []);

  useEffect(() => {
    if (!wantBlob || cached || cur.blob || cur.blobFailed || cur.retry || cur.trying || cur.failed) return;
    const ac = new AbortController();
    void loadFaceBlob(url, { signal: ac.signal })
      .then((blobURL) => {
        if (ac.signal.aborted || !live.current) return;
        setAt((s) => (s.key === key && (s.retry || s.trying || s.failed)
          ? s
          : (blobURL ? { key, blob: blobURL } : { key, blobFailed: true })));
      })
      .catch(() => {
        if (ac.signal.aborted || !live.current) return;
        setAt((s) => (s.key === key && (s.retry || s.trying || s.failed) ? s : { key, blobFailed: true }));
      });
    return () => ac.abort();
  }, [url, key, wantBlob, cached, cur.blob, cur.blobFailed, cur.retry, cur.trying, cur.failed]);

  const settle = (next: { blob?: string; blobFailed?: boolean; retry?: string; failed?: boolean }) => {
    if (live.current) setAt((s) => (s.key === key ? { key, blobFailed: s.blobFailed, ...next } : s));
  };
  const showingBlob = Boolean(cached || cur.blob);
  const onError = () => {
    if (!url || cur.failed || cur.trying) return;
    if (cur.retry) {
      if (showingBlob) evictFaceBlob(url);
      setAt({ key, blobFailed: cur.blobFailed, retry: cur.retry, failed: true });
      return;
    }
    setAt({ key, blobFailed: cur.blobFailed, trying: true });
    if (showingBlob) {
      evictFaceBlob(url);
      void loadFaceBlob(url, { fresh: true }).then(
        (blobURL) => settle(blobURL ? { blob: blobURL, retry: blobURL } : { failed: true }),
        () => settle({ failed: true }),
      );
      return;
    }
    void signURL(url, { fresh: true }).then(
      (signed) => settle(signed ? { retry: signed } : { failed: true }),
      () => settle({ failed: true }),
    );
  };
  const src = !url
    ? undefined
    : cur.retry ?? cached ?? cur.blob ?? (!wantBlob || cur.blobFailed ? url : undefined);
  return { src, failed: Boolean(cur.failed), onError };
}

export function PackagePersonaAvatar({ size, persona, fallback, className, current = false }: FaceProps) {
  const dark = useDarkPage();
  const file = persona ? avatarFile(persona.manifest, size * Math.max(2, Math.ceil(typeof devicePixelRatio === "number" ? devicePixelRatio : 2)), dark) : undefined;
  const face = useFaceSource(persona && file ? personaFileURL(persona, file) : "");
  if (!persona || !file || face.failed) return current ? <MochiFace size={size} className={className} /> : <>{fallback}</>;
  return (
    <SignedImg
      src={face.src}
      alt=""
      aria-hidden
      draggable={false}
      onError={face.onError}
      width={size}
      height={size}
      className={cx("shrink-0 rounded-full object-cover", className)}
      style={{ width: size, height: size }}
    />
  );
}

export function PackagePersonaDot({ size, state, persona, fallback, className, current = false }: FaceProps & { state: PersonaState }) {
  const still = useReducedMotion();
  const file = persona ? dotFile(persona.manifest, state) : undefined;
  const face = useFaceSource(persona && file ? personaFileURL(persona, file) : "");
  if (!persona || !file || face.failed) return current ? <MochiFace size={size} state={state} className={className} /> : <>{fallback}</>;
  if (still) return <StillFrame url={face.src} size={size} className={className} onError={face.onError} />;
  return (
    <SignedImg
      src={face.src}
      alt=""
      aria-hidden
      draggable={false}
      onError={face.onError}
      width={size}
      height={size}
      className={cx("shrink-0 object-contain", className)}
      style={{ width: size, height: size }}
    />
  );
}

function StillFrame({ url, size, className, onError }: { url: string | undefined; size: number; className?: string; onError: () => void }) {
  const ref = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    if (!url) return;
    const ac = new AbortController();
    let live = true;
    const resolve = url.startsWith("blob:")
      ? Promise.resolve(url)
      : loadFaceBlob(url, { signal: ac.signal }).then((blobURL) => blobURL ?? signURL(url, { signal: ac.signal }));
    void resolve
      .then((resolved) => {
        if (!live) return;
        if (!resolved) {
          onError();
          return;
        }
        const img = new Image();
        img.onload = () => {
          const c = ref.current;
          if (!live || !c) return;
          const k = Math.max(1, Math.ceil(typeof devicePixelRatio === "number" ? devicePixelRatio : 1));
          c.width = size * k;
          c.height = size * k;
          const g = c.getContext("2d");
          g?.clearRect(0, 0, c.width, c.height);
          g?.drawImage(img, 0, 0, c.width, c.height);
        };
        img.onerror = () => live && onError();
        img.src = resolved;
      })
      .catch(() => {
        if (live) onError();
      });
    return () => {
      live = false;
      ac.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [url, size]);
  return <canvas ref={ref} aria-hidden className={cx("shrink-0", className)} style={{ width: size, height: size }} />;
}
