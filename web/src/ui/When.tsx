// A past moment by the one time rule (lib/format.ts when, #23234; docs/design/DESIGN_SYSTEM.md "5.8 Times"): the words
// shown ("3 hours ago", "Dec 4"), the exact time in the hover text and for screen readers. Every <When> on a page reads
// one shared clock that moves every 15 seconds, so a long list keeps one timer, not one per row.
import { useSyncExternalStore } from "react";
import { cx } from "./atoms";
import { when, whenExact } from "../lib/format";

const TICK = 15_000;
const listeners = new Set<() => void>();
let timer: ReturnType<typeof setInterval> | undefined;

function subscribe(listener: () => void) {
  listeners.add(listener);
  timer ??= setInterval(() => listeners.forEach((l) => l()), TICK);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && timer !== undefined) {
      clearInterval(timer);
      timer = undefined;
    }
  };
}

/** Now, held to the tick: the same value between ticks, as useSyncExternalStore needs. */
const tickNow = () => Math.floor(Date.now() / TICK) * TICK;

export function useWhenNow(): number {
  return useSyncExternalStore(subscribe, tickNow, tickNow);
}

export function When({ at, className, placementId }: { at?: string; className?: string; placementId?: string }) {
  const now = useWhenNow();
  const text = when(at, now);
  if (!text) return null;
  const exact = whenExact(at);
  return (
    <time dateTime={at} title={exact} data-ui-placement={placementId} className={cx("tabular-nums", className)}>
      <span aria-hidden>{text}</span>
      <span className="sr-only">{exact}</span>
    </time>
  );
}
