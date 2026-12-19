// Open detail and search surfaces listen independently of the list's validators.
type Change = { id: string; manager?: string } | "detail" | "reset" | undefined;
const listeners = new Set<(change: Change) => void>();

export function onTodoReadsChanged(listener: (change: Change) => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function todoReadsChanged(change?: Change) {
  listeners.forEach((listener) => listener(change));
}
