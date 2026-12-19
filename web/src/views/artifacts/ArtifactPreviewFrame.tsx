import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { isSafePreviewUrl, previewSandbox } from "../../lib/artifacts";
import { Button, cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export const ARTIFACT_PREVIEW_READY_EVENT = "persona:artifact-preview-ready";
const LOAD_GRACE_MS = 400;
const LOAD_TIMEOUT_MS = 10_000;

export function ArtifactPreviewFrame({
  previewUrl,
  title,
  allowDownloads,
  heightClass = "h-72",
  compact = false,
}: {
  previewUrl: string;
  title: string;
  allowDownloads: boolean;
  heightClass?: string;
  compact?: boolean;
}) {
  const safe = isSafePreviewUrl(previewUrl);
  const expectedOrigin = useMemo(() => {
    if (!safe) return "";
    try {
      return new URL(previewUrl).origin;
    } catch {
      return "";
    }
  }, [previewUrl, safe]);

  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [attempt, setAttempt] = useState(0);
  const statusRef = useRef(status);
  statusRef.current = status;
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const graceTimerRef = useRef<number | null>(null);
  const openedExternalRef = useRef(false);

  const setStatusNow = useCallback((next: "loading" | "ready" | "error") => {
    statusRef.current = next;
    setStatus(next);
  }, []);

  const clearGraceTimer = useCallback(() => {
    if (graceTimerRef.current !== null) {
      window.clearTimeout(graceTimerRef.current);
      graceTimerRef.current = null;
    }
  }, []);

  const retry = useCallback(() => {
    clearGraceTimer();
    openedExternalRef.current = false;
    setStatusNow("loading");
    setAttempt((n) => n + 1);
  }, [clearGraceTimer, setStatusNow]);

  // Reset state whenever previewUrl changes.
  useEffect(() => {
    clearGraceTimer();
    openedExternalRef.current = false;
    setStatusNow("loading");
    setAttempt(0);
  }, [previewUrl, clearGraceTimer, setStatusNow]);

  // Listen for the preview page runtime's postMessage handshake.
  useEffect(() => {
    if (!safe || !expectedOrigin) return;
    const onMessage = (e: MessageEvent) => {
      if (e.origin !== expectedOrigin) return;
      const frameWin = iframeRef.current?.contentWindow;
      if (!frameWin || e.source !== frameWin) return;
      if (e.data && typeof e.data === "object" && (e.data as { type?: unknown }).type === ARTIFACT_PREVIEW_READY_EVENT) {
        clearGraceTimer();
        setStatusNow("ready");
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [safe, expectedOrigin, clearGraceTimer, setStatusNow]);

  // Overall timeout if the iframe never settles (e.g. stalled connection).
  useEffect(() => {
    if (!safe || status !== "loading") return;
    const timer = window.setTimeout(() => {
      if (statusRef.current === "loading") setStatusNow("error");
    }, LOAD_TIMEOUT_MS);
    return () => window.clearTimeout(timer);
  }, [safe, status, previewUrl, attempt, setStatusNow]);

  // Auto-retry once when returning to the tab after opening the preview externally
  // (for example, after accepting a local certificate in a new tab).
  useEffect(() => {
    if (!safe || status !== "error") return;
    const maybeRetry = () => {
      if (!openedExternalRef.current) return;
      if (document.visibilityState === "hidden") return;
      retry();
    };
    document.addEventListener("visibilitychange", maybeRetry);
    window.addEventListener("focus", maybeRetry);
    return () => {
      document.removeEventListener("visibilitychange", maybeRetry);
      window.removeEventListener("focus", maybeRetry);
    };
  }, [safe, status, retry]);

  useEffect(() => clearGraceTimer, [clearGraceTimer]);

  const handleLoad = () => {
    if (statusRef.current === "ready") return;
    clearGraceTimer();
    graceTimerRef.current = window.setTimeout(() => {
      graceTimerRef.current = null;
      if (statusRef.current !== "ready") setStatusNow("error");
    }, LOAD_GRACE_MS);
  };

  const handleError = useCallback(() => {
    clearGraceTimer();
    setStatusNow("error");
  }, [clearGraceTimer, setStatusNow]);

  // Native error listener ensures non-bubbling iframe error events always transition cleanly.
  useEffect(() => {
    const el = iframeRef.current;
    if (!el || status === "error") return;
    el.addEventListener("error", handleError);
    return () => el.removeEventListener("error", handleError);
  }, [status, previewUrl, attempt, handleError]);

  if (!safe) {
    return (
      <div
        role="alert"
        className="flex items-start gap-2 rounded-control border border-line bg-inset px-3 py-2.5 text-xs text-ink-2"
      >
        <Icon name="shieldAlert" size={15} className="mt-0.5 shrink-0 text-red" />
        <span className="min-w-0 break-words">
          {previewUrl ? t("artifacts.preview_unsafe_origin") : t("artifacts.preview_unavailable")}
        </span>
      </div>
    );
  }

  return (
    <div className="flex flex-col overflow-hidden rounded-control border border-line bg-inset">
      <div className="flex items-center justify-between gap-2 border-b border-line bg-surface px-2.5 py-1.5 text-label text-ink-2">
        <span className="flex min-w-0 items-center gap-1.5 truncate">
          <Icon name="shield" size={13} className="shrink-0 text-ink-3" />
          <span className="truncate">{t("artifacts.preview_isolated_hint")}</span>
        </span>
        <Button
          size="sm"
          tone="quiet"
          icon="external"
          href={previewUrl}
          onClick={() => {
            if (statusRef.current === "error") openedExternalRef.current = true;
          }}
          className="shrink-0"
        >
          {t("artifacts.open_preview")}
        </Button>
      </div>
      {status === "error" ? (
        <div
          role="status"
          data-preview-error=""
          className={cx(
            "flex w-full bg-inset",
            compact
              ? "flex-col items-start gap-2 px-3.5 py-3 text-left sm:flex-row sm:items-center sm:justify-between"
              : "flex-col items-center justify-center gap-2 px-4 py-7 text-center",
          )}
        >
          <div className={cx("flex min-w-0 items-center gap-2.5", !compact && "flex-col gap-1.5")}>
            <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-surface text-ink-3 shadow-hairline">
              <Icon name="web" size={17} />
            </span>
            <div className="min-w-0">
              <p className="text-sm font-medium text-ink">{t("artifacts.preview_load_failed_title")}</p>
              <p className={cx("text-xs leading-relaxed text-ink-2", !compact && "mx-auto mt-0.5 max-w-xs")}>
                {t("artifacts.preview_load_failed_hint")}
              </p>
            </div>
          </div>
          <div className={cx("flex shrink-0 flex-wrap items-center gap-2", !compact && "mt-1 justify-center")}>
            <Button
              size="sm"
              tone="primary"
              icon="external"
              href={previewUrl}
              testId="open-preview-new-tab"
              onClick={() => {
                openedExternalRef.current = true;
              }}
            >
              {t("artifacts.open_in_new_tab")}
            </Button>
            <Button
              size="sm"
              tone="secondary"
              icon="retry"
              data-action="retry-preview"
              onClick={retry}
            >
              {t("artifacts.retry")}
            </Button>
          </div>
        </div>
      ) : (
        <iframe
          ref={iframeRef}
          key={`${previewUrl}#${attempt}`}
          data-artifact-preview-frame=""
          src={previewUrl}
          title={t("artifacts.preview_frame_title", { title })}
          sandbox={previewSandbox(allowDownloads)}
          referrerPolicy="no-referrer"
          onLoad={handleLoad}
          onError={handleError}
          className={cx("w-full border-0 bg-white", heightClass)}
        />
      )}
    </div>
  );
}
