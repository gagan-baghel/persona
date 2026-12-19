import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import type { Session } from "../../lib/types";
import { AgentRow } from "./AgentRow";

const session = (o: Partial<Session> = {}): Session => ({ machine_id: "mac", session_id: "s1", title: "Fix the build", cwd: "/code", status: "idle", state: "unread", ...o });

it("shows an agent's latest words on one line without their Markdown (#10939)", () => {
  const html = renderToStaticMarkup(<AgentRow s={session({ last_text: "**Fixed** the `build` step.\n\n- tests pass" })} />);
  expect(html).toContain("Fixed the build step. tests pass");
  expect(html).not.toContain("**");
  expect(html).not.toContain("`");
});

it("draws no second line without latest words", () => {
  expect(renderToStaticMarkup(<AgentRow s={session()} />)).not.toContain("truncate text-label");
});

it("links the attached to-do separately from the session", () => {
  const html = renderToStaticMarkup(<AgentRow s={session({ todo: { id: "task-a", title: "Check the build" } })} />);
  expect(html).toMatch(/href="\/s\/mac\/s1".*?<\/a>.*?href="\/todos\?id=task-a"/s);
  expect(html).toContain("Check the build");
  expect(renderToStaticMarkup(<AgentRow s={session()} />)).not.toContain('href="/todos');
});

// Review finding 10 / G15: the computer row shows one name; the mono meta only adds a tab identity or runtime kind.
it("does not repeat the title as the mono tab meta when the tab name equals the title", () => {
  const html = renderToStaticMarkup(
    <AgentRow s={session({ title: "Same name", slot_id: "t1", slot_name: "Same name", agent: "claude" })} />,
  );
  expect(html.match(/Same name/g)).toHaveLength(1);
  expect(html).not.toContain("font-mono");
});

it("shows a differing tab name in the mono meta alongside the title", () => {
  const html = renderToStaticMarkup(
    <AgentRow s={session({ title: "Displayed title", slot_id: "t1", slot_name: "Tab label", agent: "claude" })} />,
  );
  expect(html).toContain("Displayed title");
  expect(html).toContain("Tab label");
});

it("renders a numeric tab as #index together with the runtime kind", () => {
  const html = renderToStaticMarkup(
    <AgentRow s={session({ title: "Fix the build", slot_id: "t2", slot_name: "2", agent: "codex" })} />,
  );
  expect(html).toContain("#2 · Codex");
});
