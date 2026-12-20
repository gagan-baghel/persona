// Strict /tasks -> /todos prefix negotiation for #34278. The safety contract in rolling-upgrade-compatibility.md
// forbids replaying side effects after a genuine handler refusal, so the fallback keys on an exact pre-handler
// route-absence wire shape rather than the 404 status alone.
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { apiTaskTwin, isPreHandlerRouteAbsent } from "./task-twin";

vi.mock("./api", async (original) => {
  const actual = await original<typeof import("./api")>();
  return { ...actual, api: vi.fn() };
});

import { api } from "./api";

const apiMock = vi.mocked(api);

function route404(message: string, code = "not_found", isJson = true): ApiError {
  return new ApiError(404, message, { error: message, code }, isJson);
}

function route405(message: string, code = "method_not_allowed"): ApiError {
  return new ApiError(405, message, { error: message, code });
}

describe("isPreHandlerRouteAbsent", () => {
  it("recognizes the hub fallback's exact standard-status JSON bodies in all three server languages", () => {
    for (const message of [
      "Not Found",
      "The requested resource was not found.",
      "找不到请求的内容。",
      "要求された内容が見つかりません。",
    ]) {
      expect(isPreHandlerRouteAbsent(route404(message))).toBe(true);
    }
  });

  it("recognizes a non-JSON 404/405/501 as the net/http ServeMux fallback", () => {
    expect(isPreHandlerRouteAbsent(new ApiError(404, "404 page not found", {}, false))).toBe(true);
    expect(isPreHandlerRouteAbsent(new ApiError(405, "Method Not Allowed", {}, false))).toBe(true);
    expect(isPreHandlerRouteAbsent(new ApiError(501, "Not Implemented", {}, false))).toBe(true);
  });

  it("recognizes an empty-body 404 normalized to an empty JSON object by the api client as route absence", () => {
    // An empty 404 (no apierr body) is parsed as {} with isJson=true; a matched handler always writes error/code keys.
    expect(isPreHandlerRouteAbsent(new ApiError(404, "HTTP 404", {}, true))).toBe(true);
  });

  it("recognizes the pre-handler Kernel/capability gate code", () => {
    expect(isPreHandlerRouteAbsent(new ApiError(409, "contracts unavailable", { code: "tasks_contracts_unavailable" }))).toBe(true);
  });

  it("does not trust the generic method_not_allowed/not_implemented code from a handler", () => {
    // A matched handler may answer 405/501 with the generic apierr code and a non-standard sentence.
    expect(isPreHandlerRouteAbsent(new ApiError(405, "custom method refusal", { code: "method_not_allowed" }))).toBe(false);
    expect(isPreHandlerRouteAbsent(new ApiError(501, "not implemented here", { code: "not_implemented" }))).toBe(false);
    // But the hub fallback's exact standard 405 sentence still identifies route absence.
    expect(isPreHandlerRouteAbsent(route405("Method Not Allowed"))).toBe(true);
  });

  it.each([
    // Registered handlers answer 404 with their own specific sentence or a business code: never route absence.
    ["todo not found", "not_found"],
    ["This to-do no longer exists", "not_found"],
    ["to-do not found", "not_found"],
    ["space not found", "not_found"],
    ["This task no longer exists.", "task_not_found"],
    ["task not found", "task_not_found"],
  ])("does not treat a handler-level 404 %j (%s) as route absence", (message, code) => {
    expect(isPreHandlerRouteAbsent(route404(message, code))).toBe(false);
  });

  it("does not treat a JSON 404 with the standard code but a non-standard message as route absence", () => {
    // A handler could coincidentally use code not_found with its own words; the exact standard text is required.
    expect(isPreHandlerRouteAbsent(route404("some custom missing detail"))).toBe(false);
  });

  it("never treats 403/409/503 or network errors as route absence", () => {
    expect(isPreHandlerRouteAbsent(new ApiError(403, "forbidden", { code: "forbidden" }))).toBe(false);
    expect(isPreHandlerRouteAbsent(new ApiError(409, "conflict", { code: "task_result_changed" }))).toBe(false);
    expect(isPreHandlerRouteAbsent(new ApiError(503, "unavailable", { code: "assistant_offline" }))).toBe(false);
    expect(isPreHandlerRouteAbsent(new TypeError("Failed to fetch"))).toBe(false);
  });
});

describe("apiTaskTwin", () => {
  beforeEach(() => apiMock.mockReset());

  it("calls only the /tasks twin when it succeeds, with the identical init", async () => {
    apiMock.mockResolvedValueOnce({ ok: true });
    const init = { method: "POST", json: { a: 1 }, headers: { "X-Persona-Manager": "m1" } };
    await expect(apiTaskTwin("/tasks/x", "/todos/x", init)).resolves.toEqual({ ok: true });
    expect(apiMock).toHaveBeenCalledTimes(1);
    expect(apiMock).toHaveBeenCalledWith("/tasks/x", init);
  });

  it("retries the identical request once at /todos only for a verified pre-handler route absence", async () => {
    apiMock
      .mockRejectedValueOnce(route404("Not Found"))
      .mockResolvedValueOnce({ legacy: true });
    const init = { method: "POST", json: { park_at: "t" } };
    await expect(apiTaskTwin("/tasks/x/watch/check", "/todos/x/watch/check", init)).resolves.toEqual({ legacy: true });
    expect(apiMock).toHaveBeenNthCalledWith(1, "/tasks/x/watch/check", init);
    expect(apiMock).toHaveBeenNthCalledWith(2, "/todos/x/watch/check", init);
    expect(apiMock).toHaveBeenCalledTimes(2);
  });

  it("does NOT replay a write when the registered handler itself answers 404 (unknown task/space)", async () => {
    const handler404 = route404("space not found");
    apiMock.mockRejectedValueOnce(handler404);
    const init = { method: "PUT", json: {} };
    await expect(apiTaskTwin("/tasks/x/spaces/m/s", "/todos/x/spaces/m/s", init)).rejects.toBe(handler404);
    expect(apiMock).toHaveBeenCalledTimes(1);
    expect(apiMock).toHaveBeenCalledWith("/tasks/x/spaces/m/s", init);
  });

  it("does NOT replay on a task_not_found business 404", async () => {
    const business = route404("This task no longer exists.", "task_not_found");
    apiMock.mockRejectedValueOnce(business);
    await expect(apiTaskTwin("/tasks/x/send-result", "/todos/x/send-result", { method: "POST" })).rejects.toBe(business);
    expect(apiMock).toHaveBeenCalledTimes(1);
  });

  it("does NOT replay on 403/409/503 refusals", async () => {
    for (const error of [
      new ApiError(403, "no", { code: "forbidden" }),
      new ApiError(409, "stale", { code: "task_result_changed" }),
      new ApiError(503, "offline", { code: "assistant_offline" }),
    ]) {
      apiMock.mockRejectedValueOnce(error);
      await expect(apiTaskTwin("/tasks/x", "/todos/x", { method: "POST" })).rejects.toBe(error);
    }
    expect(apiMock).toHaveBeenCalledTimes(3);
  });

  it("propagates the legacy failure when both prefixes are absent", async () => {
    const legacy = route404("Not Found");
    apiMock.mockRejectedValueOnce(route404("Not Found")).mockRejectedValueOnce(legacy);
    await expect(apiTaskTwin("/tasks/x", "/todos/x", { method: "GET" })).rejects.toBe(legacy);
    expect(apiMock).toHaveBeenCalledTimes(2);
  });
});
