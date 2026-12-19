// /artifacts/sign-in?return_to=/s/<token>/...:
// Where a published page's owner sign-in redirects the browser. When the browser is already signed in
// as the owner, this page immediately mints a one-time claim URL via POST /api/v1/artifacts/owner-session
// and replaces the location without requiring a click. When signed out, App renders Login at the same
// URL, and once sign-in finishes this page mounts and redirects back automatically.
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, errorText, isTemporaryViewSession, onCredentialChange, subscribeCredentialOwner } from "../../lib/api";
import {
  isArtifactErrorCode,
  isSafeArtifactClaimUrl,
  isSafeArtifactReturnTo,
  mintArtifactOwnerSession,
  type ArtifactOwnerSessionResponse,
} from "../../lib/artifacts";
import { navigate, type Route } from "../../lib/router";
import { Button, Spinner } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export interface ArtifactSignInDeps {
  mintOwnerSession?: (body: { return_to: string }) => Promise<ArtifactOwnerSessionResponse>;
  replaceLocation?: (url: string) => void;
  navigate?: (to: Route) => void;
  isTemporaryView?: () => boolean;
}

export interface ArtifactSignInProps {
  returnTo?: string;
  onSignIn?: () => void;
  deps?: ArtifactSignInDeps;
}

type SignInViewState =
  | { kind: "redirecting" }
  | { kind: "invalid" }
  | { kind: "owner_required" }
  | { kind: "needs_approval" }
  | { kind: "not_found" }
  | { kind: "disabled" }
  | { kind: "failed"; error: string };

// Deduplicate an in-flight mint per (owner, return_to) across StrictMode double-mounts;
// always clear once settled or on credential change so single-use or cross-owner claim URLs are never reused.
const inFlightMints = new Map<string, Promise<ArtifactOwnerSessionResponse>>();

function mintCacheKey(owner: string, returnTo: string): string {
  return `${owner}\0${returnTo}`;
}

if (typeof onCredentialChange === "function") {
  onCredentialChange(() => {
    inFlightMints.clear();
  });
}

export function clearArtifactSignInCache(): void {
  inFlightMints.clear();
}

