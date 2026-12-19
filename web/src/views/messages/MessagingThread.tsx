// Generic, capability-gated conversation view for any `contributes.messaging` source (/api/v1/messaging/{source}/…).
// Loaded lazily by Messages.tsx when opening `/messages/source/<sourceId>/<conversationId>`.
// Minimal-profile sources (GET status, GET conversations, GET conversations/{id}/messages) work read-only with zero
// invalid optional requests; sources declaring `send` and `read` gain message sending and read reporting.
import { useCallback, useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import type { MessagingMessage, MessagingPart } from "../../lib/extension-wire";
import { clock, safeWebURL } from "../../lib/format";
import {
  messagingAvatarUrl,
  messagingMediaUrl,
  type MessagingSourceProvider,
} from "../../lib/messaging-sources";
import { onHubEvent } from "../../lib/store";
import { Button, cx, Loading, Spinner, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { SignedImg } from "../../ui/SignedImg";
import { OutboundSenderPicker, useOutboundSenderSelection } from "../chat/outbound-sender";
import {
  invalidateMessagingSenders,
  isAlternateMessagingSender,
  isConfirmedUndeliveredError,
  outboundAttemptFingerprint,
  sendMessagingOutbound,
  shouldInvalidateMessagingSenders,
  useMessagingSenders,
} from "../inbox/outbound-senders";

function newClientId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID().toLowerCase();
  }
  return "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    return (c === "x" ? r : (r & 0x3) | 0x8).toString(16);
  });
}

function mergeById(older: readonly MessagingMessage[], newer: readonly MessagingMessage[]): MessagingMessage[] {
  const seen = new Set<string>();
  const out: MessagingMessage[] = [];
  for (const m of [...older, ...newer]) {
    if (!m?.id || seen.has(m.id)) continue;
    seen.add(m.id);
    out.push(m);
  }
  return out;
}

export interface MessagingThreadProps {
  provider: MessagingSourceProvider;
  conversationId: string;
  account?: string;
}

