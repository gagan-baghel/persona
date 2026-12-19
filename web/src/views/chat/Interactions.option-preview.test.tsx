// @vitest-environment jsdom
// An option's preview (Claude Code's AskUserQuestion `preview`) shows under its option, whole and in its own lines, and
// reading it never answers the card: only the option's own row does.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const calls = vi.hoisted(() => [] as { path: string; body: Record<string, unknown> }[]);
vi.mock("../../lib/ops", () => ({
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    calls.push({ path, body: init.json });
    return {};
  }),
}));
import { InteractionCard } from "./Interactions";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const mockup = "● Parent 0/4\n  ● Child  done\n  ○ Other  not started";
const card = {
  id: "q_preview", machine_id: "m", session_id: "s", kind: "question", tool_name: "AskUserQuestion",
  questions: [{ question: "Which rule?", header: "Rule", multi_select: false, options: [
    { label: "Show it", description: "Parent shows done", preview: `\n${mockup}\n` },
    { label: "Keep it", description: "No change", preview: "  \n" },
    { label: "Snippet", preview: "```ts\nconst limit = 4;\n```" },
  ] }],
} as Interaction;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const previews = () => [...host.querySelectorAll<HTMLElement>("[data-option-preview]")];
const option = (label: string) => [...host.querySelectorAll<HTMLButtonElement>("button[aria-pressed]")].find((b) => b.textContent?.includes(label))!;

beforeEach(() => {
  calls.length = 0;
  Object.assign(getState(), { sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] }, interactions: [], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("question option previews", () => {
  it("shows each preview under its own option, its lines kept and a blank one left out", () => {
    act(() => root.render(<InteractionCard ix={card} />));
    const shown = previews();
    expect(shown.map((p) => p.textContent)).toEqual([mockup, "const limit = 4;"]);
    // under its option, outside the option's button
    expect(shown[0].previousElementSibling).toBe(option("Show it"));
    expect(option("Show it").contains(shown[0])).toBe(false);
    expect(shown[1].previousElementSibling).toBe(option("Snippet"));
    expect(option("Keep it").nextElementSibling?.hasAttribute("data-option-preview") ?? false).toBe(false);
  });

  it("answers from the option's row, never from its preview", async () => {
    act(() => root.render(<InteractionCard ix={card} />));
    act(() => previews()[0].click());
    await flush();
    expect(calls).toEqual([]);
    act(() => option("Show it").click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/q_preview/resolve", body: { answers: { "Which rule?": "Show it" } } }]);
  });
});
