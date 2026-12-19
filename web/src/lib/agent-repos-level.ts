// Whether By repo shows a worktree level, in a module of its own so that the first screen's reader (the sidebar tree)
// does not load the repository parsing in agent-repos-core.ts with it; that module re-exports it.
import type { RepoTree } from "./agent-repos-core";

/** Whether By repo shows a worktree row, rather than putting a lone main or equivalently named worktree's agents
 *  directly under the project. A worktree with children always keeps its level, and so does a branch the node named
 *  (#1805: machine → project → branch → sessions, as Orca shows it). A host's workspace keeps it while its name says
 *  more than the repository's, or while it has no Agent to list in its place; one named after its folder, which is the
 *  repository's, only repeated that name (#13454), and its heading carries its marks and menu instead. */
export function showsWorktreeLevel(tree: RepoTree): boolean {
  if (tree.worktrees.length !== 1) return true;
  const w = tree.worktrees[0]!;
  if (w.children.length > 0 || w.branch) return true;
  if (w.workspace) return w.name !== tree.name || w.sessions.length === 0;
  return !w.main && w.name !== tree.name;
}
