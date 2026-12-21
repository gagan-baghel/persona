// Space page (`/space/<machine>/<space name>`, docs/web/web.md "Space page", iOS SpaceView, Android #89): one space of one machine — its
// running agents (a row opens the chat), the todos it and its agents hang on, and what the space's ⋯ in the sidebar
// offers (mark all seen, rename, link to a todo, pin, mute, then "New agent" / Git / copy the path). Reached from a space's
// name on the machine page and from "Open space page" in a space's menu of the Agents list.
import { useEffect, useMemo, useRef, useState } from "react";
import { flipSpaceMute, flipSpacePin } from "../lib/agent-actions";
import { isSpaceMuted, unreadOf } from "../lib/agent-filter";
import { errorText } from "../lib/api";
import { machineWithHub } from "../lib/mesh";
import { openNewAgent } from "../lib/new-agent";
import { isSpacePinned } from "../lib/pins";
import { href, navigate, onLinkClick, type Route } from "../lib/router";
import { useWorkspaceCatalog } from "../lib/workspace-catalog";
import { boardAgentPreset } from "../lib/workspace-agent-preset";
import { sessionWorkspace } from "../lib/agent-repos";
import { spaceNameOf, spaceTodos, spaceView } from "../lib/space-page";
import { refresh, refreshTodos, useStore } from "../lib/store";
import { usePublicUIPlacements } from "../lib/ui-placements-client";
import { retryAgentList, useFullAgentSessions } from "../lib/sessions";
import { makeSessionLookup, todoStatus, unlinkSpaceFromTodo, type TodoTone } from "../lib/todos";
import { todoLook, waitOf } from "../lib/todo-wait-reason";
import type { Session } from "../lib/types";
import { shortPath } from "../lib/format";
import { Button, cx, EASE, IconButton, Loading, toast } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { NARROW, useMedia } from "../ui/media-query";
import { MarkSeenDialog, SpaceMenu } from "./AgentMenus";
import { Tag } from "./assistant/parts";
import { RenameSpaceDialog } from "./chat/SessionDialogs";
import { LinkTodoDialog, type LinkTargetSpace } from "./LinkTodoDialog";
import { AgentRow } from "./machines/AgentRow";
import { Empty } from "./session/files/parts";
import {
  PROJECTS_SPACE_LINK_TODO,
  PROJECTS_SPACE_MUTE,
  PROJECTS_SPACE_PIN,
  PROJECTS_SPACE_UNLINK_TODO,
  projectSpacesActions,
} from "./spaces/spaces-actions-placements";
import { t } from "../i18n";
import { markAllSeenLabel, stateCount } from "../lib/state-labels";
import { homeSession, spaceGroupLabel } from "../lib/space-name";

const TONE: Record<TodoTone, string> = {
  red: "bg-red-tint text-red",
  green: "bg-green-tint text-green",
  amber: "bg-orange-tint text-orange",
  idle: "bg-field text-ink-2",
  off: "bg-field text-ink-3",
  attention: "bg-field text-status-needs-ink",
};

