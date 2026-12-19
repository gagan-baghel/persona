// Auto Rename (#32843): "Renaming…" at once, the server's name through the sessions push (never written from the answer),
// Undo as a manual rename of the title it replaced, and a failure that keeps the old name and says the server's reason.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const toast = vi.fn();
vi.mock("../ui/atoms", () => ({ toast: (...args: unknown[]) => toast(...args) }));

import { initI18n, t } from "../i18n";
import { autoRenameAgent } from "./agent-autoname";
import { agentNaming, AGENT_AUTONAME_FEATURE, canAutoRename, startAutoRename } from "./agent-naming";
import { getSession, reset, upsertSession } from "./store";
import type { Session } from "./types";

const agent: Session = { machine_id: "m1", session_id: "s1", cwd: "/repo/app", title: "fix the flaky login test and also look at…", status: "idle" };

interface Call { method: string; path: string; body: unknown }

/** The hub: every request recorded; `answer` decides the reply per path. */
function hub(answer: (call: Call) => { status?: number; body: unknown }) {
  const calls: Call[] = [];
  vi.stubGlobal("fetch", vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
    const call = { method: init?.method ?? "GET", path: url.replace(/^.*\/api\/v1/, "").split("?")[0]!, body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    const { status = 200, body } = answer(call);
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  }));
  return calls;
}

const settle = async () => {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
};

beforeEach(async () => {
  await initI18n("en");
  reset();
  toast.mockClear();
  vi.stubGlobal("localStorage", { getItem: () => "mock-token", setItem: () => {}, removeItem: () => {} });
  upsertSession(agent);
});

afterEach(() => {
  vi.unstubAllGlobals();
  reset();
});

describe("Auto Rename", () => {
  it("is offered for Agents on a server that names them, never for Persona's own conversations", () => {
    expect(canAutoRename(agent, [AGENT_AUTONAME_FEATURE])).toBe(true);
    expect(canAutoRename(agent, [])).toBe(false);
    expect(canAutoRename({ ...agent, assistant: true }, [AGENT_AUTONAME_FEATURE])).toBe(false);
  });

  it("says Renaming… at once, asks once, and offers Undo that writes the old title back", async () => {
    const calls = hub(({ path }) => path.endsWith("/autoname")
      ? { body: { ok: true, title: "Fix the flaky login test", title_source: "auto", changed: true } }
      : { body: { ok: true } });
    startAutoRename(agent);
    expect(agentNaming("m1", "s1")).toBe(true);
    startAutoRename(agent); // a second choice while the first is out
    await settle();
    expect(calls.filter((c) => c.path.endsWith("/autoname"))).toEqual([{ method: "POST", path: "/sessions/m1/s1/autoname", body: {} }]);
    expect(agentNaming("m1", "s1")).toBe(false);
    // the answer's title is only said: the list gets it from the server's push
    expect(getSession("m1", "s1")?.title).toBe(agent.title);
    const [text, tone, action] = toast.mock.calls.at(-1)!;
    expect([text, tone, action.label]).toEqual([t("agent-autoname.renamed_to", { title: "Fix the flaky login test" }), "ok", t("agent-autoname.undo")]);
    action.run();
    await settle();
    expect(calls.at(-1)).toEqual({ method: "POST", path: "/sessions/m1/s1/rename", body: { title: agent.title } });
    expect(toast.mock.calls.at(-1)![0]).toBe(t("agent-autoname.restored"));
  });

  it("offers no Undo when the name did not change", async () => {
    hub(() => ({ body: { ok: true, title: agent.title, changed: false } }));
    await autoRenameAgent(agent);
    expect(toast.mock.calls.at(-1)![2]).toBeUndefined();
  });

  it("keeps the old name and says the server's reason, with Try Again only when it may help", async () => {
    hub(() => ({ status: 502, body: { error: "The naming model could not be reached. Try again", code: "model_failed", retryable: true } }));
    await autoRenameAgent(agent);
    let [text, tone, action] = toast.mock.calls.at(-1)!;
    expect([text, tone]).toEqual(["The naming model could not be reached. Try again", "error"]);
    expect(action.label).toBe(t("agent-autoname.retry"));
    expect(getSession("m1", "s1")?.title).toBe(agent.title);

    hub(() => ({ status: 409, body: { error: "This agent has no conversation to name it from yet", code: "no_dialogue", retryable: false } }));
    await autoRenameAgent(agent);
    [text, tone, action] = toast.mock.calls.at(-1)!;
    expect(text).toBe("This agent has no conversation to name it from yet");
    expect(action).toBeUndefined();
  });

  it("treats a rename that finished meanwhile as news, not a failure", async () => {
    hub(() => ({ status: 409, body: { error: "This agent was renamed while its name was being written. The new name was kept", code: "renamed_meanwhile", retryable: false } }));
    await autoRenameAgent(agent);
    expect(toast.mock.calls.at(-1)!.slice(0, 2)).toEqual(["This agent was renamed while its name was being written. The new name was kept", "info"]);
  });
});
