import { afterEach, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { api, ApiError } from "./api";
import { parseDocument } from "./configuration/contract";
import { collaborationRolesSettingsHref, collaborationWorkspaceLabsSource } from "./labs-collaboration-workspace";
import { MANAGER_HEADER } from "./manager-choice";
import { COLLABORATION_ROLES_SETTINGS_ANCHOR } from "./settings-href";
import { onHubEvent, patchAssistant } from "./store";

const { selection } = vi.hoisted(() => ({ selection: { manager: "work" } }));
vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: vi.fn() }));
vi.mock("./manager-choice", async (original) => ({ ...await original<typeof import("./manager-choice")>(), shownManager: () => selection.manager }));
vi.mock("./store", () => ({ onHubEvent: vi.fn(), patchAssistant: vi.fn() }));
afterEach(() => { vi.resetAllMocks(); selection.manager = "work"; });

const all = (collaboration_roles: boolean, workspace_checkpoint_rewind: boolean, worktree_build_cache: boolean) =>
  ({ collaboration_roles, workspace_checkpoint_rewind, worktree_build_cache });

it("reads the three independent switches from one unified document", async () => {
  const manager = "work";
  const source = collaborationWorkspaceLabsSource(manager);
  expect(source.key).toBe(`labs:assistant-collaboration-workspace:${manager}`);
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, true, false) });
  const { doc } = parseDocument(await source.read());
  expect(doc.id).toBe("assistant-collaboration-workspace");
  expect(doc.revision).toBe("0|1|0");
  expect(doc.groups).toHaveLength(1);
  expect(doc.groups[0].fields.map((field) => field.id))
    .toEqual(["collaboration_roles", "workspace_checkpoint_rewind", "worktree_build_cache"]);
  expect(doc.values).toEqual(all(false, true, false));
  expect(api).toHaveBeenCalledWith("/assistant", expect.objectContaining({ headers: { [MANAGER_HEADER]: manager } }));
});

it("writes only the switch that changed, with its own expected value", async () => {
  const manager = "work";
  const source = collaborationWorkspaceLabsSource(manager);
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, true, false) });
  const { doc } = parseDocument(await source.read());
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(true, true, false) });
  const { doc: saved } = parseDocument(await source.update({ ...doc, changes: { collaboration_roles: true } }));
  expect(saved.values.collaboration_roles).toBe(true);
  expect(saved.notices?.collaboration_roles).toEqual({ kind: "info", message: t("settings-labs.collaboration_roles_saved") });
  expect(api).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    method: "PUT",
    headers: { [MANAGER_HEADER]: manager },
    json: { collaboration_roles: true, expected_collaboration_roles: false },
  }));
  expect(patchAssistant).toHaveBeenLastCalledWith(all(true, true, false));

  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(true, true, true) });
  const { doc: cache } = parseDocument(await source.update({ ...saved, changes: { worktree_build_cache: true } }));
  expect(cache.notices?.worktree_build_cache).toEqual({ kind: "info", message: t("settings-labs.worktree_build_cache_saved") });
  expect(api).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: { worktree_build_cache: true, expected_worktree_build_cache: false },
  }));
});

it("writes the shortcuts as one atomic update with all three expected values", async () => {
  const manager = "work";
  const source = collaborationWorkspaceLabsSource(manager);
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, false, false) });
  const { doc } = parseDocument(await source.read());
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(true, true, true) });
  const { doc: on } = parseDocument(await source.update({
    ...doc,
    changes: { collaboration_roles: true, workspace_checkpoint_rewind: true, worktree_build_cache: true },
  }));
  expect(on.values).toEqual(all(true, true, true));
  expect(on.notices?.collaboration_roles).toBeUndefined();
  expect(api).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: {
      collaboration_roles: true, expected_collaboration_roles: false,
      workspace_checkpoint_rewind: true, expected_workspace_checkpoint_rewind: false,
      worktree_build_cache: true, expected_worktree_build_cache: false,
    },
  }));
  expect(patchAssistant).toHaveBeenLastCalledWith(all(true, true, true));

  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, false, false) });
  const { doc: off } = parseDocument(await source.update({
    ...on,
    changes: { collaboration_roles: false, workspace_checkpoint_rewind: false, worktree_build_cache: false },
  }));
  expect(off.values).toEqual(all(false, false, false));
  expect(api).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: {
      collaboration_roles: false, expected_collaboration_roles: true,
      workspace_checkpoint_rewind: false, expected_workspace_checkpoint_rewind: true,
      worktree_build_cache: false, expected_worktree_build_cache: true,
    },
  }));
});

