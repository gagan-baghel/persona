// Startup-safe reader for the readable chat work rows lab toggle (#30031).
import { sameManager, shownManager, useShownManager } from "./manager-choice";
import { useStore } from "./store";
import type { AssistantInfo } from "./types";

export function readableWorkRowsEnabled(
  assistant: Pick<AssistantInfo, "manager" | "readable_work_rows"> | null | undefined,
  manager = shownManager(),
): boolean {
  return assistant?.readable_work_rows === true && sameManager(assistant.manager, manager);
}

export function useReadableWorkRows(): boolean {
  const manager = useShownManager();
  return useStore((s) => readableWorkRowsEnabled(s.assistant, manager));
}