export function ArtifactSignIn({ returnTo, onSignIn, deps }: ArtifactSignInProps) {
  const trimmedReturnTo = returnTo?.trim() ?? "";
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "");
  const [attempt, setAttempt] = useState(0);
  const [view, setView] = useState<SignInViewState>(() => {
    if ((deps?.isTemporaryView ?? isTemporaryViewSession)()) return { kind: "owner_required" };
    if (!isSafeArtifactReturnTo(trimmedReturnTo)) return { kind: "invalid" };
    return { kind: "redirecting" };
  });

  const depsRef = useRef(deps);
  depsRef.current = deps;

  useEffect(() => {
    document.title = t("artifacts.sign_in_title");
  }, []);

  useEffect(() => {
    const checkTemp = depsRef.current?.isTemporaryView ?? isTemporaryViewSession;
    if (checkTemp()) {
      setView({ kind: "owner_required" });
      return;
    }
    if (!isSafeArtifactReturnTo(trimmedReturnTo)) {
      setView({ kind: "invalid" });
      return;
    }

    let live = true;
    setView({ kind: "redirecting" });

    const mintFn = depsRef.current?.mintOwnerSession ?? mintArtifactOwnerSession;
    const replaceFn = depsRef.current?.replaceLocation ?? ((url: string) => window.location.replace(url));
    const cacheKey = mintCacheKey(owner, trimmedReturnTo);

    let req = inFlightMints.get(cacheKey);
    if (!req) {
      const nextReq = mintFn({ return_to: trimmedReturnTo });
      req = nextReq;
      inFlightMints.set(cacheKey, nextReq);
      const cleanup = () => {
        if (inFlightMints.get(cacheKey) === nextReq) {
          inFlightMints.delete(cacheKey);
        }
      };
      void nextReq.then(cleanup, cleanup);
    }

    const activeReq = req;
    void activeReq.then(
      (res) => {
        if (!live || credentialOwner() !== owner) return;
        if (inFlightMints.get(cacheKey) === activeReq) {
          inFlightMints.delete(cacheKey);
        }
        if (!isSafeArtifactClaimUrl(res.claim_url)) {
          setView({ kind: "failed", error: t("artifacts.sign_in_unsafe_url") });
          return;
        }
        replaceFn(res.claim_url);
      },
      (err) => {
        if (!live || credentialOwner() !== owner) return;
        if (isArtifactErrorCode(err, "human_owner_required")) {
          setView({ kind: "owner_required" });
          return;
        }
        if (isArtifactErrorCode(err, "owner_enrollment_required")) {
          setView({ kind: "needs_approval" });
          return;
        }
        if (isArtifactErrorCode(err, "not_found")) {
          setView({ kind: "not_found" });
          return;
        }
        if (isArtifactErrorCode(err, "disabled")) {
          setView({ kind: "disabled" });
          return;
        }
        setView({ kind: "failed", error: errorText(err) });
      },
    );

    return () => {
      live = false;
    };
  }, [trimmedReturnTo, owner, attempt]);

  const go = useCallback((route: Route) => {
    (depsRef.current?.navigate ?? navigate)(route);
  }, []);

  const retry = () => {
    inFlightMints.delete(mintCacheKey(owner, trimmedReturnTo));
    setAttempt((n) => n + 1);
  };

  return (
    <div
      data-artifact-sign-in=""
      data-sign-in-state={view.kind}
      className="flex min-h-full items-center justify-center bg-page px-4 py-10"
    >
      <section
        aria-labelledby="artifact-sign-in-title"
        role={view.kind === "redirecting" ? "status" : "region"}
        aria-live={view.kind === "redirecting" ? "polite" : undefined}
        className="w-full max-w-md rounded-card border border-line bg-surface p-6 text-center shadow-card"
      >
        <div className="mx-auto mb-4 grid size-12 place-items-center rounded-full bg-inset text-ink shadow-hairline">
          <Icon
            name={
              view.kind === "redirecting"
                ? "key"
                : view.kind === "owner_required" || view.kind === "needs_approval"
                  ? "lock"
                  : "shieldAlert"
            }
            size={22}
            className={
              view.kind === "redirecting"
                ? "text-accent-ink"
                : view.kind === "owner_required" || view.kind === "needs_approval"
                  ? "text-orange"
                  : "text-red"
            }
          />
        </div>

        <h1 id="artifact-sign-in-title" className="text-card-title font-semibold text-ink">
          {view.kind === "redirecting"
            ? t("artifacts.sign_in_redirecting_title")
            : view.kind === "owner_required"
              ? t("artifacts.sign_in_owner_required_title")
              : view.kind === "needs_approval"
                ? t("artifacts.owner_enrollment_title")
                : view.kind === "not_found"
                ? t("artifacts.sign_in_not_found_title")
                : view.kind === "disabled"
                  ? t("artifacts.disabled_title")
                  : view.kind === "invalid"
                    ? t("artifacts.sign_in_invalid_title")
                    : t("artifacts.sign_in_failed_title")}
        </h1>

        <p className="mt-2 text-meta leading-relaxed text-ink-2">
          {view.kind === "redirecting"
            ? t("artifacts.sign_in_redirecting_detail")
            : view.kind === "owner_required"
              ? t("artifacts.sign_in_owner_required_detail")
              : view.kind === "needs_approval"
                ? t("artifacts.owner_enrollment_detail")
                : view.kind === "not_found"
                ? t("artifacts.sign_in_not_found_detail")
                : view.kind === "disabled"
                  ? t("artifacts.disabled_detail")
                  : view.kind === "invalid"
                    ? t("artifacts.sign_in_invalid_detail")
                    : view.error}
        </p>

        {view.kind === "redirecting" ? (
          <div className="mt-5 inline-flex items-center gap-2 rounded-full bg-inset px-3.5 py-1.5 text-xs text-ink-2">
            <Spinner size={13} />
            <span>{t("artifacts.sign_in_working")}</span>
          </div>
        ) : (
          <div className="mt-6 flex flex-wrap items-center justify-center gap-2">
            {view.kind === "owner_required" && onSignIn && (
              <Button tone="primary" data-action="sign-in-as-owner" onClick={onSignIn}>
                {t("artifacts.sign_in_as_owner_action")}
              </Button>
            )}
            {(view.kind === "failed" || view.kind === "needs_approval") && (
              <Button tone="primary" icon="retry" data-action="retry-sign-in" onClick={retry}>
                {t("artifacts.retry")}
              </Button>
            )}
            <Button tone="secondary" data-action="go-published" onClick={() => go({ name: "published" })}>
              {t("artifacts.manage_pages")}
            </Button>
            <Button tone="quiet" data-action="go-home" onClick={() => go({ name: "persona" })}>
              {t("artifacts.sign_in_back_home")}
            </Button>
          </div>
        )}
      </section>
    </div>
  );
}
