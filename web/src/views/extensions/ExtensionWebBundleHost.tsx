import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import {
  defaultWebBundleClient,
  isWebBundleEnabled,
  isWebBundleUseRejected,
  webBundlePublisherLabel,
  WEB_BUNDLE_GRANT_REVOKED,
  type ExtensionWebBundleClient,
  type WebBundlePageStatus,
  type WebBundlePayload,
} from "../../lib/extension-web-bundle";
import { FRAME_SANDBOX } from "../../lib/html-runtime/sanitize";
import { WEB_BUNDLE_FRAME_NAME } from "../../lib/html-runtime/web-bundle-document";
import { runWebBundle } from "../../lib/html-runtime/web-bundle-frame";
import { defaultManager, messageManager } from "../../lib/manager-choice";
import { isResumed } from "../../lib/reconnect";
import { onHubEvent } from "../../lib/store";
import { Button, cx, Dialog, dropToastsSaying, IconButton, Loading, Pill, Spinner } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { nameBesideTitle, navIcon } from "./ExtensionSlots";
import { ExtensionWebRiskCard } from "./ExtensionWebRiskCard";
import { NavPageIcon } from "./NavPageIcon";

type StopReason = "crash" | "revoked" | "digest_mismatch";
type SandboxPhase =
  | { kind: "loading" }
  | { kind: "running" }
  | { kind: "stopped"; reason: StopReason };

type ChromeTrustTier = "official" | "third_party" | "unsigned";

function resolveChromeTrustTier(status: WebBundlePageStatus): ChromeTrustTier {
  if (status.provenance === "official_signed") return "official";
  if (status.provenance === "third_party_signed") return "third_party";
  if (status.provenance === "unsigned" || !status.publisher.verified) return "unsigned";
  return "official";
}

const STOP_REASON_KEY: Record<StopReason, string> = {
  revoked: "extensions-webbundle.runtime_stopped_revoked",
  crash: "extensions-webbundle.runtime_crash",
  digest_mismatch: "extensions-webbundle.payload_digest_mismatch",
};

export interface ExtensionWebBundleHostProps {
  status: WebBundlePageStatus;
  payload: WebBundlePayload;
  manager?: string;
  revoking?: boolean;
  /** When true (embedded card/section without a page header), keep boxed card framing and show extension identity. */
  embedded?: boolean;
  onRevoke: () => void | Promise<void>;
  onSwitchToFallback?: () => void;
  onUseRejected?: (grantId: string) => void;
  client?: ExtensionWebBundleClient;
  worker?: () => Worker;
  /** Optional height class override for embedded layouts (defaults to full flexible container). */
  className?: string;
}

