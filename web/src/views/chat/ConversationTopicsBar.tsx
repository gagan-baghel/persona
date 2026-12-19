// Conversation Topics Phase 1 Web UI: compact 1-line top collapsible bar and grouped review drawer.
// Empty conversations have zero presence; rolling-upgrade/unavailable states stay explicit and never show 0 pending.
import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type MouseEvent } from "react";
import { t } from "../../i18n";
import { ApiError, errorText, isAbort } from "../../lib/api";
import {
  addConversationTopic,
  extractAtItemId,
  fetchConversationTopics,
  groupConversationTopics,
  hasSubstantiveBoard,
  isPendingDeliveryTopic,
  isSameConversationSourcePath,
  patchConversationTopic,
  refreshConversationTopics,
  todoProjectionBadge,
  topicsEventMatchesConversation,
  topicSourceHref,
  type ConversationTopic,
  type ConversationTopicBoard,
  type ConversationTopicFreshness,
  type ConversationTopicLabels,
  type ConversationTopicsRead,
  type ConversationTopicStatus,
  type TodoBadgeTone,
} from "../../lib/conversation-topics";
import { conversationPage } from "../../lib/conversation-page";
import { setConversationTopicsBarShown } from "../../lib/conversation-topics-bar";
import type { DisplayLayout } from "../display-placement-edits";
import { navigate } from "../../lib/router";
import { onHubEvent } from "../../lib/store";
import { PHONE, useMedia } from "../../lib/viewport";
import { Button, cx, Spinner, toast } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { lazyDialog } from "../LazyOverlay";

// the resolve note (#21118) only opens on a click: its chunk, and its words, load then
const ResolveDialog = lazyDialog(() => import("./ConversationTopicsResolveDialog").then((m) => m.default));

export interface ConversationTopicsBarProps {
  layout?: DisplayLayout;
  sid: string;
  mid: string;
  manager?: string;
  persistentFallback?: boolean;
  featureAvailable: boolean;
  nonDefaultManager?: boolean;
  onJumpToItem: (itemId: string) => void;
  onOpenTodo: (todoId: string) => void;
}

type TopicsViewState =
  | { kind: "loading" }
  | { kind: "hidden" }
  | { kind: "unavailable"; labels?: ConversationTopicLabels }
  | { kind: "ready"; board: ConversationTopicBoard; labels?: ConversationTopicLabels };

const TODO_TONE_CLASS: Record<TodoBadgeTone, string> = {
  attention: "bg-inset text-status-needs-ink border-status-needs/30",
  accent: "bg-inset text-accent-ink border-line",
  green: "bg-green-tint text-green border-green/20",
  red: "bg-inset text-red border-red/30",
  muted: "bg-inset text-ink-2 border-line",
};

function freshnessLabel(freshness: ConversationTopicFreshness, labels?: ConversationTopicLabels): string {
  switch (freshness) {
    case "fresh":
      return labels?.fresh || t("conversation-topics.freshness_fresh");
    case "stale":
      return labels?.stale || t("conversation-topics.freshness_stale");
    case "incomplete":
      return labels?.incomplete || t("conversation-topics.freshness_incomplete");
    case "error":
      return labels?.error || t("conversation-topics.freshness_error");
    case "unavailable":
      return labels?.unavailable || t("conversation-topics.unavailable");
    default:
      return labels?.unknown || t("conversation-topics.freshness_unknown");
  }
}

function freshnessToneClass(freshness: ConversationTopicFreshness): string {
  switch (freshness) {
    case "error":
      return "text-red";
    case "incomplete":
      return "text-attention";
    case "stale":
      return "text-ink-2";
    case "fresh":
      return "text-ink-3";
    default:
      return "text-ink-3";
  }
}

function isResumedHello(msg: Record<string, unknown>): boolean {
  return msg.resumed === true;
}

