/** An RFC3339 time in milliseconds; NaN for none or one that does not parse. */
export function timeOrNaN(at?: string | null): number {
  return at ? Date.parse(at) : NaN;
}

/** The same time with 0 for none or one that does not parse. The hub's times are not fixed-width (Go
 * drops a fraction's trailing zeros: `…:05.12Z` and `…:05.123Z`) and may carry an offset (`+08:00`), so they are
 * compared as times, never as strings. */
export function timeMs(at?: string | null): number {
  const ms = timeOrNaN(at);
  return Number.isNaN(ms) ? 0 : ms;
}

/** An RFC3339 instant at the wire's full nanosecond precision; null when it is absent or malformed. */
export function timeNs(at?: string | null): bigint | null {
  const match = at ? /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)$/.exec(at) : null;
  if (!match) return null;
  const seconds = Date.parse(match[1] + match[3]) / 1000;
  if (!Number.isInteger(seconds)) return null;
  return BigInt(seconds) * 1_000_000_000n + BigInt((match[2] ?? "0").padEnd(9, "0"));
}

/** Compares two times for a sort: the earlier first (swap the arguments for the latest first); none is the earliest. */
export function byTime(a?: string | null, b?: string | null): number {
  return timeMs(a) - timeMs(b);
}

/** The earliest instant a real activity time can carry: 2020-01-01T00:00:00Z. Every placeholder a hub or an Apple
 *  client sends for "no time" falls before it — Go's zero time (year 1), the Unix epoch, and the Apple reference date's
 *  zero (`Date(timeIntervalSinceReferenceDate: 0)`, 2001-01-01) alike — while a real session, task or inbox moment of
 *  a product this age never does. Apple's PersonaWire floors at 2000-01-01 (`Date.isMeaningful`), which lets the 2001
 *  reference-date zero through; this floor is deliberately later so the web never draws "2001年1月1日" (the owner's
 *  screenshot, 2026-12-07). */
export const MEANINGFUL_SINCE_MS = Date.UTC(2020, 0, 1);

/** How far ahead of `now` a time may be and still be real: another computer's clock runs a little fast, so a moment a
 *  few minutes ahead is "just now" (the one time rule) rather than a placeholder. A day's slack covers any real skew;
 *  a placeholder is years away, not minutes. */
const CLOCK_SKEW_MS = 86_400_000;

/** Whether a time is one a row can say ("3 hours ago", "Dec 4") rather than a placeholder the hub or an Apple client
 *  sent for "no time". The zero values of Go (`0001-01-01T00:00:00Z`), the Unix epoch sentinel (`1970-01-01`), the Apple
 *  reference date's zero (`2001-01-01T00:00:00Z`) and a placeholder far in the future are not; a real moment, past or a
 *  little ahead of `now` (another computer's clock, which the caller renders "just now"), is. Formatting zero and
 *  out-of-range times through this predicate keeps a row from ever drawing "2001年1月1日" or the year 1. */
export function isMeaningfulTime(at?: string | null, now = Date.now()): at is string {
  const ms = timeOrNaN(at);
  return Number.isFinite(ms) && ms >= MEANINGFUL_SINCE_MS && ms <= now + CLOCK_SKEW_MS;
}