export function MessagingThread({ provider, conversationId, account }: MessagingThreadProps) {
  const { source, capabilities } = provider;
  const [messages, setMessages] = useState<MessagingMessage[]>([]);
  const [hasOlder, setHasOlder] = useState(false);
  const [olderCursor, setOlderCursor] = useState<string | undefined>();
  const [loading, setLoading] = useState(true);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [error, setError] = useState("");
  const [draft, setDraft] = useState("");
  const [sending, setSending] = useState(false);
  const [sendUnsupported, setSendUnsupported] = useState(false);
  const lastReadPos = useRef<string | null>(null);
  const endRef = useRef<HTMLDivElement>(null);
  const sendingRef = useRef(false);
  const sendSeqRef = useRef(0);
  const convKey = `${source.id}\0${conversationId}\0${account ?? ""}`;
  const convKeyRef = useRef(convKey);
  convKeyRef.current = convKey;
  const outboundAttemptRef = useRef<{ fingerprint: string; clientId: string } | null>(null);
  const canCompose = capabilities.canSend && !sendUnsupported && Boolean(provider.send);
  const sendersEnabled = canCompose && Boolean(conversationId);
  const senders = useMessagingSenders({
    source: source.id,
    conversationId,
    account,
    enabled: sendersEnabled,
  });
  const sender = useOutboundSenderSelection({
    scopeKey: convKey,
    options: senders.options,
    defaultSender: senders.defaultSender,
    busy: sending,
    loading: sendersEnabled && senders.loading,
  });

  const reportRead = useCallback((list: readonly MessagingMessage[]) => {
    if (!capabilities.canRead || !provider.markRead || !list.length) return;
    const latest = list[list.length - 1];
    if (!latest?.position || latest.position === lastReadPos.current) return;
    lastReadPos.current = latest.position;
    void provider.markRead(conversationId, { position: latest.position }, account).catch(() => {});
  }, [capabilities.canRead, provider, conversationId, account]);

  const loadLatest = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const page = await provider.messages(conversationId, { limit: 40, account });
      const list = page.messages ?? [];
      setMessages(list);
      setHasOlder(Boolean(page.has_older));
      setOlderCursor(page.older_cursor || list[0]?.position);
      setError("");
      reportRead(list);
    } catch (e) {
      if (!silent) setError(errorText(e));
    } finally {
      if (!silent) setLoading(false);
    }
  }, [provider, conversationId, account, reportRead]);

  useEffect(() => {
    lastReadPos.current = null;
    outboundAttemptRef.current = null;
    sendSeqRef.current += 1;
    sendingRef.current = false;
    setSending(false);
    setMessages([]);
    setDraft("");
    setSendUnsupported(false);
    setError("");
    void loadLatest(false);
  }, [loadLatest]);

  // Refresh when the hub broadcasts a `messaging` event for this source/conversation.
  useEffect(() => {
    return onHubEvent("messaging", (ev) => {
      if (ev.source !== source.id) return;
      const convs = Array.isArray(ev.conversations) ? ev.conversations : [];
      if (convs.length === 0 || convs.includes(conversationId)) {
        void loadLatest(true);
      }
    });
  }, [source.id, conversationId, loadLatest]);

  const loadOlder = async () => {
    if (!hasOlder || !olderCursor || loadingOlder) return;
    setLoadingOlder(true);
    try {
      const page = await provider.messages(conversationId, { before: olderCursor, limit: 40, account });
      const batch = page.messages ?? [];
      setMessages((cur) => mergeById(batch, cur));
      setHasOlder(Boolean(page.has_older) && batch.length > 0);
      setOlderCursor(page.older_cursor || batch[0]?.position);
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setLoadingOlder(false);
    }
  };

  const canSubmit = Boolean(draft.trim()) && canCompose && !sending && sender.canSend;

  const handleSend = async () => {
    const text = draft.trim();
    if (!text || !canCompose || sendingRef.current || sending || !sender.canSend) return;
    const useAlternate = isAlternateMessagingSender(sender, source.id);
    const selectedSender = sender.effectiveSelected;
    if (useAlternate && !selectedSender) return;
    if (!useAlternate && !provider.send) return;
    const sentKey = convKey;
    const seq = ++sendSeqRef.current;
    sendingRef.current = true;
    setSending(true);
    try {
      if (useAlternate && selectedSender) {
        const fp = outboundAttemptFingerprint({ selectedSender, text });
        const clientId = outboundAttemptRef.current?.fingerprint === fp
          ? outboundAttemptRef.current.clientId
          : newClientId();
        outboundAttemptRef.current = { fingerprint: fp, clientId };
        await sendMessagingOutbound(source.id, conversationId, {
          selected_sender: selectedSender,
          text,
          client_id: clientId,
          account,
        });
        if (convKeyRef.current === sentKey) outboundAttemptRef.current = null;
      } else {
        await provider.send!(conversationId, { client_id: newClientId(), text }, account);
      }
      if (convKeyRef.current !== sentKey) return;
      setDraft("");
      await loadLatest(true);
      if (convKeyRef.current === sentKey) {
        endRef.current?.scrollIntoView({ block: "end" });
      }
    } catch (e) {
      if (useAlternate) {
        if (convKeyRef.current === sentKey && isConfirmedUndeliveredError(e)) {
          outboundAttemptRef.current = null;
        }
        if (shouldInvalidateMessagingSenders(e)) {
          invalidateMessagingSenders(source.id, conversationId);
        }
      }
      if (!useAlternate && convKeyRef.current === sentKey && e instanceof ApiError && (e.code === "unsupported" || e.status === 501)) {
        setSendUnsupported(true);
      } else {
        toast(errorText(e), "error");
      }
    } finally {
      if (sendSeqRef.current === seq) {
        sendingRef.current = false;
        setSending(false);
      }
    }
  };

  if (loading && !messages.length) {
    return <div className="p-5"><Loading label={t("messages.loading_source", { name: source.name })} /></div>;
  }

  if (error && !messages.length) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <Icon name="alertCircle" size={20} className="text-orange" />
        <p className="max-w-[340px] text-tree-row text-ink-2">{error}</p>
        <Button tone="secondary" icon="retry" onClick={() => void loadLatest(false)}>
          {t("messages.retry")}
        </Button>
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4 sm:px-6">
        <div className="mx-auto flex max-w-[760px] flex-col gap-3">
          {hasOlder && (
            <div className="flex justify-center pb-1">
              <Button tone="secondary" busy={loadingOlder} onClick={() => void loadOlder()}>
                {t("messages.load_earlier")}
              </Button>
            </div>
          )}
          {messages.length === 0 ? (
            <div className="py-12 text-center text-tree-row text-ink-3">
              {t("messages.empty_conversation")}
            </div>
          ) : (
            messages.map((m) => (
              <MessageRow
                key={m.id}
                message={m}
                sourceId={source.id}
                account={account}
                showReactions={capabilities.hasReactions}
                showThreads={capabilities.hasThreads}
              />
            ))
          )}
          <div ref={endRef} />
        </div>
      </div>

      {canCompose ? (
        <div className="shrink-0 border-t border-line bg-surface px-4 py-3 sm:px-6">
          <div className="mx-auto max-w-[760px]">
            {sender.hasOptions && (
              <div className="mb-1.5 flex flex-wrap items-center gap-1.5">
                <OutboundSenderPicker selection={sender} variant="chip" disabled={sending} />
              </div>
            )}
            <div className="flex items-end gap-2">
              <textarea
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.shiftKey && !e.altKey && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    void handleSend();
                  }
                }}
                rows={1}
                placeholder={t("messages.composer_placeholder", { name: source.name })}
                aria-label={t("messages.composer_placeholder", { name: source.name })}
                className="max-h-32 min-h-[38px] flex-1 resize-none rounded-control bg-field px-3 py-2 text-tree-row text-ink outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)]"
              />
              <Button
                tone="primary"
                icon="send"
                busy={sending}
                disabled={!canSubmit}
                onClick={() => void handleSend()}
              >
                {t("messages.send")}
              </Button>
            </div>
          </div>
        </div>
      ) : (
        <div
          data-testid="messaging-readonly-notice"
          className="flex shrink-0 items-center justify-center gap-1.5 border-t border-line bg-inset px-4 py-2.5 text-submeta text-ink-3"
        >
          <Icon name="lock" size={12} className="shrink-0" />
          <span>{t("messages.read_only_notice", { name: source.name })}</span>
        </div>
      )}
    </div>
  );
}

