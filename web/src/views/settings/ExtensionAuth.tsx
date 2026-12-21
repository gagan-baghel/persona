import { OAuthStep } from "./OAuthStep";
// An extension's sign-in (#4507, docs/protocol/protocol.md): the "Sign in" group on its detail (state, "Sign in" / "Sign in again",
// "Sign out") and the dialog of steps the extension's program asks for: fields to fill in, a device code (a link to open,
// the code to enter, and the link's QR code for another phone), a QR code to scan, or loopback_oauth (automatic
// same-machine browser callback with graceful fallback on remote access). A device code / QR step is asked again every
// interval (lib/extension-auth.ts pollAuth) until it is done or another step comes. The rules and words are in
// lib/extension-auth.ts; the QR code is the one the connectors' sign-in draws (LoginSteps.tsx).
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { ApiError, errorText } from "../../lib/api";
import type { ScopedAssistantClient } from "../../lib/scoped-assistant-api";
import { fieldInput } from "../../lib/connectors";
import type { AuthMode } from "../../lib/extension-wire";
import {
  authLogout, authStateText, authStep, authStepView, authTone, cancelLoopbackAuth, canSignOut, isLoopbackOrigin,
  isPolled, onAuthChange, pollAuth, pollLoopbackAuth, safeLink, signInLabel, startLoopbackAuth, supportsLoopbackOAuth,
  type AuthPrompt, type ExtensionAuth,
} from "../../lib/extension-auth";
import { t } from "../../i18n";
import { Button, copyText, cx, Dialog, IconButton, Spinner, toast } from "../../ui/atoms";
import { QRCode, saveQR, UnsupportedStep } from "./LoginSteps";
import { Group } from "./SettingsParts";

const DOT: Record<ReturnType<typeof authTone>, string> = { red: "bg-red", orange: "bg-orange", green: "bg-green", idle: "bg-line-strong" };
const TEXT: Record<ReturnType<typeof authTone>, string> = { red: "text-red", orange: "text-orange", green: "text-ink", idle: "text-ink-3" };

const fieldClass = "h-8 w-full rounded-control bg-field px-2.5 text-[12.5px] text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

const LOOPBACK_POLL_MS = 1500;

/**
 * The "Sign in" group: the state, "Sign in" ("Sign in again" once signed in to) and "Sign out". `enabled` false: a switched-off extension
 * cannot sign in. `start` opens the dialog once (an install whose next step is to sign in). `onChange` takes the new state.
 */
