// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const health = vi.hoisted(() => ({ listener: undefined as ((msg: unknown) => void) | undefined }));
vi.mock("./store", () => ({
  onHubEvent: (type: string, listener: (msg: unknown) => void) => {
    if (type === "launcher_health") health.listener = listener;
    return () => { if (health.listener === listener) health.listener = undefined; };
  },
}));
import { modelList, readModels, resetModelListsForTests, subscribeModelLists } from "./session-models";

const limited = { agent: "agy", models: [{ id: "carbon", name: "Carbon" }], unavailable_models: { carbon: "2026-12-03T06:58:00Z" } };
const recovered = { ...limited, unavailable_models: {} };
const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
let stop: () => void;
beforeEach(async () => { resetModelListsForTests(); stop = subscribeModelLists(() => {}); await vi.waitFor(() => expect(health.listener).toBeTypeOf("function")); });
afterEach(() => { stop(); vi.unstubAllGlobals(); });

it("refreshes cached model availability immediately after a health event", async () => {
  const fetch = vi.fn().mockResolvedValueOnce(json(limited)).mockResolvedValueOnce(json(recovered));
  vi.stubGlobal("fetch", fetch);
  await readModels("health-live", "agy", { purpose: "assistant" });
  expect(modelList("health-live", "agy", "assistant").list?.unavailable_models).toHaveProperty("carbon");
  health.listener?.({ record: { machine: "health-live", launcher: "agy" } });
  await vi.waitFor(() => expect(modelList("health-live", "agy", "assistant").list?.unavailable_models).toEqual({}));
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("does not let an overlapping stale GET undo successful recovery", async () => {
  let answer!: (response: Response) => void;
  const fetch = vi.fn().mockImplementationOnce(() => new Promise<Response>((resolve) => { answer = resolve; })).mockResolvedValueOnce(json(recovered));
  vi.stubGlobal("fetch", fetch);
  const first = readModels("health-race", "agy", { purpose: "assistant" });
  await vi.waitFor(() => expect(answer).toBeTypeOf("function"));
  health.listener?.({ record: { machine: "health-race", launcher: "agy" } });
  answer(json(limited));
  await first;
  await vi.waitFor(() => expect(modelList("health-race", "agy", "assistant").list?.unavailable_models).toEqual({}));
  expect(fetch).toHaveBeenCalledTimes(2);
});
