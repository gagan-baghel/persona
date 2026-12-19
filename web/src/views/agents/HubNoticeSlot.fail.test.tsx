// @vitest-environment jsdom
// A notice chunk that will not load leaves the sidebar alive: the empty slot reports the failure and draws nothing.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
vi.hoisted(() => {
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;
});
const failed = vi.hoisted(() => ({ loads: 0 }));
vi.mock("./HubNoticeBody", () => {
  failed.loads++;
  throw new Error("Failed to fetch dynamically imported module: /assets/HubNoticeBody-x.js");
});
const reported = vi.hoisted(() => [] as string[]);
vi.mock("../../lib/error-hook", async (load) => ({
  ...(await load<typeof import("../../lib/error-hook")>()),
  reportBoundary: (_e: unknown, where: string) => reported.push(where),
}));
import { HubNoticeLine } from "./HubNoticeRow";

it("draws nothing and keeps its sibling when the chunk cannot load", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(<div><span data-testid="sidebar-sibling">Agents</span><HubNoticeLine /></div>));
  for (let i = 0; i < 100 && !reported.length; i++) await act(async () => new Promise((r) => setTimeout(r, 5)));
  expect(reported).toEqual(["hub_notice"]);
  expect(failed.loads).toBeGreaterThan(0);
  expect(host.querySelector('[data-testid="sidebar-sibling"]')).not.toBeNull();
  expect(host.querySelector('[data-testid="hub-notice"]')).toBeNull();
  expect(host.firstElementChild?.childElementCount).toBe(1);
  act(() => root.unmount());
  host.remove();
});
