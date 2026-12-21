import { afterEach, expect, it, vi } from "vitest";
import { api, ApiError } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import { parseDocument } from "./configuration/contract";
import { mainContextMenuLabsSource } from "./labs-main-context-menu";
import { t } from "../i18n";

vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: vi.fn() }));
afterEach(() => vi.resetAllMocks());

it("binds the Labs read, save, and reset to the manager whose form was opened", async () => {
  const manager = "example";
  const source = mainContextMenuLabsSource(manager);
  expect(source.key).toBe(`labs:assistant-main-context-menu:${manager}`);
  const request = vi.mocked(api);
  request.mockResolvedValueOnce({ manager, main_context_menu: null });
  const { doc } = parseDocument(await source.read());
  expect(doc.id).toBe("assistant-main-context-menu");
  expect(doc.values.main_context_menu).toBe(false);
  expect(doc.groups[0].fields[0]).toMatchObject({ default: false });
  expect(doc.groups[0].fields[0].details?.map((d) => d.title)).toEqual([
    t("settings-labs.scope"),
    t("settings-labs.activation"),
    t("settings-labs.rollback"),
  ]);
  expect(request).toHaveBeenCalledWith("/assistant", expect.objectContaining({ headers: { [MANAGER_HEADER]: manager } }));
  request.mockResolvedValueOnce({ manager, main_context_menu: true });
  const { doc: saved } = parseDocument(await source.update({ ...doc, changes: { main_context_menu: true } }));
  expect(saved.values.main_context_menu).toBe(true);
  expect(saved.notices?.main_context_menu?.kind).toBe("info");
  expect(request).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    headers: { [MANAGER_HEADER]: manager }, json: { main_context_menu: true, expected_ui_labs: { main_context_menu: null } },
  }));
  request.mockResolvedValueOnce({ manager, main_context_menu: null });
  expect(parseDocument(await source.update({ ...saved, reset: ["main_context_menu"] })).doc.values.main_context_menu).toBe(false);
  expect(request).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: { main_context_menu: null, expected_ui_labs: { main_context_menu: true } },
  }));
});

it("leaves older managers read-only, reports unconfirmed saves, and surfaces 409 conflicts", async () => {
  const source = mainContextMenuLabsSource("example");
  vi.mocked(api).mockResolvedValueOnce({ manager: "example" });
  const { doc } = parseDocument(await source.read());
  expect(doc.groups[0].fields[0].read_only).toBe(true);
  expect(doc.values.main_context_menu).toBe(false);
  expect(doc.groups[0].fields[0].disabled_reason).toBe(t("settings-labs.main_context_menu_unsupported"));

  vi.mocked(api).mockResolvedValueOnce({ manager: "other", main_context_menu: true });
  await expect(source.update({ schema_version: 1, id: doc.id, revision: "false", changes: { main_context_menu: true } }))
    .rejects.toMatchObject({ code: "configuration_unavailable" });

  vi.mocked(api).mockRejectedValueOnce(new ApiError(409, "main_context_menu setting changed", { code: "configuration_conflict", error: "main_context_menu setting changed" }));
  await expect(source.update({ schema_version: 1, id: doc.id, revision: "false", changes: { main_context_menu: true } }))
    .rejects.toMatchObject({ code: "configuration_conflict" });
});