function MessageRow({
  message: m,
  sourceId,
  account,
  showReactions,
  showThreads,
}: {
  message: MessagingMessage;
  sourceId: string;
  account?: string;
  showReactions: boolean;
  showThreads: boolean;
}) {
  if (m.sender?.kind === "system") {
    return (
      <div className="py-1 text-center text-submeta text-ink-3">
        {m.text || m.parts?.map((p) => ("text" in p && p.text ? p.text : "")).join("")}
      </div>
    );
  }
  const avatar = messagingAvatarUrl(sourceId, m.sender ?? {}, account);
  const senderName = m.sender?.name || "?";
  const timeText = m.created_at ? clock(m.created_at) : "";
  const reactions = showReactions ? (m.reactions ?? []) : [];

  return (
    <div className={cx("flex gap-2.5", m.mine ? "flex-row-reverse" : "flex-row")}>
      <div className="flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-full bg-field text-submeta font-medium text-ink-2">
        {avatar ? <SignedImg src={avatar} alt={senderName} className="size-full object-cover" /> : senderName.slice(0, 1).toUpperCase()}
      </div>
      <div className={cx("flex max-w-[78%] min-w-0 flex-col gap-1", m.mine ? "items-end" : "items-start")}>
        <div className="flex items-center gap-2 text-submeta text-ink-3">
          <span className="font-medium text-ink-2">{senderName}</span>
          {timeText && <span className="tabular-nums">{timeText}</span>}
          {m.edited && <span>{t("messages.edited")}</span>}
          {m.state === "pending" && <Spinner />}
        </div>
        {m.reply_to && (
          <div className="rounded-[8px] border-l-2 border-line-strong bg-field px-2.5 py-1 text-submeta text-ink-3">
            {m.reply_to.sender_name ? `${m.reply_to.sender_name}: ` : ""}{m.reply_to.summary}
          </div>
        )}
        <div
          className={cx(
            "rounded-[14px] px-3.5 py-2 text-tree-row leading-relaxed break-words",
            m.mine ? "bg-accent-tint text-ink" : "bg-surface text-ink shadow-card",
          )}
        >
          {m.recalled && (!m.parts || !m.parts.length) ? (
            <span className="italic text-ink-3">{t("messages.recalled")}</span>
          ) : m.parts?.length ? (
            <div className="flex flex-col gap-1.5">
              {m.parts.map((part, idx) => (
                <PartView key={idx} part={part} sourceId={sourceId} account={account} />
              ))}
            </div>
          ) : (
            <span className="whitespace-pre-wrap">{m.text}</span>
          )}
        </div>
        {reactions.length > 0 && (
          <div className="flex flex-wrap gap-1 pt-0.5">
            {reactions.map((r) => (
              <span
                key={r.key}
                className={cx(
                  "rounded-full px-2 py-0.5 text-submeta tabular-nums",
                  r.mine ? "bg-accent-tint text-accent-ink" : "bg-field text-ink-2",
                )}
              >
                {r.key} {r.count}
              </span>
            ))}
          </div>
        )}
        {showThreads && m.thread && m.thread.count > 0 && (
          <span className="text-submeta text-ink-3">
            {t("messages.thread_replies", { count: m.thread.count })}
          </span>
        )}
      </div>
    </div>
  );
}

