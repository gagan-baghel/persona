// Tokenless `/file` open-in-new-tab handoff page: mints a short-lived single-resource signed URL using the browser's
// normal Authorization header so plain file links never carry long-lived device tokens in DOM, copied links, or history.
import { useCallback, useEffect, useState } from "react";
import { t } from "../i18n";
import { api, enc, errorText, fileDownloadURL, isAbort } from "../lib/api";
import { dirName, fileName } from "../lib/files";
import { navigate, type Route } from "../lib/router";
import { safeApiPath } from "../lib/safe-media-url";
import { downloadHubFile, signURL } from "../lib/url-sign";
import { Button, Loading } from "../ui/atoms";
import { Icon } from "../ui/icons";

type FileOpenRoute = Extract<Route, { name: "file-open" }>;

const ALLOWED_TARGET_PREFIXES = [
  "/api/v1/machines/",
  "/api/v1/sessions/",
  "/api/v1/mail/",
  "/api/v1/lark/",
  "/api/v1/connectors/",
  "/api/v1/messaging/",
  "/api/v1/review-shares/",
  "/api/v1/remote-image",
  "/api/v1/extensions/",
  "/api/v1/agents/",
  "/api/v1/avatars/",
  "/api/v1/personas/",
];

const INLINE_PREVIEW_EXT = /\.(?:png|jpe?g|gif|webp|avif|bmp|ico|svg|pdf|mp4|m4v|mov|webm|ogv|mp3|m4a|aac|wav|ogg|oga|opus|flac)$/i;

type Phase =
  | { kind: "loading" }
  | { kind: "started" }
  | { kind: "invalid" }
  | { kind: "error"; message: string };

function validatedTarget(route: FileOpenRoute): { apiURL: string; name: string; inlineNavigate: boolean; machine?: { mid: string; path: string } } | null {
  if (route.mid && route.path) {
    // The handoff already carries a decoded filename, not a Markdown reference.
    const resolved = route.path;
    const name = route.fileName || fileName(resolved) || resolved;
    const apiURL = fileDownloadURL(route.mid, resolved, route.cwd, route.inline && !route.download ? { inline: true } : undefined);
    const inlineNavigate = Boolean(route.inline && !route.download && INLINE_PREVIEW_EXT.test(resolved));
    return { apiURL, name, inlineNavigate, machine: { mid: route.mid, path: resolved } };
  }
  if (route.target) {
    const safe = safeApiPath(route.target, "/api/v1/");
    if (!safe || !ALLOWED_TARGET_PREFIXES.some((prefix) => safe.startsWith(prefix))) return null;
    if (/[?&](?:token|sig)=/i.test(safe)) return null;
    const parsed = new URL(safe, "http://hub.invalid");
    const rawName = route.fileName || parsed.searchParams.get("entry") || parsed.searchParams.get("path") || parsed.pathname.split("/").pop() || "";
    const name = rawName ? fileName(rawName) || rawName : "";
    const inlineNavigate = !route.download && (!safe.includes("/download") || parsed.searchParams.get("inline") === "1");
    return { apiURL: safe, name, inlineNavigate };
  }
  return null;
}