export function SpacePage({ mid, space: routeName, workspaceId, onToggleSidebar }: { mid: string; space: string; workspaceId?: string; onToggleSidebar: () => void }) {
  const machines = useStore((s) => s.machines);
  const loaded = useStore((s) => s.loaded);
  // The computer's agents, read as its page reads them (MachineDetail): a hub that pages its Agents list pushes no
  // sessions, so the store has none of them. A child session folds into its parent (#5120): never a row of its own.
  const full = useFullAgentSessions();
  const sessions = useMemo(() => full.sessions.filter((s) => s.machine_id === mid), [full.sessions, mid]);
  const pins = useStore((s) => s.pins);
  const mutes = useStore((s) => s.mutes);
  const todos = useStore((s) => s.todos);
  const todosLoaded = useStore((s) => s.todosLoaded);
  const todosSupported = useStore((s) => s.todosSupported);
  const spacesSupported = useStore((s) => s.spacesSupported);
  const m = machines.find((x) => x.id === mid);
  const online = m?.online !== false;
  const machineName = m ? machineWithHub(mid, machines) : mid;

  const catalog = useWorkspaceCatalog(Boolean(workspaceId));
  const known = workspaceId ? catalog.workspaces.find(w => w.machine_id === mid && w.id === workspaceId) : undefined;
  const view = useMemo(() => workspaceId
    ? spaceView(known ? sessions.filter(s => sessionWorkspace(s, catalog.workspaces, catalog.manager) === known) : [], mid)
    : spaceView(sessions, mid, routeName), [sessions, mid, routeName, workspaceId, known, catalog]);
  const space = workspaceId ? (view.first && spaceNameOf(view.first)) || "" : routeName;
  const catalogFailed = workspaceId && (catalog.failedMachines === null || catalog.failedMachines?.includes(mid));
  const cwd = known?.cwd || view.cwd;
  const linked = useMemo(() => spaceTodos(todos, view.live, mid, space), [todos, view.live, mid, space]);
  const lookup = useMemo(() => makeSessionLookup(sessions), [sessions]);
  const sp = useMemo(() => ({ key: `${mid}/${space}`, machineId: mid, name: space, sessions: view.live.length ? view.live : view.recent }), [mid, space, view]);
  const pinned = isSpacePinned(mid, space, pins);
  const muted = isSpaceMuted(sp, mutes);

  // Renamed (here or on another device): the workspace this page showed has a new name, and the page follows it.
  const workspace = useRef<string | undefined>(undefined);
  if (view.first) workspace.current = view.first.workspace_id ?? view.first.space_id;
  const renamedTo = !workspaceId && !view.first && workspace.current ? sessions.find((s) => (s.workspace_id ?? s.space_id) === workspace.current && s.space_id)?.space_name : undefined;
  useEffect(() => {
    if (renamedTo && renamedTo !== space) navigate({ name: "space", mid, space: renamedTo }, true);
  }, [renamedTo, space, mid]);

  const [menu, setMenu] = useState<HTMLElement | null>(null);
  const [renaming, setRenaming] = useState<Session | null>(null);
  const [confirmSeen, setConfirmSeen] = useState<Session[] | null>(null);
  const [linkTarget, setLinkTarget] = useState<LinkTargetSpace | undefined>();
  const [unlinking, setUnlinking] = useState(false);
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const spacesPlacement = useMemo(
    () => projectSpacesActions(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );
  const headerPinned = useMemo(
    () => spacesPlacement.pinned.filter((id) => id === PROJECTS_SPACE_PIN || id === PROJECTS_SPACE_MUTE),
    [spacesPlacement.pinned],
  );
  const linkTodoVis = spacesPlacement.visibility[PROJECTS_SPACE_LINK_TODO];
  const unlinkTodoVis = spacesPlacement.visibility[PROJECTS_SPACE_UNLINK_TODO];

  const machineRoute: Route = { name: "machine", mid };
  const header = (
    <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-3 sm:px-4">
      {/* host-owned sidebar navigation toggle */}
      <IconButton icon="sidebar" label={t("space-page.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
      <a
        href={href(machineRoute)}
        onClick={(e) => onLinkClick(e, machineRoute)}
        className="flex h-7 min-w-0 max-w-[40%] shrink-0 items-center gap-0.5 whitespace-nowrap rounded-[7px] pr-2 pl-1 text-[12.5px] text-ink-3 transition-colors hover:bg-hover hover:text-ink"
        title={t("space-page.back_to_machine", { name: machineName })}
      >
        <Icon name="chevronLeft" size={14} stroke={2.2} className="shrink-0" />
        <span className="truncate">{machineName}</span>
      </a>
      <h1 className="flex min-w-0 flex-1 items-center gap-1.5 text-[14px] font-semibold text-ink">
        <span className="truncate">{sp.sessions.some(homeSession) ? spaceGroupLabel(sp) : known?.title || routeName}</span>
        {pinned && <span title={t("space-page.pinned")} className="shrink-0 text-accent"><Icon name="pin" size={12} stroke={2.2} /><span className="sr-only">{t("space-page.pinned")}</span></span>}
        {muted && <span title={t("space-page.muted")} className="shrink-0 text-ink-3"><Icon name="bellOff" size={12} stroke={2.2} /><span className="sr-only">{t("space-page.muted")}</span></span>}
      </h1>
      {space && view.first && headerPinned.map((id) =>
        id === PROJECTS_SPACE_PIN ? (
          <span key={id} data-ui-placement={id} className="inline-flex">
            {/* projected inline space-pin action */}
            <IconButton
              icon="pin"
              label={pinned ? t("agentmenus.unpin_space") : t("agentmenus.pin_space")}
              active={pinned}
              onClick={() => void flipSpacePin(mid, space)}
            />
          </span>
        ) : (
          <span key={id} data-ui-placement={id} className="inline-flex">
            {/* projected inline space-mute action */}
            <IconButton
              icon={muted ? "bell" : "bellOff"}
              label={muted ? t("agentmenus.unmute_space") : t("agentmenus.mute_space")}
              active={muted}
              onClick={() => void flipSpaceMute(mid, space)}
            />
          </span>
        ),
      )}
      {space && view.first && (
        /* overflow menu trigger for projected space actions */
        <IconButton icon="more" label={t("space-page.actions")} onClick={(e) => setMenu((x) => (x ? null : e.currentTarget))} />
      )}
    </header>
  );

  if ((!view.first && !known) || (workspaceId && !full.loaded)) {
    return (
      <div className="flex h-full flex-col">
        {header}
        {/* not found only once the agents are read: until then (or while they can't be) nobody knows */}
        {!loaded || renamedTo || (workspaceId && catalog.failedMachines === undefined) || (!full.loaded && !full.error) ? (
          <div className="flex flex-1 items-center justify-center"><Loading /></div>
        ) : catalogFailed && !known ? (
          <p role="alert" className="p-4 text-sm text-ink-2">{t("machines-machinedetail.workspaces_failed")}</p>
        ) : !full.loaded ? (
          <div className="flex min-h-0 flex-1 flex-col pb-[10vh]" data-agents="failed">
            <Empty
              icon="alertCircle"
              title={t("space-page.agents_failed_title")}
              detail={t("space-page.agents_failed_detail")}
              action={
                <span className="flex items-center gap-2">
                  {/* retries failed agent list load on space page */}
                  <Button tone="secondary" icon="retry" onClick={retryAgentList}>{t("space-page.retry")}</Button>
                  {/* navigates back to the parent machine page */}
                  <Button tone="quiet" icon="machine" onClick={() => navigate(machineRoute)}>{t("space-page.back_to_machine_button")}</Button>
                </span>
              }
            />
          </div>
        ) : (
          <div className="flex min-h-0 flex-1 flex-col pb-[10vh]">
            <Empty
              icon="layers"
              title={t("space-page.gone_title")}
              detail={t("space-page.gone_detail", { name: routeName, machine: machineName })}
              action={
                /* navigates back to the parent machine page from gone state */
                <Button tone="secondary" icon="machine" onClick={() => navigate(machineRoute)}>{t("space-page.back_to_machine_button")}</Button>
              }
            />
          </div>
        )}
      </div>
    );
  }


  const supportSpaces = Boolean(space) && todosLoaded && todosSupported !== false && spacesSupported !== false;
  const spaceTodo = linked.find((x) => x.via === "space");
  const counts = [
    view.counts.needs && stateCount("needs_you", view.counts.needs),
    view.counts.working && stateCount("working", view.counts.working),
    view.counts.unread && stateCount("unread", view.counts.unread),
  ].filter(Boolean).join(" · ");
  const unread = unreadOf(view.live);

  return (
    <div className="flex h-full flex-col">
      {header}
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex max-w-[880px] flex-col gap-7 px-4 py-6 sm:px-8">
          {/* the space: where it is, how many agents, what they are doing */}
          <section className="flex items-start gap-3 rounded-card bg-surface px-4 py-3.5 shadow-card" style={{ animation: `fade-up 420ms ${EASE} both` }}>
            <span className="flex size-9 shrink-0 items-center justify-center rounded-control bg-accent-tint text-accent-ink">
              <Icon name="layers" size={16} />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex min-w-0 items-center gap-2">
                <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", online ? "bg-green" : "bg-line-strong")} />
                <span className="truncate text-[13px] font-medium text-ink">{machineName}</span>
                <span className="shrink-0 text-[12px] whitespace-nowrap text-ink-3">{t("space-page.summary_agents", { count: view.live.length })}</span>
              </div>
              {cwd && <p className="mt-0.5 truncate font-mono text-[11.5px] text-ink-3" title={cwd}>{shortPath(cwd)}</p>}
              {counts && <p className="mt-1 truncate text-[12px] text-ink-2">{counts}</p>}
              {!online && <p className="mt-1 text-[12px] text-ink-3">{t("space-page.machine_offline")}</p>}
            </div>
          </section>

          {/* the agents */}
          <section>
            <Heading
              title={t("space-page.agents")}
              count={view.live.length}
              right={
                <span className="flex items-center gap-1">
                  {unread.length > 0 && (
                    /* marks unread agents in this space as seen */
                    <Button tone="quiet" icon="check" onClick={() => setConfirmSeen(unread)}>{markAllSeenLabel()}</Button>
                  )}
                  {online && known?.available !== false && known?.online !== false && cwd && (
                    /* starts a new agent inside this machine space */
                    <Button tone="secondary" icon="plus" onClick={() => openNewAgent(known ? boardAgentPreset(known) : { machineId: mid, cwd })}>{t("space-page.new_agent")}</Button>
                  )}
                </span>
              }
            />
            {view.live.length === 0 ? (
              <p className="rounded-card bg-surface px-4 py-3 text-[12.5px] text-ink-3 shadow-card">{online ? t("space-page.no_agents") : t("space-page.machine_offline")}</p>
            ) : (
              <div className="divide-y divide-line overflow-hidden rounded-card bg-surface shadow-card" style={{ animation: `fade-up 420ms ${EASE} 50ms both` }}>
                {view.live.map((s) => <AgentRow key={s.session_id} s={s} />)}
              </div>
            )}
          </section>

          {/* the todos it hangs on (docs/assistant/todos.md): the space's own, then its agents' */}
          {todosSupported !== false && (space || linked.length > 0) ? (
            <section>
              <Heading
                title={t("space-page.todos")}
                count={linked.length || undefined}
                right={supportSpaces ? (
                  <span className="flex items-center gap-1">
                    {linkTodoVis === "pinned" && (
                      <span data-ui-placement={PROJECTS_SPACE_LINK_TODO} className="inline-flex">
                        {/* projected space-link-todo action */}
                        <Button tone="quiet" icon="todo" onClick={() => setLinkTarget({ machineId: mid, space })}>{spaceTodo ? t("space-page.relink_todo") : t("space-page.link_todo")}</Button>
                      </span>
                    )}
                    {unlinkTodoVis === "pinned" && spaceTodo && (
                      <span data-ui-placement={PROJECTS_SPACE_UNLINK_TODO} className="inline-flex">
                        {/* projected inline space-unlink-todo action */}
                        <Button
                          tone="quiet"
                          icon="x"
                          busy={unlinking}
                          onClick={() => {
                            if (unlinking) return;
                            setUnlinking(true);
                            void unlinkSpaceFromTodo(spaceTodo.id, mid, space)
                              .then(async () => {
                                await refreshTodos();
                                await refresh();
                                toast(t("agentmenus.removed_from_todo"), "ok");
                              })
                              .catch((e) => toast(t("agentmenus.remove_failed", { error: errorText(e) }), "error"))
                              .finally(() => setUnlinking(false));
                          }}
                        >
                          {t("agentmenus.remove_from_todo")}
                        </Button>
                      </span>
                    )}
                  </span>
                ) : undefined}
              />
              {linked.length === 0 ? (
                <p className="rounded-card bg-surface px-4 py-3 text-[12.5px] text-ink-3 shadow-card">{spacesSupported === false ? t("space-page.todos_unsupported") : t("space-page.no_todo")}</p>
              ) : (
                <div className="divide-y divide-line overflow-hidden rounded-card bg-surface shadow-card">
                  {linked.map((x) => {
                    const to: Route = { name: "todos", id: x.id };
                    const status = x.todo ? todoStatus(x.todo, lookup) : undefined;
                    // a waiting one's word says what it waits on, attention only on the owner (#11090)
                    const look = x.todo && status ? todoLook(x.todo, status, waitOf(x.todo, status, lookup), status) : undefined;
                    return (
                      <a key={x.id} href={href(to)} onClick={(e) => onLinkClick(e, to)} className="group flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-hover">
                        <Icon name="todo" size={14} className="shrink-0 text-ink-3" />
                        <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-ink">{x.title}</span>
                        <span className="shrink-0 text-[11.5px] whitespace-nowrap text-ink-3">{x.via === "space" ? t("space-page.todo_via_space") : t("space-page.todo_via_agent")}</span>
                        {x.todo?.kind === "concern" && <Tag><span data-testid="todo-concern">{t("todos.concern")}</span></Tag>}
                        {look && (
                          <span className={cx("inline-flex h-5 shrink-0 items-center whitespace-nowrap rounded-full px-1.5 text-[11px] font-medium", TONE[look.tone])}>{look.label}</span>
                        )}
                        <Icon name="chevronRight" size={13} stroke={2.2} className="shrink-0 text-ink-3 transition-transform duration-150 group-hover:translate-x-0.5" />
                      </a>
                    );
                  })}
                </div>
              )}
            </section>
          ) : null}

          {/* agents of this space that are no longer running */}
          {view.recent.length > 0 && (
            <section>
              <Heading title={t("space-page.recent")} count={view.recent.length} />
              <div className="divide-y divide-line overflow-hidden rounded-card bg-surface shadow-card">
                {view.recent.map((s) => <AgentRow key={s.session_id} s={s} />)}
              </div>
            </section>
          )}
        </div>
      </div>

      {menu && (
        <SpaceMenu
          sp={sp}
          anchor={menu}
          openPage={false}
          onClose={() => setMenu(null)}
          onRename={setRenaming}
          onMarkSeen={setConfirmSeen}
          onLinkTodo={() => setLinkTarget({ machineId: mid, space })}
        />
      )}
      {renaming && <RenameSpaceDialog open session={renaming} onClose={() => setRenaming(null)} />}
      <MarkSeenDialog list={confirmSeen} onClose={() => setConfirmSeen(null)} />
      <LinkTodoDialog open={Boolean(linkTarget)} space={linkTarget} onClose={() => setLinkTarget(undefined)} />
    </div>
  );
}

function Heading({ title, count, right }: { title: string; count?: number; right?: React.ReactNode }) {
  return (
    <div className="mb-2.5 flex min-h-7 items-center gap-2 px-1">
      <h2 className="text-[13px] font-medium whitespace-nowrap text-ink">{title}</h2>
      {count !== undefined && <span className="text-[12px] text-ink-3 tabular-nums">{count}</span>}
      <span className="flex-1" />
      {right}
    </div>
  );
}