export default function ConversationTopicsBar({
  layout,
  sid,
  mid,
  manager,
  persistentFallback = false,
  featureAvailable,
  nonDefaultManager = false,
  onJumpToItem,
  onOpenTodo,
}: ConversationTopicsBarProps) {
  const drawerId = useId();
  const hide = () => {
    if (!layout) return setConversationTopicsBarShown(false);
    void import("../display-placement-edits").then(({ saveTopicsBar }) => saveTopicsBar(layout, false)).catch((error) => toast(errorText(error), "error"));
  };
  const isPhone = useMedia(PHONE);
  const [state, setState] = useState<TopicsViewState>({ kind: "loading" });
  const [open, setOpen] = useState(false);
  const [reorganizing, setReorganizing] = useState(false);
  const [mutatingId, setMutatingId] = useState<string | null>(null);
  const [addOpen, setAddOpen] = useState(false);
  const [addTitle, setAddTitle] = useState("");
  const [addStatus, setAddStatus] = useState<Extract<ConversationTopicStatus, "needs_action" | "resolved">>("needs_action");
  const [addResolution, setAddResolution] = useState("");
  const [adding, setAdding] = useState(false);
  const [retrying, setRetrying] = useState(false);
  // One-click resolve of a topic that has no conclusion yet must collect a nonblank resolution: the server rejects a
  // resolved row with an empty resolution (400 conversation_topics_invalid, #21118).
  const [resolveTarget, setResolveTarget] = useState<ConversationTopic | null>(null);
  const [resolveNote, setResolveNote] = useState("");
  // the open drawer offers Resolve: its note dialog's chunk loads then, so the first click draws it at once
  useEffect(() => {
    if (open) void ResolveDialog.preload().catch(() => {});
  }, [open]);

  const toggleRef = useRef<HTMLButtonElement>(null);
  const addInputRef = useRef<HTMLInputElement>(null);
  const readSeqRef = useRef(0);
  const boardRef = useRef<ConversationTopicBoard | null>(null);
  const mountedRef = useRef(true);
  const pendingRefreshVersionRef = useRef<number | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const applyRead = useCallback((read: ConversationTopicsRead, options?: { fromMutation?: boolean }) => {
    if (!mountedRef.current) return;
    if (read.capability === "unavailable" || !read.board) {
      boardRef.current = null;
      setReorganizing(false);
      pendingRefreshVersionRef.current = null;
      setState({ kind: "unavailable", labels: read.labels });
      return;
    }
    const prev = boardRef.current;
    if (!options?.fromMutation && prev && read.board.version < prev.version) {
      return;
    }
    boardRef.current = read.board;
    if (pendingRefreshVersionRef.current !== null && read.board.version > pendingRefreshVersionRef.current) {
      setReorganizing(false);
      pendingRefreshVersionRef.current = null;
    }
    setState({ kind: "ready", board: read.board, labels: read.labels });
  }, []);

  const loadBoard = useCallback(async (options?: { signal?: AbortSignal; lane?: "background" }) => {
    const signal = options?.signal;
    const seq = ++readSeqRef.current;
    try {
      const read = await fetchConversationTopics(sid, { manager, ...options });
      if (signal?.aborted || !mountedRef.current || seq !== readSeqRef.current) return;
      applyRead(read);
    } catch (e) {
      if (isAbort(e) || signal?.aborted || !mountedRef.current || seq !== readSeqRef.current) return;
      if (e instanceof ApiError && e.status === 404) {
        if (e.code === "conversation_topics_not_found" || nonDefaultManager) {
          boardRef.current = null;
          setState({ kind: "hidden" });
          return;
        }
      }
      boardRef.current = null;
      setReorganizing(false);
      pendingRefreshVersionRef.current = null;
      setState((prev) => ({ kind: "unavailable", labels: "labels" in prev ? prev.labels : undefined }));
    }
  }, [sid, manager, nonDefaultManager, applyRead]);

  // Initial load & capability drop handling (rolling upgrades).
  useEffect(() => {
    if (!featureAvailable) {
      boardRef.current = null;
      setReorganizing(false);
      pendingRefreshVersionRef.current = null;
      setState((prev) => (prev.kind === "hidden" ? prev : { kind: "unavailable", labels: "labels" in prev ? prev.labels : undefined }));
      return;
    }
    const controller = new AbortController();
    void loadBoard({ signal: controller.signal, lane: "background" });
    return () => controller.abort();
  }, [featureAvailable, loadBoard]);

  // Real-time WebSocket invalidation & non-resumed reconnect refresh.
  useEffect(() => {
    if (!featureAvailable) return;
    const controller = new AbortController();
    const load = () => void loadBoard({ signal: controller.signal, lane: "background" });
    const offTopics = onHubEvent("conversation_topics", (msg) => {
      const match = topicsEventMatchesConversation(msg, sid, manager);
      if (!match.matches) return;
      const currentVersion = boardRef.current?.version;
      if (match.version !== undefined && currentVersion !== undefined && match.version <= currentVersion) {
        return;
      }
      load();
    });
    const offHello = onHubEvent("hello", (msg) => {
      if (!isResumedHello(msg)) {
        load();
      }
    });
    return () => {
      controller.abort();
      offTopics();
      offHello();
    };
  }, [featureAvailable, sid, manager, loadBoard]);

  useEffect(() => {
    if (addOpen) {
      addInputRef.current?.focus();
    }
  }, [addOpen]);

  const handleRetryUnavailable = useCallback(async () => {
    if (retrying) return;
    setRetrying(true);
    try {
      await loadBoard();
    } finally {
      if (mountedRef.current) setRetrying(false);
    }
  }, [retrying, loadBoard]);

  const handleReorganize = useCallback(async () => {
    if (reorganizing) return;
    setReorganizing(true);
    pendingRefreshVersionRef.current = boardRef.current?.version ?? 0;
    try {
      await refreshConversationTopics(sid, { manager });
      toast(t("conversation-topics.reorganize_queued"), "info");
    } catch (e) {
      if (!mountedRef.current) return;
      pendingRefreshVersionRef.current = null;
      toast(errorText(e), "error");
    } finally {
      if (mountedRef.current) setReorganizing(false);
    }
  }, [reorganizing, sid, manager]);

  const handleMutationError = useCallback((e: unknown) => {
    if (e instanceof ApiError && e.status === 409 && e.code === "conversation_topics_conflict") {
      toast(t("conversation-topics.conflict_toast"), "info");
      void loadBoard();
      return;
    }
    toast(errorText(e), "error");
  }, [loadBoard]);

  const patchTopicStatus = useCallback(async (topic: ConversationTopic, nextStatus: ConversationTopicStatus, resolution?: string) => {
    const board = boardRef.current;
    if (!board || mutatingId) return;
    setMutatingId(topic.id);
    try {
      const updated = await patchConversationTopic(
        sid,
        topic.id,
        {
          expected_version: board.version,
          status: nextStatus,
          // A resolved row must carry a nonblank conclusion; the server validates this and rejects an empty one (#21118).
          ...(resolution !== undefined ? { resolution } : {}),
        },
        { manager },
      );
      applyRead(updated, { fromMutation: true });
      return true;
    } catch (e) {
      handleMutationError(e);
      return false;
    } finally {
      if (mountedRef.current) setMutatingId(null);
    }
  }, [sid, manager, mutatingId, applyRead, handleMutationError]);

  const handleStatusChange = useCallback(async (topic: ConversationTopic, nextStatus: ConversationTopicStatus) => {
    await patchTopicStatus(topic, nextStatus);
  }, [patchTopicStatus]);

  // The row's one-click Resolve action: a topic that already has a conclusion (e.g. a reopened one) keeps and resends
  // it; a bare pending topic opens the note dialog so the PATCH never hits the server's resolved-needs-resolution 400.
  const handleResolveRequest = useCallback((topic: ConversationTopic) => {
    const existing = topic.resolution?.trim();
    if (existing) {
      void patchTopicStatus(topic, "resolved", existing);
      return;
    }
    setResolveNote("");
    setResolveTarget(topic);
  }, [patchTopicStatus]);

  const handleResolveNoteConfirm = useCallback(async () => {
    const topic = resolveTarget;
    const note = resolveNote.trim();
    if (!topic || !note || mutatingId) return;
    const ok = await patchTopicStatus(topic, "resolved", note);
    // Keep the dialog open on failure so the owner can correct the note or retry; the error is toasted by the handler.
    if (ok && mountedRef.current) {
      setResolveTarget(null);
      setResolveNote("");
    }
  }, [resolveTarget, resolveNote, mutatingId, patchTopicStatus]);

  const closeResolveDialog = useCallback(() => {
    if (mutatingId) return;
    setResolveTarget(null);
    setResolveNote("");
  }, [mutatingId]);

  const handleRestore = useCallback(async (topicId: string) => {
    const board = boardRef.current;
    if (!board) return;
    try {
      const updated = await patchConversationTopic(
        sid,
        topicId,
        { expected_version: board.version, deleted: false },
        { manager },
      );
      applyRead(updated, { fromMutation: true });
      toast(t("conversation-topics.restored_toast"), "ok");
    } catch (e) {
      handleMutationError(e);
    }
  }, [sid, manager, applyRead, handleMutationError]);

  const handleDelete = useCallback(async (topic: ConversationTopic) => {
    const board = boardRef.current;
    if (!board || mutatingId) return;
    setMutatingId(topic.id);
    try {
      const updated = await patchConversationTopic(
        sid,
        topic.id,
        { expected_version: board.version, deleted: true },
        { manager },
      );
      applyRead(updated, { fromMutation: true });
      toast(t("conversation-topics.deleted_toast"), "info", {
        label: t("conversation-topics.undo"),
        run: () => {
          void handleRestore(topic.id);
        },
      });
    } catch (e) {
      handleMutationError(e);
    } finally {
      if (mountedRef.current) setMutatingId(null);
    }
  }, [sid, manager, mutatingId, applyRead, handleMutationError, handleRestore]);

  const handleAddSubmit = useCallback(async (e: FormEvent) => {
    e.preventDefault();
    const title = addTitle.trim();
    const resolution = addResolution.trim();
    const board = boardRef.current;
    if (!title || adding) return;
    // A resolved topic needs a nonblank conclusion on the server contract (#21118); the submit button is disabled
    // until the note is present, and this guard keeps programmatic submits honest.
    if (addStatus === "resolved" && !resolution) return;
    setAdding(true);
    try {
      const updated = await addConversationTopic(
        sid,
        {
          expected_version: board?.version ?? 0,
          title,
          status: addStatus,
          resolution: addStatus === "resolved" ? resolution : undefined,
        },
        { manager },
      );
      applyRead(updated, { fromMutation: true });
      setAddTitle("");
      setAddResolution("");
      setAddStatus("needs_action");
      setAddOpen(false);
    } catch (err) {
      // Preserve draft text so the owner never loses what they typed.
      handleMutationError(err);
    } finally {
      if (mountedRef.current) setAdding(false);
    }
  }, [addTitle, addStatus, addResolution, adding, sid, manager, applyRead, handleMutationError]);

  const handleKeyDown = useCallback((e: KeyboardEvent<HTMLElement>) => {
    if (e.key !== "Escape" || !open) return;
    // The resolve-note Dialog is portaled above the drawer and owns Escape through the overlay stack's
    // useEscapeClose. The drawer's section handler must not stop the event (which would starve the window
    // handler) and collapse the drawer while the dialog is open (#21132 ARK P2).
    if (resolveTarget) return;
    const target = e.target as HTMLElement | null;
    if (addOpen && target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT")) {
      e.stopPropagation();
      setAddOpen(false);
      return;
    }
    e.stopPropagation();
    setOpen(false);
    toggleRef.current?.focus();
  }, [open, addOpen, resolveTarget]);

  const handleJump = useCallback((e: MouseEvent<HTMLAnchorElement>, topic: ConversationTopic) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    const itemId = extractAtItemId(topic);
    if (!itemId) return;
    e.preventDefault();
    if (isSameConversationSourcePath(topic.source_path, sid)) {
      onJumpToItem(itemId);
    } else if (topic.source_path) {
      navigate(topic.source_path);
    } else {
      onJumpToItem(itemId);
    }
    if (isPhone) setOpen(false);
  }, [sid, onJumpToItem, isPhone]);

  const board = state.kind === "ready" ? state.board : null;
  const labels = state.kind === "ready" || state.kind === "unavailable" ? state.labels : undefined;
  const grouped = useMemo(() => groupConversationTopics(board?.topics ?? []), [board?.topics]);

  // Empty state: zero presence until substantive topics (or an error/incomplete state) exist.
  if (state.kind === "loading" || state.kind === "hidden") return null;

  if (state.kind === "unavailable") {
    const unavailableText = labels?.unavailable || t("conversation-topics.unavailable");
    return (
      <section
        aria-label={t("conversation-topics.region_label")}
        data-conversation-topics-bar="unavailable"
        className="shrink-0 border-b border-line bg-inset/70"
      >
        <div className="mx-auto flex w-full reading items-center gap-2 px-5 py-1.5 text-xs text-ink-2 sm:px-8">
          <Icon name="info" size={14} stroke={1.9} className="shrink-0 text-ink-3" />
          <span className="min-w-0 flex-1 truncate">{unavailableText}</span>
          <Button size="sm" tone="quiet" onClick={handleRetryUnavailable} busy={retrying} testId="topics-unavailable-retry">
            {t("conversation-topics.retry")}
          </Button>
          <Button
            size="sm"
            tone="quiet"
            icon="x"
            testId="topics-bar-hide"
            title={t("conversation-topics.hide_bar_label")}
            aria-label={t("conversation-topics.hide_bar_label")}
            onClick={hide}
          >
            {t("conversation-topics.hide_bar")}
          </Button>
        </div>
      </section>
    );
  }

  if (!board || (!hasSubstantiveBoard(board) && !open)) return null;

  const isPersistent = Boolean(board.persistent || persistentFallback);
  const { counts } = board;
  const hasNeedsAction = counts.needs_action > 0;
  const isFresh = board.freshness === "fresh";
  const allRecordedHandled = !isPersistent && isFresh && counts.total > 0 && counts.needs_action === 0;
  const mainline = board.goal.trim() || t("conversation-topics.title");
  const showFreshnessPill = !isFresh;
  const freshnessText = freshnessLabel(board.freshness, labels);
  const currentPathname = typeof window !== "undefined" ? `${window.location.pathname}${window.location.search}` : "/";

  return (
    <section
      aria-label={t("conversation-topics.region_label")}
      data-conversation-topics-bar="ready"
      data-topics-persistent={isPersistent ? "true" : "false"}
      data-topics-freshness={board.freshness}
      onKeyDown={handleKeyDown}
      className="relative z-10 shrink-0 border-b border-line bg-surface"
    >
      <div className="mx-auto flex w-full reading items-center gap-1 px-5 sm:px-8">
        <button
          ref={toggleRef}
          type="button"
          aria-expanded={open}
          aria-controls={drawerId}
          aria-label={open ? t("conversation-topics.collapse") : t("conversation-topics.expand")}
          data-testid="topics-bar-toggle"
          onClick={() => setOpen((v) => !v)}
          className="flex min-h-10 min-w-0 flex-1 items-center gap-2 py-1.5 text-left transition-colors hover:text-ink"
        >
          <span className="flex shrink-0 items-center" aria-hidden="true">
            {hasNeedsAction ? (
              <span className="size-2 rounded-full bg-status-needs" />
            ) : board.freshness === "error" ? (
              <Icon name="alertCircle" size={14} stroke={2} className="text-red" />
            ) : isFresh && counts.total > 0 ? (
              <Icon name="check" size={14} stroke={2.2} className="text-green" />
            ) : (
              <Icon name="list" size={14} stroke={1.9} className="text-ink-3" />
            )}
          </span>

          <span data-testid="topics-bar-mainline" className="min-w-0 flex-1 truncate text-sm font-medium text-ink">
            {mainline}
          </span>

          <span
            data-testid="topics-bar-summary"
            className="flex shrink-0 items-center gap-1.5 whitespace-nowrap text-xs tabular-nums"
          >
            {allRecordedHandled ? (
              <span className="font-medium text-green">{t("conversation-topics.all_recorded_handled")}</span>
            ) : (
              <TopicsCountSummary counts={counts} />
            )}
          </span>

          {showFreshnessPill && (
            <span
              data-testid="topics-bar-freshness"
              className={cx(
                "hidden shrink-0 rounded-full bg-inset px-2 py-0.5 text-xs whitespace-nowrap sm:inline-flex",
                freshnessToneClass(board.freshness),
              )}
            >
              {freshnessText}
            </span>
          )}

          <Icon
            name="chevron"
            size={14}
            stroke={2}
            className={cx("shrink-0 text-ink-3 transition-transform duration-150", open && "rotate-180")}
          />
        </button>
        <Button
          size="sm"
          tone="quiet"
          icon="x"
          testId="topics-bar-hide"
          title={t("conversation-topics.hide_bar_label")}
          aria-label={t("conversation-topics.hide_bar_label")}
          onClick={hide}
          className="shrink-0"
        >
          {t("conversation-topics.hide_bar")}
        </Button>
      </div>

      {open && (
        <div
          id={drawerId}
          data-testid="topics-drawer"
          className="border-t border-line bg-surface"
        >
          <div className="mx-auto max-h-[min(56dvh,28rem)] w-full reading overflow-y-auto overscroll-contain px-5 py-3 sm:px-8">
            <div className="flex flex-col gap-2 pb-2.5 sm:flex-row sm:items-start sm:justify-between">
              <div className="min-w-0 flex-1">
                {board.goal.trim() && (
                  <p className="text-sm font-medium text-ink">{board.goal}</p>
                )}
                {(!isPersistent || !isFresh) && (
                  <p data-testid="topics-drawer-freshness" className={cx("mt-0.5 text-xs", freshnessToneClass(board.freshness))}>
                    {freshnessText}
                  </p>
                )}
              </div>

              <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                <Button
                  size="sm"
                  tone="quiet"
                  icon="plus"
                  testId="topics-add-toggle"
                  onClick={() => setAddOpen((v) => !v)}
                >
                  {t("conversation-topics.add_topic")}
                </Button>
                <Button
                  size="sm"
                  tone="quiet"
                  icon="retry"
                  testId="topics-reorganize-btn"
                  busy={reorganizing}
                  onClick={handleReorganize}
                >
                  {reorganizing ? t("conversation-topics.reorganizing") : t("conversation-topics.reorganize")}
                </Button>
              </div>
            </div>

            {addOpen && (
              <form
                onSubmit={handleAddSubmit}
                data-testid="topics-add-form"
                className="mb-3 flex flex-col gap-2 rounded-control border border-line bg-inset p-3"
              >
                <input
                  ref={addInputRef}
                  type="text"
                  value={addTitle}
                  onChange={(e) => setAddTitle(e.target.value)}
                  maxLength={160}
                  placeholder={t("conversation-topics.add_title_placeholder")}
                  aria-label={t("conversation-topics.add_title_placeholder")}
                  data-testid="topics-add-title"
                  className="w-full rounded-control border border-line bg-surface px-2.5 py-1.5 text-sm text-ink placeholder:text-ink-3 focus:border-line-strong focus:outline-none"
                />
                <div className="flex flex-wrap items-center gap-2">
                  <label className="flex items-center gap-1.5 text-xs text-ink-2">
                    <span>{t("conversation-topics.add_status_label")}</span>
                    <select
                      value={addStatus}
                      onChange={(e) => setAddStatus(e.target.value as "needs_action" | "resolved")}
                      data-testid="topics-add-status"
                      className="rounded-control border border-line bg-surface px-2 py-1 text-xs text-ink"
                    >
                      <option value="needs_action">{labels?.needs_action || t("conversation-topics.status_needs_action")}</option>
                      <option value="resolved">{labels?.resolved || t("conversation-topics.status_resolved")}</option>
                    </select>
                  </label>
                  {addStatus === "resolved" && (
                    <input
                      type="text"
                      value={addResolution}
                      onChange={(e) => setAddResolution(e.target.value)}
                      maxLength={240}
                      placeholder={t("conversation-topics.add_resolution_placeholder")}
                      aria-label={t("conversation-topics.add_resolution_placeholder")}
                      data-testid="topics-add-resolution"
                      className="min-w-44 flex-1 rounded-control border border-line bg-surface px-2.5 py-1 text-xs text-ink placeholder:text-ink-3 focus:border-line-strong focus:outline-none"
                    />
                  )}
                  <div className="ml-auto flex items-center gap-1.5">
                    <Button size="sm" tone="quiet" type="button" onClick={() => setAddOpen(false)}>
                      {t("conversation-topics.add_cancel")}
                    </Button>
                    <Button size="sm" tone="primary" type="submit" busy={adding} disabled={!addTitle.trim() || (addStatus === "resolved" && !addResolution.trim())} testId="topics-add-submit">
                      {t("conversation-topics.add_submit")}
                    </Button>
                  </div>
                </div>
              </form>
            )}

            {board.topics.length === 0 ? (
              <p className="py-2 text-xs text-ink-3">{t("conversation-topics.empty_drawer")}</p>
            ) : (
              <div className="flex flex-col gap-3">
                {grouped.needsAction.length > 0 && (
                  <TopicGroup
                    status="needs_action"
                    heading={labels?.needs_action || t("conversation-topics.status_needs_action")}
                    topics={grouped.needsAction}
                    labels={labels}
                    mutatingId={mutatingId}
                    currentPathname={currentPathname}
                    mid={mid}
                    manager={manager}
                    onJump={handleJump}
                    onOpenTodo={onOpenTodo}
                    onResolve={handleResolveRequest}
                    onReopen={(topic) => void handleStatusChange(topic, "needs_action")}
                    onDelete={(topic) => void handleDelete(topic)}
                  />
                )}
                {grouped.handedOff.length > 0 && (
                  <TopicGroup
                    status="handed_off"
                    heading={labels?.handed_off || t("conversation-topics.status_handed_off")}
                    topics={grouped.handedOff}
                    labels={labels}
                    mutatingId={mutatingId}
                    currentPathname={currentPathname}
                    mid={mid}
                    manager={manager}
                    onJump={handleJump}
                    onOpenTodo={onOpenTodo}
                    onResolve={handleResolveRequest}
                    onReopen={(topic) => void handleStatusChange(topic, "needs_action")}
                    onDelete={(topic) => void handleDelete(topic)}
                  />
                )}
                {grouped.resolved.length > 0 && (
                  <TopicGroup
                    status="resolved"
                    heading={labels?.resolved || t("conversation-topics.status_resolved")}
                    topics={grouped.resolved}
                    labels={labels}
                    mutatingId={mutatingId}
                    currentPathname={currentPathname}
                    mid={mid}
                    manager={manager}
                    onJump={handleJump}
                    onOpenTodo={onOpenTodo}
                    onResolve={handleResolveRequest}
                    onReopen={(topic) => void handleStatusChange(topic, "needs_action")}
                    onDelete={(topic) => void handleDelete(topic)}
                  />
                )}
              </div>
            )}
          </div>
        </div>
      )}

      <ResolveDialog
        open={resolveTarget !== null}
        onClose={closeResolveDialog}
        topicTitle={resolveTarget?.title}
        note={resolveNote}
        onNoteChange={setResolveNote}
        busy={resolveTarget !== null && mutatingId === resolveTarget.id}
        onConfirm={() => void handleResolveNoteConfirm()}
      />
    </section>
  );
}

