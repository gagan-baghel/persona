// Short-lived, single-resource-scoped signed URLs and WebSocket auth helpers.
// What the first screen reads is in lib/url-sign-reads.ts, which this file re-exports. Here: what only lazy chunks call:
// the batched hook for a list of URLs, whether signs are pending, the signed socket handle, downloads and the new tab.
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { credentialOwner, enc, subscribeCredentialOwner } from "./api";
import { fileOpenRoutePath, hasSigParam, inFlight, isHubApiURL, peekSignedURL, queued, revokeBlobURL, signSocketURL, signURL } from "./url-sign-reads";

export {
  authHeaders,
  fetchWithAuth,
  fileOpenRoutePath,
  isHubApiURL,
  peekSignedURL,
  resetSignedURLCache,
  signSocketURL,
  signURL,
  toHubApiPath,
  useSignedURL,
  wsAuthProtocols,
} from "./url-sign-reads";

/** Whether any short-lived URL sign requests are currently queued or in flight. */
export function hasPendingSigns(): boolean {
  return queued.length > 0 || inFlight.size > 0;
}

/** React hook that resolves a list of URLs to short-lived signed URLs in a single batched sign call. Like useSignedURL,
 *  past the cache's refresh point each URL keeps the newest signed one shown, never an older one (#29512). */
export function useSignedURLs(urls: readonly string[]): (string | undefined)[] {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "");
  const sigKey = `${owner}\0${urls.join("\n")}`;
  const [map, setMap] = useState<Record<string, string>>({});
  const shown = useRef<Record<string, string>>({});

  useEffect(() => {
    const missing = [...new Set(urls.filter((u) => isHubApiURL(u) && !hasSigParam(u) && !peekSignedURL(u)))];
    if (!missing.length) return;
    const ac = new AbortController();
    void Promise.all(
      missing.map((u) =>
        signURL(u, { signal: ac.signal })
          .then((signed) => [u, signed] as const)
          .catch(() => [u, ""] as const),
      ),
    ).then((pairs) => {
      if (ac.signal.aborted) return;
      setMap((prev) => {
        let changed = false;
        const next = { ...prev };
        for (const [u, signed] of pairs) {
          const k = `${owner}\0${u}`;
          if (signed && next[k] !== signed) {
            next[k] = signed;
            changed = true;
          }
        }
        return changed ? next : prev;
      });
    });
    return () => ac.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sigKey]);

  const out = urls.map((u) => {
    const k = `${owner}\0${u}`;
    return peekSignedURL(u) ?? shown.current[k] ?? map[k];
  });
  useEffect(() => {
    const next: Record<string, string> = {};
    urls.forEach((u, i) => {
      const signed = out[i];
      if (signed) next[`${owner}\0${u}`] = signed;
    });
    shown.current = next; // only the URLs drawn now: a list that changes does not keep the others
  });
  return out;
}

export interface SignedSocketLike {
  binaryType: BinaryType;
  readonly readyState: number;
  onopen: ((ev: Event) => unknown) | null;
  onmessage: ((ev: MessageEvent) => unknown) | null;
  onerror: ((ev: Event) => unknown) | null;
  onclose: ((ev: CloseEvent) => unknown) | null;
  send(data: string | ArrayBufferLike | Blob | ArrayBufferView): void;
  close(code?: number, reason?: string): void;
}

/**
 * Opens a relayed hub WebSocket after asynchronously minting a fresh short-lived `?sig=` URL, presenting the standard
 * socket handle immediately so state machines (`VoiceConversation`, meeting `recorder`) can bind handlers synchronously.
 */
export function openSignedSocket(wsURL: string, opts?: { token?: string }): SignedSocketLike {
  const ac = new AbortController();
  let real: WebSocket | null = null;
  let closed = false;
  let binaryType: BinaryType = "blob";

  const proxy: SignedSocketLike = {
    get binaryType() {
      return real ? real.binaryType : binaryType;
    },
    set binaryType(v: BinaryType) {
      binaryType = v;
      if (real) real.binaryType = v;
    },
    get readyState() {
      if (real) return real.readyState;
      return closed ? WebSocket.CLOSED : WebSocket.CONNECTING;
    },
    onopen: null,
    onmessage: null,
    onerror: null,
    onclose: null,
    send(data) {
      real?.send(data);
    },
    close(code?: number, reason?: string) {
      if (closed) return;
      closed = true;
      ac.abort();
      if (real) {
        real.close(code, reason);
      }
    },
  };

  const failClosed = () => {
    if (closed) return;
    closed = true;
    proxy.onerror?.(new Event("error"));
    proxy.onclose?.(typeof CloseEvent !== "undefined" ? new CloseEvent("close") : ({ type: "close" } as CloseEvent));
  };

  void signSocketURL(wsURL, { signal: ac.signal, token: opts?.token })
    .then((signed) => {
      if (closed) return;
      if (!signed) {
        failClosed();
        return;
      }
      const ws = new WebSocket(signed);
      ws.binaryType = binaryType;
      real = ws;
      ws.onopen = (ev) => proxy.onopen?.(ev);
      ws.onmessage = (ev) => proxy.onmessage?.(ev);
      ws.onerror = (ev) => proxy.onerror?.(ev);
      ws.onclose = (ev) => {
        closed = true;
        proxy.onclose?.(ev);
      };
    })
    .catch(() => failClosed());

  return proxy;
}

/** Triggers a native streaming browser download using a fresh short-lived single-file signed URL (supports large files). */
export async function downloadHubFile(apiURL: string, filename?: string): Promise<void> {
  const signed = isHubApiURL(apiURL) ? await signURL(apiURL, { fresh: true, noCache: true }) : apiURL;
  if (!signed) throw new Error("Unable to sign download URL");
  const a = document.createElement("a");
  a.href = signed;
  a.download = filename ?? "";
  a.rel = "noopener";
  document.body.append(a);
  a.click();
  a.remove();
  if (signed.startsWith("blob:")) {
    window.setTimeout(() => revokeBlobURL(signed), 60_000);
  }
}

/** Opens a hub file in a new tab synchronously via the tokenless `/file` SPA route (avoids popup blockers and token leaks). */
export function openHubFileInNewTab(apiURL: string, opts?: { download?: boolean; name?: string }): void {
  const target = isHubApiURL(apiURL) ? fileOpenRoutePath(apiURL, opts) : apiURL;
  if (!target) return;
  window.open(target, "_blank", "noopener,noreferrer");
}

/** Convenience click handler for download links (`<a>`) that keeps `href` tokenless and streams via a fresh signed URL on click. */
export function onDownloadLinkClick(
  e: { defaultPrevented: boolean; button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; preventDefault: () => void },
  apiURL: string,
  filename?: string,
  onError?: (err: unknown) => void,
): void {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  void downloadHubFile(apiURL, filename).catch((err) => onError?.(err));
}

export { enc };