export function FileOpenPage({ route }: { route: FileOpenRoute }) {
  const resolved = validatedTarget(route);
  const [phase, setPhase] = useState<Phase>(() => (resolved ? { kind: "loading" } : { kind: "invalid" }));
  const [attempt, setAttempt] = useState(0);
  const [downloading, setDownloading] = useState(false);

  const label = resolved?.name || "";

  useEffect(() => {
    if (!resolved) {
      setPhase({ kind: "invalid" });
      return;
    }
    const ac = new AbortController();
    setPhase({ kind: "loading" });

    (async () => {
      if (resolved.machine && !route.download) {
        try {
          const stat = await api<{ stats?: { kind?: string }[] }>(
            `/machines/${enc(resolved.machine.mid)}/stat?paths=${enc(resolved.machine.path)}&cwd=${enc(route.cwd ?? "")}`,
            { signal: ac.signal },
          );
          if (ac.signal.aborted) return;
          if (stat?.stats?.[0]?.kind === "dir") {
            navigate({ name: "machine", mid: resolved.machine.mid, subview: "files", path: resolved.machine.path }, true);
            return;
          }
        } catch (err) {
          if (ac.signal.aborted || isAbort(err)) return;
          // Fall through to signing/downloading if stat is unavailable on older nodes.
        }
      }

      const signed = await signURL(resolved.apiURL, { fresh: true, signal: ac.signal });
      if (ac.signal.aborted) return;
      if (!signed) throw new Error(t("file-open.invalid_link"));

      if (resolved.inlineNavigate) {
        window.location.replace(signed);
        // If the hub answers with Content-Disposition: attachment instead of inline, keep the tab informative.
        window.setTimeout(() => {
          if (!ac.signal.aborted) setPhase({ kind: "started" });
        }, 1200);
        return;
      }

      const a = document.createElement("a");
      a.href = signed;
      a.download = resolved.name;
      a.rel = "noopener";
      document.body.append(a);
      a.click();
      a.remove();
      setPhase({ kind: "started" });
    })().catch((err: unknown) => {
      if (ac.signal.aborted || isAbort(err)) return;
      setPhase({ kind: "error", message: errorText(err) });
    });

    return () => ac.abort();
  }, [resolved?.apiURL, resolved?.inlineNavigate, resolved?.name, resolved?.machine?.mid, resolved?.machine?.path, route.cwd, route.download, attempt]);

  const redownload = useCallback(async () => {
    if (!resolved || downloading) return;
    setDownloading(true);
    try {
      await downloadHubFile(resolved.apiURL, resolved.name);
      setPhase({ kind: "started" });
    } catch (err) {
      setPhase({ kind: "error", message: errorText(err) });
    } finally {
      setDownloading(false);
    }
  }, [resolved, downloading]);

  const openInApp = useCallback(() => {
    if (!resolved?.machine) {
      navigate({ name: "home" }, true);
      return;
    }
    const folder = dirName(resolved.machine.path) || "/";
    navigate({ name: "machine", mid: resolved.machine.mid, subview: "files", path: folder, file: resolved.machine.path }, true);
  }, [resolved]);

  return (
    <main className="flex min-h-dvh items-center justify-center bg-bg p-6">
      <div className="w-full max-w-md rounded-card bg-surface p-6 text-center shadow-card">
        {phase.kind === "loading" && (
          <div className="flex flex-col items-center gap-3 py-4">
            <Loading label={label ? t("file-open.opening", { name: label }) : t("file-open.opening_generic")} />
          </div>
        )}
        {phase.kind === "started" && (
          <div className="flex flex-col items-center gap-3">
            <span className="flex size-10 items-center justify-center rounded-full bg-inset text-accent-ink">
              <Icon name="download" size={18} />
            </span>
            <h1 className="max-w-full truncate text-title font-semibold text-ink" title={label}>
              {label || t("file-open.download_started")}
            </h1>
            <p className="text-meta text-ink-2">{t("file-open.download_started")}</p>
            <p className="text-submeta text-ink-3">{t("file-open.download_hint")}</p>
            <div className="mt-2 flex flex-wrap items-center justify-center gap-2">
              {/* primary retry-download handoff action on standalone /file page */}
              <Button tone="primary" icon="download" busy={downloading} onClick={() => void redownload()}>
                {t("file-open.download_again")}
              </Button>
              {resolved?.machine && (
                // standalone /file handoff return-to-app navigation
                <Button tone="secondary" icon="folder" onClick={openInApp}>
                  {t("file-open.open_in_app")}
                </Button>
              )}
            </div>
          </div>
        )}
        {phase.kind === "invalid" && (
          <div className="flex flex-col items-center gap-3">
            <Icon name="info" size={20} className="text-ink-3" />
            <p className="text-meta text-ink-2">{t("file-open.invalid_link")}</p>
            {/* invalid-link recovery navigation */}
            <Button tone="secondary" onClick={() => navigate({ name: "home" }, true)}>
              {t("file-open.back_home")}
            </Button>
          </div>
        )}
        {phase.kind === "error" && (
          <div className="flex flex-col items-center gap-3">
            <Icon name="info" size={20} className="text-red" />
            <p className="text-meta text-red" role="alert">{t("file-open.open_failed", { error: phase.message })}</p>
            <div className="mt-1 flex flex-wrap items-center justify-center gap-2">
              {/* error recovery retry on standalone /file page */}
              <Button tone="primary" onClick={() => setAttempt((n) => n + 1)}>
                {t("file-open.retry")}
              </Button>
              {/* error recovery navigation back home */}
              <Button tone="secondary" onClick={() => navigate({ name: "home" }, true)}>
                {t("file-open.back_home")}
              </Button>
            </div>
          </div>
        )}
      </div>
    </main>
  );
}
