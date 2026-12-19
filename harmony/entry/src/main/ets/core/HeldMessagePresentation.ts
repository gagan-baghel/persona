export interface UndeliveredBackgroundTask {
  readonly description: string;
  readonly startedAtMs: number | null;
}

export interface HeldBlockerMeta {
  readonly blocker: string;
  readonly tasks: readonly UndeliveredBackgroundTask[];
  readonly totalCount: number;
}

export interface HeldMessageStatusInput {
  readonly computer: string;
  readonly line: string;
  readonly state: string;
  readonly queued: boolean;
}

export function formatHeldStatusLine(held: HeldMessageStatusInput, trFn: (key: string) => string): string {
  const line = held.line.trim();
  if (line) return line;
  const computer = held.computer.trim();
  if (held.state === 'failed') {
    return computer
      ? trFn('agent_delivery_failed').replace('{computer}', () => computer)
      : trFn('chat_undelivered_failed_default');
  }
  if (held.queued) return trFn('chat_undelivered_queued_default');
  return computer
    ? trFn('agent_delivery_waiting').replace('{computer}', () => computer)
    : trFn('chat_undelivered_waiting_default');
}

export function formatHeldBlockerStatusLine(
  line: string,
  blocker: HeldBlockerMeta,
  trFn: (key: string) => string
): string {
  const explicit = line.trim();
  if (explicit) return explicit;
  const count = Math.max(1, blocker.totalCount || blocker.tasks.length);
  const head = count === 1
    ? trFn('chat_undelivered_bg_headline_one')
    : trFn('chat_undelivered_bg_headline_other').replace('{count}', String(count));
  const names = blocker.tasks.slice(0, 2).map((task: UndeliveredBackgroundTask) => task.description).join(' · ');
  return names ? head + ' · ' + names : head;
}
