// "Jump to the step that started it" (#2719, iOS ChatView.jumpToCall): from a background task's notice to the call that started it. The
// chat asks; each exchange on screen looks for the call in its own work groups (lib/work-groups.ts groupsHolding) and
// opens the ones it is folded in; the chat then brings the call's row into view.
import { useEffect } from "react";
import { groupsHolding, type WorkNode } from "../../lib/work-groups";
import { openExpanded } from "./expanded";

type Seeker = (scope: string, call: string) => boolean;
const seekers = new Set<Seeker>();

/** Opens the groups the call is folded in; true when an exchange on screen holds it. */
export function openToCall(scope: string, call: string): boolean {
  let found = false;
  seekers.forEach((s) => {
    if (!found && s(scope, call)) found = true;
  });
  return found;
}

/** An exchange answers `openToCall` for its own nodes (`scope`: the chat's, as its groups' keys are). */
export function useCallSeeker(scope: string, nodes: WorkNode[]) {
  useEffect(() => {
    const seek: Seeker = (s, call) => {
      if (s !== scope) return false;
      const path = groupsHolding(nodes, call);
      if (!path) return false;
      openExpanded(path.map((id) => scope + id));
      return true;
    };
    seekers.add(seek);
    return () => void seekers.delete(seek);
  }, [scope, nodes]);
}
