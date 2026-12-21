// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeAll, describe, expect, it } from "vitest";
import { receiveLive, resetLive } from "../../lib/live";
import type { Step } from "../../lib/turns";
import type { WorkGroupNode } from "../../lib/work-groups";
import { turnCapsule } from "./TurnStatusCapsule";
import { WorkGroup, type WorkProps } from "./WorkGroup";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(async () => {
  await turnCapsule.load();
});
afterEach(() => resetLive());

const thought: Step = { kind: "thinking", id: "th#0", item: { id: "th#0", seq: 1, role: "assistant", kind: "thinking", text: "Checking" } };
const group = (live: boolean): WorkGroupNode => ({ kind: "group", id: `work-${live}`, children: [{ kind: "step", step: thought }], live, startedAt: Date.now() });
const props: WorkProps = { mid: "m", sid: "s", scope: "t:", expandFold: async () => {}, agentStatus: () => "completed", liveLabel: "正在回复…" };
const retry = { retry_error: "stream reading error: unexpected EOF", retry_attempt: 2 };

function mount(p: WorkProps, g = group(true)) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() => root.render(<WorkGroup g={g} p={p} />));
  return {
    text: () => host.textContent ?? "",
    // the steps done and the time: "narrow" while they give way to the retry in a narrow column (turn-capsule.css)
    yields: () => host.querySelector('[data-slot="meta"]')?.getAttribute("data-yield") ?? null,
    rerender: (next: WorkGroupNode) => act(() => root.render(<WorkGroup g={next} p={p} />)),
    done: () => {
      act(() => root.unmount());
      host.remove();
    },
  };
}

describe("a Persona conversation's live capsule during a model retry (#30411)", () => {
  it("says the retry instead of \"Replying…\", and goes back when the retry ends", () => {
    const view = mount({ ...props, lineStyle: "assistant" });
    try {
      expect(view.text()).toContain("正在回复…");
      expect(view.yields()).toBeNull();
      act(() => receiveLive({ machine_id: "m", session_id: "s", live: { verb: "Generating", ...retry } }));
      expect(view.text()).toContain("正在重试（第 1 次）· 和模型服务的连接断了…");
      expect(view.text()).not.toContain("正在回复…");
      expect(view.text()).not.toContain("EOF");
      expect(view.yields()).toBe("narrow");
      // Output again: the runtime's next line has no retry.
      act(() => receiveLive({ machine_id: "m", session_id: "s", live: { verb: "Generating", tokens_down: 40 } }));
      expect(view.text()).toContain("正在回复…");
      expect(view.text()).not.toContain("重试");
      expect(view.yields()).toBeNull();
    } finally {
      view.done();
    }
  });

  it("leaves Agents chats (their bar shows retries) and other sessions' retries alone", () => {
    act(() => receiveLive({ machine_id: "m", session_id: "s", live: retry }));
    const agents = mount(props);
    const other = mount({ ...props, lineStyle: "assistant", sid: "other" });
    try {
      expect(agents.text()).toContain("正在回复…");
      expect(agents.text()).not.toContain("重试");
      expect(agents.yields()).toBeNull();
      expect(other.text()).toContain("正在回复…");
      expect(other.text()).not.toContain("重试");
    } finally {
      agents.done();
      other.done();
    }
  });

  it("does not put a retry on a finished group's heading", () => {
    act(() => receiveLive({ machine_id: "m", session_id: "s", live: retry }));
    const view = mount({ ...props, lineStyle: "assistant" }, { ...group(false), durationMs: 65_000 });
    try {
      expect(view.text()).not.toContain("重试");
    } finally {
      view.done();
    }
  });
});