export function ExtensionWebBundleHost({
  status,
  payload,
  manager,
  revoking = false,
  embedded = false,
  onRevoke,
  onSwitchToFallback,
  onUseRejected,
  client = defaultWebBundleClient,
  className,
}: ExtensionWebBundleHostProps) {
  const frame = useRef<HTMLIFrameElement | null>(null);
  const run = useRef<(() => void) | null>(null);

  const authorized = isWebBundleEnabled(status);
  const digestMatches = Boolean(status.digest && payload.digest === status.digest && payload.revision === status.revision && payload.entry === status.entry);

  const [phase, setPhase] = useState<SandboxPhase>(() => {
    if (!authorized) return { kind: "stopped", reason: "revoked" };
    if (!digestMatches) return { kind: "stopped", reason: "digest_mismatch" };
    return { kind: "loading" };
  });
  const [hasScriptError, setHasScriptError] = useState(false);
  const [runEpoch, setRunEpoch] = useState(0);
  const [confirmation, setConfirmation] = useState<{ action: string; destructive: boolean; reauthorize: boolean; finish: (accepted: boolean) => void }>();
  const confirmationDetails = useId();

  const confirm = useCallback((action: string, destructive: boolean, reauthorize: boolean, signal: AbortSignal) =>
    new Promise<boolean>((resolve) => {
      dropToastsSaying(t("extensions-webbundle.biometric_required"));
      const cancel = () => finish(false);
      const finish = (accepted: boolean) => {
        signal.removeEventListener("abort", cancel);
        setConfirmation(undefined);
        resolve(accepted);
      };
      signal.addEventListener("abort", cancel, { once: true });
      setConfirmation({ action, destructive, reauthorize, finish });
    }), []);

  const live = authorized && digestMatches && !revoking && phase.kind !== "stopped";
  useLayoutEffect(() => {
    if (!authorized || revoking) setPhase({ kind: "stopped", reason: "revoked" });
    else if (!digestMatches) setPhase({ kind: "stopped", reason: "digest_mismatch" });
    else setPhase({ kind: "loading" });
  }, [authorized, revoking, digestMatches, status.grant_id, payload.digest, payload.revision, runEpoch]);

  useLayoutEffect(() => {
    if (!live || !frame.current) return;
    setHasScriptError(false);
    const stop = runWebBundle({
      frame: frame.current, status, payload, manager, client, confirm, onUseRejected,
      onReady: () => setPhase({ kind: "running" }),
      onError: () => setHasScriptError(true),
      onStop: reason => setPhase({ kind: "stopped", reason }),
    });
    run.current = stop;
    return () => {
      run.current = null;
      stop();
    };
  }, [live, status, payload, manager, client, confirm, onUseRejected]);

  const handleRevoke = useCallback(() => {
    run.current?.();
    setPhase({ kind: "stopped", reason: "revoked" });
    void onRevoke();
  }, [onRevoke]);

  const subtitle = nameBesideTitle(status.extension_name, status.page_title);
  const publisherLabel = webBundlePublisherLabel(status);
  const trustTier = resolveChromeTrustTier(status);
  const isOfficial = trustTier === "official";
  const isUnsigned = trustTier === "unsigned";
  const sandboxBadgeLabel = t(status.tier === "static" ? "extensions-webbundle.sandbox_badge" : "extensions-webbundle.sandbox_badge_privileged");
  const revokeLabel = revoking ? t("extensions-webbundle.revoking") : t("extensions-webbundle.revoke_button");
  const disableShortLabel = revoking ? t("extensions-webbundle.revoking") : t("extensions-webbundle.disable_button");
  const revokeDisabled = revoking || (phase.kind === "stopped" && phase.reason === "revoked");
  const frameTitle = t("extensions-webbundle.frame_title", {
    extension: status.extension_name || status.extension_id,
    page: status.page_title || status.page_id,
  });

  return (
    <div
      className={cx(
        "flex min-h-0 flex-1 flex-col overflow-hidden",
        embedded ? "rounded-card bg-surface shadow-card" : "bg-page",
        className,
      )}
      data-extension-web-host=""
      data-host-presentation={embedded ? "embedded" : "flush"}
      data-sandbox-state={phase.kind}
      data-sandbox-reason={phase.kind === "stopped" ? phase.reason : undefined}
      data-extension-id={status.extension_id}
      data-page-id={status.page_id}
    >
      {/* Unforgeable native Persona utility bar strictly outside the sandbox frame */}
      <div
        className={cx(
          "relative z-10 flex min-h-8 shrink-0 items-center gap-2 border-b border-line px-3 py-0.5 sm:px-4",
          embedded ? (isUnsigned ? "bg-inset" : "bg-surface") : "bg-page",
        )}
        data-extension-web-chrome=""
        data-chrome-trust={trustTier}
      >
        <div className="flex min-w-0 flex-1 items-center gap-2">
          {embedded && (
            <>
              <span className="flex size-5 shrink-0 items-center justify-center rounded-chip bg-field text-ink-2">
                <NavPageIcon
                  icon={navIcon(status.icon)}
                  navIconUrl={status.nav_icon_url}
                  manager={manager}
                  size={12}
                  templateSize={13}
                />
              </span>

              <div className="flex min-w-0 max-w-36 items-baseline gap-1.5 sm:max-w-none">
                <span className="truncate text-label font-semibold text-ink" data-chrome-extension-name="">
                  {status.extension_name}
                </span>
                {subtitle && (
                  <span className="hidden truncate text-submeta text-ink-3 md:inline">
                    · {status.page_title}
                  </span>
                )}
              </div>
            </>
          )}

          {isOfficial ? (
            <span
              className="inline-flex min-w-0 items-center gap-1 text-submeta text-ink-3"
              title={publisherLabel}
              data-chrome-publisher-verified="true"
            >
              <Icon name="check" size={11} stroke={2.4} className="shrink-0 text-green" />
              <span className="truncate">{publisherLabel}</span>
            </span>
          ) : isUnsigned ? (
            <Pill tone="orange" size="sm" className="min-w-0 max-w-full shrink!" title={publisherLabel}>
              <span className="inline-flex min-w-0 items-center gap-1" data-chrome-publisher-verified="false">
                <Icon name="warning" size={10.5} stroke={2.2} className="shrink-0" />
                <span className="truncate">{publisherLabel}</span>
              </span>
            </Pill>
          ) : (
            <Pill tone="outline" size="sm" className="min-w-0 max-w-full shrink! bg-surface text-ink-2" title={publisherLabel}>
              <span className="inline-flex min-w-0 items-center gap-1" data-chrome-publisher-verified="true">
                <Icon name="shield" size={10.5} stroke={2.1} className="shrink-0 text-ink-3" />
                <span className="truncate">{publisherLabel}</span>
              </span>
            </Pill>
          )}

          <span
            className="sr-only shrink-0 items-center gap-1 text-submeta text-ink-3 sm:not-sr-only sm:inline-flex"
            title={sandboxBadgeLabel}
            data-chrome-sandbox-badge=""
          >
            <Icon name="lock" size={10.5} stroke={2.1} className="shrink-0" />
            <span className="sr-only md:not-sr-only">{sandboxBadgeLabel}</span>
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {status.fallback_ui && onSwitchToFallback && (
            <Button
              tone="quiet"
              size="sm"
              icon="arrowRight"
              testId="ext-web-chrome-fallback-btn"
              aria-label={t("extensions-webbundle.standard_view")}
              title={t("extensions-webbundle.standard_view")}
              className="touch-hit px-2 text-ink-2 sm:px-2.5"
              onClick={onSwitchToFallback}
            >
              <span className="sr-only sm:not-sr-only sm:truncate">{t("extensions-webbundle.standard_view")}</span>
            </Button>
          )}

          {isOfficial ? (
            revoking ? (
              <Button
                tone="quiet"
                size="sm"
                busy
                disabled
                testId="ext-web-revoke-btn"
                aria-label={revokeLabel}
                title={revokeLabel}
                className="touch-hit w-7 px-0"
              >
                <span className="sr-only">{revokeLabel}</span>
              </Button>
            ) : (
              <IconButton
                icon="power"
                label={revokeLabel}
                title={revokeLabel}
                size={26}
                iconSize={13.5}
                disabled={revokeDisabled}
                testId="ext-web-revoke-btn"
                className="enabled:hover:bg-danger-wash enabled:hover:text-red"
                onClick={handleRevoke}
              />
            )
          ) : (
            <Button
              tone="quiet"
              size="sm"
              icon="power"
              busy={revoking}
              disabled={revokeDisabled}
              testId="ext-web-revoke-btn"
              aria-label={revokeLabel}
              title={revokeLabel}
              className={cx(
                "touch-hit px-2 sm:px-2.5",
                isUnsigned
                  ? "text-red enabled:hover:bg-danger-wash"
                  : "text-ink-2 enabled:hover:bg-danger-wash enabled:hover:text-red",
              )}
              onClick={handleRevoke}
            >
              <span className="truncate">{disableShortLabel}</span>
            </Button>
          )}
        </div>
      </div>

      {/* Strictly isolated sandbox viewport: cannot escape or stack above Persona chrome/dialogs */}
      <div className="relative isolate z-0 flex min-h-[300px] flex-1 flex-col overflow-hidden bg-page" data-extension-web-sandbox="">
        {live ? (
          <>
            {phase.kind === "loading" && (
              <div className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center gap-2 bg-page/80 text-tree-row text-ink-3" role="status">
                <Spinner size={13} />
                <span>{t("extensions-webbundle.runtime_loading")}</span>
              </div>
            )}
            <iframe
              ref={frame}
              name={WEB_BUNDLE_FRAME_NAME}
              sandbox={FRAME_SANDBOX}
              referrerPolicy="no-referrer"
              title={frameTitle}
              className="block size-full min-h-0 flex-1 border-0 bg-transparent"
            />
          </>
        ) : (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 py-10 text-center" role="status">
            <span className="flex size-10 items-center justify-center rounded-full bg-inset text-ink-3 shadow-hairline">
              <Icon name={phase.kind === "stopped" && phase.reason === "revoked" ? "lock" : "shieldAlert"} size={18} />
            </span>
            <p className="max-w-md text-meta leading-relaxed text-ink-2">
              {t(STOP_REASON_KEY[phase.kind === "stopped" ? phase.reason : !authorized ? "revoked" : "digest_mismatch"])}
            </p>
            <div className="flex flex-wrap items-center justify-center gap-2">
              {phase.kind === "stopped" && phase.reason !== "revoked" && phase.reason !== "digest_mismatch" && (
                <Button tone="secondary" size="sm" icon="retry" testId="ext-web-retry-btn" onClick={() => setRunEpoch((n) => n + 1)}>
                  <span className="truncate">{t("extensions-webbundle.runtime_retry")}</span>
                </Button>
              )}
              {status.fallback_ui && onSwitchToFallback && (
                <Button tone="quiet" size="sm" icon="arrowRight" onClick={onSwitchToFallback}>
                  <span className="truncate">{t("extensions-webbundle.open_standard_view")}</span>
                </Button>
              )}
            </div>
          </div>
        )}
      </div>

      {hasScriptError && live && (
        <p className="relative z-10 shrink-0 border-t border-line bg-surface px-4 py-1.5 text-submeta text-ink-3" role="status">
          {t("extensions-webbundle.runtime_error_line")}
        </p>
      )}
      <Dialog
        open={!!confirmation}
        onClose={() => confirmation?.finish(false)}
        title={t(confirmation?.reauthorize ? "extensions-webbundle.reauthorize_title" : "extensions-webbundle.action_confirm_title")}
        describedBy={confirmationDetails}
        footer={<>
          <Button tone="secondary" className="min-h-11" onClick={() => confirmation?.finish(false)}>{t("common.cancel")}</Button>
          <Button tone={confirmation?.destructive ? "danger" : "primary"} className="min-h-11" onClick={() => confirmation?.finish(true)} testId="ext-web-confirm-action">
            {t("extensions-webbundle.action_confirm_button")}
          </Button>
        </>}
      >
        <p id={confirmationDetails} className="wrap-anywhere text-meta text-ink">
          {t(confirmation?.reauthorize ? "extensions-webbundle.reauthorize_body" : "extensions-webbundle.action_confirm_body",
            { extension: status.extension_name, action: confirmation?.action ?? "" })}
        </p>
        {confirmation?.destructive && <p className="mt-2 text-meta text-ink-2">{t("extensions-webbundle.action_destructive")}</p>}
      </Dialog>
    </div>
  );
}