export function AuthGroup({ id, auth, enabled, start, onChange, client, hideHeader = false, hideSignOut = false }: {
  id: string;
  client?: ScopedAssistantClient;
  auth: ExtensionAuth;
  enabled: boolean;
  start?: boolean;
  onChange: (a?: ExtensionAuth) => void;
  hideHeader?: boolean;
  hideSignOut?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const started = useRef(false);
  useEffect(() => {
    if (start && enabled && !started.current) {
      started.current = true;
      setOpen(true);
    }
  }, [start, enabled]);
  const tone = authTone(auth);
  const signOut = async () => {
    setLeaving(true);
    try {
      onChange(await authLogout(id, client));
      toast(t("settings-extensionauth.signed_out"), "ok");
    } catch (e) {
      toast(t("settings-extensionauth.sign_out_failed", { error: errorText(e) }), "error");
    } finally {
      setLeaving(false);
    }
  };
  return (
    <Group title={hideHeader ? undefined : t("settings-extensionauth.title")} footer={enabled ? auth.description : t("settings-extensionauth.enable_first")}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2.5">
        <span className="flex min-w-0 flex-1 items-center gap-2">
          <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", DOT[tone])} />
          <span className="min-w-0">
            <span className="block truncate text-[13px] text-ink">{auth.title}</span>
            <span className={cx("block truncate text-[11.5px]", TEXT[tone])} title={auth.message}>{authStateText(auth)}</span>
          </span>
        </span>
        <span className="flex shrink-0 items-center gap-2">
          {!hideSignOut && canSignOut(auth) && (
            <Button tone="quiet" icon="logout" busy={leaving} disabled={!enabled} onClick={() => void signOut()}>
              {t("settings-extensionauth.sign_out")}
            </Button>
          )}
          <Button tone={auth.state === "signed_in" ? "secondary" : "accent"} icon="key" disabled={!enabled || leaving} onClick={() => setOpen(true)}>
            {signInLabel(auth)}
          </Button>
        </span>
      </div>
      {open && <SignInDialog id={id} client={client} title={auth.title} flows={auth.flows} onClose={() => setOpen(false)} onDone={() => onChange()} />}
    </Group>
  );
}

/** The sign-in, one step at a time; closes itself when the extension says it is done (onDone asks for the new state). */
export function SignInDialog(props: { id: string; client?: ScopedAssistantClient; title: string; flows?: AuthMode[]; onClose: () => void; onDone: () => void }) {
  return <SignInFlow key={props.client?.key ?? props.id} {...props} />;
}

type AuthRun = { busy: boolean };

function isLoopbackFallbackError(e: unknown): boolean {
  return e instanceof ApiError && (e.status === 403 || e.status === 404 || e.status === 409);
}

function SignInFlow({ id, title, flows, onClose, onDone, client }: Parameters<typeof SignInDialog>[0]) {
  const loopbackSupported = supportsLoopbackOAuth({ flows });
  const [prompt, setPrompt] = useState<AuthPrompt | null>(null);
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(true);
  const [failure, setFailure] = useState("");
  const [loopbackToken, setLoopbackToken] = useState<string | null>(null);
  const [remoteFallback, setRemoteFallback] = useState(false);
  const run = useRef<AuthRun | null>(null);
  const currentPrompt = useRef<AuthPrompt | null>(null);
  const stopPolling = useRef<(() => void) | undefined>(undefined);
  const loopbackTokenRef = useRef<string | null>(null);
  const callbacks = useRef({ onClose, onDone });
  // Status pushes replace the parent's callbacks; completion uses the latest committed ones without restarting auth.
  useLayoutEffect(() => { callbacks.current = { onClose, onDone }; }, [onClose, onDone]);

  const clearLoopback = useCallback((revoke: boolean) => {
    const tok = loopbackTokenRef.current;
    loopbackTokenRef.current = null;
    setLoopbackToken(null);
    if (revoke && tok) void cancelLoopbackAuth(id, tok, client).catch(() => {});
  }, [client, id]);

  const close = useCallback(() => {
    if (!run.current) return;
    run.current = null;
    stopPolling.current?.();
    clearLoopback(true);
    callbacks.current.onClose();
  }, [clearLoopback]);

  const take = useCallback((p: AuthPrompt, owner: AuthRun) => {
    if (run.current !== owner) return;
    setFailure("");
    if (p.done) {
      run.current = null;
      stopPolling.current?.();
      clearLoopback(false);
      toast(p.account ? t("settings-extensionauth.signed_in_as", { account: p.account }) : t("settings-extensionauth.signed_in"), "ok");
      const { onDone, onClose } = callbacks.current;
      onDone();
      onClose();
      return;
    }
    const cur = currentPrompt.current;
    if (!cur || (p.step ?? "") !== (cur.step ?? "")) setValues({}); // a new step: its fields start empty
    currentPrompt.current = p;
    setPrompt(p);
  }, [clearLoopback]);

  const send = useCallback(async (step: string, vals: Record<string, string>, owner = run.current) => {
    if (!owner || run.current !== owner || owner.busy) return;
    owner.busy = true; // Form submission, Next and Restart share synchronous admission before React rerenders.
    setBusy(true);
    try {
      if (step === "" && loopbackSupported) {
        clearLoopback(true);
        if (isLoopbackOrigin()) {
          setRemoteFallback(false);
          try {
            const started = await startLoopbackAuth(id, client);
            if (run.current !== owner) {
              if (started.session_token) void cancelLoopbackAuth(id, started.session_token, client).catch(() => {});
              return;
            }
            if (started.session_token && !started.prompt.done && authStepView(started.prompt) === "loopback_oauth") {
              loopbackTokenRef.current = started.session_token;
              setLoopbackToken(started.session_token);
            }
            take(started.prompt, owner);
            return;
          } catch (e) {
            if (!isLoopbackFallbackError(e)) throw e;
            if (run.current === owner) setRemoteFallback(true);
          }
        } else {
          setRemoteFallback(true);
        }
      }
      take(await authStep(id, step, vals, client), owner);
    } catch (e) {
      if (run.current === owner) setFailure(errorText(e));
    } finally {
      if (run.current === owner) {
        owner.busy = false;
        setBusy(false);
      }
    }
  }, [clearLoopback, client, id, loopbackSupported, take]);

  useLayoutEffect(() => {
    const owner: AuthRun = { busy: false };
    run.current = owner;
    // StrictMode replays setup/cleanup before this task; only the surviving lifetime may start a mutating step.
    void Promise.resolve().then(() => send("", {}, owner));
    return () => {
      // Retire at commit, before a replaced identity's pending requests can publish into the next flow.
      if (run.current === owner) run.current = null;
      clearLoopback(true);
    };
  }, [clearLoopback, send]);

  // a device code or QR code: the same step again every interval, until it is done or another step comes
  const view = prompt ? authStepView(prompt) : null;
  useEffect(() => {
    const owner = run.current;
    if (!owner || !prompt || !isPolled(prompt)) return;
    const stop = pollAuth(prompt, (step) => authStep(id, step, undefined, client), (p) => take(p, owner), (e) => {
      if (run.current === owner) setFailure(errorText(e));
    });
    stopPolling.current = stop;
    return () => {
      stop();
      if (stopPolling.current === stop) stopPolling.current = undefined;
    };
  }, [prompt, client, id, take]);

  // Same-machine hub loopback OAuth: poll the one-time session and listen for extension_auth completion.
  useEffect(() => {
    const owner = run.current;
    if (!owner || !loopbackToken || view !== "loopback_oauth") return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const stopAll = () => {
      stopped = true;
      if (timer) clearTimeout(timer);
      offAuth();
    };
    const offAuth = onAuthChange((extId, auth) => {
      if (stopped || run.current !== owner || extId !== id || auth.state !== "signed_in") return;
      stopAll();
      clearLoopback(false);
      take({ done: true, account: auth.account }, owner);
    });
    const schedule = () => {
      if (stopped) return;
      timer = setTimeout(async () => {
        if (stopped || run.current !== owner) return;
        try {
          const res = await pollLoopbackAuth(id, loopbackToken, client);
          if (stopped || run.current !== owner) return;
          switch (res.outcome) {
            case "pending":
              schedule();
              return;
            case "completed":
              stopAll();
              clearLoopback(false);
              take({ done: true, account: res.account }, owner);
              return;
            case "next_step":
              stopAll();
              clearLoopback(false);
              if (res.prompt) take(res.prompt, owner);
              else setFailure(res.detail || t("settings-extensionauth.loopback_failed"));
              return;
            case "oauth_error":
              stopAll();
              clearLoopback(false);
              setFailure(t("settings-extensionauth.loopback_denied"));
              return;
            case "invalid_or_expired":
              stopAll();
              clearLoopback(false);
              setFailure(t("settings-extensionauth.loopback_expired"));
              return;
            default:
              stopAll();
              clearLoopback(false);
              setFailure(res.detail || t("settings-extensionauth.loopback_failed"));
              return;
          }
        } catch (e) {
          if (stopped || run.current !== owner) return;
          setFailure(errorText(e));
          schedule();
        }
      }, LOOPBACK_POLL_MS);
    };
    schedule();
    return stopAll;
  }, [clearLoopback, client, id, loopbackToken, take, view]);

  const fields = prompt?.fields ?? [];
  const stepUrl = view === "fields" ? safeLink(prompt?.url) : "";
  const loopbackUrl = view === "loopback_oauth" ? safeLink(prompt?.url) : "";
  const canSend = view === "fields" && !busy && fields.every((f) => (values[f.name] ?? "").trim().length > 0);
  const submit = () => {
    if (canSend && prompt) void send(prompt.step ?? "", values);
  };
  const restart = () => {
    if (!run.current || run.current.busy) return;
    clearLoopback(true);
    currentPrompt.current = null;
    setPrompt(null);
    setValues({});
    setFailure("");
    void send("", {});
  };

  return (
    <Dialog
      open
      onClose={close}
      title={title}
      width={400}
      footer={
        <>
          <Button tone="quiet" onClick={close}>{t("common.cancel")}</Button>
          {view === "fields" && (
            <Button tone="accent" disabled={!canSend} busy={busy} onClick={submit}>
              {busy ? t("settings-extensionauth.verifying") : t("settings-extensionauth.next")}
            </Button>
          )}
        </>
      }
    >
      {!prompt && busy && (
        <p className="flex items-center gap-2 py-6 text-meta text-ink-3"><Spinner size={11} />{t("settings-extensionauth.starting")}</p>
      )}
      {prompt?.hint && <p className="mb-3 text-meta leading-relaxed text-ink-2">{prompt.hint}</p>}
      {prompt && view === "oauth2" && <OAuthStep prompt={prompt} />}
      {prompt && view === "device_code" && <DeviceCode p={prompt} />}
      {prompt && view === "loopback_oauth" && (
        <div className="flex flex-col gap-3">
          {loopbackUrl && <OpenLink url={loopbackUrl} />}
          {loopbackToken ? (
            <Waiting text={t("settings-extensionauth.waiting_callback")} />
          ) : (
            <div>
              <Button tone="secondary" onClick={restart}>{t("settings-extensionauth.start_again")}</Button>
            </div>
          )}
        </div>
      )}
      {prompt && view === "qr" && (
        <div className="flex flex-col items-center gap-3 py-1">
          <QRCode rows={prompt.qr!.rows} label={t("settings-extensionauth.qr_label")} />
          <Waiting text={t("settings-extensionauth.waiting_scan")} />
          <Button tone="secondary" icon="download" onClick={() => saveQR(prompt.qr!.rows, title)}>{t("settings-loginsteps.save_qr")}</Button>
        </div>
      )}
      {prompt && view === "qr_link" && (
        <div className="flex flex-col gap-3">
          <p className="text-meta leading-relaxed text-ink-2">{t("settings-extensionauth.qr_link")}</p>
          <Link url={safeLink(prompt.url)} />
          <Waiting text={t("settings-extensionauth.waiting")} />
        </div>
      )}
      {prompt && view === "unsupported" && (
        <div className="-mx-4">
          <UnsupportedStep onRestart={restart} onCancel={close} />
        </div>
      )}
      {prompt && view === "fields" && (
        <div className="flex flex-col gap-3">
          {remoteFallback && (
            <p className="rounded-control bg-inset px-3 py-1.5 text-meta leading-relaxed text-ink-2 shadow-hairline">
              {t("settings-extensionauth.loopback_remote_hint")}
            </p>
          )}
          {stepUrl && <OpenLink url={stepUrl} />}
          <form
            className="flex flex-col gap-2.5"
            onSubmit={(e) => {
              e.preventDefault();
              submit();
            }}
          >
            {fields.map((f, i) => {
              const input = fieldInput(f);
              return (
                <label key={f.name} className="flex flex-col gap-1">
                  <span className="text-label text-ink-2">{f.label}</span>
                  <input
                    value={values[f.name] ?? ""}
                    onChange={(e) => setValues((cur) => ({ ...cur, [f.name]: e.target.value }))}
                    type={input.type}
                    inputMode={input.inputMode}
                    autoComplete={input.autoComplete}
                    placeholder={f.placeholder ?? f.label}
                    spellCheck={false}
                    autoCapitalize="off"
                    autoFocus={i === 0}
                    disabled={busy}
                    className={fieldClass}
                  />
                </label>
              );
            })}
            {/* Enter sends the form; the dialog's footer has the button */}
            <button type="submit" hidden aria-hidden tabIndex={-1} />
          </form>
        </div>
      )}
      {(prompt?.error || failure) && (
        <p role="alert" className="mt-2.5 text-meta leading-relaxed break-words text-red">{prompt?.error || failure}</p>
      )}
    </Dialog>
  );
}

function Waiting({ text }: { text: string }) {
  return (
    <p className="flex items-center gap-2 text-meta text-ink-3" aria-live="polite">
      <Spinner size={11} />
      {text}
    </p>
  );
}

/** A link to open in a new tab (https or loopback http), copyable. */
function Link({ url }: { url: string }) {
  return (
    <div className="flex min-w-0 items-center gap-2 rounded-control bg-inset px-3 py-1.5 shadow-hairline">
      <a href={url} target="_blank" rel="noopener noreferrer" className="min-w-0 flex-1 truncate font-mono text-[12px] text-accent-ink hover:underline">
        {url}
      </a>
      <IconButton
        icon="copy"
        label={t("settings-extensionauth.copy_link")}
        onClick={() => void copyText(url, { done: t("settings-extensionauth.link_copied"), failed: t("settings-extensionauth.copy_failed") })}
      />
    </div>
  );
}

/** Action button + copyable link box shared by device-code, loopback OAuth, and fields steps that provide a URL. */
function OpenLink({ url }: { url: string }) {
  return (
    <div className="flex flex-col gap-2">
      <div>
        <Button tone="accent" icon="external" href={url}>{t("settings-extensionauth.open_page")}</Button>
      </div>
      <Link url={url} />
    </div>
  );
}

/** A device code: the page to open, the code to enter there (when there is one), and the page's QR code for another phone. */
function DeviceCode({ p }: { p: AuthPrompt }) {
  const url = safeLink(p.url);
  return (
    <div className="flex flex-col gap-3">
      {url && <OpenLink url={url} />}
      {p.user_code && (
        <div className="flex flex-col gap-1">
          <span className="text-label text-ink-3">{t("settings-extensionauth.code_label")}</span>
          <div className="flex items-center gap-3">
            <span className="min-w-0 flex-1 truncate font-mono text-[26px] font-semibold tracking-[0.12em] text-ink select-all">{p.user_code}</span>
            <IconButton
              icon="copy"
              label={t("settings-extensionauth.copy_code")}
              onClick={() => void copyText(p.user_code ?? "", { done: t("settings-extensionauth.code_copied"), failed: t("settings-extensionauth.copy_failed") })}
            />
          </div>
        </div>
      )}
      {!!p.qr?.rows?.length && (
        <div className="flex flex-col items-center gap-1.5 pt-1">
          <QRCode rows={p.qr.rows} size={152} label={t("settings-extensionauth.qr_label")} />
          <span className="text-submeta text-ink-3">{t("settings-extensionauth.qr_other_phone")}</span>
        </div>
      )}
      <Waiting text={t("settings-extensionauth.waiting")} />
    </div>
  );
}
