// What a task waits for and what waits for it (#26743). "Blocked by" lists the tasks, pull requests and other things a
// task waits for before it starts, each task a link by its title; "Blocks" lists the open tasks waiting for this one.
// The owner adds a blocker by picking a task by its title, pasting a pull request's link, or naming something else
// they mark done themselves: never an id to type, and never the words gate or epoch (docs/design/DESIGN_SYSTEM.md 5.6).
import { useEffect, useId, useMemo, useState } from "react";
import { t } from "../../i18n";
import { safeWebURL } from "../../lib/format";
import { href, type Route } from "../../lib/router";
import { Button, cx, Dialog } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import {
  listTasks,
  TASK_GATE_KINDS,
  type TaskDependent,
  type TaskGateInput,
  type TaskGateKind,
  type TaskGateRecord,
  type TaskSummary,
} from "../../features/tasks";

/** A task by its title, opening its page (a plain link: a new tab with ⌘ or Ctrl). */
export function TaskTitleLink({ id, title, manager, onOpen }: { id: string; title: string; manager?: string; onOpen: (id: string) => void }) {
  const route: Route = { name: "tasks", id, ...(manager ? { manager } : {}) };
  return (
    <a
      href={href(route)}
      className="task-blocker-link"
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        onOpen(id);
      }}
    >
      {title}
    </a>
  );
}

function targetStatusWords(status: string | undefined): string {
  if (status === "done") return t("tasks-core.phase_done");
  if (status === "cancelled") return t("tasks-core.phase_cancelled");
  return t("tasks-core.phase_idle");
}

/** A pull request's link as people read it: owner/repo#12 for a GitHub-style address, else the address. */
function pullRequestName(url: string): string {
  const m = /^https?:\/\/[^/]+\/([^/]+\/[^/]+)\/(?:pull|pulls|merge_requests|-\/merge_requests)\/(\d+)/.exec(url.trim());
  return m ? `${m[1]}#${m[2]}` : url.trim();
}

/** What one blocker is: the task by its title (a link), the pull request (a link), or the thing to mark done. */
export function BlockerTarget({ gate, manager, onOpen, muted }: { gate: TaskGateRecord; manager?: string; onOpen: (id: string) => void; muted?: boolean }) {
  if (gate.kind === "todo_done") {
    const title = gate.target_title?.trim();
    return (
      <span className="flex min-w-0 items-center gap-2">
        <Icon name="target" size={14} className="shrink-0 text-ink-3" />
        {title ? (
          <TaskTitleLink id={gate.target} title={title} manager={manager} onOpen={onOpen} />
        ) : (
          <span className="min-w-0 truncate text-tree-row text-ink-3">{t("tasks-core.gate_task_missing")}</span>
        )}
        {title && (
          <span className="tasks-core-pill shrink-0" data-tone={gate.target_status === "done" ? "green" : "muted"}>
            {targetStatusWords(gate.target_status)}
          </span>
        )}
      </span>
    );
  }
  if (gate.kind === "pr_merged") {
    const url = safeWebURL(gate.target);
    return (
      <span className="flex min-w-0 flex-col">
        <span className="flex min-w-0 items-center gap-2">
          <Icon name="pullRequest" size={14} className="shrink-0 text-ink-3" />
          {url ? (
            <a href={url} target="_blank" rel="noopener noreferrer" className="task-blocker-link" title={gate.target}>
              {pullRequestName(gate.target)}
            </a>
          ) : (
            <span className="min-w-0 truncate text-tree-row text-ink">{gate.target}</span>
          )}
        </span>
        {!muted && <span className="text-submeta text-ink-3">{t("tasks-core.gate_pr_waits")}</span>}
      </span>
    );
  }
  return (
    <span className="flex min-w-0 flex-col">
      <span className="flex min-w-0 items-center gap-2">
        <Icon name="flag" size={14} className="shrink-0 text-ink-3" />
        <span className={cx("min-w-0 text-tree-row [overflow-wrap:anywhere]", muted ? "text-ink-2" : "font-medium text-ink")}>{gate.target}</span>
      </span>
      {!muted && <span className="text-submeta text-ink-3">{t("tasks-core.gate_manual_waits")}</span>}
    </span>
  );
}

interface BlockedByProps {
  compact?: boolean;
  taskId: string;
  manager?: string;
  /** The blockers still in force. */
  gates: readonly TaskGateRecord[];
  canWrite: boolean;
  terminal: boolean;
  formOpen: boolean;
  onFormOpen: (open: boolean) => void;
  busyAction: string | null;
  onAdd: (input: TaskGateInput) => void;
  onMarkDone: (gateId: string) => void;
  onRemove: (gateId: string) => void;
  onOpen: (id: string) => void;
}

