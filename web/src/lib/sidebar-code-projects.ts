import { sameManager } from "./manager-choice";
import type { RepoMachine, RepoTree, RepoWorktree } from "./agent-repos-core";
import type { Todo } from "./todos";
import type { Session } from "./types";

/** Conversation identity includes manager: session ids are only unique within an Assistant scope. */
export const conversationKey = (c: Pick<Session, "manager" | "session_id">) => `${c.manager ?? ""}\0${c.session_id}`;
/** Composite join key; RepoTree.key is itself machine-qualified, and the outer id avoids parsing it. */
export const repoPlacementKey = (machineId: string, repoKey: string) => `${machineId}\0${repoKey}`;
const agentLinkKey = (machineId: string, sessionId: string) => `${machineId}\0${sessionId}`;

export interface CodeProjectPlacement {
  machineId: string;
  repoKey: string;
}

export interface CodeProjectProjection {
  /** Conversation identity → its one unambiguous repository. */
  placed: Map<string, CodeProjectPlacement>;
  /** Composite repository key → conversations in their original relative order. */
  byRepo: Map<string, Session[]>;
  /** Every input conversation without exactly one valid current placement. */
  other: Session[];
}

function worktrees(tree: RepoTree): RepoWorktree[] {
  const out: RepoWorktree[] = [];
  const visit = (w: RepoWorktree) => {
    out.push(w);
    w.children.forEach(visit);
  };
  tree.worktrees.forEach(visit);
  return out;
}

/** Index only sessions the existing By-repository tree actually knows how to place. `navigationTree` includes pinned
 *  and current rows added back outside the recent page; `tree` is the fallback for simpler/tree-only callers. */
function agentRepositories(machines: readonly RepoMachine[]): Map<string, Set<string>> {
  const out = new Map<string, Set<string>>();
  for (const m of machines) {
    for (const repo of m.repos) {
      const repoKey = repoPlacementKey(m.machine.id, repo.key);
      for (const w of worktrees(repo)) {
        const rows = w.navigationTree ?? w.directSessions ?? w.tree;
        for (const s of rows) {
          if (s.assistant) continue;
          const key = agentLinkKey(s.machine_id, s.session_id);
          const repos = out.get(key) ?? new Set<string>();
          repos.add(repoKey);
          out.set(key, repos);
        }
      }
    }
  }
  return out;
}

/** Current task ownership only. Released/dismissed historical Agents, closed tasks, stored cwd snapshots, KB projects,
 *  directions and conversation text are not evidence. Multiple current repositories are a conflict, not a vote. */
export function projectConversations(input: {
  conversations: readonly Session[];
  todos: readonly Todo[];
  machines: readonly RepoMachine[];
  manager?: string;
}): CodeProjectProjection {
  const { conversations, todos, machines, manager } = input;
  const agentRepos = agentRepositories(machines);
  const byOrigin = new Map<string, Todo[]>();
  for (const todo of todos) {
    if (!todo.origin || todo.done_at || todo.cancelled_at) continue;
    const list = byOrigin.get(todo.origin) ?? [];
    list.push(todo);
    byOrigin.set(todo.origin, list);
  }

  const placed = new Map<string, CodeProjectPlacement>();
  const byRepo = new Map<string, Session[]>();
  const other: Session[] = [];
  for (const conversation of conversations) {
    if (manager !== undefined && !sameManager(conversation.manager, manager)) {
      other.push(conversation);
      continue;
    }
    const candidates = new Map<string, CodeProjectPlacement>();
    let unresolved = false;
    for (const todo of byOrigin.get(conversation.session_id) ?? []) {
      if (!sameManager(todo.manager, conversation.manager)) continue;
      for (const link of todo.agents ?? []) {
        if (!link || link.released_at || link.dismissed_at || link.start_error || !link.machine_id || !link.session_id) continue;
        const repos = agentRepos.get(agentLinkKey(link.machine_id, link.session_id));
        if (!repos?.size) {
          // A current link absent from this tree is not evidence for a partial guess. It may be filtered, offline or
          // still loading; the conversation stays findable in Other until every current link agrees.
          unresolved = true;
          continue;
        }
        for (const repoKey of repos) {
          const separator = repoKey.indexOf("\0");
          const machineId = separator < 0 ? "" : repoKey.slice(0, separator);
          candidates.set(repoKey, { machineId, repoKey });
        }
      }
    }
    if (unresolved || candidates.size !== 1) {
      other.push(conversation);
      continue;
    }
    const placement = [...candidates.values()][0]!;
    const key = conversationKey(conversation);
    placed.set(key, placement);
    const rows = byRepo.get(placement.repoKey) ?? [];
    rows.push(conversation);
    byRepo.set(placement.repoKey, rows);
  }
  return { placed, byRepo, other };
}
