// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { OverviewDigest } from "./digest-types";
import {
  AGE_BUCKETS,
  CLUSTER_UNGROUPED,
  ageChartItem,
  barChartItem,
  bucketChartItem,
  defaultClusterKey,
  digestRoute,
  durationPart,
  kindKey,
  lifecycleChartItem,
  reasonCount,
  reasonKey,
} from "./digest-model";

const labels = {
  buckets: { needs_you: "Needs you", in_progress: "In progress", done: "Done" },
  ages: { lt_1d: "<1d", d1_7: "1-7d", d7_30: "7-30d", gt_30d: ">30d" },
  lifecycle: { active: "Active", expired: "Expired" },
};

describe("reasonKey", () => {
  it("maps every stable Go code to its catalog key", () => {
    for (const code of [
      "owner_decision_waiting_age",
      "acceptance_waiting_age",
      "irreversible",
      "overdue",
      "lifecycle_expired",
      "lifecycle_needs_recheck",
      "recipient_invalid",
      "blocks_children",
      "p0_card",
      "p1_card",
      "priority_high",
      "deterministic_backoff",
    ]) {
      expect(reasonKey(code)).toBe(`overview-digest.reason_${code}`);
    }
  });

  it("falls back to the unknown-signal key for codes a newer manager adds", () => {
    expect(reasonKey("some_future_code")).toBe("overview-digest.reason_unknown");
  });
});

describe("kindKey", () => {
  it("maps the five kinds and defaults unknown to todo", () => {
    expect(kindKey("ask")).toBe("overview-digest.kind_ask");
    expect(kindKey("acceptance")).toBe("overview-digest.kind_acceptance");
    expect(kindKey("decision")).toBe("overview-digest.kind_decision");
    expect(kindKey("task")).toBe("overview-digest.kind_task");
    expect(kindKey("todo")).toBe("overview-digest.kind_todo");
    expect(kindKey(undefined)).toBe("overview-digest.kind_todo");
    expect(kindKey("weird")).toBe("overview-digest.kind_todo");
  });
});

describe("durationPart", () => {
  it("picks the largest whole unit", () => {
    expect(durationPart(0)).toEqual({ key: "overview-digest.duration_seconds", count: 0 });
    expect(durationPart(45)).toEqual({ key: "overview-digest.duration_seconds", count: 45 });
    expect(durationPart(90)).toEqual({ key: "overview-digest.duration_minutes", count: 1 });
    expect(durationPart(3600 * 23)).toEqual({ key: "overview-digest.duration_hours", count: 23 });
    expect(durationPart(3600 * 26)).toEqual({ key: "overview-digest.duration_days", count: 1 });
    expect(durationPart(86400 * 3 + 10)).toEqual({ key: "overview-digest.duration_days", count: 3 });
    expect(durationPart(undefined).count).toBe(0);
  });
});

describe("digestRoute", () => {
  it("links todo/ask/acceptance/decision items to the to-do detail", () => {
    expect(digestRoute({ id: "todo_ask_1", kind: "ask", deep_link: { todo_id: "todo_ask_1" } })).toEqual({
      name: "todos",
      id: "todo_ask_1",
    });
    expect(digestRoute({ id: "todo_verify_1", kind: "acceptance", deep_link: { todo_id: "todo_verify_1" } })).toEqual({
      name: "todos",
      id: "todo_verify_1",
    });
  });

  it("links task items and task deep links to the routines page", () => {
    expect(digestRoute({ id: "t1", kind: "task", deep_link: { task_id: "t1" } })).toEqual({ name: "routines" });
    expect(digestRoute({ id: "t2", kind: "task" })).toEqual({ name: "routines" });
  });

  it("falls back to the originating conversation", () => {
    expect(digestRoute({ id: "x", deep_link: { conversation_id: "conv_1" } })).toEqual({
      name: "persona",
      sid: "conv_1",
    });
  });

  it("returns null without any hint", () => {
    expect(digestRoute({ id: "x" })).toBeNull();
  });
});

describe("chart builders", () => {
  const cluster = {
    key: "cat_eng",
    total: 6,
    buckets: { needs_you: 2, in_progress: 1, done: 3, cancelled: 4 },
    age_buckets: { lt_1d: 1, d1_7: 2, d7_30: 3 },
    lifecycle: { active: 4, expired: 2 },
  };

  it("builds a bar UIItem with aligned labels and values", () => {
    const item = barChartItem("t", ["a", "b"], [1, 2]);
    expect(item.type).toBe("chart");
    expect(item.kind).toBe("bar");
    expect(item.series?.[0].points).toEqual([
      { label: "a", value: 1 },
      { label: "b", value: 2 },
    ]);
  });

  it("age chart uses the stable bucket order and localized labels", () => {
    const item = ageChartItem(cluster, "Age", labels.ages);
    const points = item.series?.[0].points ?? [];
    expect(points.map((p) => p.label)).toEqual(["<1d", "1-7d", "7-30d"]);
    expect(points.map((p) => p.value)).toEqual([1, 2, 3]);
    expect(AGE_BUCKETS).toHaveLength(4);
  });

  it("bucket chart keeps active work separate from done/cancelled history", () => {
    const item = bucketChartItem(cluster, "State", labels.buckets);
    const points = item.series?.[0].points ?? [];
    expect(points.map((p) => p.label)).toEqual(["Needs you", "In progress"]);
    expect(points.map((p) => p.value)).toEqual([2, 1]);
    expect(points.some((p) => p.label === "Done")).toBe(false);
  });

  it("lifecycle chart maps the state counts", () => {
    const item = lifecycleChartItem(cluster, "Life", labels.lifecycle);
    const points = item.series?.[0].points ?? [];
    expect(points.map((p) => p.label)).toEqual(["Active", "Expired"]);
    expect(points.map((p) => p.value)).toEqual([4, 2]);
  });

  it("tolerates missing count maps", () => {
    const item = ageChartItem({ key: "x", total: 0 }, "Age", labels.ages);
    expect(item.series?.[0].points).toEqual([]);
  });
});

describe("reasonCount and cluster selection", () => {
  it("reads children/fails numeric params", () => {
    expect(reasonCount({ code: "blocks_children", params: { children: 4 } })).toBe(4);
    expect(reasonCount({ code: "deterministic_backoff", params: { fails: 3, active: true } })).toBe(3);
    expect(reasonCount({ code: "overdue", params: { source: "state" } })).toBeNull();
    expect(reasonCount({ code: "p0_card" })).toBeNull();
  });

  it("defaults the selected cluster to the first (server-ordered) one", () => {
    const d: OverviewDigest = { clusters: [{ key: "a", total: 1 }, { key: "b", total: 2 }] };
    expect(defaultClusterKey(d.clusters ?? [])).toBe("a");
    expect(defaultClusterKey([])).toBe("");
    expect(CLUSTER_UNGROUPED).toBe("ungrouped");
  });
});
