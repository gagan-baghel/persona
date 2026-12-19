// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ExternalBinding } from "../../features/external-sources/api";
import { clearTaskCache, taskID, taskManagerID, type TaskDetailsResponse } from "../../features/tasks";
import { settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { Toasts } from "../../ui/atoms";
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

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  clearTaskCache();
  settleRosterDefault();
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Home", online: true, tasks_contracts_v1: true }] });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setRoster(null);
  clearTaskCache();
  vi.unstubAllGlobals();
});

describe("TaskDetailView Tier-2 inbox_item & external source bindings (#22810 P4-20d)", () => {
  it("renders inbox_item snapshot with unlink action and external bindings with following/paused badge and pause/resume/unbind controls", async () => {
    let bindings: ExternalBinding[] = [
      {
        id: "bind_pr_22810",
        target_kind: "todo",
        target_id: "todo_p420d",
        external_ref: {
          provider: "github",
          container: { kind: "repository", id: "nwverse/persona" },
          item: { kind: "pull_request", id: "22810" },
        },
        policy: { mode: "realtime", action_role: "owner" },
      },
      {
        id: "bind_chat_team",
        target_kind: "todo",
        target_id: "todo_p420d",
        external_ref: {
          provider: "lark",
          container: { kind: "chat", id: "oc_release_room" },
        },
        policy: { mode: "realtime", action_role: "owner" },
      },
    ];

    let links: NonNullable<TaskDetailsResponse["links"]> = [
      {
        id: "lk_pr_22810",
        kind: "github_pr",
        external_ref: "nwverse/persona#22810",
        role: "delivery",
        delivery_state: "open",
        label: "Web Inbox task linking UI",
        url: "https://github.com/nwverse/persona/pull/22810",
        created_at: "2026-12-05T00:00:00Z",
        updated_at: "2026-12-05T00:00:00Z",
      },
      {
        id: "lk_inbox_snapshot",
        kind: "inbox_item",
        external_ref: "inbox:lark:oc_release_room:9001",
        role: "context",
        label: "PM sign-off on linking UX",
        created_at: "2026-12-05T00:00:00Z",
        updated_at: "2026-12-05T00:00:00Z",
      },
    ];

    const calls: { method: string; path: string; body?: unknown }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const url = new URL(input, location.origin);
        const method = init?.method ?? "GET";
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method, path: url.pathname, body });

        if (url.pathname === "/api/v1/tasks/todo_p420d") {
          const detail: TaskDetailsResponse = {
            task: {
              id: taskID("todo_p420d"),
              manager: taskManagerID("assistant"),
              title: "Deliver Inbox task linking UI",
              notes: "Track Inbox integration.",
              phase: "working",
              created_at: "2026-12-05T00:00:00Z",
              updated_at: "2026-12-05T00:00:00Z",
              done_at: null,
              quiet: false,
              agents: [],
            },
            criteria: [],
            rounds: [],
            decisions: [],
            links,
            gates: [],
            handoffs: [],
          };
          return Response.json(detail);
        }
        if (url.pathname === "/api/v1/tasks/todo_p420d/timeline") {
          return Response.json({ id: "todo_p420d", manager: "assistant", events: [] });
        }
        if (url.pathname === "/api/v1/assistant/external-source-bindings" && method === "GET") {
          return Response.json({ bindings });
        }
        if (url.pathname.startsWith("/api/v1/assistant/external-source-bindings/") && method === "PUT") {
          const id = decodeURIComponent(url.pathname.split("/").pop()!);
          const updated: ExternalBinding = { id, ...(body as Omit<ExternalBinding, "id">) };
          bindings = bindings.map((b) => (b.id === id ? updated : b));
          return Response.json(updated);
        }
        if (url.pathname.startsWith("/api/v1/assistant/external-source-bindings/") && method === "DELETE") {
          const id = decodeURIComponent(url.pathname.split("/").pop()!);
          bindings = bindings.filter((b) => b.id !== id);
          return new Response(null, { status: 204 });
        }
        if (url.pathname.startsWith("/api/v1/tasks/todo_p420d/inbox-items/") && method === "DELETE") {
          links = links.filter((lk) => lk.id !== "lk_inbox_snapshot");
          return new Response(null, { status: 204 });
        }
        return Response.json({});
      }),
    );

    act(() => {
      root.render(
        <>
          <TaskDetailView taskId="todo_p420d" manager="assistant" />
          <Toasts />
        </>,
      );
    });
    await flush();

    // 1. PR row displays Following badge and Pause / Unbind controls
    const repoItem = host.querySelector<HTMLElement>('[data-testid="task-links-repo-item"]')!;
    expect(repoItem).not.toBeNull();
    const prBadge = repoItem.querySelector<HTMLElement>('[data-testid="task-binding-status"]')!;
    expect(prBadge.getAttribute("data-binding-state")).toBe("following");
    expect(prBadge.textContent).toContain("持续跟进中");

    // Pause PR follow-up -> PUT with mode: "off" -> pill flips to 已暂停
    await act(async () => repoItem.querySelector<HTMLButtonElement>('[data-testid="task-binding-toggle"]')!.click());
    await flush();
    expect(calls.some((c) => c.method === "PUT" && c.path === "/api/v1/assistant/external-source-bindings/bind_pr_22810" && (c.body as ExternalBinding).policy.mode === "off")).toBe(true);
    expect(repoItem.querySelector('[data-testid="task-binding-status"]')?.getAttribute("data-binding-state")).toBe("paused");
    expect(repoItem.querySelector('[data-testid="task-binding-status"]')?.textContent).toContain("已暂停");

    // Resume PR follow-up -> PUT with mode: "realtime" -> pill flips back to 持续跟进中
    await act(async () => repoItem.querySelector<HTMLButtonElement>('[data-testid="task-binding-toggle"]')!.click());
    await flush();
    expect(repoItem.querySelector('[data-testid="task-binding-status"]')?.getAttribute("data-binding-state")).toBe("following");

    // 2. Other items contain inbox_item snapshot card AND bound lark_chat card
    const otherItems = [...host.querySelectorAll<HTMLElement>('[data-testid="task-links-other-item"]')];
    expect(otherItems.map((el) => el.getAttribute("data-source-type"))).toEqual(["inbox_item", "lark_chat"]);
    expect(otherItems[0]!.textContent).toContain("收件箱消息");
    expect(otherItems[0]!.textContent).toContain("PM sign-off on linking UX");

    // Unlink inbox_item calls DELETE /api/v1/tasks/todo_p420d/inbox-items/...
    const unlinkInboxBtn = otherItems[0]!.querySelector<HTMLButtonElement>('button[aria-label="解除收件箱消息关联"]')!;
    expect(unlinkInboxBtn).not.toBeNull();
    await act(async () => unlinkInboxBtn.click());
    await flush();
    expect(calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/tasks/todo_p420d/inbox-items/lark%3Aoc_release_room%3A9001")).toBe(true);

    // 3. Unbind bound lark_chat calls DELETE /api/v1/assistant/external-source-bindings/bind_chat_team
    const larkRow = host.querySelector<HTMLElement>('[data-testid="task-links-other-item"][data-source-type="lark_chat"]')!;
    await act(async () => larkRow.querySelector<HTMLButtonElement>('[data-testid="task-binding-unbind"]')!.click());
    await flush();
    expect(calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/assistant/external-source-bindings/bind_chat_team")).toBe(true);
    expect(host.querySelector('[data-testid="task-links-other-item"][data-source-type="lark_chat"]')).toBeNull();
  });

  it("renders persisted concrete mail/Lark entity names and meta.detail without exposing mail thread hashes (#24225 P4-24b)", async () => {
    const mailBinding: ExternalBinding = {
      id: "bind_mail_1",
      target_kind: "todo",
      target_id: "todo_p424b",
      external_ref: {
        provider: "mail",
        channel: "work@example.com",
        container: { kind: "mailbox", id: "INBOX" },
        item: { kind: "thread", id: "7f4a2c8e9b10" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const larkBinding: ExternalBinding = {
      id: "bind_lark_1",
      target_kind: "todo",
      target_id: "todo_p424b",
      external_ref: {
        provider: "lark",
        container: { kind: "chat", id: "oc_release" },
        item: { kind: "thread", id: "omt_500" },
      },
      policy: { mode: "off", action_role: "owner" },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const url = new URL(input, location.origin);
        if (url.pathname === "/api/v1/tasks/todo_p424b") {
          const detail: TaskDetailsResponse = {
            task: {
              id: taskID("todo_p424b"),
              manager: taskManagerID("assistant"),
              title: "Coordinate Q3 rollout",
              notes: "Track email and Lark follow-ups.",
              phase: "working",
              created_at: "2026-12-06T00:00:00Z",
              updated_at: "2026-12-06T00:00:00Z",
              done_at: null,
              quiet: false,
              agents: [],
            },
            criteria: [],
            rounds: [],
            decisions: [],
            links: [
              {
                id: "lk_bind_mail_1",
                kind: "external_binding",
                external_ref: "binding:bind_mail_1",
                role: "context",
                label: "Q3 Roadmap Review",
                meta: { binding_id: "bind_mail_1", external_ref: mailBinding.external_ref, detail: "work@example.com · INBOX" },
                created_at: "2026-12-06T00:00:00Z",
                updated_at: "2026-12-06T00:00:00Z",
              },
              {
                id: "lk_bind_lark_1",
                kind: "external_binding",
                external_ref: "binding:bind_lark_1",
                role: "context",
                label: "发布窗口确认",
                meta: { binding_id: "bind_lark_1", external_ref: larkBinding.external_ref, detail: "Release Team" },
                created_at: "2026-12-06T00:00:00Z",
                updated_at: "2026-12-06T00:00:00Z",
              },
            ],
            gates: [],
            handoffs: [],
          };
          return Response.json(detail);
        }
        if (url.pathname === "/api/v1/tasks/todo_p424b/timeline") {
          return Response.json({ id: "todo_p424b", manager: "assistant", events: [] });
        }
        if (url.pathname === "/api/v1/assistant/external-source-bindings") {
          return Response.json({ bindings: [mailBinding, larkBinding] });
        }
        return Response.json({});
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_p424b" manager="assistant" />));
    await flush();

    const mailRow = host.querySelector<HTMLElement>('[data-testid="task-links-other-item"][data-source-type="mail"]')!;
    expect(mailRow).not.toBeNull();
    expect(mailRow.querySelector('[data-source-icon]')?.getAttribute("data-source-icon")).toBe("mail");
    expect(mailRow.textContent).toContain("Q3 Roadmap Review");
    expect(mailRow.querySelector('[data-testid="task-links-other-detail"]')?.textContent).toBe("work@example.com · INBOX");
    expect(mailRow.textContent).not.toContain("7f4a2c8e9b10");

    const larkRow = host.querySelector<HTMLElement>('[data-testid="task-links-other-item"][data-source-type="lark_chat"]')!;
    expect(larkRow).not.toBeNull();
    expect(larkRow.textContent).toContain("发布窗口确认");
    expect(larkRow.querySelector('[data-testid="task-links-other-detail"]')?.textContent).toBe("Release Team");
    expect(larkRow.textContent).not.toContain("oc_release");
    expect(larkRow.textContent).not.toContain("omt_500");
  });
});
