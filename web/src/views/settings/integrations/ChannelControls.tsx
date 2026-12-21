import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../../i18n";
import { errorText } from "../../../lib/api";
import {
  bindTitle, canBind, channelStateText, channelTone, forgetChannels, isBound, isPolled, targetText,
  type Channel, type ChannelPrompt, type ChannelTarget, type ChannelTargetOverride, type ChannelTone,
} from "../../../lib/channels";
import { canSendStep, fieldInput } from "../../../lib/connectors";
import { safeWebURL } from "../../../lib/format";
import type { ScopedAssistantClient } from "../../../lib/scoped-assistant-api";
import { useStore } from "../../../lib/store";
import { byTime } from "../../../lib/times";
import { Button, copyText, cx, Dialog, IconButton, Spinner, toast } from "../../../ui/atoms";
import { ChannelMark } from "../../../ui/ChannelMark";
import { Icon } from "../../../ui/icons";
import { QRStep, useStepPolling } from "../LoginSteps";
import { Group, Row, SettingsHint } from "../SettingsParts";
import type { ChannelController } from "../useChannelController";

const DOT: Record<ChannelTone, string> = { green: "bg-green", red: "bg-red", idle: "bg-line-strong" };
const fieldClass = "h-8 w-full rounded-control bg-field px-2.5 text-tree-row text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

function targetOverrideText(override: ChannelTargetOverride): string {
  switch (override.mode) {
    case "groups_and_topics":
      return t("settings-channels.target_override_groups_and_topics");
    case "chats_and_topics":
      return t("settings-channels.target_override_chats_and_topics");
    case "topics":
      return t("settings-channels.target_override_topics");
    case "threads":
      return t("settings-channels.target_override_threads");
    default:
      return t("settings-channels.target_override_generic");
  }
}

export function ChannelStateInline({ c }: { c: Channel }) {
  return (
    <span className={cx("flex shrink-0 items-center gap-1.5 whitespace-nowrap text-label", c.state === "error" ? "text-red" : "text-ink-2")}>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", DOT[channelTone(c)])} />
      <span>{channelStateText(c)}</span>
    </span>
  );
}

/** Link to another channel contributed by this extension, using the extension's owning assistant. */
export function ChannelLink({ id, client, onOpen }: { id: string; client: ScopedAssistantClient; onOpen: () => void }) {
  const hasChannels = useStore((s) => s.features.includes("channels"));
  const [list, setList] = useState<{ client: ScopedAssistantClient; channels: Channel[] }>();

  useEffect(() => {
    if (!hasChannels) return;
    const request = new AbortController();
    void client.read<{ channels?: Channel[] }>("/channels", { signal: request.signal }).then(({ channels }) => {
      if (!request.signal.aborted) setList({ client, channels: channels ?? [] });
    }, () => {});
    return () => request.abort();
  }, [client, hasChannels]);

  const c = list?.client === client ? list.channels.find((channel) => channel.id === id) : undefined;
  if (!hasChannels || !c) return null;
  return (
    <Group footer={t("settings-channels.link_footer", { name: c.name })}>
      <Row
        label={
          <span className="flex items-center gap-2">
            <ChannelMark c={c} size={18} />
            {t("settings-channels.link_label", { name: c.name })}
          </span>
        }
        onClick={onOpen}
      />
    </Group>
  );
}