function TopicsCountSummary({ counts }: { counts: ConversationTopicBoard["counts"] }) {
  const parts: { key: string; node: React.ReactNode; compactHide?: boolean }[] = [];
  if (counts.needs_action > 0) {
    parts.push({
      key: "needs_action",
      node: <span className="font-medium text-status-needs-ink">{t("conversation-topics.count_needs_action", { count: counts.needs_action })}</span>,
    });
  }
  if (counts.handed_off > 0) {
    parts.push({
      key: "handed_off",
      compactHide: counts.needs_action > 0,
      node: <span className="text-ink-2">{t("conversation-topics.count_handed_off", { count: counts.handed_off })}</span>,
    });
  }
  if (counts.resolved > 0) {
    parts.push({
      key: "resolved",
      compactHide: counts.needs_action > 0 && counts.handed_off > 0,
      node: <span className="text-ink-3">{t("conversation-topics.count_resolved", { count: counts.resolved })}</span>,
    });
  }
  if (parts.length === 0) return null;
  return (
    <>
      {parts.map((part, idx) => (
        <span key={part.key} className={cx("inline-flex items-center gap-1.5", part.compactHide && "max-sm:hidden")}>
          {idx > 0 && <span className="text-ink-3" aria-hidden="true">·</span>}
          {part.node}
        </span>
      ))}
    </>
  );
}