it("keeps a field an older manager omits read-only and out of the write", async () => {
  const manager = "work";
  const source = collaborationWorkspaceLabsSource(manager);
  vi.mocked(api).mockResolvedValueOnce({ manager, collaboration_roles: false });
  const { doc } = parseDocument(await source.read());
  expect(doc.revision).toBe("0|-|-");
  expect(doc.groups[0].fields[0].read_only).toBeUndefined();
  expect(doc.groups[0].fields[1].read_only).toBe(true);
  expect(doc.groups[0].fields[1].disabled_reason).toBe(t("settings-labs.checkpoint_rewind_unsupported"));
  expect(doc.groups[0].fields[2].read_only).toBe(true);
  expect(doc.groups[0].fields[2].disabled_reason).toBe(t("settings-labs.worktree_build_cache_unsupported"));

  vi.mocked(api).mockResolvedValueOnce({ manager, collaboration_roles: true });
  const { doc: on } = parseDocument(await source.update({ ...doc, changes: { collaboration_roles: true } }));
  expect(on.values.collaboration_roles).toBe(true);
  expect(api).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: { collaboration_roles: true, expected_collaboration_roles: false },
  }));

  await expect(source.update({
    ...doc,
    changes: { collaboration_roles: true, workspace_checkpoint_rewind: true, worktree_build_cache: true },
  })).rejects.toMatchObject({ code: "configuration_invalid", fieldErrors: expect.arrayContaining([{ id: "workspace_checkpoint_rewind", code: "read_only" }]) });
  expect(vi.mocked(api).mock.calls.filter(([, init]) => init?.method === "PUT")).toHaveLength(1);
});

it("resets a switch to off with its existing expected key", async () => {
  const manager = "work";
  const source = collaborationWorkspaceLabsSource(manager);
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(true, false, false) });
  const { doc } = parseDocument(await source.read());
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, false, false) });
  const { doc: off } = parseDocument(await source.update({ ...doc, reset: ["collaboration_roles"] }));
  expect(off.values.collaboration_roles).toBe(false);
  expect(off.notices?.collaboration_roles?.kind).toBe("info");
  expect(api).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: { collaboration_roles: false, expected_collaboration_roles: true },
  }));
});

it("refuses an unmatched response, surfaces conflicts, and leaves another assistant's store alone", async () => {
  const manager = "work";
  const source = collaborationWorkspaceLabsSource(manager);
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, false, false) });
  const { doc } = parseDocument(await source.read());

  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(false, false, false) });
  await expect(source.update({ ...doc, changes: { collaboration_roles: true } }))
    .rejects.toMatchObject({ code: "configuration_unavailable" });
  expect(patchAssistant).not.toHaveBeenCalled();

  vi.mocked(api).mockResolvedValueOnce({ manager: "personal", ...all(true, false, false) });
  await expect(source.update({ ...doc, changes: { collaboration_roles: true } }))
    .rejects.toMatchObject({ code: "configuration_unavailable" });
  expect(patchAssistant).not.toHaveBeenCalled();

  selection.manager = "personal";
  vi.mocked(api).mockResolvedValueOnce({ manager, ...all(true, false, false) });
  await source.update({ ...doc, changes: { collaboration_roles: true } });
  expect(patchAssistant).not.toHaveBeenCalled();

  vi.mocked(api).mockRejectedValueOnce(new ApiError(409, "Setting changed", { code: "configuration_conflict", error: "Setting changed" }));
  await expect(source.update({ ...doc, changes: { collaboration_roles: true } }))
    .rejects.toMatchObject({ code: "configuration_conflict" });
});

it("refreshes only on settings events for its assistant", () => {
  const changed = vi.fn();
  const stop = vi.fn();
  vi.mocked(onHubEvent).mockReturnValueOnce(stop);
  expect(collaborationWorkspaceLabsSource("work").subscribe?.(changed)).toBe(stop);
  const [name, listener] = vi.mocked(onHubEvent).mock.calls[0];
  expect(name).toBe("assistant_settings");
  listener({ type: "assistant_settings", manager: "personal" });
  expect(changed).not.toHaveBeenCalled();
  listener({ type: "assistant_settings", manager: "work" });
  expect(changed).toHaveBeenCalledTimes(1);
});

it("links to the collaboration roles editor anchor on the Models uses page", () => {
  const href = collaborationRolesSettingsHref("work");
  expect(href).toBe(`/settings?tab=models&manager=work&view=uses#${COLLABORATION_ROLES_SETTINGS_ANCHOR}`);
  expect(COLLABORATION_ROLES_SETTINGS_ANCHOR).toBe("settings-collaboration-roles");
});
