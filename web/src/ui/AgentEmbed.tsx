// Lazy-loaded sandboxed renderer for Antigravity `<agent-embed src="file:///...html">` blocks.
// Fetches the local HTML through the hub's authenticated file endpoint (capped at 2 MB), injects
// theme tokens + ResizeObserver + strict CSP, and degrades to a clickable file card on failure.

import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { errorText, fileDownloadURL, isAbort, READ_TIMEOUT_MS } from "../lib/api";
import { fetchWithAuth } from "../lib/url-sign";
import { AGENT_EMBED_MAX_BYTES, isTrustedAgentEmbedPath } from "../lib/agent-embed";
import {
  AGENT_EMBED_MIN_HEIGHT,
  AGENT_EMBED_NARROW_BREAKPOINT_PX,
  buildAgentEmbedDocument,
  clampAgentEmbedHeight,
  mapPersonaToAntigravityThemeVars,
} from "../lib/agent-embed-doc";
import { boundedBlobReader } from "../lib/bounded-blob";
import { fileName } from "../lib/files";
import { observePageThemeTokens, readPageThemeTokens, type ThemeSnapshot } from "../lib/html-runtime/theme-tokens";
import { openPanel } from "../lib/panel";
import { Icon } from "./icons";
import { ReplyStreaming } from "./ReplyBlocks";

const ALLOWED_HTML_MIMES = [
  "text/html",
  "application/xhtml+xml",
  "text/plain",
  "application/octet-stream",
  "",
] as const;

export const AGENT_EMBED_SANDBOX = "allow-scripts allow-popups allow-popups-to-escape-sandbox";

function makeNonce(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `ae-${Math.random().toString(36).slice(2)}-${Date.now().toString(36)}`;
}

async function readBlobText(blob: Blob): Promise<string> {
  if (typeof blob.text === "function") return await blob.text();
  if (typeof blob.arrayBuffer === "function") {
    return new TextDecoder("utf-8").decode(await blob.arrayBuffer());
  }
  return await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ""));
    reader.onerror = () => reject(reader.error ?? new Error("Failed to read HTML blob"));
    reader.readAsText(blob, "utf-8");
  });
}

function useNarrowViewport(): boolean {
  const [narrow, setNarrow] = useState(() => {
    if (typeof window === "undefined") return false;
    if (typeof window.matchMedia === "function") {
      return window.matchMedia(`(max-width: ${AGENT_EMBED_NARROW_BREAKPOINT_PX - 1}px)`).matches;
    }
    return window.innerWidth < AGENT_EMBED_NARROW_BREAKPOINT_PX;
  });

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia(`(max-width: ${AGENT_EMBED_NARROW_BREAKPOINT_PX - 1}px)`);
    const update = () => setNarrow(mq.matches);
    update();
    mq.addEventListener?.("change", update);
    return () => mq.removeEventListener?.("change", update);
  }, []);

  return narrow;
}

export interface AgentEmbedProps {
  mid: string;
  cwd?: string;
  path: string;
  readOnly?: boolean;
}

type LoadState =
  | { status: "idle" }
  | { status: "loading" }
  | { status: "ready"; html: string; initialTheme: ThemeSnapshot }
  | { status: "error"; reason: string };