/** Binding and account controls for channels that can be linked from the detail. */
export function ChannelBindingBlock({ ctl, hideUnbind = false, hideHeader = false }: {
  ctl: ChannelController;
  hideUnbind?: boolean;
  hideHeader?: boolean;
}) {
  const [unbinding, setUnbinding] = useState(false);
  const d = ctl.detail;
  useEffect(() => {
    setUnbinding(false);
  }, [ctl.resourceKey]);
  if (!d) return null;
  const editable = !d.read_only && d.source !== "market";
  if (!editable) return null;

  return (
    <>
      {canBind(d) && <BindSteps key={ctl.resourceKey} c={d} bind={ctl.bind} onDone={ctl.load} />}
      {isBound(d) && (
        <Group title={hideHeader ? undefined : t("settings-channels.binding")} footer={t("settings-channels.binding_footer")}>
          <Row label={t("settings-channels.bound_account")}>
            <span className="flex items-center gap-2">
              <ChannelMark c={d} size={18} />
              <span className="truncate">{d.account?.name ?? t("settings-channels.bound")}</span>
            </span>
          </Row>
          {!hideUnbind && (
            <div className="px-4 py-2.5">
              <Button tone="quiet" icon="logout" onClick={() => setUnbinding(true)} disabled={!!ctl.busy} className="-ml-2 text-red">
                {t("settings-channels.unbind")}
              </Button>
            </div>
          )}
        </Group>
      )}
      {!hideUnbind && (
        <Dialog
          open={unbinding}
          onClose={() => setUnbinding(false)}
          title={t("settings-channels.unbind_title", { name: d.name })}
          footer={
            <>
              <Button tone="quiet" onClick={() => setUnbinding(false)}>{t("common.cancel")}</Button>
              <Button
                tone="danger"
                busy={ctl.busy === "unbind"}
                disabled={!!ctl.busy && ctl.busy !== "unbind"}
                onClick={() =>
                  void ctl.unbind().then((ok) => {
                    if (!ok) return;
                    setUnbinding(false);
                    toast(t("settings-channels.unbound"), "ok");
                  })
                }
              >
                {t("settings-channels.unbind")}
              </Button>
            </>
          }
        >
          <p className="px-5 py-4 text-meta leading-relaxed text-ink-2">{t("settings-channels.unbind_body", { name: d.name })}</p>
        </Dialog>
      )}
    </>
  );
}

/** The default destination and any active routing override. */
export function ChannelTargetControls({ ctl, onSettings, embedded = false }: {
  ctl: ChannelController;
  onSettings?: (url: string) => void;
  embedded?: boolean;
}) {
  const [picking, setPicking] = useState(false);
  const d = ctl.detail;
  useEffect(() => {
    setPicking(false);
  }, [ctl.resourceKey]);
  if (!d) return null;

  const editable = !d.read_only && d.source !== "market";
  const rows = editable && d.target ? (
    <>
      <Row label={t("settings-channels.target_row")} onClick={() => !ctl.busy && setPicking(true)}>
        <span className="max-w-[220px] truncate" data-channel-saved-target={d.target.kind}>{targetText(d.target)}</span>
      </Row>
      {d.target_override && (
        <div data-target-override={d.target_override.mode}>
          <SettingsHint>
            {targetOverrideText(d.target_override)}
            {d.settings_url && onSettings && (
              <>
                {" "}
                <button
                  type="button"
                  onClick={() => onSettings(d.settings_url!)}
                  className="font-medium whitespace-nowrap text-accent-ink hover:underline"
                >
                  {d.source === "plugin"
                    ? t("settings-channels.target_override_extension_settings")
                    : t("settings-channels.target_override_settings")}
                </button>
              </>
            )}
          </SettingsHint>
        </div>
      )}
    </>
  ) : null;
  return (
    <>
      {rows && (embedded ? rows : (
        <Group title={t("settings-channels.target_title")} footer={t("settings-channels.target_footer")}>
          {rows}
        </Group>
      ))}
      <TargetPicker
        open={picking}
        current={d.target}
        onClose={() => setPicking(false)}
        onPick={(target) => {
          setPicking(false);
          void ctl.change("target", { target });
        }}
      />
    </>
  );
}

