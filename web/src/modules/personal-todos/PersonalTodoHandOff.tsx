// Inbox-style compact Hand-off bar anchored at the bottom of the Personal To-do detail drawer,
// plus floating Hand-off toasts with 5-second Undo and View actions.
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type RefObject } from "react";
import { t } from "../../i18n";
import {
  agentChoices,
  conversationChoices,
  conversationChoicesInMenu,
  sessionTargetPath,
  storedHandOffTarget,
  type AgentChoice,
  type ConversationChoice,
  type HandOffJob,
  type HandOffPreset,
  type HandOffTarget,
} from "../../lib/inbox-handoff";
import { browserStartKeys } from "../../lib/new-agent";
import { cx, EASE, Menu, Spinner, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import {
  getPersonalTodoHandoffOffers,
  type PersonalTodo,
  type PersonalTodoHandoffOffers,
} from "./api";
import {
  handOffPersonalTodoToNewAgent,
  ownPersonalTodoAgents,
  personalTodoHandOffs,
  personalTodoPresets,
  personalTodoTargetName,
  queuePersonalTodoHandOff,
  setPersonalTodoTypedAsk,
  usePersonalTodoTypedAsk,
  type PersonalTodoHandOffPayload,
} from "./handoff";

const PRESET_ICONS: Record<string, IconName> = {
  handle: "agent",
  background: "search",
  summarize: "list",
};

export function PersonalTodoHandOffBar({
  item,
  manager,
  fieldRef,
  onItemUpdated,
}: {
  item: PersonalTodo;
  manager: string;
  fieldRef?: RefObject<HTMLTextAreaElement | null>;
  onItemUpdated: (item: PersonalTodo) => void;
}) {
  const internalFieldRef = useRef<HTMLTextAreaElement>(null);
  const field = fieldRef ?? internalFieldRef;
  const [offers, setOffers] = useState<PersonalTodoHandoffOffers | null>(null);
  const [target, setTarget] = useState<HandOffTarget>({ kind: "main" });
  const text = usePersonalTodoTypedAsk(item.id);
  const pending = useSyncExternalStore(
    personalTodoHandOffs.subscribe,
    () => personalTodoHandOffs.pending(item.id)?.phase,
    () => personalTodoHandOffs.pending(item.id)?.phase,
  );
  const blocked = pending === "sending";
  const menu = useMenu();
  const keys = useMemo(() => browserStartKeys(), []);

  // Load hand-off offers for the currently opened item; reset target to Main chat when switching managers.
  useEffect(() => {
    setTarget({ kind: "main" });
  }, [manager]);

  useEffect(() => {
    if (item.schedule_only) {
      setOffers(null);
      return;
    }
    const controller = new AbortController();
    setOffers(null);
    void getPersonalTodoHandoffOffers(item.id, false, controller.signal, manager)
      .then((res) => {
        if (!controller.signal.aborted) setOffers(res);
      })
      .catch(() => {
        // Fallback presets & local agents remain usable even if offers fail to load.
      });
    return () => {
      controller.abort();
    };
  }, [item.id, item.schedule_only, manager]);

  // Grow the field with typed content up to a few lines.
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 108)}px`;
  }, [text, field]);

  const presets = useMemo(() => personalTodoPresets(offers), [offers]);
  const destination = personalTodoTargetName(target);

  if (item.schedule_only) return null;

  const send = (ask: { preset: HandOffPreset } | { text: string }) => {
    if (blocked) return;
    queuePersonalTodoHandOff({ item, manager, onItemUpdated }, target, ask);
  };

  const sendTyped = () => {
    const words = text.trim();
    if (!words || blocked) return;
    setPersonalTodoTypedAsk(item.id, "");
    send({ text: words });
  };

  const launchNewAgent = () => {
    const ask = text.trim() || presets[0]?.ask || "";
    handOffPersonalTodoToNewAgent(
      item,
      ask,
      (agentTarget) => {
        setPersonalTodoTypedAsk(item.id, "");
        setTarget(agentTarget);
      },
      onItemUpdated,
      manager,
    );
  };

  const menuItems = (): MenuItem[] => {
    const { first, more } = agentChoices(offers, ownPersonalTodoAgents());
    const conversations = conversationChoices(offers ?? undefined);
    const named = conversationChoicesInMenu(conversations, target);
    const shownPaths = new Set(named.map(sessionTargetPath));
    const remaining = conversations.filter((c) => !shownPaths.has(sessionTargetPath(c)));
    const hasMoreConversations = (offers?.more_conversations ?? 0) > 0;

    const isSelected = (to: HandOffTarget) => storedHandOffTarget(target) === storedHandOffTarget(to);
    const row = (to: HandOffTarget, key: string, label: string, icon: IconName, detail?: string): MenuItem => ({
      key,
      label,
      detail,
      icon,
      radio: true,
      checked: isSelected(to),
      onSelect: () => setTarget(to),
    });
    const agentRow = (a: AgentChoice) =>
      row(
        { kind: "agent", ...a },
        `agent:${sessionTargetPath(a)}`,
        a.title || t("personal-todos.handoff_target_agent"),
        "agent",
        a.machine,
      );
    const conversationRow = (c: ConversationChoice) => {
      const to: HandOffTarget = { ...c, kind: "conversation" };
      return row(to, storedHandOffTarget(to), personalTodoTargetName(to), "chat");
    };

    const loadMoreConversations = async (): Promise<MenuItem[]> => {
      const full = await getPersonalTodoHandoffOffers(item.id, true, undefined, manager);
      const all = conversationChoices(full);
      const rest = all.filter((c) => !shownPaths.has(sessionTargetPath(c)));
      return rest.length
        ? rest.map(conversationRow)
        : [{ key: "empty", label: t("personal-todos.handoff_no_more_conversations"), note: true, onSelect: () => {} }];
    };

    return [
      row({ kind: "main" }, "main", t("personal-todos.handoff_target_main"), "spark"),
      row({ kind: "new" }, "new", t("personal-todos.handoff_target_new"), "compose"),
      ...named.map(conversationRow),
      ...(remaining.length > 0 || hasMoreConversations
        ? [
            {
              key: "more-conversations",
              label: t("personal-todos.handoff_more_conversations"),
              icon: "more" as const,
              children: hasMoreConversations ? loadMoreConversations : remaining.map(conversationRow),
              onSelect: () => {},
            },
          ]
        : []),
      {
        key: "new-agent",
        label: t("personal-todos.handoff_target_new_agent"),
        icon: "plus",
        divider: true,
        onSelect: launchNewAgent,
      },
      ...first.map(agentRow),
      ...(more.length > 0
        ? [
            {
              key: "more-agents",
              label: t("personal-todos.handoff_more_agents"),
              icon: "more" as const,
              children: more.map(agentRow),
              onSelect: () => {},
            },
          ]
        : []),
    ];
  };

  return (
    <div
      data-testid="personal-todo-handoff-bar"
      className="shrink-0 border-t border-line bg-surface px-4 pt-3 pb-3.5"
    >
      <div className="flex flex-col gap-2">
        <div
          data-handoff-composer
          className="personal-todo-handoff-composer min-w-0 rounded-control border border-line transition-colors"
        >
          <div className="flex items-center p-1">
            <button
              type="button"
              onClick={menu.open}
              aria-haspopup="menu"
              aria-expanded={Boolean(menu.anchor)}
              data-testid="personal-todo-handoff-target"
              aria-label={t("personal-todos.handoff_target_label", { target: destination })}
              className="inline-flex min-h-8 min-w-11 max-w-full items-center gap-1.5 rounded-control px-2 text-meta font-medium whitespace-nowrap text-ink transition-colors duration-150 hover:bg-hover pointer-coarse:min-h-11"
            >
              <Icon
                name={
                  target.kind === "main"
                    ? "spark"
                    : target.kind === "new"
                      ? "compose"
                      : target.kind === "conversation"
                        ? "chat"
                        : "agent"
                }
                size={13}
                className={cx("shrink-0", target.kind === "main" ? "text-ai" : "text-ink-2")}
              />
              <span className="min-w-0 truncate">
                {t("personal-todos.handoff_hand_to", { target: destination })}
              </span>
              <Icon name="chevron" size={11} className="shrink-0 text-ink-2" />
            </button>
          </div>
          <div className="flex min-w-0 items-end border-t border-line">
            <textarea
              ref={field}
              rows={1}
              value={text}
              data-testid="personal-todo-handoff-field"
              onChange={(e) => setPersonalTodoTypedAsk(item.id, e.target.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  sendTyped();
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  e.currentTarget.blur();
                }
              }}
              placeholder={t("personal-todos.handoff_field_placeholder")}
              aria-label={t("personal-todos.handoff_field_label")}
              className="personal-todo-handoff-field block min-h-10 min-w-0 flex-1 resize-none bg-transparent px-3 py-2.5 text-meta leading-5 text-ink outline-none placeholder:text-ink-3"
            />
            {text.trim() ? (
              <button
                type="button"
                onClick={sendTyped}
                disabled={blocked}
                data-testid="personal-todo-handoff-send"
                aria-label={t("personal-todos.handoff_send")}
                title={
                  keys
                    ? t("personal-todos.handoff_with_key", { label: t("personal-todos.handoff_send"), key: keys })
                    : t("personal-todos.handoff_send")
                }
                className="flex size-10 shrink-0 items-center justify-center transition-[filter] duration-150 enabled:hover:brightness-105 disabled:opacity-45"
              >
                <span className="flex size-7 items-center justify-center rounded-full bg-accent-ink text-surface">
                  <Icon name="arrowUp" size={14} stroke={2.4} />
                </span>
              </button>
            ) : keys ? (
              <span
                aria-hidden
                className="mr-2 shrink-0 self-center rounded-control bg-field px-1.5 text-submeta leading-5 text-ink-3 pointer-coarse:hidden"
              >
                {keys}
              </span>
            ) : null}
          </div>
        </div>

        {presets.length > 0 && (
          <div
            role="group"
            aria-label={t("personal-todos.handoff_quick_actions")}
            className="flex min-w-0 max-w-full flex-wrap gap-1.5"
          >
            {presets.map((p) => (
              <button
                key={p.id}
                type="button"
                disabled={blocked}
                data-testid={`personal-todo-handoff-chip-${p.id}`}
                onClick={() => send({ preset: p })}
                title={p.ask}
                className="inline-flex min-h-8 min-w-11 max-w-full items-center gap-1.5 rounded-full bg-inset px-3 text-tree-row font-medium whitespace-nowrap text-ink shadow-hairline transition-colors duration-150 enabled:hover:bg-hover disabled:opacity-45 pointer-coarse:min-h-11"
              >
                <Icon name={PRESET_ICONS[p.id] ?? "spark"} size={12} stroke={2.1} className="shrink-0 text-ai" />
                <span className="min-w-0 truncate">{p.title}</span>
              </button>
            ))}
          </div>
        )}
      </div>

      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} side="top" width={264} items={menuItems()} />}
    </div>
  );
}

function handoffToastText(job: HandOffJob<PersonalTodoHandOffPayload>): string {
  const to = personalTodoTargetName(job.target);
  const what = job.label.length > 40 ? `${job.label.slice(0, 40)}…` : job.label;
  switch (job.phase) {
    case "queued":
      return t("personal-todos.handoff_toast_queued", { target: to, what });
    case "sending":
      return t("personal-todos.handoff_toast_sending", { target: to });
    case "sent":
      return t("personal-todos.handoff_toast_sent", { target: to });
    default:
      return t("personal-todos.handoff_toast_failed", {
        target: to,
        error: job.error || t("personal-todos.handoff_not_sent"),
      });
  }
}

function ToastActionButton({
  children,
  onClick,
  testId,
}: {
  children: React.ReactNode;
  onClick: () => void;
  testId?: string;
}) {
  return (
    <button
      type="button"
      data-testid={testId}
      onClick={onClick}
      className="touch-hit ml-1 shrink-0 font-semibold whitespace-nowrap text-accent hover:underline"
    >
      {children}
    </button>
  );
}

export function PersonalTodoHandOffToasts({ className }: { className?: string }) {
  const jobs = useSyncExternalStore(
    personalTodoHandOffs.subscribe,
    personalTodoHandOffs.snapshot,
    personalTodoHandOffs.snapshot,
  );
  if (jobs.length === 0) return null;
  return (
    <div
      aria-live="polite"
      className={cx("personal-todo-handoff-toasts pointer-events-none fixed inset-x-0 bottom-5 flex flex-col items-center gap-2 px-4", className)}
    >
      {jobs.map((job) => (
        <div
          key={job.id}
          data-testid="personal-todo-handoff-toast"
          data-handoff-phase={job.phase}
          onPointerEnter={(e) => e.pointerType === "mouse" && personalTodoHandOffs.hold(job.id, true)}
          onPointerLeave={(e) => e.pointerType === "mouse" && personalTodoHandOffs.hold(job.id, false)}
          onFocus={() => personalTodoHandOffs.hold(job.id, true)}
          onBlur={(e) =>
            !e.currentTarget.contains(e.relatedTarget as Node | null) && personalTodoHandOffs.hold(job.id, false)
          }
          className="pointer-events-auto flex max-w-[min(100%,var(--container-md))] items-center gap-2 rounded-control border border-tooltip-border bg-tooltip-bg px-3 py-2 text-tree-row text-tooltip-fg shadow-overlay [&>.busy-motion]:border-tooltip-fg/30 [&>.busy-motion]:border-t-tooltip-fg"
          style={{ animation: `slide-up 220ms ${EASE} both` }}
        >
          {job.phase === "sending" && <Spinner />}
          {job.phase === "failed" && <Icon name="warning" size={13} stroke={2.2} className="shrink-0 text-red" />}
          {job.phase === "sent" && <Icon name="check" size={13} stroke={2.6} className="shrink-0 text-green" />}
          <span className="min-w-0 wrap-anywhere">{handoffToastText(job)}</span>
          {job.phase === "queued" && (
            <ToastActionButton testId="personal-todo-handoff-undo" onClick={() => personalTodoHandOffs.undo(job.id)}>
              {t("personal-todos.undo")}
            </ToastActionButton>
          )}
          {(job.phase === "queued" || job.phase === "sent") && (
            <ToastActionButton testId="personal-todo-handoff-view" onClick={() => personalTodoHandOffs.view(job.id)}>
              {t("personal-todos.handoff_view")}
            </ToastActionButton>
          )}
          {job.phase === "failed" && (
            <ToastActionButton testId="personal-todo-handoff-retry" onClick={() => personalTodoHandOffs.retry(job.id)}>
              {t("personal-todos.retry")}
            </ToastActionButton>
          )}
          {(job.phase === "sent" || job.phase === "failed") && (
            <button
              type="button"
              aria-label={t("ui-atoms.close")}
              title={t("ui-atoms.close")}
              onClick={() => personalTodoHandOffs.dismiss(job.id)}
              className="touch-hit -mr-1.5 ml-0.5 flex size-5 shrink-0 items-center justify-center rounded-chip text-tooltip-muted transition-colors duration-150 hover:bg-tooltip-border hover:text-tooltip-fg"
            >
              <Icon name="x" size={12} stroke={2.2} />
            </button>
          )}
        </div>
      ))}
    </div>
  );
}
