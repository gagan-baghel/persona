// The Tasks page's row hover card (#30043, docs/web/web.md "Tasks page panes"): resting a fine pointer on a task row in
// either view (the Workspace tree, the List) for half a second shows the task's primary Agent: its state, the last
// it said and computer · Agent · time, as the sidebar's session card does (views/SidebarRowHoverCard.tsx). A task no
// Agent ever worked on shows none, a touch shows none, and the row itself gains nothing. The card reads what the page
// already has (the task's cached detail, its to-do row, the session list's preview); only a task neither has is read
// once, its detail alone. Nothing here opens the session, so a hover never counts as having seen it.
import { useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { getCachedTaskDetail, readTaskDetail, readTaskTimeline, setCachedTaskDetail, setCachedTaskTimeline } from "../../features/tasks";
import { t } from "../../i18n";
import { credentialOwner, onCredentialChange } from "../../lib/api";
import { dataSaverEnabled } from "../../lib/lazy-page";
import { sessionHarnessLabel } from "../../lib/agent-chatlist-filter";
import { sessionPreview } from "../../lib/format";
import { executionMachineId, machineWithHub } from "../../lib/mesh";
import { plainMarkdown } from "../../lib/plain-markdown";
import { relativeTime } from "../../lib/relative-time";
import { subscribeRoute } from "../../lib/router";
import { stateName } from "../../lib/state-labels";
import { useStore } from "../../lib/store";
import { useTodoLookup } from "../../lib/todo-owner-needs";
import type { TodoAgent } from "../../lib/todos";
import type { StatusMarkState } from "../../lib/types";
import { isContextKey } from "../../ui/menu-model";
import { NAV_RAIL_METRICS } from "../../ui/nav-rail-metrics";
import { StatusMark } from "../../ui/StatusMark";
import { latestHistoryAgent, primaryActiveAgent, splitLinkedAgents } from "./task-linked-agents";

/** How long the pointer rests on a row before its card shows. */
export const TASK_ROW_HOVER_DWELL_MS = 500;
const TASK_PREFETCH_FRESH_MS = 5_000;

/** Warms detail and timeline on pointer-down so TaskDetailView can reuse the in-flight deduped reads on click. */
export function prefetchTaskDetail(target: { id: string; manager?: string }): void {
  if (!target.id || dataSaverEnabled()) return;
  const cached = getCachedTaskDetail(target.manager, target.id);
  if (cached?.timeline && Date.now() - cached.fetchedAt < TASK_PREFETCH_FRESH_MS) return;
  const owner = credentialOwner();
  let detailDone = false;
  let earlyTimeline: Awaited<ReturnType<typeof readTaskTimeline>> | undefined;
  void readTaskDetail(target.id, { manager: target.manager, dedupe: true, owner })
    .then((detail) => {
      if (credentialOwner() !== owner) return;
      detailDone = true;
      setCachedTaskDetail(detail.task.manager || target.manager, target.id, detail, earlyTimeline);
    })
    .catch(() => {});
  void readTaskTimeline(target.id, { manager: target.manager, dedupe: true, owner })
    .then((timeline) => {
      if (credentialOwner() !== owner) return;
      earlyTimeline = timeline;
      if (detailDone) setCachedTaskTimeline(target.manager, target.id, timeline);
    })
    .catch(() => {});
}

export interface TaskRowHoverTarget {
  id: string;
  manager?: string;
  title: string;
}

type Hover = { row: HTMLElement; target: TaskRowHoverTarget };
type Linked = { agents: TodoAgent[]; done_at?: string | null };

const listeners = new Set<() => void>();
let open: Hover | null = null;
let anchor: HTMLElement | null = null;
let stop: (() => void) | undefined;
// short-lived negative cache for tasks with no Agents yet, cleared on credential change or host unmount
const emptyReadAt = new Map<string, number>();
const EMPTY_CACHE_MS = 10_000;

let credentialOwnerSeen: string | undefined;
onCredentialChange((owner) => {
  if (credentialOwnerSeen !== undefined && credentialOwnerSeen !== owner) {
    emptyReadAt.clear();
    dismissTaskRowHover();
  }
  credentialOwnerSeen = owner;
});

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
const snapshot = () => open;

export function dismissTaskRowHover() {
  stop?.();
  stop = undefined;
  anchor = null;
  if (!open) return;
  open = null;
  listeners.forEach((listener) => listener());
}

/** The row's pointer handlers: spread them on a task row of either Tasks view. */
export function taskRowHover(target: TaskRowHoverTarget) {
  return {
    onPointerEnter(e: React.PointerEvent<HTMLElement>) {
      const row = e.currentTarget;
      if (e.pointerType === "touch" || e.buttons) return;
      // only a pointer that hovers and points precisely: never a touch screen
      const media = window.matchMedia?.("(hover: hover) and (pointer: fine)");
      if (!media?.matches) return;
      dismissTaskRowHover();
      anchor = row;
      const controller = new AbortController();
      const { signal } = controller;
      const capture = { capture: true, signal };
      for (const event of ["pointerdown", "click", "contextmenu"]) window.addEventListener(event, dismissTaskRowHover, capture);
      window.addEventListener("scroll", dismissTaskRowHover, capture);
      window.addEventListener("resize", dismissTaskRowHover, { signal });
      window.addEventListener("keydown", (event) => {
        if (event.key === "Escape" || isContextKey(event)) dismissTaskRowHover();
      }, capture);
      media.addEventListener?.("change", dismissTaskRowHover, { signal });
      const unroute = subscribeRoute(dismissTaskRowHover);
      const timer = window.setTimeout(() => {
        if (!row.isConnected || !media.matches || row.closest("[inert]")) return dismissTaskRowHover();
        open = { row, target };
        listeners.forEach((listener) => listener());
      }, TASK_ROW_HOVER_DWELL_MS);
      stop = () => {
        window.clearTimeout(timer);
        controller.abort();
        unroute();
      };
    },
    onPointerLeave(e: React.PointerEvent<HTMLElement>) {
      if (anchor === e.currentTarget) dismissTaskRowHover();
    },
  };
}

/** The page's one card; mounted once by the Tasks page. */
export function TaskRowHoverHost() {
  const hover = useSyncExternalStore(subscribe, snapshot, () => null);
  useEffect(() => () => {
    emptyReadAt.clear();
    dismissTaskRowHover();
  }, []);
  return hover ? <TaskRowHoverCard key={`${hover.target.manager ?? ""}/${hover.target.id}`} hover={hover} /> : null;
}

function readLinked(target: TaskRowHoverTarget, signal: AbortSignal): Promise<Linked | null> {
  const key = `${target.manager ?? ""}\u0000${target.id}`;
  const seenEmpty = emptyReadAt.get(key);
  if (seenEmpty !== undefined && Date.now() - seenEmpty < EMPTY_CACHE_MS) {
    return Promise.resolve({ agents: [] });
  }
  return readTaskDetail(target.id, { manager: target.manager, dedupe: true, signal })
    .then((d) => {
      if (d.task.agents.length === 0) {
        emptyReadAt.set(key, Date.now());
      } else {
        emptyReadAt.delete(key);
        setCachedTaskDetail(target.manager, target.id, d);
      }
      return { agents: d.task.agents, done_at: d.task.done_at };
    })
    .catch(() => null);
}

/** The task's linked Agents as the page has them: its detail read before, else its to-do row; else none known yet. */
function useKnownLinked(target: TaskRowHoverTarget): Linked | undefined {
  const todo = useStore((s) => s.todos.find((x) => x.id === target.id && (!target.manager || !x.manager || x.manager === target.manager)));
  const cached = getCachedTaskDetail(target.manager, target.id)?.detail.task;
  if (cached) return { agents: cached.agents, done_at: cached.done_at };
  if (todo?.agents?.length) return { agents: todo.agents, done_at: todo.done_at };
  return undefined;
}

const { previewGap: gap, previewWidth } = NAV_RAIL_METRICS;

function TaskRowHoverCard({ hover: { row, target } }: { hover: Hover }) {
  const id = useId();
  const panel = useRef<HTMLDivElement>(null);
  const known = useKnownLinked(target);
  const [fetched, setFetched] = useState<Linked | null>();
  useEffect(() => {
    if (known) return;
    let live = true;
    const controller = new AbortController();
    void readLinked(target, controller.signal).then((linked) => {
      if (live) setFetched(linked);
    });
    return () => {
      live = false;
      controller.abort();
    };
  }, [known, target]);
  const linked = known ?? fetched ?? undefined;
  const lookup = useTodoLookup();
  const machines = useStore((s) => s.machines);
  const split = splitLinkedAgents(linked?.agents, linked?.done_at, lookup);
  const agent = primaryActiveAgent(split.activeAgents) ?? latestHistoryAgent(split.historyAgents);
  const session = agent ? lookup(agent.machine_id, agent.session_id) : undefined;
  const activeState = agent && split.activeAgents.find((a) => a.agent === agent)?.state;
  const state = (activeState ?? (session ? "idle" : "offline")) as StatusMarkState;

  useLayoutEffect(() => {
    const card = panel.current;
    if (!card) return;
    const place = () => {
      const box = row.getBoundingClientRect();
      if (!row.isConnected || !box.height || row.closest("[inert]")) return dismissTaskRowHover();
      const screenW = document.documentElement.clientWidth || window.innerWidth;
      const screenH = document.documentElement.clientHeight || window.innerHeight;
      const width = Math.min(previewWidth, screenW - gap * 2);
      // beside the row, on the right where there is room, else on its left
      const right = box.right + gap;
      const left = right + width + gap <= screenW ? right : Math.max(gap, box.left - gap - width);
      card.style.width = `${width}px`;
      card.style.maxHeight = `${screenH - gap * 2}px`;
      card.style.left = `${left}px`;
      card.style.top = `${Math.max(gap, Math.min(box.top, screenH - card.offsetHeight - gap))}px`;
    };
    place();
    const previous = row.getAttribute("aria-describedby");
    const description = previous ? `${previous} ${id}` : id;
    row.setAttribute("aria-describedby", description);
    const resize = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(place);
    resize?.observe(card);
    resize?.observe(row);
    return () => {
      resize?.disconnect();
      if (row.getAttribute("aria-describedby") !== description) return;
      if (previous) row.setAttribute("aria-describedby", previous);
      else row.removeAttribute("aria-describedby");
    };
  }, [id, row, agent]);

  // a task no Agent ever worked on (or not read yet) shows no card
  if (!agent) return null;
  const preview = session ? plainMarkdown(sessionPreview(session)) : "";
  const machine = session ? machineWithHub(executionMachineId(session), machines) : machineWithHub(agent.machine_id, machines);
  const tool = session ? sessionHarnessLabel(session) : agent.agent ?? "";
  const at = session?.updated_at || agent.linked_at;
  const footer = [machine, tool, relativeTime(at, Date.now(), true)].filter(Boolean).join(" · ");
  const title = agent.title?.trim() || session?.title?.trim() || target.title;

  return createPortal(
    <div
      ref={panel}
      id={id}
      role="tooltip"
      data-task-row-hover-card
      className="pointer-events-none fixed z-40 overflow-hidden rounded-nav-preview border border-line bg-surface p-4 text-left shadow-nav-preview"
    >
      <p className="wrap-anywhere text-sm font-semibold leading-snug text-ink">{title}</p>
      <div className="mt-2 flex flex-wrap gap-1.5 text-submeta">
        <span data-task-row-hover-state={state} className="flex items-center gap-1.5 rounded-full bg-hover px-2 py-0.5 text-ink-2">
          <span className="sr-only">{t("sidebar-row-hover.status")}</span>
          <StatusMark state={state} size="sm" label={false} />
          {stateName(state)}
        </span>
      </div>
      {preview && <p data-task-row-hover-preview className="mt-2 line-clamp-3 wrap-anywhere text-meta leading-snug text-ink-2">{preview}</p>}
      {footer && <p data-task-row-hover-footer className="mt-3 border-t border-line pt-3 text-submeta leading-snug text-ink-3">{footer}</p>}
    </div>,
    document.body,
  );
}
