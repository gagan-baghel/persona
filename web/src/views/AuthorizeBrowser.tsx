// /#/authorize-browser?request=<id> (and /authorize-browser?request=<id>):
// Signed-in Persona Web page that lets the owner inspect and approve a browser extension's
// Browser QR Sign-in request via POST /api/v1/auth/browser-login/approve, showing the
// 2-digit anti-phishing number instead of passing tokens over the webpage DOM or postMessage (#19490).
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { api, ApiError, errorText } from "../lib/api";
import { navigate, type Route } from "../lib/router";
import { Button, IconButton, Spinner } from "../ui/atoms";
import { Empty } from "./session/files/parts";

export interface BrowserLoginApproveResponse {
  name: string;
  state: string;
  expires_at?: string;
  source?: string;
  network?: string;
  age_seconds?: number;
  number?: string;
}

export interface AuthorizeBrowserDeps {
  getHubId?: () => Promise<string>;
  approve?: (body: { id: string; hub: string; allow?: boolean; show_number?: boolean }) => Promise<BrowserLoginApproveResponse>;
  navigate?: (to: Route) => void;
}

export interface AuthorizeBrowserProps {
  requestId: string;
  onToggleSidebar: () => void;
  deps?: AuthorizeBrowserDeps;
}

type ViewState =
  | { kind: "missing" }
  | { kind: "loading" }
  | { kind: "ready"; info: BrowserLoginApproveResponse }
  | { kind: "confirm"; info: BrowserLoginApproveResponse }
  | { kind: "confirm_elsewhere" }
  | { kind: "approved"; info: BrowserLoginApproveResponse }
  | { kind: "declined" }
  | { kind: "expired" }
  | { kind: "failed"; error: string };

async function defaultGetHubId(): Promise<string> {
  const health = await api<{ hub_id?: string }>("/health", { dedupe: false });
  const id = typeof health.hub_id === "string" ? health.hub_id.trim() : "";
  if (!id) throw new Error("Hub identity unavailable");
  return id;
}

async function defaultApprove(body: {
  id: string;
  hub: string;
  allow?: boolean;
  show_number?: boolean;
}): Promise<BrowserLoginApproveResponse> {
  return api<BrowserLoginApproveResponse>("/auth/browser-login/approve", {
    method: "POST",
    json: body,
  });
}

function sourceSummary(info: BrowserLoginApproveResponse): string {
  const source = info.source?.trim() || "—";
  if (info.network === "lan") return t("authorize-browser.network_lan", { source });
  if (info.network === "internet") return t("authorize-browser.network_internet", { source });
  return t("authorize-browser.network_unknown", { source });
}

function isExpiredOrCancelled(err: unknown): boolean {
  if (!(err instanceof ApiError)) return false;
  return err.status === 410 || err.code === "expired";
}

function mapReplyToState(reply: BrowserLoginApproveResponse): ViewState {
  switch (reply.state) {
    case "pending":
    case "scanned":
      return { kind: "ready", info: reply };
    case "confirm":
      return reply.number ? { kind: "confirm", info: reply } : { kind: "confirm_elsewhere" };
    case "approved":
      return { kind: "approved", info: reply };
    case "denied":
      return { kind: "declined" };
    case "voided":
      return { kind: "expired" };
    default:
      return { kind: "ready", info: reply };
  }
}

