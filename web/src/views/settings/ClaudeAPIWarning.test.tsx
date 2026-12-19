// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { ClaudeAPIWarning, useClaudeAPIWarning } from "./ClaudeAPIWarning";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

it("shows the manager notice and waits for its current preview without sending credentials", async () => {
 let answer!: (r: Response) => void;
 const fetch = vi.fn(() => new Promise<Response>((r) => { answer = r; }));
 vi.stubGlobal("fetch", fetch);
 const host = document.createElement("div");
 const root = createRoot(host);
 function Preview({ model }: { model: string }) {
  const risk = useClaudeAPIWarning({ base_url: "http://localhost:12345", model });
  return <><ClaudeAPIWarning warning={risk.warning} /><button disabled={!risk.ready}>Test</button></>;
 }
 try {
  await act(async () => root.render(<Preview model="claude-example" />));
  expect(host.querySelector("button")?.disabled).toBe(true);
  expect(String(fetch.mock.calls[0])).not.toContain("api_key");
  await act(async () => answer(new Response(JSON.stringify({ api_warning: "Subscription OAuth may lead to an account ban." }), { headers: { "Content-Type": "application/json" } })));
  expect(host.textContent).toContain("account ban");
  expect(host.querySelector("button")?.disabled).toBe(false);
  await act(async () => root.render(<Preview model="other" />));
  expect(host.querySelector('[data-testid="claude-api-warning"]')).toBeNull();
  expect(host.querySelector("button")?.disabled).toBe(true);
 } finally {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
 }
});


it("keeps non-API model controls loaded without requesting a preview", async () => {
 const fetch = vi.fn();
 vi.stubGlobal("fetch", fetch);
 const host = document.createElement("div");
 const root = createRoot(host);
 function Preview() {
  const risk = useClaudeAPIWarning(null);
  return <>{risk.loaded && <input aria-label="Model" />}<button disabled={!risk.ready}>Test</button><ClaudeAPIWarning warning={risk.warning} /></>;
 }
 try {
  await act(async () => root.render(<Preview />));
  expect(host.querySelector("input")).not.toBeNull();
  expect(host.querySelector("button")?.disabled).toBe(false);
  expect(host.querySelector('[data-testid="claude-api-warning"]')).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
 } finally {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
 }
});