/** "Send messages to": the main conversation, a new one, or one of the assistant's conversations. */
function TargetPicker({ open, current, onClose, onPick }: { open: boolean; current?: ChannelTarget; onClose: () => void; onPick: (t: ChannelTarget) => void }) {
  const sessions = useStore((s) => s.sessions);
  const conversations = useMemo(
    () =>
      Object.values(sessions)
        .flat()
        .filter((s) => s.assistant && !s.archived)
        .sort((a, b) => byTime(b.updated_at, a.updated_at))
        .slice(0, 12),
    [sessions],
  );
  const option = (key: string, label: string, hint: string | undefined, on: boolean, target: ChannelTarget) => (
    <button key={key} type="button" onClick={() => onPick(target)} className="flex w-full items-center gap-3 px-5 py-2.5 text-left transition-colors hover:bg-hover">
      <div className="min-w-0 flex-1">
        <div className="truncate text-meta text-ink">{label}</div>
        {hint && <div className="mt-0.5 truncate text-submeta text-ink-3">{hint}</div>}
      </div>
      {on && <Icon name="check" size={14} stroke={2.2} className="shrink-0 text-accent" />}
    </button>
  );
  return (
    <Dialog open={open} onClose={onClose} title={t("settings-channels.target_title")}>
      <div className="max-h-[60vh] divide-y divide-line overflow-y-auto">
        {option("main", t("settings-channels.main_chat"), t("settings-channels.main_chat_hint"), current?.kind === "main", { kind: "main" })}
        {option("new", t("settings-channels.new_chat"), t("settings-channels.new_chat_hint"), current?.kind === "new", { kind: "new" })}
        {conversations.map((s) =>
          option(s.session_id, s.title || t("settings-channels.a_chat"), s.last_text, current?.kind === "conversation" && current.session_id === s.session_id, {
            kind: "conversation",
            machine_id: s.machine_id,
            session_id: s.session_id,
          }),
        )}
      </div>
    </Dialog>
  );
}

// ── binding, a step at a time ────────────────────────────

/**
 * Binding `c` a step at a time. The Lark bot's page reuses it to create the bot's app by scanning (#5818), with its own
 * `title`, `footer` and `startLabel` for the first button; everything after the first press is the same steps.
 */
