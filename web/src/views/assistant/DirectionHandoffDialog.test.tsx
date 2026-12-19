// @vitest-environment jsdom
// Tests for DirectionHandoffDialog (#32597):
// - Confirmation flow calls POST /api/v1/assistant/directions/{id}/handoff with summary + archive defaults,
//   refreshes assistant/direction state, navigates to the replacement conversation, and announces carried vs plain toast
// - Single-flight guard prevents duplicate handoff requests on rapid clicks
// - Friendly inline error handling for 409 busy, 404 unsupported server, 404 inactive direction, and generic failures
// - Refresh failure enters Retry state and retries refresh/navigation without re-sending handoff
// - Unmount and scope-switch fencing drop stale async resolutions
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { ApiError } from "../../lib/api";
import type { DirectionHandoffRequest, DirectionHandoffResponse } from "../../lib/direction-handoff";
import type { Route } from "../../lib/router";
import type { Session } from "../../lib/types";
import { DirectionHandoffDialog } from "./DirectionHandoffDialog";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const SESSION: Session = {
  machine_id: "hub",
  session_id: "dir-old-1",
  title: "Release Rollout",
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
};

const RECEIPT: DirectionHandoffResponse = {
  ok: true,
  old_conversation_id: "dir-old-1",
  new_conversation_id: "dir-new-2",
  machine_id: "hub-2",
  carried: true,
  archived: true,
  transferred_todos: 2,
  direction_name: "Release Rollout",
};

beforeEach(async () => {
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  await initI18n("zh-Hans");
});

