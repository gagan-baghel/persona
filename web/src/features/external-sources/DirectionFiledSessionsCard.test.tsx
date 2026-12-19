// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetDirectionSessions, type DirectionDetailRead } from "../../lib/direction-sessions";
import { resetDirectionTree } from "../../lib/direction-tree";
import { reset } from "../../lib/store";
import { DirectionFiledSessionsCard } from "./DirectionFiledSessionsCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetDirectionSessions();
  resetDirectionTree();
  reset();
  vi.unstubAllGlobals();
});

describe("DirectionFiledSessionsCard", () => {
  it("renders first 5 filed sessions, expands to all N, shows standing and leader source badge", async () => {
    const detail: DirectionDetailRead = {
      id: "lead-a",
      name: "Product",
      sessions_unavailable: false,
      sessions: [
        { machine_id: "mac", session_id: "s1", title: "Session 1", source: "owner", at: "2026-12-04T09:00:00Z", state: "needs_you" },
        { machine_id: "mac", session_id: "s2", title: "Session 2", source: "leader", at: "2026-12-04T08:00:00Z", state: "working" },
        { machine_id: "mac", session_id: "s3", title: "Session 3", source: "owner", at: "2026-12-04T07:00:00Z", state: "computer_offline" },
        { machine_id: "mac", session_id: "s4", title: "Session 4", source: "owner", at: "2026-12-04T06:00:00Z", state: "not_listed" },
        { machine_id: "mac", session_id: "s5", title: "Session 5", source: "owner", at: "2026-12-04T05:00:00Z", state: "computer_removed" },
        { machine_id: "mac", session_id: "s6", title: "Session 6", source: "owner", at: "2026-12-04T04:00:00Z", state: "list_unknown" },
      ],
    };

    act(() => {
      root.render(<DirectionFiledSessionsCard id="lead-a" readDetail={() => Promise.resolve(detail)} />);
    });
    await flush();

    expect(host.querySelectorAll('[data-testid="direction-filed-session-row"]')).toHaveLength(5);
    expect(host.querySelector('[data-filed-source="leader"]')).not.toBeNull();
    expect(host.querySelector('a[href="/s/mac/s1"]')).not.toBeNull();

    const showAllBtn = host.querySelector<HTMLButtonElement>('[data-testid="direction-sessions-show-all"]')!;
    expect(showAllBtn).not.toBeNull();
    act(() => showAllBtn.click());
    await flush();

    expect(host.querySelectorAll('[data-testid="direction-filed-session-row"]')).toHaveLength(6);
    expect(host.querySelector('a[href="/s/mac/s6"]')).not.toBeNull();
  });

  it("shows honest degradation when sessions_unavailable is true", async () => {
    const detail: DirectionDetailRead = {
      id: "lead-a",
      name: "Product",
      sessions: [],
      sessions_unavailable: true,
    };

    act(() => {
      root.render(<DirectionFiledSessionsCard id="lead-a" readDetail={() => Promise.resolve(detail)} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="direction-sessions-unavailable"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="direction-filed-sessions-empty"]')).toBeNull();
  });

  it("hides row action menu on ended directions", async () => {
    const detail: DirectionDetailRead = {
      id: "lead-old",
      name: "Old project",
      ended_at: "2026-11-20T00:00:00Z",
      sessions_unavailable: false,
      sessions: [{ machine_id: "mac", session_id: "s1", title: "Archived work", source: "owner", state: "not_listed" }],
    };

    act(() => {
      root.render(<DirectionFiledSessionsCard id="lead-old" readDetail={() => Promise.resolve(detail)} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="direction-filed-ended"]')).not.toBeNull();
    const row = host.querySelector('[data-testid="direction-filed-session-row"]')!;
    expect(row.querySelector("button")).toBeNull();
  });
});
