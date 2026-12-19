import type { TodoAgent } from "../../lib/todos";
import { onDemand } from "../../lib/on-demand";

const todoTimeline = onDemand(() => import("./TodoTimeline"));

export interface TodoTimelineProps {
  todoId: string;
  manager?: string;
  updatedAt?: string;
  agents?: readonly TodoAgent[];
  sessionTitle?: (machine: string, session: string) => string | undefined;
  /** The task progress tab draws a vertical feed and shares its latest line with the wait notice. */
  onProgress?: (summary: { count: number; latest: string }) => void;
}

export function TodoTimeline(props: TodoTimelineProps) {
  const module = todoTimeline.useModule();
  // The outer React.lazy + <Suspense fallback={null}> in TodoDetail owns the wrapper chunk's load boundary.
  // The inner on-demand section renders nothing until its chunk is ready; never inject a nameless focusable
  // button into the tab order while pending (the section's own retry bar covers data-load failures).
  if (!module?.TodoTimelineSection) return null;
  return <module.TodoTimelineSection {...props} />;
}
