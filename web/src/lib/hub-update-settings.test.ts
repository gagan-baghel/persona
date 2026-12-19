// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { setToken } from "./api";
import type { HubBackupEntriesResponse, HubBackupScopeResponse } from "./hub-update";
import { checkHubUpdate, hubUpdateBackupEntries, hubUpdateBackupScope } from "./hub-update-settings";

beforeEach(() => setToken("fixture-token"));
afterEach(() => {
  setToken("");
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("reads the declared scope at the root and carries a logical path as one GET query value", async () => {
  const root = { policy_version: 1, path: "", parent: "", breadcrumbs: [], entries: [] } satisfies HubBackupScopeResponse;
  const path = "data/Notes & plans+#";
  const folder = {
    ...root,
    path,
    parent: "data",
    breadcrumbs: [{ name: "data", path: "data" }, { name: "Notes & plans+#", path }],
  } satisfies HubBackupScopeResponse;
  const fetcher = vi.fn<(path: string, init: RequestInit) => Promise<Response>>()
    .mockImplementationOnce(async () => Response.json(root))
    .mockImplementationOnce(async () => Response.json(folder));
  vi.stubGlobal("fetch", fetcher);

  await expect(hubUpdateBackupScope()).resolves.toEqual(root);
  await expect(hubUpdateBackupScope(path)).resolves.toEqual(folder);
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual([
    "/api/v1/hub/update/backup-scope",
    "/api/v1/hub/update/backup-scope?path=data%2FNotes+%26+plans%2B%23",
  ]);
  for (const [, init] of fetcher.mock.calls) expect(init.method ?? "GET").toBe("GET");
});

it("uses a separate path segment for a snapshot ID and accepts legacy snapshot metadata", async () => {
  const id = "snapshot-fixture";
  const response = {
    backup: { id, version: "saved", build: 42, commit: "a".repeat(40), updated_at: "", created_at: "2026-11-12T00:00:00Z" },
    path: "",
    parent: "",
    breadcrumbs: [],
    entries: [{
      name: "data", path: "data", kind: "dir", size: 0, file_count: 0, included: true,
      hub_version_coupled: true, category: "state", purpose_key: "knowledge_base",
      purpose: "Saved knowledge base", has_children: false, has_nested_exclusions: false,
    }],
  } satisfies HubBackupEntriesResponse;
  const fetcher = vi.fn<(path: string, init: RequestInit) => Promise<Response>>()
    .mockImplementationOnce(async () => Response.json(response))
    .mockImplementationOnce(async () => Response.json({ error: "Invalid snapshot" }, { status: 409 }));
  vi.stubGlobal("fetch", fetcher);

  await expect(hubUpdateBackupEntries(id, "")).resolves.toEqual(response);
  await expect(hubUpdateBackupEntries("invalid/id", "data/notes")).rejects.toMatchObject({ status: 409 });
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual([
    "/api/v1/hub/update/backups/snapshot-fixture/entries",
    "/api/v1/hub/update/backups/invalid%2Fid/entries?path=data%2Fnotes",
  ]);
});


it("reads background progress by ID until the original candidate result is ready", async () => {
  vi.useFakeTimers();
  const id = "a".repeat(32);
  const pending = { check_id: id, check_stage: "downloading", candidate_version: "v2" };
  const blocked = { state: "available", can_update: false, error: "Update requires attention", upgrade: { risk: "hard_block" } };
  const fetcher = vi.fn<(path: string, init: RequestInit) => Promise<Response>>()
    .mockImplementationOnce(async () => Response.json(pending, { status: 202 }));
  for (let poll = 0; poll < 17; poll++) {
    fetcher.mockImplementationOnce(async () => Response.json(pending, { status: 202 }));
  }
  fetcher.mockImplementationOnce(async () => Response.json(blocked));
  vi.stubGlobal("fetch", fetcher);

  const result = checkHubUpdate(true, new AbortController().signal);
  await vi.advanceTimersByTimeAsync(36_001);
  await expect(result).resolves.toEqual(blocked);
  expect(fetcher.mock.calls[0]?.[0]).toBe("/api/v1/hub/update/check?async=1");
  expect(fetcher.mock.calls.slice(1).map(([url]) => url)).toEqual(
    Array(18).fill(`/api/v1/hub/update/check/${id}`),
  );
  expect(fetcher.mock.calls[0]?.[1].body).toBe('{"preview":true}');
});

it("cancels a pending check when the page leaves", async () => {
  vi.useFakeTimers();
  const fetcher = vi.fn(async () => Response.json({ check_id: "a".repeat(32), check_stage: "downloading" }, { status: 202 }));
  vi.stubGlobal("fetch", fetcher);
  const controller = new AbortController();
  const result = checkHubUpdate(false, controller.signal);
  const cancelled = expect(result).rejects.toMatchObject({ name: "AbortError" });
  await vi.advanceTimersByTimeAsync(0);
  controller.abort();
  await vi.advanceTimersByTimeAsync(60_000);
  await cancelled;
  expect(fetcher).toHaveBeenCalledTimes(1);
});
