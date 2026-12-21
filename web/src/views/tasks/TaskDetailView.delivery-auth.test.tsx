// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import {
  clearTaskCache,
  taskID,
  taskManagerID,
  type TaskDetailsResponse,
} from "../../features/tasks";
import { settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { applyCompleteSessions, reset } from "../../lib/store";
import { TaskDetailView } from "./TaskDetailView";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const AT = "2026-12-16T10:00:00Z";
const PR_URL = "https://github.com/org/app/pull/42";

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

let host: HTMLDivElement;
let root: Root;

function makeDetail(over: Partial<TaskDetailsResponse["task"]> = {}): TaskDetailsResponse {
  return {
    task: {
      id: taskID("t1"),
      manager: taskManagerID("m1"),
      title: "Ship release fix",
      notes: "Merged PR waiting to close.",
      phase: "pending_review",
      created_at: AT,
      updated_at: AT,
      done_at: null,
      quiet: false,
      agents: [],
      ...over,
    } as TaskDetailsResponse["task"],
    criteria: [],
    rounds: [],
    decisions: [],
    links: [],
    gates: [],
  };
}

function stubTaskFetch(detail: TaskDetailsResponse) {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input).split("?")[0];
    if (path.endsWith(`/tasks/${detail.task.id}`)) return Response.json(detail);
    if (path.endsWith(`/tasks/${detail.task.id}/timeline`)) return Response.json({ events: [] });
    if (path.includes("/external-bindings")) return Response.json({ bindings: [] });
    return Response.json({});
  }));
}

beforeEach(async () => {
  await initI18n("en");
  reset();
  clearTaskCache();
  settleRosterDefault();
  setRoster({ default: "m1", managers: [{ id: "m1", name: "Home", online: true, tasks_contracts_v1: true }] });
  history.replaceState(null, "", "/tasks?id=t1");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setRoster(null);
  clearTaskCache();
  reset();
  history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

describe("TaskDetailView pr_read_failed GitHub auth notice", () => {
  it("renders amber notice for supervision.check.delivery_verification and jumps to Automation and GitHub authentication", async () => {
    const detail = makeDetail({
      supervision: {
        supervisor: "s1",
        state: "pending_review",
        check: {
          delivery_verification: {
            schema_version: 1,
            checked_at: AT,
            checks: [
              {
                kind: "pr",
                status: "unverified",
                reason: "pr_read_failed",
                summary: "PR status was not checked: GitHub authentication unavailable",
                url: PR_URL,
                subject: PR_URL,
              },
            ],
          },
        },
      },
    });
    stubTaskFetch(detail);

    await act(async () => root.render(<TaskDetailView taskId="t1" manager="m1" canWrite />));
    await flush();

    const notice = host.querySelector('[data-testid="task-delivery-auth-notice"]');
    expect(notice).not.toBeNull();
    expect(notice?.textContent).toContain(t("tasks-core.delivery_pr_auth_title"));
    expect(notice?.textContent).toContain(t("tasks-core.delivery_pr_auth_body"));

    const automationBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-delivery-auth-automation"]');
    const reposBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-delivery-auth-repositories"]');
    expect(automationBtn).not.toBeNull();
    expect(reposBtn).not.toBeNull();

    expect(reposBtn?.textContent).toContain(t("tasks-core.delivery_pr_auth_open_connector"));

    await act(async () => automationBtn!.click());
    expect(location.pathname + location.search + location.hash).toBe("/settings?tab=automation#delivery-gate");

    await act(async () => reposBtn!.click());
    expect(location.pathname + location.search + location.hash).toBe("/settings?tab=integrations&integration=builtin%3Agithub");
  });

  it("renders notice from task.check.delivery_verification and scopes manager query on multi-assistant hubs", async () => {
    setRoster({
      default: "m1",
      managers: [
        { id: "m1", name: "Home", online: true, tasks_contracts_v1: true },
        { id: "m2", name: "Work", online: true, tasks_contracts_v1: true },
      ],
    });
    const detail = makeDetail({
      manager: taskManagerID("m2"),
      check: {
        verdict: "undelivered",
        at: AT,
        delivery_verification: {
          schema_version: 1,
          checked_at: AT,
          checks: [
            {
              kind: "pr",
              status: "unverified",
              reason: "pr_read_failed",
              summary: "PR status was not checked: GitHub authentication unavailable",
              url: PR_URL,
            },
          ],
        },
      },
    });
    stubTaskFetch(detail);

    await act(async () => root.render(<TaskDetailView taskId="t1" manager="m2" canWrite />));
    await flush();

    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="task-delivery-auth-automation"]')!.click());
    expect(location.pathname + location.search + location.hash).toBe("/settings?tab=automation&manager=m2#delivery-gate");

    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="task-delivery-auth-repositories"]')!.click());
    expect(location.pathname + location.search + location.hash).toBe("/settings?tab=integrations&manager=m2&integration=builtin%3Agithub%40m2");
  });

  it("hides the blocking notice when this assistant has delivery_gate off", async () => {
    applyCompleteSessions([{ machine_id: "m", session_id: "s" } as never], [], {
      assistant: { manager: "m1", machine_id: "m", delivery_gate: "off", conversations: [] },
    });
    stubTaskFetch(makeDetail({
      check: {
        verdict: "undelivered",
        at: AT,
        delivery_verification: {
          checks: [{ kind: "pr", status: "unverified", reason: "pr_read_failed", summary: "GitHub authentication unavailable", url: PR_URL }],
        },
      },
    }));

    await act(async () => root.render(<TaskDetailView taskId="t1" manager="m1" canWrite />));
    await flush();

    expect(host.querySelector('[data-testid="task-delivery-auth-notice"]')).toBeNull();
  });

  it("does not show the GitHub auth notice for unmerged PR mismatches or non-auth unverified checks", async () => {
    for (const check of [
      { kind: "pr", status: "mismatch", reason: "pr_not_merged", summary: "The closeout says merged=yes, but the PR is open.", url: PR_URL },
      { kind: "pr", status: "unverified", reason: "pr_read_failed", summary: "GitHub request timed out.", url: PR_URL },
      { kind: "pr", status: "unverified", reason: "pr_read_failed", summary: "GitHub returned 503.", url: PR_URL },
      { kind: "pr", status: "unverified", reason: "no_linked_pr", summary: "No pull request was linked to this result." },
      { kind: "pr", status: "unverified", reason: "pr_state_unknown", summary: "The code host returned no usable PR state.", url: PR_URL },
      { kind: "pr", status: "unverified", reason: "host_not_connected", summary: "This code platform was not verified.", url: "https://git.example.com/org/app/-/merge_requests/3" },
    ]) {
      clearTaskCache();
      const detail = makeDetail({
        check: {
          verdict: "undelivered",
          at: AT,
          delivery_verification: { schema_version: 1, checked_at: AT, checks: [check] },
        },
      });
      stubTaskFetch(detail);

      await act(async () => root.render(<TaskDetailView taskId="t1" manager="m1" canWrite />));
      await flush();

      expect(host.querySelector('[data-testid="task-delivery-auth-notice"]'), JSON.stringify(check)).toBeNull();
    }
  });
});
