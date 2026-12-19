// Pure presentation helpers for the overview digest: stable reason-code -> i18n key mapping, duration
// formatting parts, click-through route selection and ExtensionChart spec builders. No React, no fetch, so the
// whole mapping is unit-testable.
import type { Route } from "../../../lib/router";
import type { UIItem } from "../../../lib/extension-ui";
import type { DigestCluster, DigestDeepLink, DigestReason } from "./digest-types";

/** Every stable reason code the Go builder can emit (server overviewdigest/digest.go). Unknown codes fall back
 *  to reason_unknown so a newer manager's signal still renders. The full key literals double as the i18n catalog
 *  "every key is used" surface. */
export const REASON_KEYS: Record<string, string> = {
  owner_decision_waiting_age: "overview-digest.reason_owner_decision_waiting_age",
  acceptance_waiting_age: "overview-digest.reason_acceptance_waiting_age",
  irreversible: "overview-digest.reason_irreversible",
  overdue: "overview-digest.reason_overdue",
  lifecycle_expired: "overview-digest.reason_lifecycle_expired",
  lifecycle_needs_recheck: "overview-digest.reason_lifecycle_needs_recheck",
  recipient_invalid: "overview-digest.reason_recipient_invalid",
  blocks_children: "overview-digest.reason_blocks_children",
  p0_card: "overview-digest.reason_p0_card",
  p1_card: "overview-digest.reason_p1_card",
  priority_high: "overview-digest.reason_priority_high",
  deterministic_backoff: "overview-digest.reason_deterministic_backoff",
};

export function reasonKey(code: string): string {
  return REASON_KEYS[code] ?? "overview-digest.reason_unknown";
}

export const KIND_KEYS: Record<string, string> = {
  todo: "overview-digest.kind_todo",
  ask: "overview-digest.kind_ask",
  acceptance: "overview-digest.kind_acceptance",
  decision: "overview-digest.kind_decision",
  task: "overview-digest.kind_task",
};

export function kindKey(kind?: string): string {
  return KIND_KEYS[kind ?? "todo"] ?? KIND_KEYS.todo;
}

export interface DurationPart {
  key: string;
  count: number;
}

/** Picks the largest whole unit for a non-negative second count. */
export function durationPart(seconds: number | undefined): DurationPart {
  const s = Math.max(0, Math.floor(seconds ?? 0));
  if (s >= 86_400) return { key: "overview-digest.duration_days", count: Math.floor(s / 86_400) };
  if (s >= 3_600) return { key: "overview-digest.duration_hours", count: Math.floor(s / 3_600) };
  if (s >= 60) return { key: "overview-digest.duration_minutes", count: Math.floor(s / 60) };
  return { key: "overview-digest.duration_seconds", count: s };
}

/** The router destination for a ranked item: tasks open the routines page, to-dos/asks/decisions open the
 *  to-do detail (which hosts the decision card), and a bare conversation hint opens that chat. Only the routing
 *  fields are needed, so callers may pass a partial row (tests, future projections). */
export function digestRoute(item: {
  id: string;
  kind?: string;
  deep_link?: DigestDeepLink;
}): Route | null {
  const dl = item.deep_link;
  if (item.kind === "task" || dl?.task_id) return { name: "routines" };
  if (dl?.todo_id) return { name: "todos", id: dl.todo_id };
  if (dl?.conversation_id) return { name: "persona", sid: dl.conversation_id };
  return null;
}

export const AGE_BUCKETS = ["lt_1d", "d1_7", "d7_30", "gt_30d"] as const;
export const BOARD_BUCKETS = [
  "needs_you",
  "can_wait",
  "in_progress",
  "pending_review",
  "waiting",
  "todo",
  "someday",
  "done",
  "cancelled",
] as const;
export const OPEN_BOARD_BUCKETS = BOARD_BUCKETS.filter((key) => key !== "done" && key !== "cancelled");
export const LIFECYCLE_STATES = [
  "active",
  "needs_recheck",
  "expired",
  "recipient_invalid",
  "unset",
] as const;

export function barChartItem(title: string, labels: string[], values: number[]): UIItem {
  return {
    type: "chart",
    kind: "bar",
    title,
    series: [{ name: title, points: labels.map((label, i) => ({ label, value: values[i] ?? 0 })) }],
  } as UIItem;
}

function pointsFor(keys: readonly string[], counts: Record<string, number> | undefined, labels: Record<string, string>) {
  const present = keys.filter((k) => (counts?.[k] ?? 0) > 0);
  return {
    labels: present.map((k) => labels[k] ?? k),
    values: present.map((k) => counts?.[k] ?? 0),
  };
}

export function ageChartItem(c: DigestCluster, title: string, labels: Record<string, string>): UIItem {
  const p = pointsFor(AGE_BUCKETS, c.age_buckets, labels);
  return barChartItem(title, p.labels, p.values);
}

export function bucketChartItem(c: DigestCluster, title: string, labels: Record<string, string>): UIItem {
  const p = pointsFor(OPEN_BOARD_BUCKETS, c.buckets, labels);
  return barChartItem(title, p.labels, p.values);
}

export function lifecycleChartItem(c: DigestCluster, title: string, labels: Record<string, string>): UIItem {
  const p = pointsFor(LIFECYCLE_STATES, c.lifecycle, labels);
  return barChartItem(title, p.labels, p.values);
}

/** A numeric count a reason chip can append (blocked children, consecutive deterministic failures). */
export function reasonCount(reason: DigestReason): number | null {
  const params = reason.params ?? {};
  for (const key of ["children", "fails"]) {
    const v = params[key];
    if (typeof v === "number" && Number.isFinite(v)) return v;
  }
  return null;
}

export function defaultClusterKey(clusters: DigestCluster[]): string {
  return clusters[0]?.key ?? "";
}

/** Mirrors the Go overviewdigest.ClusterUngrouped sentinel for axis values with no group. */
export const CLUSTER_UNGROUPED = "ungrouped";
