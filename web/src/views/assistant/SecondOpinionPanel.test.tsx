// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { TaskPlan } from "../../lib/feed";
import { planContentHash, type SecondOpinionResponse } from "../../lib/second-opinion";
import SecondOpinionPanel from "./SecondOpinionPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let digests: Promise<ArrayBuffer>[] = [];

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

// The panel hashes the plan with crypto.subtle.digest, which resolves off the microtask queue, so flush() alone can
// return before a new hash lands (#27896). settle() waits inside act for every digest started so far, then for one
// macrotask so the panel's own continuation (microtasks) has set the hash, then flushes as before.
const settle = async () => {
  await act(async () => {
    await Promise.allSettled(digests);
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  await flush();
};

beforeEach(() => {
  const digest = crypto.subtle.digest.bind(crypto.subtle);
  digests = [];
  vi.spyOn(crypto.subtle, "digest").mockImplementation((...args: Parameters<SubtleCrypto["digest"]>) => {
    const pending = digest(...args);
    digests.push(pending);
    return pending;
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("SecondOpinionPanel anti-rubber-stamp and stale hash behavior", () => {
  it("renders neutral no_blocking_found with uncovered scope (no green approve) and flags stale badge after edit", async () => {
    const planV1: TaskPlan = {
      id: "plan-so-1",
      state: "open",
      conversation: "conv-1",
      tasks: [{ title: "Rollout", prompt: "Deploy v2", machine: "m1", cwd: "/repo" }],
    };
    const hashV1 = await planContentHash(planV1.id, planV1.tasks);
    const response: SecondOpinionResponse = {
      opinion_id: "so_1",
      kind: "plan",
      plan_id: planV1.id,
      outcome: "no_blocking_found",
      summary: "No blocking issues found in the submitted steps.",
      findings: [],
      uncovered_scope: ["Production database load was not inspected."],
      content_hash: hashV1,
      report_markdown: "",
      provider: "launcher.reviewer",
      model: "review-model",
      cached: false,
      advisory_only: true,
      quota: { direction_id: "dir-1", used: 1, limit: 10, resets_at: "2026-12-07T00:00:00Z" },
    };

    const requests: { url: string; body: Record<string, unknown> }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url: String(url), body: JSON.parse(String(init?.body ?? "{}")) });
      return new Response(JSON.stringify(response), { status: 200, headers: { "Content-Type": "application/json" } });
    }));

    act(() => root.render(<SecondOpinionPanel kind="plan" plan={planV1} />));
    await flush();

    expect(requests).toHaveLength(1);
    expect(requests[0]!.url).toContain("/modules/second-opinion/review");
    const outcomeBadge = host.querySelector("[data-second-opinion-outcome='no_blocking_found']");
    expect(outcomeBadge).not.toBeNull();
    expect(outcomeBadge!.className).not.toContain("green");
    expect(host.innerHTML).not.toContain("bg-green");
    expect(host.innerHTML).not.toContain("text-green");
    expect(host.textContent).toContain(t("assistant-second-opinion.outcome_no_blocking"));
    expect(host.textContent).toContain("Production database load was not inspected.");
    expect(host.textContent).toContain(t("assistant-second-opinion.advisory_only"));
    expect(host.querySelector("[data-second-opinion-stale]")).toBeNull();

    // Mutate the plan task prompt -> content_hash diverges -> orange stale badge appears immediately.
    const planV2: TaskPlan = {
      ...planV1,
      tasks: [{ title: "Rollout", prompt: "Deploy v2 with migration", machine: "m1", cwd: "/repo" }],
    };
    act(() => root.render(<SecondOpinionPanel kind="plan" plan={planV2} />));
    await settle();

    const stale = host.querySelector("[data-second-opinion-stale]");
    expect(stale).not.toBeNull();
    expect(stale!.className).toContain("bg-orange-tint");
    expect(stale!.className).toContain("text-orange");
    expect(stale!.textContent).toContain(t("assistant-second-opinion.stale_badge"));

    // Clicking Re-evaluate sends force_refresh: true.
    const reEvalBtn = stale!.querySelector("button");
    expect(reEvalBtn).not.toBeNull();
    act(() => reEvalBtn!.click());
    await flush();
    expect(requests).toHaveLength(2);
    expect(requests[1]!.body.force_refresh).toBe(true);
  });

  it("renders blocking findings with evidence and what_would_change_decision", async () => {
    const planV1: TaskPlan = {
      id: "plan-so-2",
      state: "open",
      conversation: "conv-1",
      tasks: [{ title: "Schema change", prompt: "Drop column", machine: "m1", cwd: "/repo" }],
    };
    const hashV1 = await planContentHash(planV1.id, planV1.tasks);
    const response: SecondOpinionResponse = {
      opinion_id: "so_2",
      kind: "plan",
      plan_id: planV1.id,
      outcome: "blocking_found",
      summary: "Destructive migration lacks backup step.",
      findings: [{
        severity: "blocking",
        title: "Missing rollback",
        detail: "Dropping a column without backfill cannot be undone.",
        evidence_ref: "Task 1: Drop column",
        what_would_change_decision: "Add a two-phase expand/contract migration.",
      }],
      uncovered_scope: ["Migration table row count unknown."],
      content_hash: hashV1,
      report_markdown: "",
      provider: "launcher.reviewer",
      model: "review-model",
      cached: true,
      advisory_only: true,
      quota: { direction_id: "dir-1", used: 2, limit: 10, resets_at: "2026-12-07T00:00:00Z" },
    };

    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(response), { status: 200, headers: { "Content-Type": "application/json" } })));

    act(() => root.render(<SecondOpinionPanel kind="plan" plan={planV1} />));
    await flush();

    expect(host.querySelector("[data-second-opinion-outcome='blocking_found']")).not.toBeNull();
    expect(host.querySelector("[data-second-opinion-finding='blocking']")).not.toBeNull();
    expect(host.textContent).toContain("Missing rollback");
    expect(host.textContent).toContain("Task 1: Drop column");
    expect(host.textContent).toContain("Add a two-phase expand/contract migration.");
  });

  it("cancels superseded slow responses, disables stale button while loading, and resets on target switch", async () => {
    const plan1: TaskPlan = {
      id: "plan-race-1",
      state: "open",
      conversation: "conv-1",
      tasks: [{ title: "Step A", prompt: "Original", machine: "m1", cwd: "/repo" }],
    };
    const plan1Edited: TaskPlan = {
      ...plan1,
      tasks: [{ title: "Step A", prompt: "Edited", machine: "m1", cwd: "/repo" }],
    };
    const plan2: TaskPlan = {
      id: "plan-race-2",
      state: "open",
      conversation: "conv-1",
      tasks: [{ title: "Step B", prompt: "Other plan", machine: "m1", cwd: "/repo" }],
    };
    const hash1 = await planContentHash(plan1.id, plan1.tasks);
    const hash1Edited = await planContentHash(plan1Edited.id, plan1Edited.tasks);
    const hash2 = await planContentHash(plan2.id, plan2.tasks);

    const pending: { resolve: (r: Response) => void; signal?: AbortSignal | null; body: Record<string, unknown> }[] = [];
    vi.stubGlobal("fetch", vi.fn((_url: string, init?: RequestInit) => new Promise<Response>((resolve) => {
      pending.push({
        resolve,
        signal: init?.signal,
        body: JSON.parse(String(init?.body ?? "{}")),
      });
    })));

    const makeResp = (id: string, planId: string, summary: string, contentHash: string): Response =>
      new Response(JSON.stringify({
        opinion_id: id,
        kind: "plan",
        plan_id: planId,
        outcome: "no_blocking_found",
        summary,
        findings: [],
        uncovered_scope: ["runtime"],
        content_hash: contentHash,
        report_markdown: "",
        provider: "launcher.reviewer",
        model: "review-model",
        cached: false,
        advisory_only: true,
        quota: { direction_id: "dir-1", used: 1, limit: 10, resets_at: "2026-12-07T00:00:00Z" },
      } satisfies SecondOpinionResponse), { status: 200, headers: { "Content-Type": "application/json" } });

    act(() => root.render(<SecondOpinionPanel kind="plan" plan={plan1} />));
    await flush();
    expect(pending).toHaveLength(1);
    pending[0]!.resolve(makeResp("so_r1", plan1.id, "Initial review v1", hash1));
    await flush();
    expect(host.querySelector("[data-second-opinion-summary]")?.textContent).toBe("Initial review v1");

    // Edit plan1 -> stale banner appears; click Re-evaluate -> stale button disables while loading.
    act(() => root.render(<SecondOpinionPanel kind="plan" plan={plan1Edited} />));
    await settle();
    const staleBtn = host.querySelector<HTMLButtonElement>("[data-second-opinion-stale] button")!;
    expect(staleBtn).not.toBeNull();
    expect(staleBtn.disabled).toBe(false);
    act(() => staleBtn.click());
    await flush();
    expect(pending).toHaveLength(2);
    expect(host.querySelector<HTMLButtonElement>("[data-second-opinion-stale] button")?.disabled).toBe(true);

    // Switch target to plan2 while request #2 is still in flight: request #2 must be aborted, old opinion cleared, request #3 started.
    act(() => root.render(<SecondOpinionPanel kind="plan" plan={plan2} />));
    await flush();
    expect(pending[1]!.signal?.aborted).toBe(true);
    expect(pending).toHaveLength(3);
    expect(host.querySelector("[data-second-opinion-summary]")).toBeNull();

    // Resolve newer request #3 first, then resolve stale request #2 late: UI must keep #3 and never revert to #2.
    pending[2]!.resolve(makeResp("so_r3", plan2.id, "Fresh review for plan2", hash2));
    await flush();
    expect(host.querySelector("[data-second-opinion-summary]")?.textContent).toBe("Fresh review for plan2");

    pending[1]!.resolve(makeResp("so_r2_late", plan1.id, "Stale late review from plan1", hash1Edited));
    await flush();
    expect(host.querySelector("[data-second-opinion-summary]")?.textContent).toBe("Fresh review for plan2");
  });
});