function PartView({ part, sourceId, account }: { part: MessagingPart; sourceId: string; account?: string }) {
  switch (part.kind) {
    case "text": {
      const safe = part.url ? safeWebURL(part.url) : undefined;
      if (safe) {
        return (
          <a href={safe} target="_blank" rel="noreferrer" className="text-accent underline">
            {part.text}
          </a>
        );
      }
      return <span className="whitespace-pre-wrap">{part.text}</span>;
    }
    case "link": {
      const safe = safeWebURL(part.url);
      return safe ? (
        <a href={safe} target="_blank" rel="noreferrer" className="text-accent underline">
          {part.text || part.url}
        </a>
      ) : (
        <span>{part.text || part.url}</span>
      );
    }
    case "mention":
      return <span className="font-medium text-accent">{part.text}</span>;
    case "emoji":
      return <span>{part.text}</span>;
    case "image":
    case "sticker": {
      const src = messagingMediaUrl(sourceId, part.media, account);
      return src ? (
        <SignedImg src={src} alt={part.text || ""} className="max-h-72 max-w-full rounded-[8px] object-contain" />
      ) : null;
    }
    case "file":
      return (
        <div className="flex items-center gap-2 rounded-[8px] bg-field px-2.5 py-1.5 text-submeta text-ink">
          <Icon name="file" size={14} className="shrink-0 text-ink-3" />
          <span className="truncate">{part.name}</span>
        </div>
      );
    case "code":
      return (
        <pre className="overflow-x-auto rounded-[8px] bg-field p-2.5 text-xs leading-snug text-ink">
          <code>{part.text}</code>
        </pre>
      );
    case "divider":
      return <hr className="my-1 border-line" />;
    case "share":
      return (
        <div className="rounded-[8px] border border-line bg-field px-2.5 py-2">
          <div className="text-meta font-medium text-ink">{part.title}</div>
          {part.subtitle && <div className="text-submeta text-ink-3">{part.subtitle}</div>}
        </div>
      );
    case "forward":
      return (
        <div className="rounded-[8px] border border-line bg-field px-2.5 py-2">
          <div className="text-meta font-medium text-ink">{part.title}</div>
          {(part.previews ?? []).slice(0, 3).map((p, i) => (
            <div key={i} className="truncate text-submeta text-ink-3">
              {p.sender_name ? `${p.sender_name}: ` : ""}{p.text}
            </div>
          ))}
        </div>
      );
    case "system":
      return <span className="text-submeta text-ink-3">{part.text}</span>;
    default:
      return "text" in part && typeof part.text === "string" && part.text ? <span>{part.text}</span> : null;
  }
}