interface TopicGroupProps {
  status: ConversationTopicStatus;
  heading: string;
  topics: ConversationTopic[];
  labels?: ConversationTopicLabels;
  mutatingId: string | null;
  currentPathname: string;
  mid: string;
  manager?: string;
  onJump: (e: MouseEvent<HTMLAnchorElement>, topic: ConversationTopic) => void;
  onOpenTodo: (todoId: string) => void;
  onResolve: (topic: ConversationTopic) => void;
  onReopen: (topic: ConversationTopic) => void;
  onDelete: (topic: ConversationTopic) => void;
}

function TopicGroup({
  status,
  heading,
  topics,
  labels,
  mutatingId,
  currentPathname,
  mid,
  manager,
  onJump,
  onOpenTodo,
  onResolve,
  onReopen,
  onDelete,
}: TopicGroupProps) {
  const isNeedsAction = status === "needs_action";
  const isResolved = status === "resolved";
  return (
    <div data-testid={`topics-group-${status}`} className="flex flex-col gap-1.5">
      <div className="flex items-center gap-1.5 text-xs font-semibold">
        {isNeedsAction ? (
          <span className="size-1.5 rounded-full bg-status-needs" aria-hidden="true" />
        ) : isResolved ? (
          <Icon name="check" size={12} stroke={2.2} className="text-green" />
        ) : (
          <Icon name="arrowUpRight" size={12} stroke={2} className="text-accent-ink" />
        )}
        <span className={cx(isNeedsAction ? "text-status-needs-ink" : isResolved ? "text-ink-2" : "text-ink")}>
          {heading}
        </span>
        <span className="text-ink-3 tabular-nums">{topics.length}</span>
      </div>

      <ul className="flex flex-col gap-1.5">
        {topics.map((topic) => (
          <TopicRow
            key={topic.id}
            topic={topic}
            labels={labels}
            busy={mutatingId === topic.id}
            disabled={mutatingId !== null && mutatingId !== topic.id}
            currentPathname={currentPathname}
            mid={mid}
            manager={manager}
            onJump={onJump}
            onOpenTodo={onOpenTodo}
            onResolve={onResolve}
            onReopen={onReopen}
            onDelete={onDelete}
          />
        ))}
      </ul>
    </div>
  );
}

