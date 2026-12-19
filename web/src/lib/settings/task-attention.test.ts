import { afterEach, expect, it, vi } from "vitest";
import { api, ApiError } from "../api";
import { chooseManager, MANAGER_HEADER } from "../manager-choice";
import { patchAssistant, refreshTodos } from "../store";
import type { TodosV2AttentionPrefs } from "../types";
import {
  DEFAULT_TODOS_V2_ATTENTION_PREFS,
  getTodosV2State,
  isValidTodosV2QuietHours,
  parseTodosV2QuietHours,
  readTaskAttentionSettings,
  resetTodosV2StateForTest,
  resolveTodosV2AttentionPrefs,
  saveTodosV2AttentionPrefs,
} from "./task-attention";

vi.mock("../api", async (original) => ({ ...await original<typeof import("../api")>(), api: vi.fn() }));
vi.mock("../store", () => ({ patchAssistant: vi.fn(), refreshTodos: vi.fn() }));

afterEach(() => {
  vi.resetAllMocks();
  resetTodosV2StateForTest();
  chooseManager(null);
});

it("resolves attention preferences with older-hub defaults and preserves explicit zero/false values", () => {
  expect(resolveTodosV2AttentionPrefs(undefined)).toEqual(DEFAULT_TODOS_V2_ATTENTION_PREFS);
  expect(resolveTodosV2AttentionPrefs({})).toEqual({
    todos_v2_auto_seen: "all_autonomous",
    todos_v2_pending_review_sla_hours: 24,
    todos_v2_can_wait_sla_hours: 48,
    todos_v2_fold_children: true,
    todos_v2_quiet_hours: "",
    todos_v2_digest_window_minutes: 0,
  });
  expect(resolveTodosV2AttentionPrefs({
    todos_v2_auto_seen: "off",
    todos_v2_pending_review_sla_hours: 0,
    todos_v2_can_wait_sla_hours: 0,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: "22:00-08:00",
    todos_v2_digest_window_minutes: 60,
  })).toEqual({
    todos_v2_auto_seen: "off",
    todos_v2_pending_review_sla_hours: 0,
    todos_v2_can_wait_sla_hours: 0,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: "22:00-08:00",
    todos_v2_digest_window_minutes: 60,
  });
  const invalid = {
    todos_v2_auto_seen: "unknown",
    todos_v2_pending_review_sla_hours: 36,
    todos_v2_can_wait_sla_hours: 36,
    todos_v2_fold_children: "false",
    todos_v2_quiet_hours: "22:00-22:00",
    todos_v2_digest_window_minutes: 45,
  } as unknown as TodosV2AttentionPrefs;
  expect(resolveTodosV2AttentionPrefs(invalid)).toEqual(DEFAULT_TODOS_V2_ATTENTION_PREFS);
});

it("validates and parses strict 24-hour quiet hours ranges", () => {
  expect(isValidTodosV2QuietHours("")).toBe(true);
  expect(isValidTodosV2QuietHours("22:00-08:00")).toBe(true);
  expect(isValidTodosV2QuietHours("00:00-23:59")).toBe(true);
  expect(isValidTodosV2QuietHours("22:00-22:00")).toBe(false);
  expect(isValidTodosV2QuietHours("24:00-08:00")).toBe(false);
  expect(isValidTodosV2QuietHours("9:00-17:00")).toBe(false);
  expect(isValidTodosV2QuietHours("invalid")).toBe(false);
  expect(parseTodosV2QuietHours("22:00-08:00")).toEqual({ start: "22:00", end: "08:00" });
  expect(parseTodosV2QuietHours("")).toBeNull();
  expect(parseTodosV2QuietHours("22:00-22:00")).toBeNull();
});

it("saves attention preferences without expected_todos_v2, updates store, and refreshes to-dos", async () => {
  const manager = "example";
  chooseManager(manager);
  const request = vi.mocked(api);
  request.mockResolvedValueOnce({
    manager,
    todos_v2: true,
    todos_v2_auto_seen: "subtasks",
    todos_v2_pending_review_sla_hours: 12,
    todos_v2_can_wait_sla_hours: 72,
    todos_v2_fold_children: false,
  });
  const saved = await saveTodosV2AttentionPrefs(manager, { todos_v2_auto_seen: "subtasks" });
  expect(request).toHaveBeenCalledWith("/assistant", {
    method: "PUT",
    headers: { [MANAGER_HEADER]: manager },
    json: { todos_v2_auto_seen: "subtasks" },
  });
  expect(saved).toEqual({
    todos_v2_auto_seen: "subtasks",
    todos_v2_pending_review_sla_hours: 12,
    todos_v2_can_wait_sla_hours: 72,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: "",
    todos_v2_digest_window_minutes: 0,
  });
  expect(getTodosV2State(manager)).toEqual({ prefs: saved });
  expect(patchAssistant).toHaveBeenCalledWith(saved);
  expect(refreshTodos).toHaveBeenCalledTimes(1);
});

