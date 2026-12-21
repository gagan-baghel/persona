import { OAuthStep } from "../OAuthStep";
import { useCallback, useEffect, useRef, useState } from "react";
import { t } from "../../../i18n";
import { errorText } from "../../../lib/api";
import { canSendStep, connectorLogin, fieldInput, isPolledStep, stepView, type ConnectorPrompt, type HubConnector } from "../../../lib/connectors";
import { safeLink } from "../../../lib/extension-auth";
import type { ScopedAssistantClient } from "../../../lib/scoped-assistant-api";
import { Button, copyText, cx, IconButton, Spinner, toast } from "../../../ui/atoms";
import { QRCode, QRLinkStep, QRStep, UnsupportedStep, useStepPolling } from "../LoginSteps";
import { Group } from "../SettingsParts";

export const connectorInputClass = "h-8 w-full rounded-control bg-field px-2.5 text-tree-row text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

/** Guided sign-in for connectors that supply their own steps. */
export function SignInSteps({ c, reload, footer, startLabel, startTone = "accent", bare, autoStart, client }: {
  c: HubConnector;
  client: ScopedAssistantClient;
  reload: () => Promise<void>;
  footer?: string;
  startLabel?: string;
  /** The start button's tone: the default accent, or quiet where signing in is a secondary action. */
  startTone?: "accent" | "quiet";
  /** Draw only the step content so a caller can place it inside its own section. */
  bare?: boolean;
  /** Start signing in once, as soon as this is drawn: the step that follows another the user just finished (#5818). */
  autoStart?: boolean;
}) {
  const [prompt, setPrompt] = useState<ConnectorPrompt | null>(null);
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const live = useRef(true);
  useEffect(() => {
    live.current = true; // again after StrictMode's extra unmount in development
    return () => void (live.current = false);
  }, []);

  /** True when signing in is done. */
  const send = useCallback(async (step: string, vals: Record<string, string>, quiet = false): Promise<boolean> => {
    if (!quiet) setBusy(true);
    try {
      const p = await connectorLogin(c.id, step, vals, client);
      if (!live.current) return false;
      if (p.done) {
        setPrompt(null);
        setValues({});
        toast(t("settings-hubconnector.signed_in", { name: p.account || c.name }), "ok");
        await reload();
        return true;
      }
      setPrompt((cur) => {
        if (p.step !== cur?.step) setValues({}); // a new step: its fields start empty
        return p;
      });
      if (!quiet) await reload(); // the status above follows (credentials saved: api_id shown)
    } catch (e) {
      if (live.current) toast(errorText(e), "error");
    } finally {
      if (!quiet && live.current) setBusy(false);
    }
    return false;
  }, [c.id, c.name, client, reload]);
  const started = useRef(false);
  useEffect(() => {
    if (!autoStart || started.current) return;
    started.current = true;
    void send("", {});
  }, [autoStart, send]);

  // A code on screen (GitHub's device flow) or a QR code to scan (WeChat): ask again every interval the hub gave
  // until the user has entered / scanned it.
  useStepPolling(isPolledStep(prompt) ? prompt : null, (step) => send(step, {}, true), prompt?.kind === "qr" ? 3 : 5);

  const cancel = () => (setPrompt(null), setValues({}));
  const body = !prompt ? (
    <div className="px-4 py-3">
      <Button tone={startTone} busy={busy} onClick={() => void send("", {})}>{startLabel ?? t("settings-hubconnector.sign_in_to", { name: c.name })}</Button>
    </div>
  ) : (
    <SignInStep
      name={c.name}
      prompt={prompt}
      values={values}
      busy={busy}
      onChange={(name, v) => setValues((cur) => ({ ...cur, [name]: v }))}
      onSubmit={() => void send(prompt.step ?? "", values)}
      onRestart={() => (cancel(), void send("", {}))}
      onCancel={cancel}
    />
  );
  if (bare) return body;
  return (
    <Group title={t("settings-hubconnector.sign_in")} footer={footer}>
      {body}
    </Group>
  );
}