describe("DirectionHandoffDialog (#32597)", () => {
  it("confirms handoff with summary+archive defaults, refreshes, navigates to the new direction, and toasts", async () => {
    const requests: Array<{ id: string; req: DirectionHandoffRequest }> = [];
    const navigated: Route[] = [];
    const notices: Array<{ text: string; tone: string }> = [];
    const onClose = vi.fn();
    const refresh = vi.fn(async () => {});

    act(() => {
      root.render(
        <DirectionHandoffDialog
          open
          session={SESSION}
          onClose={onClose}
          deps={{
            handoff: async (id, req) => {
              requests.push({ id, req });
              return RECEIPT;
            },
            refresh,
            navigate: (to) => navigated.push(to),
            notify: (text, tone) => notices.push({ text, tone }),
          }}
        />,
      );
    });
    await flush();

    expect(document.body.textContent).toContain(t("direction-sessions.handoff_title"));
    expect(document.body.textContent).toContain("Release Rollout");
    expect(document.body.textContent).toContain(t("direction-sessions.handoff_body"));

    const confirmBtn = document.querySelector<HTMLButtonElement>("[data-direction-handoff-confirm]")!;
    await act(async () => {
      confirmBtn.click();
      await Promise.resolve();
    });
    await flush();

    expect(requests).toEqual([{ id: "dir-old-1", req: { carry: "summary", old_conversation: "archive" } }]);
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(navigated).toHaveLength(1);
    expect(navigated[0]).toMatchObject({ name: "persona", mid: "hub-2", sid: "dir-new-2" });
    expect(notices).toEqual([{ text: t("direction-sessions.handoff_done_carried"), tone: "ok" }]);
  });

  it("announces the non-carried toast when the server reports carried=false", async () => {
    const notices: Array<{ text: string; tone: string }> = [];
    act(() => {
      root.render(
        <DirectionHandoffDialog
          open
          session={SESSION}
          onClose={() => {}}
          deps={{
            handoff: async () => ({ ...RECEIPT, carried: false }),
            refresh: async () => {},
            navigate: () => {},
            notify: (text, tone) => notices.push({ text, tone }),
          }}
        />,
      );
    });
    await flush();

    await act(async () => {
      document.querySelector<HTMLButtonElement>("[data-direction-handoff-confirm]")!.click();
      await Promise.resolve();
    });
    await flush();

    expect(notices).toEqual([{ text: t("direction-sessions.handoff_done"), tone: "ok" }]);
  });

  it("prevents duplicate handoff submissions on rapid double click", async () => {
    let resolveHandoff!: (value: DirectionHandoffResponse) => void;
    const handoff = vi.fn(
      () => new Promise<DirectionHandoffResponse>((resolve) => { resolveHandoff = resolve; }),
    );
    act(() => {
      root.render(
        <DirectionHandoffDialog
          open
          session={SESSION}
          onClose={() => {}}
          deps={{ handoff, refresh: async () => {}, navigate: () => {}, notify: () => {} }}
        />,
      );
    });
    await flush();

    const confirmBtn = document.querySelector<HTMLButtonElement>("[data-direction-handoff-confirm]")!;
    act(() => {
      confirmBtn.click();
      confirmBtn.click();
    });
    expect(handoff).toHaveBeenCalledTimes(1);

    await act(async () => {
      resolveHandoff(RECEIPT);
      await Promise.resolve();
    });
    await flush();
    expect(handoff).toHaveBeenCalledTimes(1);
  });

  it("maps busy, unsupported-server, inactive-direction, and generic errors to plain inline alerts", async () => {
    const cases: Array<{ err: unknown; want: string }> = [
      {
        err: new ApiError(409, "direction conversation is currently working or compacting", { code: "conversation_busy" }, true),
        want: t("direction-sessions.handoff_busy"),
      },
      {
        err: new ApiError(404, "404 page not found", {}, false),
        want: t("direction-sessions.not_available"),
      },
      {
        err: new ApiError(404, "no active conversation-backed direction with this id", { error: "no active conversation-backed direction with this id" }, true),
        want: t("direction-sessions.handoff_not_found"),
      },
      {
        err: new Error("temporary network issue"),
        want: t("direction-sessions.handoff_failed", { error: "temporary network issue" }),
      },
    ];

    for (const tc of cases) {
      const onClose = vi.fn();
      act(() => {
        root.render(
          <DirectionHandoffDialog
            open
            session={SESSION}
            scopeKey={tc.want}
            onClose={onClose}
            deps={{
              handoff: async () => { throw tc.err; },
              refresh: async () => {},
              navigate: () => {},
              notify: () => {},
            }}
          />,
        );
      });
      await flush();

      await act(async () => {
        document.querySelector<HTMLButtonElement>("[data-direction-handoff-confirm]")!.click();
        await Promise.resolve();
      });
      await flush();

      expect(onClose).not.toHaveBeenCalled();
      expect(document.querySelector('[role="alert"]')?.textContent).toBe(tc.want);
    }
  });

  it("retries refresh without re-posting handoff when refresh fails after a successful handoff", async () => {
    const handoff = vi.fn(async () => RECEIPT);
    let refreshCount = 0;
    const refresh = vi.fn(async () => {
      refreshCount += 1;
      if (refreshCount === 1) throw new Error("offline");
    });
    const navigated: Route[] = [];
    const onClose = vi.fn();

    act(() => {
      root.render(
        <DirectionHandoffDialog
          open
          session={SESSION}
          onClose={onClose}
          deps={{
            handoff,
            refresh,
            navigate: (to) => navigated.push(to),
            notify: () => {},
          }}
        />,
      );
    });
    await flush();

    await act(async () => {
      document.querySelector<HTMLButtonElement>("[data-direction-handoff-confirm]")!.click();
      await Promise.resolve();
    });
    await flush();

    expect(handoff).toHaveBeenCalledTimes(1);
    expect(onClose).not.toHaveBeenCalled();
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("offline");
    const retryBtn = document.querySelector<HTMLButtonElement>("[data-direction-handoff-retry]")!;
    expect(retryBtn).not.toBeNull();

    await act(async () => {
      retryBtn.click();
      await Promise.resolve();
    });
    await flush();

    expect(handoff).toHaveBeenCalledTimes(1);
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(navigated[0]).toMatchObject({ name: "persona", sid: "dir-new-2" });
  });

  it("fences stale handoff completion after scope change or unmount", async () => {
    let resolveHandoff!: (value: DirectionHandoffResponse) => void;
    const refresh = vi.fn(async () => {});
    const navigated: Route[] = [];
    const onClose = vi.fn();

    act(() => {
      root.render(
        <DirectionHandoffDialog
          open
          session={SESSION}
          scopeKey="scope-a"
          onClose={onClose}
          deps={{
            handoff: () => new Promise<DirectionHandoffResponse>((resolve) => { resolveHandoff = resolve; }),
            refresh,
            navigate: (to) => navigated.push(to),
            notify: () => {},
          }}
        />,
      );
    });
    await flush();

    act(() => {
      document.querySelector<HTMLButtonElement>("[data-direction-handoff-confirm]")!.click();
    });

    // Switch session scope before the in-flight handoff resolves.
    act(() => {
      root.render(
        <DirectionHandoffDialog
          open
          session={{ ...SESSION, session_id: "dir-other" }}
          scopeKey="scope-b"
          onClose={onClose}
          deps={{
            handoff: async () => RECEIPT,
            refresh,
            navigate: (to) => navigated.push(to),
            notify: () => {},
          }}
        />,
      );
    });
    await flush();

    await act(async () => {
      resolveHandoff(RECEIPT);
      await Promise.resolve();
    });
    await flush();

    expect(refresh).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
    expect(navigated).toEqual([]);
  });
});