it("sends explicit MANAGER_HEADER for secondary assistants without mutating the shown assistant or accepting mismatched manager responses", async () => {
  chooseManager("primary");
  const request = vi.mocked(api);
  request.mockResolvedValueOnce({
    manager: "secondary",
    todos_v2: true,
    todos_v2_auto_seen: "off",
    todos_v2_pending_review_sla_hours: 48,
    todos_v2_can_wait_sla_hours: 24,
    todos_v2_fold_children: false,
  });

  const saved = await saveTodosV2AttentionPrefs("secondary", { todos_v2_auto_seen: "off" });
  expect(request).toHaveBeenCalledWith("/assistant", {
    method: "PUT",
    headers: { [MANAGER_HEADER]: "secondary" },
    json: { todos_v2_auto_seen: "off" },
  });
  expect(saved.todos_v2_auto_seen).toBe("off");
  expect(patchAssistant).not.toHaveBeenCalled();
  expect(refreshTodos).not.toHaveBeenCalled();

  request.mockResolvedValueOnce({
    manager: "primary",
    todos_v2: true,
  });
  await expect(saveTodosV2AttentionPrefs("secondary", { todos_v2_fold_children: true }))
    .rejects.toMatchObject({ code: "configuration_unavailable" });
});

it("reads and saves all six settings outside Labs, including trimmed quiet hours and explicit off values", async () => {
  const manager = "work";
  const options = { signal: new AbortController().signal };
  const patch = {
    todos_v2_auto_seen: "off",
    todos_v2_pending_review_sla_hours: 0,
    todos_v2_can_wait_sla_hours: 0,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: "22:00-08:00",
    todos_v2_digest_window_minutes: 120,
  } as const;
  const request = vi.mocked(api);
  request.mockResolvedValueOnce({ manager, ...patch, todos_v2_quiet_hours: " 22:00-08:00 " });
  expect((await readTaskAttentionSettings(manager, options)).prefs).toEqual(patch);
  expect(request).toHaveBeenLastCalledWith("/assistant", { headers: { [MANAGER_HEADER]: manager }, ...options });

  request.mockResolvedValueOnce({ manager, ...patch });
  expect(await saveTodosV2AttentionPrefs(manager, { ...patch, todos_v2_quiet_hours: " 22:00-08:00 " })).toEqual(patch);
  expect(request).toHaveBeenLastCalledWith("/assistant", { method: "PUT", headers: { [MANAGER_HEADER]: manager }, json: patch });

  await expect(saveTodosV2AttentionPrefs(manager, { todos_v2_quiet_hours: "22:00-22:00" }))
    .rejects.toMatchObject({ code: "configuration_invalid" });
  expect(request).toHaveBeenCalledTimes(2);
});

it("refreshes the named Manager on conflict, preserves the error, and never replays the partial write", async () => {
  const manager = "work";
  chooseManager(manager);
  const request = vi.mocked(api);
  const conflict = new ApiError(409, "Settings changed", { code: "configuration_conflict" });
  request.mockRejectedValueOnce(conflict).mockResolvedValueOnce({
    manager, todos_v2: true, todos_v2_pending_review_sla_hours: 48, todos_v2_digest_window_minutes: 60,
  });

  await expect(saveTodosV2AttentionPrefs(manager, { todos_v2_pending_review_sla_hours: 12 })).rejects.toBe(conflict);

  expect(request.mock.calls).toEqual([
    ["/assistant", { method: "PUT", headers: { [MANAGER_HEADER]: manager }, json: { todos_v2_pending_review_sla_hours: 12 } }],
    ["/assistant", { dedupe: false, headers: { [MANAGER_HEADER]: manager } }],
  ]);
  expect(getTodosV2State(manager)?.prefs).toMatchObject({
    todos_v2_pending_review_sla_hours: 48, todos_v2_digest_window_minutes: 60,
  });
  expect(patchAssistant).toHaveBeenCalledWith(getTodosV2State(manager)?.prefs);
  expect(refreshTodos).toHaveBeenCalledOnce();
});

it("reads and saves all six attention preferences when the server omits the retired todos_v2 flag", async () => {
  const manager = "personal";
  chooseManager(manager);
  const request = vi.mocked(api);
  request.mockResolvedValueOnce({
    manager,
    settings_revision: "rev-42",
    todos_v2_auto_seen: "subtasks",
    todos_v2_pending_review_sla_hours: 12,
    todos_v2_can_wait_sla_hours: 24,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: "23:00-07:00",
    todos_v2_digest_window_minutes: 30,
  });

  const read = await readTaskAttentionSettings(manager);
  expect(getTodosV2State(manager)?.revision).toBe("rev-42");
  expect(read.prefs).toEqual({
    todos_v2_auto_seen: "subtasks",
    todos_v2_pending_review_sla_hours: 12,
    todos_v2_can_wait_sla_hours: 24,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: "23:00-07:00",
    todos_v2_digest_window_minutes: 30,
  });

  request.mockResolvedValueOnce({
    manager,
    settings_revision: "rev-43",
    ...read.prefs,
    todos_v2_digest_window_minutes: 60,
  });
  const saved = await saveTodosV2AttentionPrefs(manager, { todos_v2_digest_window_minutes: 60 });
  expect(request).toHaveBeenLastCalledWith("/assistant", {
    method: "PUT",
    headers: { [MANAGER_HEADER]: manager },
    json: { todos_v2_digest_window_minutes: 60 },
  });
  expect(saved.todos_v2_digest_window_minutes).toBe(60);
  expect(getTodosV2State(manager)).toEqual({ prefs: saved, revision: "rev-43" });
});
