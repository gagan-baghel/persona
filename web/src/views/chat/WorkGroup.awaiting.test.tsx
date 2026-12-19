// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";
import { WorkNodes, SessionAwaitingProvider, collectToolSteps } from "./WorkGroup";
import { assignAwaitingSteps, candidatesFromToolSteps } from "../../lib/approval-wait";
import { getState, reset } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Item } from "../../lib/types";
import type { ToolStep } from "../../lib/work-groups";
import type { WorkProps } from "./WorkGroup";

const T0 = Date.parse("2026-12-09T10:00:00Z");
const at = (sec: number) => new Date(T0 + sec * 1000).toISOString();

const props = { mid: "m", sid: "s", scope: "t:", expandFold: async () => {}, agentStatus: () => "completed" } as unknown as WorkProps;

const step = (id: string, toolUseId: string, ts: number): ToolStep => ({
  kind: "tool",
  id,
  use: {
    id: `${id}#0`, seq: 1, role: "assistant", kind: "tool_use", tool_name: "Bash",
    tool_use_id: toolUseId, tool_input: { command: "rm /tmp/scratch.txt" }, ts: at(ts),
  } as Item,
  result: undefined,
  images: [],
});

const commandOnlyCard = (over: Partial<Interaction> = {}): Interaction => ({
  id: "ix_1", machine_id: "m", session_id: "s", kind: "permission", tool_name: "Bash",
  tool_input: { command: "rm /tmp/scratch.txt" }, created_at: at(5), ...over,
});

afterEach(() => reset());

/** Render WorkNodes and return the parsed row root for a tool_use id. */
function rowFor(html: string, toolUseId: string): Element | null {
  const doc = new DOMParser().parseFromString(html, "text/html");
  return doc.querySelector(`[data-tool-use="${toolUseId}"]`);
}

