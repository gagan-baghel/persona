import { api } from "../../../lib/api";
import { chosenManager, stampedHeaders } from "../../../lib/manager-choice";
import { fetchPushDailyStats, type PushDayTotals } from "../../../lib/push-stats";
import type { AttentionMetrics } from "./attention-types";

export const ATTENTION_METRICS_PATH = "/overview/attention-metrics";

export function fetchAttentionMetrics(signal?: AbortSignal): Promise<AttentionMetrics> {
  const options: RequestInit = { headers: stampedHeaders(chosenManager() ?? undefined) };
  if (signal) options.signal = signal;
  return api<AttentionMetrics>(ATTENTION_METRICS_PATH, options).then((answer) => {
    if (!answer?.window_7d || !answer?.window_30d) throw new Error("attention-metrics: both windows are required");
    return answer;
  });
}

export interface AttentionPanelData {
  metrics: AttentionMetrics | null;
  pushes: PushDayTotals[] | null;
}

// Manager business data and hub push delivery have different owners and routing. Neither failure masks the other.
export async function fetchAttentionPanel(signal?: AbortSignal): Promise<AttentionPanelData> {
  const [manager, pushes] = await Promise.allSettled([
    fetchAttentionMetrics(signal),
    fetchPushDailyStats(14, signal),
  ]);
  if (manager.status === "rejected" && pushes.status === "rejected") throw manager.reason;
  return {
    metrics: manager.status === "fulfilled" ? manager.value : null,
    pushes: pushes.status === "fulfilled" ? pushes.value : null,
  };
}