export function AgentEmbed({ mid, cwd, path, readOnly }: AgentEmbedProps) {
  const streaming = useContext(ReplyStreaming);
  const trusted = useMemo(() => isTrustedAgentEmbedPath(path), [path]);
  const [approved, setApproved] = useState(trusted);
  const [reloadCount, setReloadCount] = useState(0);
  const [state, setState] = useState<LoadState>({ status: "idle" });
  const [measuredHeight, setMeasuredHeight] = useState<number>(160);
  const narrow = useNarrowViewport();
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const nonceRef = useRef<string>("");
  if (!nonceRef.current) nonceRef.current = makeNonce();
  const nonce = nonceRef.current;
  const loadedKeyRef = useRef<string>("");
  const latestThemeRef = useRef<ThemeSnapshot>(readPageThemeTokens());

  // Reset approval when the target path changes.
  useEffect(() => {
    setApproved(trusted);
    loadedKeyRef.current = "";
    setState({ status: "idle" });
  }, [mid, path, trusted]);

  // Fetch local HTML once streaming completes and the path is trusted or user-approved.
  useEffect(() => {
    if (streaming || !approved) return;
    const fetchKey = `${mid}\0${path}\0${reloadCount}`;
    if (loadedKeyRef.current === fetchKey) return;

    let alive = true;
    const closed = new AbortController();
    setState({ status: "loading" });

    const run = async () => {
      const timeout = new AbortController();
      const timer = setTimeout(() => timeout.abort(), READ_TIMEOUT_MS);
      const signal = typeof AbortSignal.any === "function" ? AbortSignal.any([closed.signal, timeout.signal]) : closed.signal;
      try {
        const res = await fetchWithAuth(fileDownloadURL(mid, path, ""), { signal });
        if (!res.ok) {
          await res.body?.cancel();
          throw new Error(res.status === 404 ? t("ui-markdown.embed_not_found") : `HTTP ${res.status}`);
        }
        const blob = await boundedBlobReader({
          maxBytes: AGENT_EMBED_MAX_BYTES,
          mimeTypes: ALLOWED_HTML_MIMES,
        })(res, signal);
        const html = await readBlobText(blob);
        if (!alive) return;
        const snap = readPageThemeTokens();
        latestThemeRef.current = snap;
        loadedKeyRef.current = fetchKey;
        setMeasuredHeight(160);
        setState({ status: "ready", html, initialTheme: snap });
      } catch (err) {
        if (!alive || isAbort(err)) return;
        setState({ status: "error", reason: errorText(err) });
      } finally {
        clearTimeout(timer);
      }
    };

    void run();
    return () => {
      alive = false;
      closed.abort();
    };
  }, [mid, path, streaming, approved, reloadCount]);

  const doc = useMemo(() => {
    if (state.status !== "ready") return null;
    return buildAgentEmbedDocument({
      html: state.html,
      nonce,
      theme: state.initialTheme,
    });
  }, [state, nonce]);

  const postTheme = (snap: ThemeSnapshot) => {
    const win = iframeRef.current?.contentWindow;
    if (!win) return;
    win.postMessage(
      {
        __personaAgentEmbed: true,
        nonce,
        kind: "theme",
        dark: snap.dark,
        vars: mapPersonaToAntigravityThemeVars(snap),
      },
      "*",
    );
  };

  // Live theme sync without reloading the iframe.
  useEffect(() => {
    if (state.status !== "ready") return;
    return observePageThemeTokens((snap) => {
      latestThemeRef.current = snap;
      postTheme(snap);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.status, nonce]);

  // Listen for ResizeObserver height updates from this iframe only.
  useEffect(() => {
    if (state.status !== "ready") return;
    const onMessage = (event: MessageEvent) => {
      if (!iframeRef.current || event.source !== iframeRef.current.contentWindow) return;
      const data = event.data as { __personaAgentEmbed?: unknown; nonce?: unknown; kind?: unknown; height?: unknown } | null;
      if (!data || data.__personaAgentEmbed !== true || data.nonce !== nonce) return;
      if (data.kind === "resize" && typeof data.height === "number" && Number.isFinite(data.height) && data.height > 0) {
        setMeasuredHeight(Math.ceil(data.height));
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [state.status, nonce]);

  const name = fileName(path);
  const openLocalFile = () => {
    openPanel({ kind: "file", mid, path, cwd, ...(readOnly ? { readOnly: true } : {}) });
  };

  // While streaming, hold off fetching until the reply finishes.
  if (streaming) {
    return (
      <div
        className="not-prose my-2 flex items-center gap-2 rounded-card border border-line bg-inset/60 px-3 py-2 text-label text-ink-3"
        data-agent-embed="streaming"
      >
        <Icon name="file" size={14} className="shrink-0" />
        <span className="min-w-0 flex-1 truncate font-mono">{name}</span>
        <span className="shrink-0">{t("ui-markdown.embed_streaming")}</span>
      </div>
    );
  }

  // Untrusted paths require an explicit user click before fetching and executing scripts.
  if (!approved) {
    return (
      <div
        className="not-prose my-2 flex flex-wrap items-center gap-2 rounded-card border border-line bg-inset/60 px-3 py-2 text-label text-ink-2"
        data-agent-embed="gated"
      >
        <Icon name="layers" size={14} className="shrink-0 text-ink-3" />
        <div className="min-w-0 flex-1">
          <div className="truncate font-medium text-ink" title={path}>{name}</div>
          <div className="truncate font-mono text-submeta text-ink-3" title={path}>{path}</div>
        </div>
        <button
          type="button"
          onClick={() => setApproved(true)}
          className="touch-hit inline-flex h-7 shrink-0 items-center gap-1 rounded-control bg-accent px-2.5 text-label font-medium text-accent-ink transition-opacity hover:opacity-90"
          data-agent-embed-load
        >
          {t("ui-markdown.embed_click_to_load")}
        </button>
        <button
          type="button"
          onClick={openLocalFile}
          className="touch-hit inline-flex h-7 shrink-0 items-center gap-1 rounded-control border border-line px-2 text-label text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          aria-label={t("ui-markdown.embed_open_file")}
          title={t("ui-markdown.embed_open_file")}
        >
          <Icon name="external" size={12} />
        </button>
      </div>
    );
  }

  if (state.status === "idle" || state.status === "loading") {
    return (
      <div
        className="not-prose my-2 flex items-center gap-2 rounded-card border border-line bg-inset/60 px-3 py-2 text-label text-ink-3"
        data-agent-embed="loading"
      >
        <Icon name="file" size={14} className="shrink-0" />
        <span className="min-w-0 flex-1 truncate font-mono" title={path}>{name}</span>
        <span className="shrink-0">{t("ui-markdown.embed_loading")}</span>
      </div>
    );
  }

  if (state.status === "error" || !doc) {
    return (
      <div
        className="not-prose my-2 flex flex-wrap items-center gap-2 rounded-card border border-line bg-inset/60 px-3 py-2 text-label text-ink-2"
        data-agent-embed="error"
      >
        <Icon name="file" size={14} className="shrink-0 text-ink-3" />
        <button
          type="button"
          onClick={openLocalFile}
          className="touch-hit min-w-0 flex-1 text-left hover:underline"
          title={path}
          data-agent-embed-fallback-link
        >
          <div className="truncate font-medium text-ink">{name}</div>
          <div className="truncate text-submeta text-ink-3">
            {t("ui-markdown.embed_load_failed")}
            {state.status === "error" && state.reason ? ` · ${state.reason}` : ""}
          </div>
        </button>
        <button
          type="button"
          onClick={() => {
            loadedKeyRef.current = "";
            setReloadCount((n) => n + 1);
          }}
          className="touch-hit inline-flex h-7 shrink-0 items-center gap-1 rounded-control border border-line px-2 text-label text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          data-agent-embed-retry
        >
          <Icon name="retry" size={12} />
          {t("ui-markdown.embed_retry")}
        </button>
      </div>
    );
  }

  const height = Math.max(AGENT_EMBED_MIN_HEIGHT, clampAgentEmbedHeight(measuredHeight, narrow));

  return (
    <div className="not-prose my-2 w-full min-w-0" data-agent-embed="ready" data-agent-embed-path={path}>
      <iframe
        ref={iframeRef}
        title={name}
        sandbox={AGENT_EMBED_SANDBOX}
        srcDoc={doc.srcDoc}
        onLoad={() => postTheme(latestThemeRef.current)}
        style={{ height: `${height}px` }}
        className="block w-full border-0 bg-transparent"
      />
    </div>
  );
}