export function AuthorizeBrowser({ requestId, onToggleSidebar, deps }: AuthorizeBrowserProps) {
  const trimmedId = requestId.trim();
  const [view, setView] = useState<ViewState>(() => (trimmedId ? { kind: "loading" } : { kind: "missing" }));
  const [hubId, setHubId] = useState("");
  const [busyAction, setBusyAction] = useState<"allow" | "decline" | null>(null);
  const [actionError, setActionError] = useState("");

  const depsRef = useRef(deps);
  depsRef.current = deps;
  // Bumped whenever the request id changes or the component unmounts. A decide()
  // reply that resolves after a switch must not overwrite the new request's state
  // or 2-digit number (deployment review race).
  const actionGenRef = useRef(0);

  useEffect(() => {
    if (!trimmedId) {
      setView({ kind: "missing" });
      setHubId("");
      return;
    }
    let live = true;
    // Switching to another request invalidates any decide() still in flight for the old one.
    const generation = ++actionGenRef.current;
    setView({ kind: "loading" });
    setActionError("");
    setBusyAction(null);

    const readHubId = depsRef.current?.getHubId ?? defaultGetHubId;
    const callApprove = depsRef.current?.approve ?? defaultApprove;

    (async () => {
      try {
        const resolvedHubId = await readHubId();
        if (!live || generation !== actionGenRef.current) return;
        setHubId(resolvedHubId);
        const reply = await callApprove({ id: trimmedId, hub: resolvedHubId });
        if (!live || generation !== actionGenRef.current) return;
        setView(mapReplyToState(reply));
      } catch (err) {
        if (!live || generation !== actionGenRef.current) return;
        if (isExpiredOrCancelled(err)) {
          setView({ kind: "expired" });
          return;
        }
        setView({ kind: "failed", error: errorText(err) });
      }
    })();

    return () => {
      live = false;
      actionGenRef.current += 1;
    };
  }, [trimmedId]);

  const goBack = () => {
    (depsRef.current?.navigate ?? navigate)({ name: "persona" });
  };

  const backButton = (
    <Button tone="secondary" onClick={goBack}>
      {t("authorize-browser.back_to_persona")}
    </Button>
  );

  async function decide(allow: boolean) {
    if (!trimmedId || !hubId || busyAction) return;
    const generation = actionGenRef.current;
    setBusyAction(allow ? "allow" : "decline");
    setActionError("");
    const callApprove = depsRef.current?.approve ?? defaultApprove;
    try {
      const reply = await callApprove(
        allow ? { id: trimmedId, hub: hubId, allow: true, show_number: true } : { id: trimmedId, hub: hubId, allow: false },
      );
      // A request switch (or unmount) happened while the decide was in flight:
      // drop this reply instead of overwriting the new request's card/number.
      if (generation !== actionGenRef.current) return;
      setView(mapReplyToState(reply));
    } catch (err) {
      if (generation !== actionGenRef.current) return;
      if (isExpiredOrCancelled(err)) {
        setView({ kind: "expired" });
      } else {
        setActionError(errorText(err));
      }
    } finally {
      if (generation === actionGenRef.current) setBusyAction(null);
    }
  }

  return (
    <div className="flex h-full flex-col">
      <header className="flex h-14 shrink-0 items-center px-3 sm:px-4">
        <IconButton icon="sidebar" label={t("app.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
      </header>
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center px-4 pb-[10vh]" role="status" aria-live="polite">
        {view.kind === "loading" && (
          <div className="flex items-center gap-2 text-meta text-ink-3">
            <Spinner />
            {t("authorize-browser.loading")}
          </div>
        )}
        {view.kind === "missing" && (
          <Empty
            icon="search"
            title={t("authorize-browser.missing_title")}
            detail={t("authorize-browser.missing_detail")}
            action={backButton}
          />
        )}
        {view.kind === "expired" && (
          <Empty
            icon="x"
            title={t("authorize-browser.expired_title")}
            detail={t("authorize-browser.expired_detail")}
            action={backButton}
          />
        )}
        {view.kind === "declined" && (
          <Empty
            icon="x"
            title={t("authorize-browser.declined_title")}
            detail={t("authorize-browser.declined_detail")}
            action={backButton}
          />
        )}
        {view.kind === "confirm_elsewhere" && (
          <Empty
            icon="check"
            title={t("authorize-browser.confirm_title")}
            detail={t("authorize-browser.confirm_elsewhere")}
            action={backButton}
          />
        )}
        {view.kind === "approved" && (
          <Empty
            icon="check"
            title={t("authorize-browser.approved_title")}
            detail={t("authorize-browser.approved_detail", { name: view.info.name })}
            action={backButton}
          />
        )}
        {view.kind === "failed" && (
          <Empty
            icon="x"
            title={t("authorize-browser.failed_title")}
            detail={t("authorize-browser.failed_detail", { error: view.error })}
            action={backButton}
          />
        )}
        {view.kind === "ready" && (
          <section className="w-full max-w-md rounded-card border border-line bg-surface p-6 shadow-card" aria-labelledby="auth-ext-title">
            <h1 id="auth-ext-title" className="text-card-title font-semibold text-ink">
              {t("authorize-browser.title")}
            </h1>
            <p className="mt-2 text-meta leading-relaxed text-ink-2">
              {t("authorize-browser.subtitle", { name: view.info.name })}
            </p>
            <div className="mt-4 rounded-control border border-line bg-inset px-3.5 py-2.5 text-left">
              <div className="text-submeta font-medium text-ink-3">{t("authorize-browser.source_label")}</div>
              <div className="mt-0.5 text-meta font-medium text-ink">{sourceSummary(view.info)}</div>
            </div>
            <p className="mt-3 text-meta leading-relaxed text-ink-3">{t("authorize-browser.detail")}</p>
            {actionError && (
              <p className="mt-3 text-meta text-red" role="alert">
                {actionError}
              </p>
            )}
            <div className="mt-5 flex items-center justify-end gap-2">
              <Button
                tone="secondary"
                disabled={busyAction !== null}
                testId="authorize-browser-deny"
                onClick={() => void decide(false)}
              >
                {t("authorize-browser.decline")}
              </Button>
              <Button
                tone="primary"
                busy={busyAction === "allow"}
                disabled={busyAction !== null}
                testId="authorize-browser-allow"
                onClick={() => void decide(true)}
              >
                {t("authorize-browser.authorize")}
              </Button>
            </div>
          </section>
        )}
        {view.kind === "confirm" && (
          <section className="w-full max-w-md rounded-card border border-line bg-surface p-6 text-center shadow-card" aria-labelledby="auth-ext-confirm-title">
            <h1 id="auth-ext-confirm-title" className="text-card-title font-semibold text-ink">
              {t("authorize-browser.confirm_title")}
            </h1>
            <div className="my-5 inline-flex items-center justify-center rounded-card border border-line bg-inset px-7 py-3">
              <span
                data-testid="authorize-browser-number"
                className="font-mono text-3xl font-bold tracking-[0.2em] text-ink tabular-nums"
              >
                {view.info.number}
              </span>
            </div>
            <p className="text-meta leading-relaxed text-ink-2">
              {t("authorize-browser.confirm_detail", { name: view.info.name })}
            </p>
            <div className="mt-5 flex justify-center">{backButton}</div>
          </section>
        )}
      </div>
    </div>
  );
}
