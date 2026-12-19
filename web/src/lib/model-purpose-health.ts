// How Settings › Models shows a purpose's failures (#20353): how bad its 7-day failure rate is, whether it is failing
// now, and whether the hub's "unverified" status still says anything. The kind of the last failure is the hub's.
import { formatNumber } from "../i18n";
import { isModelRunLauncher } from "./model-config-execution";
import type { ModelProvider, ModelPurpose, PurposeFailureKind, PurposeModelHealth } from "./model-config";

export type FailureTone = "muted" | "warn" | "red";

/** The tone of `failures` out of `calls`: under 2% reads as noise, up to 10% as a warning, above that as an outage. */
export function failureTone(failures: number, calls: number): FailureTone {
  if (calls <= 0 || failures <= 0) return "muted";
  const rate = failures / calls;
  return rate > 0.1 ? "red" : rate >= 0.02 ? "warn" : "muted";
}

/** `failures` out of `calls` as a percentage with at most one decimal; a rate that rounds to 0 is "<0.1%", never "0%". */
export function failureRateText(failures: number, calls: number): string {
  const percent = (n: number) => formatNumber(n, { style: "percent", maximumFractionDigits: 1 });
  const rate = calls > 0 ? failures / calls : 0;
  return rate > 0 && rate < 0.001 ? `<${percent(0.001)}` : percent(rate);
}

/** The text class of a tone; muted keeps the line's own color. */
export const FAILURE_TONE_CLASS: Record<FailureTone, string | undefined> = { muted: undefined, warn: "text-orange", red: "text-red" };

/** What the live circuit says now: no recent calls (or no circuit), a clean window, failures in it, or tripped. */
export type LiveHealth = "none" | "clean" | "failing" | "tripped";

export function liveHealth(c?: PurposeModelHealth): LiveHealth {
  if (!c) return "none";
  if (c.state === "open" || c.state === "half_open") return "tripped";
  if (c.window_calls <= 0) return "none";
  return c.window_failures > 0 ? "failing" : "clean";
}

/** Whether a lower thinking effort may help: the highest efforts, on a call that ran out of time or of output. */
export function suggestsLowerEffort(kind?: PurposeFailureKind, effort?: string): boolean {
  return (kind === "timeout" || kind === "truncated") && (effort === "max" || effort === "xhigh");
}

/** Whether the hub's "unverified" status (nothing known to be wrong) says nothing for a purpose: it calls a model API
 *  directly (a direct API connection, or a managed launcher's Messages gateway: not a CLI run per request), or some
 *  of its calls already went through. */
export function hidesUnverified(p: ModelPurpose, provider?: ModelProvider): boolean {
  const direct = p.kind === "api" && (provider?.kind === "api" || (provider?.kind === "launcher" && !isModelRunLauncher(provider)));
  const succeeded = (p.usage ? p.usage.calls > p.usage.failures : false)
    || (p.circuit ? p.circuit.total_calls > p.circuit.total_failures : false);
  return direct || succeeded;
}