/** One sign-in step as the hub sent it: its hint and error, then fields, a device code, a QR code, or why it can't be drawn. */
export function SignInStep({ name, prompt, values, busy, onChange, onSubmit, onRestart, onCancel }: {
  name: string;
  prompt: ConnectorPrompt;
  values: Record<string, string>;
  busy: boolean;
  onChange: (field: string, value: string) => void;
  onSubmit: () => void;
  onRestart: () => void;
  onCancel: () => void;
}) {
  const view = stepView(prompt);
  const canSend = canSendStep(prompt, values) && !busy;
  const deviceUrl = safeLink(prompt.url);
  return (
    <>
      {(prompt.hint || prompt.error) && (
        <div className="flex flex-col gap-1 px-4 py-2.5">
          {prompt.hint && <p className="text-tree-row leading-relaxed text-ink-2">{prompt.hint}</p>}
          {prompt.error && <p role="alert" className="text-label text-red">{prompt.error}</p>}
        </div>
      )}
      {view === "oauth2" ? <OAuthStep prompt={prompt} /> : view === "device_code" ? (
        <div className="flex flex-col gap-3 px-4 py-3">
          {prompt.qr?.rows.length ? (
            // The link carries the code (Lark's, #5818): scanning it on the phone needs nothing typed; the code and
            // the link stay below for doing it on this computer.
            <div className="flex flex-col items-center gap-2 pb-1">
              <QRCode rows={prompt.qr.rows} label={t("settings-hubconnector.qr_label")} />
              <p className="text-center text-tree-row text-ink-2">{t("settings-hubconnector.scan_to_authorize")}</p>
            </div>
          ) : null}
          <div className="flex items-center gap-3">
            <span className="min-w-0 flex-1 truncate font-mono text-[26px] font-semibold tracking-[0.12em] text-ink select-all">{prompt.user_code}</span>
            <IconButton
              icon="copy"
              label={t("settings-hubconnector.copy_code")}
              onClick={() => void copyText(prompt.user_code ?? "", { done: t("settings-hubconnector.code_copied"), failed: t("settings-hubconnector.copy_failed") })}
            />
          </div>
          <p className="flex items-center gap-2 text-tree-row text-ink-3"><Spinner size={11} />{t("settings-hubconnector.waiting_auth", { name })}</p>
          {deviceUrl && (
            <div>
              <Button tone={prompt.qr?.rows.length ? "secondary" : "accent"} icon="external" onClick={() => window.open(deviceUrl, "_blank", "noopener,noreferrer")}>{t("settings-hubconnector.open_to_enter_code", { name })}</Button>
            </div>
          )}
        </div>
      ) : view === "qr" ? (
        <QRStep rows={prompt.qr!.rows} app={name} label={t("settings-hubconnector.qr_label")} onCancel={onCancel} />
      ) : view === "qr_link" ? (
        <QRLinkStep url={prompt.url!} app={name} onCancel={onCancel} />
      ) : view === "unsupported" ? (
        <UnsupportedStep onRestart={onRestart} onCancel={onCancel} />
      ) : (
        <form
          className="flex flex-col"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSend) onSubmit();
          }}
        >
          {(prompt.fields ?? []).map((f) => {
            const input = fieldInput(f);
            return (
              <label key={f.name} className="flex items-center gap-3 border-b border-line px-4 py-2">
                <span className="w-[96px] shrink-0 truncate text-meta text-ink">{f.label}</span>
                <input
                  value={values[f.name] ?? ""}
                  onChange={(e) => onChange(f.name, e.target.value)}
                  type={input.type}
                  inputMode={input.inputMode}
                  autoComplete={input.autoComplete}
                  placeholder={f.placeholder ?? f.label}
                  spellCheck={false}
                  autoCapitalize="off"
                  disabled={busy}
                  className={cx(connectorInputClass, "font-mono")}
                />
              </label>
            );
          })}
          <div className="flex items-center gap-2 px-4 py-2.5">
            <Button type="submit" tone="accent" disabled={!canSend} busy={busy}>{busy ? t("settings-hubconnector.verifying") : t("settings-hubconnector.next")}</Button>
            <Button tone="quiet" onClick={onCancel} disabled={busy}>{t("common.cancel")}</Button>
          </div>
        </form>
      )}
    </>
  );
}