export interface ExtensionWebBundleViewProps {
  extensionId: string;
  pageId: string;
  manager?: string;
  /** Optional pre-loaded status (skips initial fetch when provided). */
  initialStatus?: WebBundlePageStatus;
  client?: ExtensionWebBundleClient;
  fallbackUi?: string;
  icon?: string;
  navIconUrl?: string;
  embedded?: boolean;
  onSwitchToFallback?: (fallbackUi: string) => void;
  /** Signals whether the authorized sandbox host is actively mounted and should fill the available viewport. */
  onFullViewport?: (active: boolean) => void;
  worker?: () => Worker;
}

function withoutGrant(status: WebBundlePageStatus): WebBundlePageStatus {
  return { ...status, state: "reviewed_pending_owner", revoked: true,
    grant_id: undefined, authorized_at: undefined };
}

export function ExtensionWebBundleView({
  extensionId,
  pageId,
  manager,
  initialStatus,
  client = defaultWebBundleClient,
  fallbackUi,
  icon,
  navIconUrl,
  embedded = false,
  onSwitchToFallback,
  onFullViewport,
  worker,
}: ExtensionWebBundleViewProps) {
  const [snapshot, setStatus] = useState<WebBundlePageStatus | null>(initialStatus ?? null);
  const [payload, setPayload] = useState<WebBundlePayload | null>(null);
  const [loading, setLoading] = useState(!initialStatus);
  const [authorizing, setAuthorizing] = useState(false);
  const [revoking, setRevoking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);
  const [revoked, setRevoked] = useState<ReadonlySet<string>>(() => new Set());
  const status = snapshot?.grant_id && revoked.has(snapshot.grant_id) ? withoutGrant(snapshot) : snapshot;
  const current = useRef(status);
  useLayoutEffect(() => { current.current = status; }, [status]);
  const rememberRevocation = useCallback((grantId: string) => {
    setRevoked((seen) => seen.has(grantId) ? seen : new Set(seen).add(grantId));
  }, []);

  const pause = useCallback((grantId: string) => {
    const active = current.current;
    flushSync(() => {
      rememberRevocation(grantId);
      if (active?.grant_id !== grantId) return;
      setPayload(null);
      setReload((n) => n + 1);
    });
  }, [rememberRevocation]);

  useLayoutEffect(() => {
    const offRevoke = onHubEvent(WEB_BUNDLE_GRANT_REVOKED, (msg) => {
      if (messageManager(msg) === (manager ?? defaultManager()) && typeof msg.grant_id === "string") pause(msg.grant_id);
    });
    const offHello = onHubEvent("hello", (msg) => {
      if (isResumed(msg)) return;
      // The Hub may have missed sending a revocation while the socket was away.
      flushSync(() => {
        setPayload(null);
        setLoading(true);
        setReload((n) => n + 1);
      });
    });
    return () => { offRevoke(); offHello(); };
  }, [manager, pause]);

  const retry = () => {
    setLoading(true);
    setError(null);
    setReload((n) => n + 1);
  };

  // Load status on mount or target change.
  useEffect(() => {
    if (initialStatus && reload === 0) {
      setStatus(initialStatus);
      setLoading(false);
      return;
    }
    let cancelled = false;
    client
      .getStatus(extensionId, pageId, manager)
      .then((next) => {
        if (!cancelled) {
          setStatus(next);
          setError(null);
          setLoading(false);
        }
      })
      .catch((e: unknown) => {
        if (!cancelled) {
          setError(errorText(e));
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [extensionId, pageId, manager, initialStatus, client, reload]);

  const enabled = status && isWebBundleEnabled(status);

  useEffect(() => {
    if (loading || revoking || !status || !enabled) return;
    const controller = new AbortController();
    setError(null);
    client
      .loadBundle(extensionId, pageId, { digest: status.digest, manager, signal: controller.signal })
      .then((next) => {
        if (controller.signal.aborted) return;
        if (next.digest === status.digest && next.revision === status.revision) setPayload(next);
        else setError(t("extensions-webbundle.payload_digest_mismatch"));
      })
      .catch((e: unknown) => {
        if (controller.signal.aborted) return;
        if (status.grant_id && isWebBundleUseRejected(e)) pause(status.grant_id);
        setError(errorText(e));
      });
    return () => controller.abort();
  }, [status, enabled, extensionId, pageId, manager, client, revoking, loading, pause]);

  const handleAuthorize = useCallback(async () => {
    if (status?.state !== "reviewed_pending_owner") return;
    setAuthorizing(true);
    setError(null);
    try {
      const next = await client.authorize(extensionId, pageId, {
        digest: status.digest,
        revision: status.revision,
        manager,
      });
      setStatus((prev) => prev === snapshot ? next : prev);
    } catch (e: unknown) {
      setError(errorText(e));
    } finally {
      setAuthorizing(false);
    }
  }, [status, snapshot, client, extensionId, pageId, manager]);

  const handleRevoke = useCallback(async () => {
    if (!status) return;
    setRevoking(true);
    setError(null);
    setPayload(null);
    setStatus(withoutGrant(status));
    try {
      const next = await client.revoke(extensionId, pageId, { digest: status.digest, revision: status.revision, manager });
      if (status.grant_id) rememberRevocation(status.grant_id);
      setStatus((prev) =>
        prev?.digest === status.digest && (!prev.grant_id || prev.grant_id === status.grant_id)
          ? next
          : prev,
      );
    } catch (e: unknown) {
      setError(errorText(e));
    } finally {
      setRevoking(false);
    }
  }, [status, client, extensionId, pageId, manager, rememberRevocation]);

  const fallback = fallbackUi ?? status?.fallback_ui;
  const switchToFallback = fallback && onSwitchToFallback ? () => onSwitchToFallback(fallback) : undefined;
  const presentation = useMemo(() => status ? {
    ...status, fallback_ui: fallback, icon: icon ?? status.icon, nav_icon_url: navIconUrl ?? status.nav_icon_url,
  } : null, [status, fallback, icon, navIconUrl]);
  const errorNotice = error && <>
    <p className="text-meta text-red" role="alert">{error}</p>
    <Button tone="secondary" size="sm" onClick={retry}>{t("extensions-webbundle.retry_status")}</Button>
  </>;
  const fallbackButton = switchToFallback && (
    <Button tone="quiet" size="sm" onClick={switchToFallback}>{t("extensions-webbundle.standard_view")}</Button>
  );
  const activeHost = Boolean(
    !loading &&
    presentation &&
    enabled &&
    !revoking &&
    payload &&
    payload.digest === presentation.digest &&
    payload.revision === presentation.revision,
  );
  useLayoutEffect(() => {
    onFullViewport?.(activeHost);
  }, [activeHost, onFullViewport]);
  useLayoutEffect(() => () => onFullViewport?.(false), [onFullViewport]);

  if (loading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Loading label={t("extensions-webbundle.loading_status")} />
      </div>
    );
  }

  if (!presentation) {
    return (
      <div className="flex flex-col items-center justify-center gap-3 py-12">
        {errorNotice}
        {fallbackButton}
      </div>
    );
  }

  if (enabled && !revoking) {
    if (!payload || payload.digest !== presentation.digest || payload.revision !== presentation.revision) {
      return (
        <div className="flex flex-col items-center justify-center gap-3 py-12">
          {errorNotice || <Loading label={t("extensions-webbundle.runtime_loading")} />}
          {fallbackButton}
        </div>
      );
    }
    return (
      <ExtensionWebBundleHost
        key={presentation.grant_id}
        status={presentation}
        payload={payload}
        manager={manager}
        embedded={embedded}
        client={client}
        onUseRejected={pause}
        onRevoke={handleRevoke}
        onSwitchToFallback={switchToFallback}
        worker={worker}
      />
    );
  }

  return (
    <>
      <ExtensionWebRiskCard
        status={presentation}
        authorizing={authorizing}
        revoking={revoking}
        error={error}
        manager={manager}
        onAuthorize={handleAuthorize}
        onSwitchToFallback={switchToFallback}
      />
      {error && <Button tone="secondary" size="sm" onClick={retry}>{t("extensions-webbundle.retry_status")}</Button>}
    </>
  );
}