describe("WorkNodes command-only approval assignment (review r2)", () => {
  it("marks only the timestamp/order-selected identical row waiting for one card", () => {
    Object.assign(getState(), { interactions: [commandOnlyCard()] });
    const nodes = [
      { kind: "step" as const, step: step("old", "toolu_old", -5) },
      { kind: "step" as const, step: step("new", "toolu_new", 2) },
    ];
    const html = renderToStaticMarkup(<WorkNodes nodes={nodes} p={props} />);
    const waiting = t("chat-actionrow.status_awaiting_approval");
    expect(rowFor(html, "toolu_new")?.textContent).toContain(waiting);
    expect(rowFor(html, "toolu_old")?.textContent).not.toContain(waiting);
    // Exactly one visible waiting state in the whole subtree.
    expect(html.split(`>${waiting}</span>`).length - 1).toBe(1);
  });

  it("assigns two cards one-to-one so both identical rows can wait", () => {
    const cards = [
      commandOnlyCard({ id: "ix_a", created_at: at(5) }),
      commandOnlyCard({ id: "ix_b", created_at: at(6) }),
    ];
    Object.assign(getState(), { interactions: cards });
    const nodes = [
      { kind: "step" as const, step: step("old", "toolu_old", -5) },
      { kind: "step" as const, step: step("new", "toolu_new", 2) },
    ];
    const html = renderToStaticMarkup(<WorkNodes nodes={nodes} p={props} />);
    const waiting = t("chat-actionrow.status_awaiting_approval");
    expect(html.split(`>${waiting}</span>`).length - 1).toBe(2);
    expect(rowFor(html, "toolu_old")?.textContent).toContain(waiting);
    expect(rowFor(html, "toolu_new")?.textContent).toContain(waiting);
  });

  it("does not mark a finished identical duplicate as waiting", () => {
    Object.assign(getState(), { interactions: [commandOnlyCard()] });
    const finished: ToolStep = {
      ...step("done", "toolu_done", 2),
      result: { id: "r", seq: 2, role: "user", kind: "tool_result", tool_use_id: "toolu_done", text: "removed" } as Item,
    };
    const html = renderToStaticMarkup(<WorkNodes nodes={[{ kind: "step", step: finished }]} p={props} />);
    expect(html).not.toContain(t("chat-actionrow.status_awaiting_approval"));
  });

  it("command-matches a card that has an id to a step missing its id (mixed old data)", () => {
    const idCard = { ...commandOnlyCard(), tool_use_id: "u_card" };
    Object.assign(getState(), { interactions: [idCard] });
    const base = step("noid", "toolu_x", 2);
    const noIdStep: ToolStep = { ...base, use: { ...base.use, tool_use_id: undefined } };
    const html = renderToStaticMarkup(<WorkNodes nodes={[{ kind: "step", step: noIdStep }]} p={props} />);
    expect(html).toContain(t("chat-actionrow.status_awaiting_approval"));
  });

  it("shares one session assignment across two parallel WorkNodes (segments)", () => {
    Object.assign(getState(), { interactions: [commandOnlyCard()] });
    const a = step("a", "toolu_a", -5);
    const b = step("b", "toolu_b", 2);
    const html = renderToStaticMarkup(
      <SessionAwaitingProvider mid="m" sid="s" steps={[a, b]}>
        <WorkNodes nodes={[{ kind: "step", step: a }]} p={props} />
        <WorkNodes nodes={[{ kind: "step", step: b }]} p={props} />
      </SessionAwaitingProvider>,
    );
    const waiting = t("chat-actionrow.status_awaiting_approval");
    expect(html.split(`>${waiting}</span>`).length - 1).toBe(1);
    expect(rowFor(html, "toolu_b")?.textContent).toContain(waiting);
    expect(rowFor(html, "toolu_a")?.textContent).not.toContain(waiting);
  });

  it("resolves one card once over identical calls in two nested run groups", () => {
    const a = step("ga", "toolu_ga", -5);
    const b = step("gb", "toolu_gb", 2);
    // Two nested run groups, one identical command each, inside an outer group.
    const nodes = [
      {
        kind: "group" as const, id: "outer", live: true, startedAt: T0, children: [
          { kind: "group" as const, id: "inner-a", live: true, startedAt: T0, children: [{ kind: "step" as const, step: a }] },
          { kind: "group" as const, id: "inner-b", live: true, startedAt: T0, children: [{ kind: "step" as const, step: b }] },
        ],
      },
    ];
    const collected = collectToolSteps(nodes as never);
    expect(collected.map((s) => s.id)).toEqual(["ga", "gb"]);
    const card = commandOnlyCard();
    const set = assignAwaitingSteps([card], candidatesFromToolSteps(collected), { mid: "m", sid: "s" });
    expect(set.size).toBe(1);
    expect([...set]).toEqual(["gb"]);
  });

  it("renders only the selected row waiting across two nested run groups", () => {
    Object.assign(getState(), { interactions: [commandOnlyCard()] });
    const a = step("ga", "toolu_ga", -5);
    const b = step("gb", "toolu_gb", 2);
    const nodes = [
      {
        kind: "group" as const, id: "outer", live: true, startedAt: T0, children: [
          { kind: "group" as const, id: "inner-a", live: true, startedAt: T0, children: [{ kind: "step" as const, step: a }] },
          { kind: "group" as const, id: "inner-b", live: true, startedAt: T0, children: [{ kind: "step" as const, step: b }] },
        ],
      },
    ];
    const nestedProps = { ...props, nested: true, rowsLive: true } as unknown as WorkProps;
    const html = renderToStaticMarkup(<WorkNodes nodes={nodes as never} p={nestedProps} />);
    const waiting = t("chat-actionrow.status_awaiting_approval");
    expect(rowFor(html, "toolu_gb")?.textContent).toContain(waiting);
    expect(rowFor(html, "toolu_ga")?.textContent).not.toContain(waiting);
    expect(html.split(`>${waiting}</span>`).length - 1).toBe(1);
  });

  it("does not transfer a waiting card to the older identical row after its selected call finishes", () => {
    Object.assign(getState(), { interactions: [commandOnlyCard()] });
    const oldStep = step("ga", "toolu_ga", -5);
    const newStep = step("gb", "toolu_gb", 2);
    const htmlLive = renderToStaticMarkup(
      <WorkNodes nodes={[{ kind: "step", step: oldStep }, { kind: "step", step: newStep }]} p={props} />,
    );
    const waiting = t("chat-actionrow.status_awaiting_approval");
    expect(rowFor(htmlLive, "toolu_gb")?.textContent).toContain(waiting);
    // The selected (newer) call now has a result while the card is still pending.
    const finishedNew: ToolStep = { ...newStep, result: { id: "r", seq: 2, role: "user", kind: "tool_result", tool_use_id: "toolu_gb", text: "removed" } as Item };
    const htmlDone = renderToStaticMarkup(
      <WorkNodes nodes={[{ kind: "step", step: oldStep }, { kind: "step", step: finishedNew }]} p={props} />,
    );
    expect(htmlDone).not.toContain(waiting);
    expect(rowFor(htmlDone, "toolu_ga")?.textContent).not.toContain(waiting);
  });

  it("assigns two cards to one call exactly once", () => {
    const one = [{ key: "only", toolUseId: "u1", command: "rm /tmp/scratch.txt", hasResult: false, order: 0 }];
    const cards = [
      commandOnlyCard({ id: "c1", created_at: at(5) }),
      commandOnlyCard({ id: "c2", created_at: at(6) }),
    ];
    const set = assignAwaitingSteps(cards, one, { mid: "m", sid: "s" });
    expect([...set]).toEqual(["only"]);
  });
});