/** "Blocked by": what this task waits for, with Add blocker. Shown while something blocks it or the form is open. */
export function TaskBlockedBySection(props: BlockedByProps) {
  const { gates, canWrite, terminal, formOpen, onFormOpen, busyAction, manager, onOpen } = props;
  const [managing, setManaging] = useState(false);
  if (gates.length === 0 && !formOpen) return null;
  const section = (
    <section className="task-detail-active-gates" data-testid="task-gates-section">
      <div className="task-detail-active-gates-head">
        <span className="inline-flex items-center gap-1.5">
          <Icon name="shieldAlert" size={14} className="shrink-0" />
          <span>{t("tasks-core.section_active_gates")}</span>
          {gates.length > 0 && <span className="tabular-nums opacity-80">{gates.length}</span>}
        </span>
        {canWrite && !terminal && (
          <Button tone="quiet" size="sm" icon="plus" expanded={formOpen} onClick={() => onFormOpen(!formOpen)}>
            {t("tasks-core.gate_add")}
          </Button>
        )}
      </div>
      {formOpen && canWrite && (
        <AddBlockerForm
          taskId={props.taskId}
          manager={manager}
          taken={gates}
          busy={busyAction === "add-gate"}
          onAdd={props.onAdd}
          onCancel={() => onFormOpen(false)}
        />
      )}
      {gates.length > 0 && (
        <ul className="task-detail-active-gate-list">
          {gates.map((g) => (
            <li key={g.id} className="task-detail-active-gate-row" data-testid="task-active-gate-row" data-kind={g.kind}>
              <div className="flex min-w-0 flex-1 items-center">
                <BlockerTarget gate={g} manager={manager} onOpen={onOpen} />
              </div>
              {canWrite && (
                <div className="flex shrink-0 items-center gap-1">
                  {g.kind === "manual_wait" && (
                    <Button tone="secondary" size="sm" icon="check" busy={busyAction === `sat:${g.id}`} onClick={() => props.onMarkDone(g.id)}>
                      {t("tasks-core.gate_satisfy")}
                    </Button>
                  )}
                  <Button tone="quiet" size="sm" busy={busyAction === `rmg:${g.id}`} onClick={() => props.onRemove(g.id)}>
                    {t("tasks-core.gate_remove")}
                  </Button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
  if (!props.compact) return section;
  return <>
    {gates.length > 0 && <div className="task-hint">
      <span className="tasks-core-status-dot" data-tone="orange" aria-hidden />
      <span>{gates[0].kind === "pr_merged" ? t("tasks-core.gate_pr_waits") : t("tasks-core.section_active_gates")}</span>
      <BlockerTarget gate={gates[0]} manager={manager} onOpen={onOpen} muted />
      <button type="button" className="touch-hit shrink-0 text-accent-ink hover:underline" onClick={() => setManaging(true)}>
        {t("tasks-core.view_blockers")}{gates.length > 1 && ` (${gates.length})`}
      </button>
    </div>}
    <Dialog open={formOpen || managing} onClose={() => { onFormOpen(false); setManaging(false); }}
      title={t(formOpen ? "tasks-core.add_prerequisite" : "tasks-core.view_blockers")} width={560}>{section}</Dialog>
  </>;
}

/** "Blocks": the open tasks waiting for this one, each a link. Nothing when none waits. */
export function TaskBlocksSection({ blocks, manager, onOpen }: { blocks: readonly TaskDependent[]; manager?: string; onOpen: (id: string) => void }) {
  if (blocks.length === 0) return null;
  return (
    <section className="tasks-core-section flex flex-col gap-2" data-testid="task-blocks-section">
      <div className="tasks-core-section-heading">
        <span className="inline-flex items-center gap-1.5">
          <span>{t("tasks-core.section_blocks")}</span>
          <span className="tabular-nums opacity-80">{blocks.length}</span>
        </span>
      </div>
      <ul className="flex flex-col gap-1.5">
        {blocks.map((b) => (
          <li key={b.id} className="tasks-core-item-row">
            <span className="flex min-w-0 items-center gap-2">
              <Icon name="arrowRight" size={14} className="shrink-0 text-ink-3" />
              <TaskTitleLink id={b.id} title={b.title} manager={manager} onOpen={onOpen} />
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

const PICKER_ROWS = 8;

function kindWords(kind: TaskGateKind): string {
  if (kind === "pr_merged") return t("tasks-core.gate_kind_pr_merged");
  if (kind === "manual_wait") return t("tasks-core.gate_kind_manual_wait");
  return t("tasks-core.gate_kind_todo_done");
}

/** Add blocker: a task picked by its title (searched as the owner types), a pull request's link, or something else. */
function AddBlockerForm({ taskId, manager, taken, busy, onAdd, onCancel }: {
  taskId: string;
  manager?: string;
  taken: readonly TaskGateRecord[];
  busy: boolean;
  onAdd: (input: TaskGateInput) => void;
  onCancel: () => void;
}) {
  const [kind, setKind] = useState<TaskGateKind>("todo_done");
  const [text, setText] = useState("");
  const [active, setActive] = useState(0);
  const listId = useId();
  const picked = useTaskCandidates(kind === "todo_done", text, manager);
  const matches = useMemo(() => {
    const busyIds = new Set([taskId, ...taken.filter((g) => g.kind === "todo_done").map((g) => g.target)]);
    return picked.rows.filter((row) => !busyIds.has(row.id)).slice(0, PICKER_ROWS);
  }, [picked.rows, taken, taskId]);
  const current = Math.min(active, Math.max(matches.length - 1, 0));
  const pick = (row: TaskSummary | undefined) => {
    if (row && !busy) onAdd({ kind: "todo_done", target: row.id });
  };
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const target = text.trim();
    if (kind === "todo_done") pick(matches[current]);
    else if (target) onAdd({ kind, target });
  };
  const onKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (kind !== "todo_done" || matches.length === 0) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setActive((current + (e.key === "ArrowDown" ? 1 : matches.length - 1)) % matches.length);
    }
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-2 rounded-control border border-line bg-surface p-3" data-testid="task-add-blocker">
      <div className="flex flex-wrap gap-1.5" role="group" aria-label={t("tasks-core.gate_add")}>
        {TASK_GATE_KINDS.map((k) => (
          <Button
            key={k}
            tone={kind === k ? "primary" : "secondary"}
            size="sm"
            aria-pressed={kind === k}
            onClick={() => {
              setKind(k);
              setText("");
            }}
          >
            {kindWords(k)}
          </Button>
        ))}
      </div>
      <input
        type={kind === "pr_merged" ? "url" : "text"}
        value={text}
        autoFocus
        placeholder={t(
          kind === "todo_done" ? "tasks-core.gate_search_placeholder" : kind === "pr_merged" ? "tasks-core.gate_pr_placeholder" : "tasks-core.gate_manual_placeholder",
        )}
        onChange={(e) => {
          setText(e.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
        className="tasks-core-input"
        {...(kind === "todo_done"
          ? { role: "combobox", "aria-expanded": true, "aria-controls": listId, "aria-autocomplete": "list" as const,
              ...(matches[current] ? { "aria-activedescendant": `${listId}-${current}` } : {}) }
          : {})}
      />
      {kind === "todo_done" && (
        <ul id={listId} role="listbox" aria-label={t("tasks-core.gate_kind_todo_done")} className="task-blocker-options">
          {picked.loading && matches.length === 0 ? (
            <li className="task-blocker-empty">{t("tasks-core.gate_search_loading")}</li>
          ) : matches.length === 0 ? (
            <li className="task-blocker-empty">{t("tasks-core.gate_search_empty")}</li>
          ) : (
            matches.map((row, i) => (
              <li key={row.id} id={`${listId}-${i}`} role="option" aria-selected={i === current} className="task-blocker-option"
                onMouseEnter={() => setActive(i)} onMouseDown={(e) => e.preventDefault()} onClick={() => pick(row)}>
                <Icon name="target" size={14} className="shrink-0 text-ink-3" />
                <span className="min-w-0 truncate">{row.title}</span>
              </li>
            ))
          )}
        </ul>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        <Button tone="quiet" size="sm" onClick={onCancel}>
          {t("tasks-core.cancel")}
        </Button>
        {kind !== "todo_done" && (
          <Button tone="primary" size="sm" type="submit" busy={busy} disabled={!text.trim()}>
            {t("tasks-core.gate_add_submit")}
          </Button>
        )}
      </div>
    </form>
  );
}

/** The open tasks the picker offers for `query`: the latest ones loaded once and filtered here as the owner types, and,
 *  when there are more than one page holds, the hub's own search for the words (an older hub that cannot search keeps
 *  the local matches). */
function useTaskCandidates(on: boolean, query: string, manager?: string): { rows: TaskSummary[]; loading: boolean } {
  const [loaded, setLoaded] = useState<{ rows: TaskSummary[]; more: boolean } | null>(null);
  const [found, setFound] = useState<{ q: string; rows: TaskSummary[] } | null>(null);
  useEffect(() => {
    if (!on || loaded) return;
    const ctl = new AbortController();
    listTasks({ filter: "active", limit: 200, manager, signal: ctl.signal })
      .then((r) => !r.notModified && setLoaded({ rows: r.data.tasks, more: Boolean(r.data.next_cursor) }))
      .catch(() => !ctl.signal.aborted && setLoaded({ rows: [], more: true }));
    return () => ctl.abort();
  }, [on, loaded, manager]);
  const q = query.trim().toLowerCase();
  useEffect(() => {
    if (!on || !q || !loaded?.more) return;
    const ctl = new AbortController();
    const timer = setTimeout(() => {
      listTasks({ filter: "active", search: q, limit: 20, manager, signal: ctl.signal })
        .then((r) => !r.notModified && setFound({ q, rows: r.data.tasks }))
        .catch(() => undefined);
    }, 250);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [on, q, loaded?.more, manager]);
  return useMemo(() => {
    const local = (loaded?.rows ?? []).filter((row) => !q || row.title.toLowerCase().includes(q));
    const remote = found && found.q === q ? found.rows.filter((row) => !local.some((l) => l.id === row.id)) : [];
    return { rows: [...local, ...remote], loading: loaded === null };
  }, [loaded, found, q]);
}