export function BindSteps({ c, bind, onDone, title, footer: startFooter, startLabel, autoStart = false }: {
  c: Pick<Channel, "name" | "bind">;
  bind: ChannelController["bind"];
  onDone: () => Promise<void>;
  title?: string;
  footer?: string;
  startLabel?: string;
  autoStart?: boolean;
}) {
  const [prompt, setPrompt] = useState<ChannelPrompt | null>(null);
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const live = useRef(true);
  const started = useRef(false);
  const attempt = useRef(0);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      attempt.current++;
    };
  }, []);

  const cancel = useCallback(() => {
    attempt.current++;
    setPrompt(null);
    setValues({});
    setBusy(false);
  }, []);

  /** True when binding is done. */
  const send = useCallback(async (step: string, vals: Record<string, string>, quiet = false): Promise<boolean> => {
    const run = quiet ? attempt.current : ++attempt.current;
    if (!quiet) setBusy(true);
    try {
      const p = await bind(step, vals);
      if (!live.current || run !== attempt.current) return false;
      if (p.done) {
        setPrompt(null);
        setValues({});
        forgetChannels();
        toast(p.account ? t("settings-channels.bound_account_toast", { account: p.account }) : t("settings-channels.bound_channel_toast", { name: c.name }), "ok");
        await onDone();
        return true;
      }
      setPrompt((cur) => {
        if (p.step !== cur?.step) setValues({});
        return p;
      });
    } catch (e) {
      if (live.current && run === attempt.current && !quiet) toast(errorText(e), "error");
    } finally {
      if (!quiet && live.current && run === attempt.current) setBusy(false);
    }
    return false;
  }, [bind, c.name, onDone]);

  useEffect(() => {
    if (!autoStart || started.current) return;
    started.current = true;
    void send("", {});
  }, [autoStart, send]);

  // A QR code or a code on screen: ask again every interval until it is scanned / sent.
  useStepPolling(isPolled(prompt) ? prompt : null, (step) => send(step, {}, true), 3);

  const footer = startFooter ?? (c.bind === "qr" ? t("settings-channels.qr_footer", { name: c.name }) : undefined);
  if (!prompt) {
    return (
      <Group title={title ?? t("settings-channels.binding")} footer={footer ?? t("settings-channels.bind_footer")}>
        <div className="px-4 py-3">
          <Button tone="accent" icon={c.bind === "qr" || startLabel ? "image" : "link"} busy={busy} onClick={() => void send("", {})}>
            {startLabel ?? bindTitle(c)}
          </Button>
        </div>
      </Group>
    );
  }
  const canSend = canSendStep(prompt, values) && !busy;
  const promptLink = safeWebURL(prompt.link);
  return (
    <Group title={title ?? bindTitle(c)}>
      {(prompt.hint || prompt.error) && (
        <div className="flex flex-col gap-1 px-4 py-2.5">
          {prompt.hint && <p className="text-tree-row leading-relaxed text-ink-2">{prompt.hint}</p>}
          {prompt.error && <p role="alert" className="text-label text-red">{prompt.error}</p>}
        </div>
      )}
      {promptLink && (
        <div className="px-4 pb-2.5 pt-0.5">
          <a
            href={promptLink}
            target="_blank"
            rel="noopener noreferrer"
            className="touch-hit inline-flex items-center gap-1 self-start whitespace-nowrap text-tree-row font-medium text-accent hover:underline"
          >
            {prompt.link_text || promptLink}
            <Icon name="logout" size={12} />
          </a>
        </div>
      )}
      {prompt.kind === "qr" && prompt.qr ? (
        <QRStep rows={prompt.qr.rows} app={c.name} label={t("settings-channels.qr_label")} onCancel={cancel} />
      ) : prompt.kind === "pair_code" || prompt.kind === "device_code" ? (
        <div className="flex flex-col gap-3 px-4 py-3">
          <div className="flex items-center gap-3">
            <span className="min-w-0 flex-1 truncate font-mono text-[28px] font-semibold tracking-[0.18em] text-ink select-all">{prompt.user_code}</span>
            <IconButton
              icon="copy"
              label={t("settings-channels.copy_code")}
              onClick={() => void copyText(prompt.user_code ?? "", { done: t("settings-channels.copied"), failed: t("settings-channels.copy_failed") })}
            />
          </div>
          <p className="flex items-center gap-2 text-tree-row text-ink-3">
            <Spinner size={11} />
            {prompt.kind === "pair_code" ? t("settings-channels.waiting_pair", { name: c.name }) : t("settings-channels.waiting_auth")}
          </p>
          <div>
            <Button tone="quiet" onClick={cancel} className="-ml-2">{t("common.cancel")}</Button>
          </div>
        </div>
      ) : (
        <form
          className="flex flex-col"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSend) void send(prompt.step ?? "", values);
          }}
        >
          {(prompt.fields ?? []).map((f) => {
            const input = fieldInput(f);
            return (
              <label key={f.name} className="flex items-center gap-3 border-b border-line px-4 py-2">
                <span className="w-[96px] shrink-0 truncate text-meta text-ink">{f.label}</span>
                <input
                  value={values[f.name] ?? ""}
                  onChange={(e) => setValues((v) => ({ ...v, [f.name]: e.target.value }))}
                  type={input.type}
                  inputMode={input.inputMode}
                  autoComplete={input.autoComplete}
                  placeholder={f.placeholder ?? f.label}
                  spellCheck={false}
                  autoCapitalize="off"
                  disabled={busy}
                  className={cx(fieldClass, "font-mono")}
                />
              </label>
            );
          })}
          <div className="flex items-center gap-2 px-4 py-2.5">
            <Button type="submit" tone="accent" disabled={!canSend} busy={busy}>{busy ? t("settings-channels.verifying") : t("settings-channels.next")}</Button>
            <Button tone="quiet" onClick={cancel} disabled={busy}>{t("common.cancel")}</Button>
          </div>
        </form>
      )}
    </Group>
  );
}
