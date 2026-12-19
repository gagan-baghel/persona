import { lazy, Suspense, useEffect, useId, useRef, useState, useSyncExternalStore, type KeyboardEvent, type ReactNode } from "react";
import { t } from "../../i18n";
import {
  hasBoundConversation,
  type ConversationBinding,
  type ConversationContextSummary,
  type ExtensionConversation,
} from "../../lib/extension-conversation";
import { sessionTitle } from "../../lib/format";
import { getSession, useStore } from "../../lib/store";
import { Button, Collapse, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { PanelHeader } from "../../ui/PanelHeader";
import "./ExtensionConversationPanel.css";

const LazyChatView = lazy(() => import("../shell/chat/ChatView").then((m) => ({ default: m.ChatView })));

type ActionKind = "sendDraft" | "startNew" | "reconnect" | "retry";
type Feedback = { tone: "info" | "error"; message: string };

export interface ExtensionConversationChatProps {
  mid: string;
  sid: string;
  embedded: true;
  assistant: boolean;
  assistantManager: string;
}

export interface ExtensionConversationPanelProps {
  conversation: ExtensionConversation;
  onClose: () => void;
  /** Optional renderer for tests and controlled fixtures; defaults to native embedded ChatView. */
  renderChat?: (props: ExtensionConversationChatProps) => ReactNode;
}

function ScopeSummaryBar({ context, titleShownInHeader }: { context?: ConversationContextSummary; titleShownInHeader: boolean }) {
  const [open, setOpen] = useState(false);
  const detailsId = useId();
  const focusLead = !titleShownInHeader && context?.title ? context.title : undefined;
  const included = context?.included?.length ? context.included : [t("sidepanel.ext_scope_included_default")];
  const excluded = context?.excluded?.length ? context.excluded : [t("sidepanel.ext_scope_excluded_default")];

  return (
    <section className="ext-collab-scope" aria-label={t("sidepanel.ext_scope_region")} data-ext-collab-scope="">
      <button
        type="button"
        className="ext-collab-scope-trigger touch-hit"
        aria-expanded={open}
        aria-controls={detailsId}
        onClick={() => setOpen((was) => !was)}
      >
        <span className="ext-collab-scope-icon" aria-hidden="true">
          <Icon name="shield" size={13} />
        </span>
        <span className="ext-collab-scope-summary">
          {focusLead ? (
            <>
              <span className="ext-collab-scope-focus">{focusLead}</span>
              <span className="ext-collab-scope-sep" aria-hidden="true">·</span>
            </>
          ) : null}
          <span>{t("sidepanel.ext_scope_selected_only")}</span>
        </span>
        <span className="ext-collab-scope-toggle">
          <span>{t("sidepanel.ext_scope_toggle")}</span>
          <span className="ext-collab-scope-chevron" data-open={open ? "true" : "false"} aria-hidden="true">
            <Icon name="chevron" size={12} stroke={2.1} />
          </span>
        </span>
      </button>
      <Collapse open={open}>
        <div id={detailsId} className="ext-collab-scope-details" data-ext-collab-scope-details="">
          <div className="ext-collab-scope-row">
            <span className="ext-collab-scope-label">{t("sidepanel.ext_scope_included_label")}</span>
            <div className="ext-collab-scope-chips">
              {included.map((item, idx) => (
                <span key={`${idx}:${item}`} className="ext-collab-scope-chip">{item}</span>
              ))}
            </div>
          </div>
          <div className="ext-collab-scope-row">
            <span className="ext-collab-scope-label">{t("sidepanel.ext_scope_excluded_label")}</span>
            <div className="ext-collab-scope-chips">
              {excluded.map((item, idx) => (
                <span key={`${idx}:${item}`} className="ext-collab-scope-chip ext-collab-scope-chip-muted">{item}</span>
              ))}
            </div>
          </div>
          <p className="ext-collab-scope-note">{t("sidepanel.ext_scope_reassurance")}</p>
        </div>
      </Collapse>
    </section>
  );
}

function InlineFeedback({ feedback }: { feedback: Feedback }) {
  return (
    <div
      className="ext-collab-feedback"
      data-tone={feedback.tone}
      data-ext-collab-feedback=""
      role={feedback.tone === "error" ? "alert" : "status"}
    >
      <span className="ext-collab-feedback-icon" aria-hidden="true">
        <Icon name={feedback.tone === "error" ? "alertCircle" : "info"} size={14} />
      </span>
      <span>{feedback.message}</span>
    </div>
  );
}

export default function ExtensionConversationPanel({
  conversation,
  onClose,
  renderChat,
}: ExtensionConversationPanelProps) {
  const { draft, binding } = useSyncExternalStore(conversation.subscribe, conversation.getSnapshot);
  const bound = hasBoundConversation(binding) ? binding : null;
  const session = useStore(() => (bound ? getSession(bound.mid, bound.sid) : undefined));
  const rootRef = useRef<HTMLDivElement>(null);
  const mountedRef = useRef(true);
  const draftId = useId();

  const [busyAction, setBusyAction] = useState<ActionKind | null>(null);
  const [feedback, setFeedback] = useState<Feedback | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // Reset transient feedback when switching to a different object or binding status.
  useEffect(() => {
    setFeedback(null);
    setBusyAction(null);
  }, [conversation.key, binding.status]);

  // Move keyboard focus into the panel shell on open when focus was blurred or remained behind a sheet,
  // without focusing a text input (which would unexpectedly raise a phone's soft keyboard).
  useEffect(() => {
    const aside = rootRef.current?.closest<HTMLElement>("[data-side-panel]");
    if (!aside) return;
    if (!aside.contains(document.activeElement)) {
      aside.focus({ preventScroll: true });
    }
  }, [conversation.key]);

  const context = conversation.getContext();
  const actions = conversation.getActions();
  const headerTitle = context?.title || bound?.title || (session ? sessionTitle(session) : "") || t("sidepanel.ext_collab_title");
  const titleShownInHeader = Boolean(context?.title);
  const subtitle = context?.focus;

  const runAction = async (
    kind: ActionKind,
    handler: (() => Promise<ConversationBinding | void>) | undefined,
    unavailableMessage: string,
  ) => {
    if (busyAction !== null) return;
    if (!handler) {
      setFeedback({ tone: "info", message: unavailableMessage });
      return;
    }
    const sentDraft = draft;
    setBusyAction(kind);
    setFeedback(null);
    try {
      const next = await handler();
      if (!mountedRef.current) return;
      if (next) {
        conversation.applyBinding(next);
        // Only clear an initial draft after the host confirms an active bound conversation and the user has not edited further.
        if (kind === "sendDraft" && next.status === "active" && conversation.getSnapshot().draft === sentDraft) {
          conversation.setDraft("");
        }
      }
    } catch {
      if (!mountedRef.current) return;
      setFeedback({ tone: "error", message: t("sidepanel.ext_action_failed") });
    } finally {
      if (mountedRef.current) setBusyAction(null);
    }
  };

  const handleSendDraft = () => {
    const trimmed = draft.trim();
    if (!trimmed) return;
    void runAction(
      "sendDraft",
      actions?.sendDraft ? () => actions.sendDraft!(trimmed, conversation) : undefined,
      t("sidepanel.ext_send_not_connected"),
    );
  };

  const handleStartNew = () => {
    void runAction(
      "startNew",
      actions?.startNew ? () => actions.startNew!(draft, conversation) : undefined,
      t("sidepanel.ext_action_unavailable"),
    );
  };

  const handleReconnect = () => {
    void runAction(
      "reconnect",
      actions?.reconnect ? () => actions.reconnect!(draft, conversation) : undefined,
      t("sidepanel.ext_action_unavailable"),
    );
  };

  const handleRetry = () => {
    void runAction(
      "retry",
      actions?.retry ? () => actions.retry!(conversation) : undefined,
      t("sidepanel.ext_action_unavailable"),
    );
  };

  const handleUseSuggestion = (suggestion: string) => {
    const existing = conversation.getSnapshot().draft;
    conversation.setDraft(existing.trim() ? `${existing.trimEnd()}\n${suggestion}` : suggestion);
  };

  const handleDraftKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (binding.status === "unbound" && (event.metaKey || event.ctrlKey) && event.key === "Enter") {
      event.preventDefault();
      handleSendDraft();
    }
  };

  const chatView = bound ? (
    <div className="ext-collab-chat-host" data-extension-conversation-chat={`${bound.mid}/${bound.sid}`}>
      {renderChat ? (
        renderChat({
          mid: bound.mid,
          sid: bound.sid,
          embedded: true,
          assistant: session?.assistant ?? true,
          assistantManager: conversation.origin.manager,
        })
      ) : (
        <Suspense fallback={<div className="ext-collab-chat-loading"><Loading /></div>}>
          <LazyChatView
            key={`${bound.mid}/${bound.sid}`}
            mid={bound.mid}
            sid={bound.sid}
            embedded
            assistant={session?.assistant ?? true}
            assistantManager={conversation.origin.manager}
          />
        </Suspense>
      )}
    </div>
  ) : null;

  return (
    <div
      ref={rootRef}
      className="ext-collab-panel"
      data-extension-conversation-panel=""
      data-binding-status={binding.status}
    >
      <div className="ext-collab-sheet-handle" aria-hidden="true">
        <span className="ext-collab-sheet-handle-bar" />
      </div>
      <PanelHeader icon="chat" title={headerTitle} subtitle={subtitle} onClose={onClose} />
      <ScopeSummaryBar context={context} titleShownInHeader={titleShownInHeader} />

      {bound ? (
        <>
          {bound.status === "archived" && (
            <div className="ext-collab-banner" role="status" data-ext-collab-state="archived">
              <div className="ext-collab-banner-row">
                <div className="ext-collab-banner-copy">
                  <span className="ext-collab-banner-icon" aria-hidden="true">
                    <Icon name="archive" size={14} />
                  </span>
                  <span>{t("sidepanel.ext_archived_notice")}</span>
                </div>
                <Button
                  size="sm"
                  tone="secondary"
                  icon="compose"
                  busy={busyAction === "startNew"}
                  disabled={busyAction !== null && busyAction !== "startNew"}
                  onClick={handleStartNew}
                >
                  {t("sidepanel.ext_start_new")}
                </Button>
              </div>
              {feedback && <InlineFeedback feedback={feedback} />}
            </div>
          )}
          {chatView}
        </>
      ) : (
        <>
          <div className="ext-collab-body">
            {binding.status === "unbound" && (
              <div className="ext-collab-stage" data-ext-collab-state="unbound">
                <span className="ext-collab-medallion" aria-hidden="true">
                  <Icon name="chat" size={18} />
                </span>
                <h2 className="ext-collab-state-title">{t("sidepanel.ext_unbound_title")}</h2>
                <p className="ext-collab-state-body">{t("sidepanel.ext_unbound_body")}</p>
                {binding.suggestedPrompt ? (
                  <button
                    type="button"
                    className="ext-collab-suggestion card-interactive"
                    data-ext-collab-suggestion=""
                    onClick={() => handleUseSuggestion(binding.suggestedPrompt!)}
                  >
                    <span className="ext-collab-suggestion-head">
                      <span>{t("sidepanel.ext_suggestion_label")}</span>
                      <span className="ext-collab-suggestion-cta">{t("sidepanel.ext_suggestion_use")}</span>
                    </span>
                    <p className="ext-collab-suggestion-text">{binding.suggestedPrompt}</p>
                  </button>
                ) : null}
              </div>
            )}

            {binding.status === "invalidated" && (
              <div className="ext-collab-card" role="status" data-ext-collab-state="invalidated">
                <div className="ext-collab-card-head">
                  <span className="ext-collab-medallion ext-collab-medallion-warn" aria-hidden="true">
                    <Icon name="link" size={18} />
                  </span>
                  <div className="ext-collab-card-copy">
                    <h2 className="ext-collab-state-title">{t("sidepanel.ext_invalidated_title")}</h2>
                    <p className="ext-collab-state-body">{t("sidepanel.ext_invalidated_body")}</p>
                    {binding.reason ? <p className="ext-collab-card-reason">{binding.reason}</p> : null}
                  </div>
                </div>
                <div className="ext-collab-card-actions">
                  <Button
                    size="sm"
                    tone="primary"
                    icon="retry"
                    busy={busyAction === "reconnect"}
                    disabled={busyAction !== null && busyAction !== "reconnect"}
                    onClick={handleReconnect}
                  >
                    {t("sidepanel.ext_reconnect")}
                  </Button>
                  <Button
                    size="sm"
                    tone="secondary"
                    icon="compose"
                    busy={busyAction === "startNew"}
                    disabled={busyAction !== null && busyAction !== "startNew"}
                    onClick={handleStartNew}
                  >
                    {t("sidepanel.ext_start_new")}
                  </Button>
                </div>
                {feedback && <InlineFeedback feedback={feedback} />}
              </div>
            )}

            {binding.status !== "unbound" && binding.status !== "invalidated" && (
              <div
                className="ext-collab-card"
                role={binding.status === "unsupported" && binding.reason ? "alert" : "status"}
                data-ext-collab-state="unsupported"
              >
                <div className="ext-collab-card-head">
                  <span
                    className={binding.status === "unsupported" && binding.reason ? "ext-collab-medallion ext-collab-medallion-error" : "ext-collab-medallion"}
                    aria-hidden="true"
                  >
                    <Icon name={binding.status === "unsupported" && binding.reason ? "alertCircle" : "info"} size={18} />
                  </span>
                  <div className="ext-collab-card-copy">
                    <h2 className="ext-collab-state-title">
                      {binding.status === "unsupported" && binding.reason ? t("sidepanel.ext_error_title") : t("sidepanel.ext_unsupported_title")}
                    </h2>
                    <p className="ext-collab-state-body">
                      {(binding.status === "unsupported" && binding.reason) || t("sidepanel.local_draft")}
                    </p>
                  </div>
                </div>
                <div className="ext-collab-card-actions">
                  <Button
                    size="sm"
                    tone="secondary"
                    icon="retry"
                    busy={busyAction === "retry"}
                    disabled={busyAction !== null && busyAction !== "retry"}
                    onClick={handleRetry}
                  >
                    {t("sidepanel.ext_retry")}
                  </Button>
                </div>
                {feedback && <InlineFeedback feedback={feedback} />}
              </div>
            )}
          </div>

          <div className="ext-collab-dock">
            {binding.status === "unbound" && feedback && <InlineFeedback feedback={feedback} />}
            {binding.status !== "unbound" && (
              <div className="ext-collab-dock-note">
                <Icon name="pencil" size={12} />
                <span>{t("sidepanel.ext_draft_preserved")}</span>
              </div>
            )}
            <div className="ext-collab-composer">
              <label className="sr-only" htmlFor={draftId}>{t("sidepanel.ext_draft_label")}</label>
              <textarea
                id={draftId}
                className="ext-collab-textarea"
                rows={3}
                placeholder={t("sidepanel.ext_draft_placeholder")}
                value={draft}
                onChange={(event) => conversation.setDraft(event.target.value)}
                onKeyDown={handleDraftKeyDown}
              />
              {binding.status === "unbound" && (
                <div className="ext-collab-composer-bar">
                  <span className="ext-collab-composer-status">
                    {actions?.sendDraft ? t("sidepanel.ext_draft_ready") : t("sidepanel.ext_draft_saved_local")}
                  </span>
                  <Button
                    size="sm"
                    tone="primary"
                    icon="send"
                    disabled={!draft.trim() || busyAction !== null}
                    busy={busyAction === "sendDraft"}
                    onClick={handleSendDraft}
                  >
                    {t("sidepanel.ext_send")}
                  </Button>
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </div>
  );
}
