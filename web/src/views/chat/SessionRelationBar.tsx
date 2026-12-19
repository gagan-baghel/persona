import { useMemo, useState } from "react";
import { t } from "../../i18n";
import { conversationPage, spacePage } from "../../lib/conversation-page";
import { machineWithHub } from "../../lib/mesh";
import { href, navigate, onLinkClick, type Route } from "../../lib/router";
import { resolveSessionRelations, sessionRelationParent, type RelatedSession, type SessionRelationLink } from "../../lib/session-relations";
import { useTaskChatFallback } from "../../lib/task-chat-origins";
import { useStore } from "../../lib/store";
import type { AssistantInfo, Session } from "../../lib/types";
import { useChildSessions } from "../../lib/use-child-sessions";
import { cx, Menu, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { StatusMark } from "../../ui/StatusMark";

function relationRoute(row: SessionRelationLink): Route {
  if (row.assistant && row.space) return spacePage(row.space, row.sid);
  if (row.assistant) return conversationPage(row.sid, row.mid, row.manager, undefined, true);
  return { name: "session", sid: row.sid, mid: row.mid };
}

function StepLink({ row, previous }: { row?: RelatedSession; previous?: boolean }) {
  const label = t(previous ? "session-relations.previous" : "session-relations.next");
  const icon = <Icon name={previous ? "chevronLeft" : "chevronRight"} size={14} />;
  const style = "flex h-7 w-7 shrink-0 items-center justify-center rounded-control";
  if (!row) return <button type="button" disabled aria-label={label} className={cx(style, "text-ink-3 opacity-50")}>{icon}</button>;
  const to = relationRoute(row);
  return <a href={href(to)} onClick={(e) => onLinkClick(e, to)} aria-label={label} title={row.label}
    className={cx(style, "text-ink-2 hover:bg-hover hover:text-ink")}>{icon}</a>;
}

export interface SessionRelationBarProps {
  session: Session;
  assistant: AssistantInfo | null;
}

const NO_CONVERSATIONS: Session[] = [];

export function SessionRelationBar({ session, assistant }: SessionRelationBarProps) {
  const cached = useStore((s) => Object.values(s.sessions).flat());
  const summaries = useStore((s) => s.sessionSummaries);
  const todos = useStore((s) => s.todos);
  const machines = useStore((s) => s.machines);
  const conversations = assistant?.conversations ?? NO_CONVERSATIONS;
  const parent = sessionRelationParent(session);
  const readSiblings = Boolean(parent && !session.todo);
  const { rows: children } = useChildSessions(parent?.mid ?? "", parent?.sid ?? "", readSiblings, readSiblings);
  const machineNames = useMemo(() => new Map(machines.map((m) => [m.id, machineWithHub(m.id, machines)])), [machines]);
  const taskChats = useTaskChatFallback(conversations, assistant?.main, assistant?.background_supervisor);
  const relations = useMemo(() => resolveSessionRelations({
    session,
    sessions: [...cached, ...summaries, ...children],
    conversations,
    todos,
    main: assistant?.main ? { sid: assistant.main, mid: assistant.main_machine_id || assistant.machine_id, manager: assistant.manager } : undefined,
    background: assistant?.background_supervisor,
    taskChats,
    machineNames,
  }), [session, cached, summaries, children, conversations, assistant, todos, taskChats, machineNames]);
  const { root, parent: direct, todo, currentKey, siblingsTotal, recentAndActive, older, prevSibling, nextSibling, derivedTodos, derivedTotal, derivedActiveCount, derivedRecentAndActive, derivedOlder } = relations;
  const menu = useMenu();
  const derivedMenu = useMenu();
  const [olderOpen, setOlderOpen] = useState(false);
  const [derivedOlderOpen, setDerivedOlderOpen] = useState(false);
  const crumbs: { label: string; to: Route; kind: "main" | "chat" | "todo" }[] = [];
  if (root) crumbs.push({ label: root.label, to: relationRoute(root), kind: "main" });
  if (direct) crumbs.push({ label: direct.label, to: relationRoute(direct), kind: "chat" });
  if (todo) crumbs.push({ label: todo.title || t("session-relations.todo"), to: { name: "todos", id: todo.id, manager: todo.manager }, kind: "todo" });
  const hasDerived = derivedTotal > 0 || derivedTodos.length > 0;
  if (!crumbs.length && siblingsTotal <= 1 && !hasDerived) return null;

  const sessionMenuItem = (row: RelatedSession, allowCheck = true): MenuItem => {
    const current = allowCheck && row.key === currentKey;
    const machine = row.machineName || t("session-relations.unknown_machine");
    return {
      key: row.key,
      label: row.label,
      state: row.state,
      ...(allowCheck ? { checked: current, radio: true, current } : {}),
      lead: <span title={machine} className={cx("max-w-20 shrink-0 truncate rounded px-1 text-submeta", current ? "bg-ai-tint font-semibold text-ai" : "bg-field text-ink-2")}>{machine}</span>,
      onSelect: () => { if (!current) navigate(relationRoute(row)); },
    };
  };
  const items: MenuItem[] = menu.anchor ? recentAndActive.map((row) => sessionMenuItem(row, true)) : [];
  if (menu.anchor && older.length) {
    items.push({
      key: "older",
      label: t("session-relations.older", { count: older.length }),
      icon: olderOpen ? "chevron" : "chevronRight",
      expanded: olderOpen,
      divider: true,
      keepOpen: true,
      onSelect: () => setOlderOpen((open) => !open),
    });
    if (olderOpen) items.push(...older.map((row) => sessionMenuItem(row, true)));
  }

  const derivedItems: MenuItem[] = derivedMenu.anchor ? derivedRecentAndActive.map((row) => sessionMenuItem(row, false)) : [];
  if (derivedMenu.anchor && derivedOlder.length) {
    derivedItems.push({
      key: "derived-older",
      label: t("session-relations.older", { count: derivedOlder.length }),
      icon: derivedOlderOpen ? "chevron" : "chevronRight",
      expanded: derivedOlderOpen,
      divider: true,
      keepOpen: true,
      onSelect: () => setDerivedOlderOpen((open) => !open),
    });
    if (derivedOlderOpen) derivedItems.push(...derivedOlder.map((row) => sessionMenuItem(row, false)));
  }
  if (derivedMenu.anchor && derivedTodos.length) {
    derivedItems.push({ key: "derived-todos-heading", label: t("session-relations.derived_todos"), heading: true, divider: true, onSelect: () => {} });
    for (const td of derivedTodos) {
      derivedItems.push({
        key: `todo:${td.id}`,
        label: td.title,
        icon: "todo",
        state: td.state,
        onSelect: () => navigate({ name: "todos", id: td.id, manager: td.manager }),
      });
    }
  }
  const derivedWorking = derivedRecentAndActive.some((row) => row.state === "working") || derivedTodos.some((td) => td.state === "working");
  const derivedNeeds = derivedRecentAndActive.some((row) => row.state === "needs_you") || derivedTodos.some((td) => td.state === "needs_you");

  return (
    <nav aria-label={t("session-relations.navigation")} className="flex h-8 min-h-8 shrink-0 items-center justify-between gap-1 border-b border-line bg-page px-2 text-submeta">
      <ol className="flex min-w-0 flex-1 items-center gap-0.5">
        {crumbs.map(({ label, to, kind }, i) => (
          <li key={href(to)} className="flex min-w-0 items-center gap-0.5">
            {i > 0 && <Icon name="chevronRight" size={11} className="shrink-0 text-ink-3" />}
            <a href={href(to)} onClick={(e) => onLinkClick(e, to)} title={label}
              className="flex h-7 min-w-0 items-center gap-1 rounded-control bg-field px-1.5 text-ink-2 hover:bg-hover hover:text-ink">
              {kind === "main" && <Icon name="arrowLeft" size={12} className="shrink-0" />}
              {kind === "chat" && <Icon name="chat" size={11} className="shrink-0 text-ink-3" />}
              {kind === "todo" && <Icon name="todo" size={11} className="shrink-0 text-ink-3" />}
              <span className="min-w-0 truncate">{label}</span>
            </a>
          </li>
        ))}
      </ol>
      <div className="flex shrink-0 items-center gap-1">
        {hasDerived && (
          <button type="button" data-derived-trigger aria-haspopup="menu" aria-expanded={Boolean(derivedMenu.anchor)} onClick={(e) => { setDerivedOlderOpen(false); derivedMenu.open(e); }}
            className="flex h-7 items-center gap-1 whitespace-nowrap rounded-full bg-field px-2 font-medium text-ink-2 hover:bg-hover hover:text-ink">
            {(derivedNeeds || derivedWorking) && <StatusMark state={derivedNeeds ? "needs_you" : "working"} size="sm" />}
            {derivedActiveCount > 0
              ? t("session-relations.derived_active", { count: derivedTotal || derivedTodos.length, active: derivedActiveCount })
              : t("session-relations.derived", { count: derivedTotal || derivedTodos.length })}
            <Icon name="chevron" size={11} />
          </button>
        )}
        {siblingsTotal > 1 && <div className="flex shrink-0 items-center gap-0.5">
          <StepLink row={prevSibling} previous />
          <button type="button" aria-haspopup="menu" aria-expanded={Boolean(menu.anchor)} onClick={(e) => { setOlderOpen(false); menu.open(e); }}
            className="flex h-7 items-center gap-1 whitespace-nowrap rounded-full bg-field px-2 font-medium text-ink-2 hover:bg-hover hover:text-ink">
            {t("session-relations.batch", { count: recentAndActive.length })}
            <Icon name="chevron" size={11} />
          </button>
          <StepLink row={nextSibling} />
        </div>}
      </div>
      {menu.anchor && siblingsTotal > 1 && <Menu anchor={menu.anchor} items={items} onClose={menu.close} align="right" width={340} />}
      {derivedMenu.anchor && hasDerived && <Menu anchor={derivedMenu.anchor} items={derivedItems} onClose={derivedMenu.close} align="right" width={360} />}
    </nav>
  );
}