interface TopicRowProps {
  topic: ConversationTopic;
  labels?: ConversationTopicLabels;
  busy: boolean;
  disabled: boolean;
  currentPathname: string;
  mid: string;
  manager?: string;
  onJump: (e: MouseEvent<HTMLAnchorElement>, topic: ConversationTopic) => void;
  onOpenTodo: (todoId: string) => void;
  onResolve: (topic: ConversationTopic) => void;
  onReopen: (topic: ConversationTopic) => void;
  onDelete: (topic: ConversationTopic) => void;
}

function TopicRow({
  topic,
  labels,
  busy,
  disabled,
  currentPathname,
  mid,
  manager,
  onJump,
  onOpenTodo,
  onResolve,
  onReopen,
  onDelete,
}: TopicRowProps) {
  const isNeedsAction = topic.status === "needs_action";
  const isResolved = topic.status === "resolved";
  const pendingDelivery = isPendingDeliveryTopic(topic);
  const todoBadge = todoProjectionBadge(topic.todo);
  const sourceHref = topic.source_state === "available" ? topicSourceHref(topic, currentPathname) : undefined;

  return (
    <li
      data-testid={`topic-row-${topic.id}`}
      data-topic-status={topic.status}
      className={cx(
        "flex items-start gap-2 rounded-control border px-3 py-2",
        isNeedsAction
          ? "border-line border-l-2 border-l-attention bg-inset/70"
          : "border-line bg-surface",
      )}
    >
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className={cx("text-sm", isResolved ? "text-ink-2" : "font-medium text-ink")}>
            {topic.title}
          </span>

          {pendingDelivery && (
            <span
              data-testid={`topic-pending-delivery-${topic.id}`}
              className="inline-flex items-center rounded-full border border-status-needs/30 bg-surface px-2 py-0.5 text-xs whitespace-nowrap text-status-needs-ink"
            >
              {labels?.pending_delivery || t("conversation-topics.pending_delivery")}
            </span>
          )}

          {topic.todo_id && todoBadge && (
            <button
              type="button"
              data-testid={`topic-todo-badge-${topic.id}`}
              aria-label={t("conversation-topics.open_todo", { status: t(todoBadge.key) })}
              onClick={() => onOpenTodo(topic.todo_id!)}
              className={cx(
                "inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs whitespace-nowrap transition-colors hover:bg-hover",
                TODO_TONE_CLASS[todoBadge.tone],
              )}
            >
              <Icon name="todo" size={11} stroke={2} className="shrink-0" />
              <span>{t(todoBadge.key)}</span>
            </button>
          )}

          {topic.status === "handed_off" && topic.target_conversation_id && (
            <button
              type="button"
              data-testid={`topic-target-conv-${topic.id}`}
              onClick={() => navigate(conversationPage(topic.target_conversation_id!, mid, manager))}
              className="inline-flex items-center gap-1 rounded-full border border-line bg-inset px-2 py-0.5 text-xs whitespace-nowrap text-ink-2 transition-colors hover:bg-hover hover:text-ink"
            >
              <Icon name="arrowUpRight" size={11} stroke={2} className="shrink-0" />
              <span>{t("conversation-topics.open_conversation")}</span>
            </button>
          )}
        </div>

        {topic.resolution && (
          <p data-testid={`topic-resolution-${topic.id}`} className="mt-1 text-xs leading-relaxed text-ink-2">
            {topic.resolution}
          </p>
        )}

        <div className="mt-1.5 flex flex-wrap items-center gap-2 text-xs">
          {sourceHref ? (
            <a
              href={sourceHref}
              data-testid={`topic-jump-${topic.id}`}
              onClick={(e) => onJump(e, topic)}
              className="inline-flex items-center gap-1 whitespace-nowrap text-accent-ink hover:underline"
            >
              <Icon name="cornerUpLeft" size={12} stroke={2} className="shrink-0" />
              <span>{t("conversation-topics.jump_source")}</span>
            </a>
          ) : topic.source_state === "missing" ? (
            <span data-testid={`topic-source-missing-${topic.id}`} className="text-ink-3">
              {t("conversation-topics.source_missing")}
            </span>
          ) : null}
        </div>
      </div>

      <div className="flex shrink-0 items-center gap-0.5">
        {busy ? (
          <span className="flex size-7 items-center justify-center text-ink-3">
            <Spinner size={12} />
          </span>
        ) : (
          <>
            {!isResolved ? (
              <TopicActionButton
                icon="check"
                label={t("conversation-topics.action_resolve")}
                testId={`topic-resolve-${topic.id}`}
                disabled={disabled}
                onClick={() => onResolve(topic)}
              />
            ) : (
              <TopicActionButton
                icon="undo"
                label={t("conversation-topics.action_reopen")}
                testId={`topic-reopen-${topic.id}`}
                disabled={disabled}
                onClick={() => onReopen(topic)}
              />
            )}
            {topic.status === "handed_off" && (
              <TopicActionButton
                icon="undo"
                label={t("conversation-topics.action_reopen")}
                testId={`topic-reopen-${topic.id}`}
                disabled={disabled}
                onClick={() => onReopen(topic)}
              />
            )}
            <TopicActionButton
              icon="trash"
              label={t("conversation-topics.action_delete")}
              testId={`topic-delete-${topic.id}`}
              disabled={disabled}
              className="enabled:hover:text-red"
              onClick={() => onDelete(topic)}
            />
          </>
        )}
      </div>
    </li>
  );
}

function TopicActionButton({
  icon,
  label,
  testId,
  disabled,
  className = "",
  onClick,
}: {
  icon: IconName;
  label: string;
  testId: string;
  disabled?: boolean;
  className?: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      data-testid={testId}
      disabled={disabled}
      onClick={onClick}
      className={cx(
        "touch-hit flex size-7 shrink-0 items-center justify-center rounded-control text-ink-3 transition-[background-color,color,transform] duration-150 enabled:hover:bg-hover enabled:hover:text-ink enabled:active:scale-[0.94] disabled:opacity-40",
        className,
      )}
    >
      <Icon name={icon} size={14} />
    </button>
  );
}
