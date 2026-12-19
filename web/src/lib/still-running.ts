// What a task's Agent still runs when the owner closed the task (#25811): the hub closes it at once on the owner's own
// Done or Pass and says so in the reply (`still_running`, TodoStillRunning). This file words it and shows it once the
// task closed, with View (that Agent's background tasks) and Undo (reopen). The hub decides what runs; the client only
// words the kinds it names. A hub before #25811 asked through a card instead and sends no still_running.
import { formatList, t } from "../i18n";
import { clock } from "./format";
import { openPanel } from "./panel";
import type { TodoStillRunning } from "./todo-view-wire";
import { toast } from "../ui/atoms";

/** The kinds it still runs, in the owner's words, as one list ("monitoring and a scheduled wake at 18:30"). */
export function stillRunningThings(sr: TodoStillRunning): string {
  const words = sr.kinds.map((kind) => {
    switch (kind) {
      case "loop": return t("todos.still_running_loop");
      case "background": return t("todos.still_running_background");
      case "monitor": return t("todos.still_running_monitor");
      case "wake": return sr.wake_at ? t("todos.still_running_wake_at", { time: clock(sr.wake_at) }) : t("todos.still_running_wake");
      default: return "";
    }
  }).filter(Boolean);
  return formatList(words, { type: "conjunction", style: "long" });
}

/**
 * Says what still runs after the owner closed `title` (`passed`: by Pass, else by Done), with Undo (`undo`, reopening
 * it) and View (that Agent's background tasks in the side panel). Returns whether it said anything: nothing without
 * still_running, and the caller shows its own "Done" then.
 */
export function sayStillRunning(sr: TodoStillRunning | null | undefined, title: string, passed: boolean, undo?: () => void): boolean {
  if (!sr?.kinds?.length) return false;
  // An Agent started for the task usually carries its title: "its Agent" then, not the same name twice
  const own = !sr.agent.trim() || sr.agent.trim() === title.trim();
  const key = passed ? (own ? "todos.still_running_passed_own" : "todos.still_running_passed") : (own ? "todos.still_running_done_own" : "todos.still_running_done");
  const text = t(key, { title, agent: sr.agent, things: stillRunningThings(sr) });
  const view = { label: t("todos.still_running_view"), run: () => openPanel({ kind: "background", mid: sr.machine_id, sid: sr.session_id }) };
  toast(text, "ok", undo
    ? { label: t("lib-agents.undo"), run: undo, durationMs: 8000, second: view }
    : { ...view, durationMs: 8000 });
  return true;
}
