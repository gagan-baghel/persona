// @vitest-environment jsdom
// Settings › Notifications › Extension alerts (#13402): hidden without the hub feature or an empty list, one switch
// per category with the extension name as hint (plus a plain-words reason when the switch is dimmed: config-file
// read-only can_disable=false, read-only session, or Saving while pending), optimistic toggles that persist through the
// contribution PUT, and a revert plus a failure toast when the hub refuses.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/extension-notifications/categories.json";
import { setToken } from "../../lib/api";
import type { ExtensionAlertCategory } from "../../lib/extension-notifications-wire";

const hub = vi.hoisted(() => ({ features: [] as string[], readOnlySession: false }));
const alerts = vi.hoisted(() => ({ load: vi.fn(), set: vi.fn() }));
const toast = vi.fn();

vi.mock("../../lib/store", () => ({
  getState: () => hub,
  hubHas: (features: string[], feature: string) => features.includes(feature),
  useStore: <T,>(select: (s: typeof hub) => T): T => select(hub),
}));
vi.mock("../../lib/extension-alerts", () => ({
  EXTENSION_NOTIFY_CATEGORIES_FEATURE: "extension_notify_categories",
  loadAlertCategories: (...args: unknown[]) => alerts.load(...args),
  setAlertCategory: (...args: unknown[]) => alerts.set(...args),
}));
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: (...args: unknown[]) => toast(...args),
}));

import { ExtensionAlertSettings } from "./ExtensionAlertSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const FLAG = "extension_notify_categories";
const categories = fixture.cases[0].expected.categories.categories as unknown as ExtensionAlertCategory[];

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const render = () => act(async () => root.render(<ExtensionAlertSettings />));
const switchNamed = (label: string) =>
  host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${label}"]`);

beforeEach(() => {
  hub.features = [];
  hub.readOnlySession = false;
  alerts.load.mockReset();
  alerts.set.mockReset();
  alerts.set.mockResolvedValue(undefined);
  toast.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Extension alerts settings", () => {
  it("renders nothing and does not read the list when the hub lacks the feature", async () => {
    await render();
    await flush();
    expect(host.querySelector("[data-group-title]")).toBeNull();
    expect(host.textContent).toBe("");
    expect(alerts.load).not.toHaveBeenCalled();
  });

  it("renders nothing when the feature is on but the list is empty (older manager or no categories)", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue([]);
    await render();
    await flush();
    expect(alerts.load).toHaveBeenCalledTimes(1);
    expect(host.querySelector("[data-group-title]")).toBeNull();
    expect(host.textContent).toBe("");
  });

  it("renders one switch per category with the title as label and the extension name as hint", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    expect(host.querySelector("[data-group-title]")?.textContent).toBe("扩展提醒");
    expect(host.textContent).toContain("关闭后，你的所有设备都不再收到这类提醒。");
    for (const c of categories) {
      const sw = switchNamed(c.title);
      expect(sw).toBeTruthy();
      expect(sw?.getAttribute("aria-checked")).toBe(String(c.enabled));
      const hint = sw?.closest("[data-row]")?.querySelector("[data-row-hint]")?.textContent ?? "";
      // The extension name leads the secondary line; only the config-file read-only (can_disable:false) row appends a
      // reason in the owner session, and it uses the shared cross-client wording.
      expect(hint.startsWith(c.extension_name)).toBe(true);
      if (!c.can_disable) {
        expect(hint).toBe(`${c.extension_name} · 在这个助手的配置文件中设置，请到那里修改`);
      } else {
        expect(hint).toBe(c.extension_name);
      }
    }
    // The fixture's P0 category is marked cannot-disable (a read-only config-file extension): its switch is disabled
    // and the secondary line says why instead of showing only the extension name (#23142 controller point 2).
    expect(switchNamed("Medication reminders")?.disabled).toBe(true);
    expect(
      switchNamed("Medication reminders")
        ?.closest("[data-row]")
        ?.querySelector("[data-row-hint]")
        ?.textContent,
    ).toBe("Health reminders · 在这个助手的配置文件中设置，请到那里修改");
    expect(switchNamed("Water reminders")?.disabled).toBe(false);
    expect(switchNamed("Movement reminders")?.getAttribute("aria-checked")).toBe("false");
  });

  it("explains the read-only view session on every row's secondary line", async () => {
    hub.features = [FLAG];
    hub.readOnlySession = true;
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();
    for (const c of categories) {
      const sw = switchNamed(c.title)!;
      expect(sw.disabled, c.title).toBe(true);
      const hint = sw.closest("[data-row]")?.querySelector("[data-row-hint]")?.textContent ?? "";
      if (!c.can_disable) {
        // The stable config-file read-only reason takes precedence over the session reason.
        expect(hint).toBe(`${c.extension_name} · 在这个助手的配置文件中设置，请到那里修改`);
      } else {
        // Every otherwise-editable row in a read-only/view session names the owner-only reason.
        expect(hint).toBe(`${c.extension_name} · 只有所有者可以更改这类提醒`);
      }
    }
    // Explicit anchors for the two states the finding calls out.
    expect(
      switchNamed("Medication reminders")
        ?.closest("[data-row]")
        ?.querySelector("[data-row-hint]")
        ?.textContent,
    ).toContain("在这个助手的配置文件中设置，请到那里修改");
    expect(
      switchNamed("Water reminders")
        ?.closest("[data-row]")
        ?.querySelector("[data-row-hint]")
        ?.textContent,
    ).toBe("Health reminders · 只有所有者可以更改这类提醒");
    expect(
      switchNamed("Morning briefing")
        ?.closest("[data-row]")
        ?.querySelector("[data-row-hint]")
        ?.textContent,
    ).toBe("Daily briefing · 只有所有者可以更改这类提醒");
  });

  it("shows the Saving word on the row whose own PUT is in flight", async () => {
    hub.features = [FLAG];
    hub.readOnlySession = false;
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    let settlePut: (error?: unknown) => void = () => {};
    alerts.set.mockImplementationOnce(
      () => new Promise<void>((resolve, reject) => { settlePut = (error) => (error ? reject(error) : resolve()); }),
    );
    const water = switchNamed("Water reminders")!;
    await act(async () => water.click());
    const pendingHint = switchNamed("Water reminders")
      ?.closest("[data-row]")
      ?.querySelector("[data-row-hint]")
      ?.textContent;
    expect(pendingHint).toBe("Health reminders · 正在保存…");
    expect(switchNamed("Water reminders")?.disabled).toBe(true);

    await act(async () => {
      settlePut();
      await Promise.resolve();
    });
    await flush();
    expect(
      switchNamed("Water reminders")
        ?.closest("[data-row]")
        ?.querySelector("[data-row-hint]")
        ?.textContent,
    ).toBe("Health reminders");
  });

  it("flips the switch at once and saves through the category contribution", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    const hydration = categories[1]; // enabled: true
    const sw = switchNamed("Water reminders")!;
    await act(async () => sw.click());
    expect(sw.getAttribute("aria-checked")).toBe("false"); // optimistic
    // The toggle passes the credential snapshot captured with the rows as an explicit pinned auth context.
    expect(alerts.set).toHaveBeenCalledWith(
      hydration,
      false,
      expect.objectContaining({ tokenOwner: expect.stringMatching(/^credential-\d+$/) }),
    );
    await flush();
    expect(switchNamed("Water reminders")?.getAttribute("aria-checked")).toBe("false");
  });

  it("reverts the switch and toasts with the error when the PUT fails", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    // Hold the PUT open so the optimistic state is observable before the refusal lands.
    let rejectPut: (error: unknown) => void = () => {};
    alerts.set.mockReturnValueOnce(new Promise<unknown>((_, reject) => { rejectPut = reject; }));

    const movement = categories[2]; // enabled: false
    const sw = switchNamed("Movement reminders")!;
    await act(async () => sw.click());
    expect(sw.getAttribute("aria-checked")).toBe("true"); // optimistic before the answer
    expect(alerts.set).toHaveBeenCalledWith(
      movement,
      true,
      expect.objectContaining({ tokenOwner: expect.stringMatching(/^credential-\d+$/) }),
    );

    await act(async () => {
      rejectPut(new Error("500 hub refused"));
      await Promise.resolve();
    });
    await flush();
    expect(switchNamed("Movement reminders")?.getAttribute("aria-checked")).toBe("false"); // reverted
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("无法更改这类提醒"), "error");
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("500 hub refused"), "error");
  });
});

// Round-2 GPT verifier finding: a mounted Extension alerts section must follow credential generation exactly like
// the other mounted notification controls (NotificationConsumers.credential.test.tsx). A token replacement retires the
// old login's categories, reads and writes: stale rows must hide at once, the old read is aborted/fenced, and a write
// already in flight cannot apply or toast into the replacement login.
describe("Extension alerts follow credential generation", () => {
  const titled = (suffix: string) => categories.map((c) => ({ ...c, title: `${c.title}${suffix}` }));
  const loadSignal = (callIndex: number): AbortSignal => alerts.load.mock.calls[callIndex][0] as AbortSignal;
  const controlledRead = <T,>() => {
    let resolve!: (value: T) => void;
    const promise = new Promise<T>((res) => {
      resolve = res;
    });
    return { promise, resolve };
  };

  afterEach(() => {
    // Unmount before resetting the credential so the token change cannot start another read against an
    // exhausted once-mock queue; the file-level afterEach unmounts/removes the host again (idempotent).
    act(() => root.unmount());
    act(() => setToken(""));
    localStorage.clear();
  });

  it("hides a loaded login's rows immediately and rereads the replacement login's list", async () => {
    hub.features = [FLAG];
    const nextCategories = titled(" (work)");
    const nextRead = controlledRead<ExtensionAlertCategory[] | null>();
    alerts.load.mockResolvedValueOnce(categories).mockImplementationOnce(() => nextRead.promise);
    await render();
    await flush();
    expect(switchNamed("Medication reminders")).toBeTruthy();
    expect(alerts.load).toHaveBeenCalledTimes(1);
    expect(loadSignal(0).aborted).toBe(false);

    await act(async () => setToken("test-token-b"));

    // The old login's rows are gone in the same render; the old read is aborted and a new read is started but pending.
    for (const c of categories) expect(switchNamed(c.title), `old row ${c.title}`).toBeNull();
    expect(host.querySelector("[data-group-title]")).toBeNull();
    expect(loadSignal(0).aborted).toBe(true);
    expect(alerts.load).toHaveBeenCalledTimes(2);
    expect(loadSignal(1).aborted).toBe(false);

    await act(async () => nextRead.resolve(nextCategories));
    await flush();
    expect(switchNamed("Medication reminders (work)")).toBeTruthy();
    expect(switchNamed("Water reminders (work)")?.getAttribute("aria-checked")).toBe(
      String(nextCategories[1].enabled),
    );
    // The old login's exact titles never come back.
    for (const c of categories) expect(switchNamed(c.title)).toBeNull();
  });

  it("aborts a pending old-credential read and drops its late answer before showing the new list", async () => {
    hub.features = [FLAG];
    const oldRead = controlledRead<ExtensionAlertCategory[] | null>();
    const newRead = controlledRead<ExtensionAlertCategory[] | null>();
    const nextCategories = titled(" (new)");
    alerts.load.mockImplementationOnce(() => oldRead.promise).mockImplementationOnce(() => newRead.promise);
    await render();
    await flush();
    expect(alerts.load).toHaveBeenCalledTimes(1);
    expect(loadSignal(0).aborted).toBe(false);
    expect(host.querySelector("[data-group-title]")).toBeNull();

    await act(async () => setToken("test-token-b"));
    expect(loadSignal(0).aborted).toBe(true);
    expect(alerts.load).toHaveBeenCalledTimes(2);
    expect(loadSignal(1).aborted).toBe(false);
    expect(host.querySelector("[data-group-title]")).toBeNull();

    // The superseded read answers late with the old login's categories: the fence must drop it.
    await act(async () => oldRead.resolve(categories));
    await flush();
    expect(host.querySelector("[data-group-title]")).toBeNull();
    for (const c of categories) expect(switchNamed(c.title)).toBeNull();

    // The replacement read resolves with the new login's categories.
    await act(async () => newRead.resolve(nextCategories));
    await flush();
    await vi.waitFor(() => expect(switchNamed("Medication reminders (new)")).toBeTruthy());
    expect(host.textContent).toContain("Water reminders (new)");
  });

  it("fences a write started under the old credential so its late result cannot revert or toast into the new login", async () => {
    hub.features = [FLAG];
    const nextCategories = titled(" (new)");
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    const water = categories[1]; // enabled: true
    const oldSwitch = switchNamed("Water reminders")!;
    expect(oldSwitch.getAttribute("aria-checked")).toBe("true");

    let settlePut: (error?: unknown) => void = () => {};
    const put = new Promise<void>((resolve, reject) => {
      settlePut = (error) => (error ? reject(error) : resolve());
    });
    alerts.set.mockImplementationOnce(() => put);
    await act(async () => oldSwitch.click());
    expect(switchNamed("Water reminders")?.getAttribute("aria-checked")).toBe("false"); // optimistic
    expect(alerts.set).toHaveBeenCalledWith(
      water,
      false,
      expect.objectContaining({ tokenOwner: expect.stringMatching(/^credential-\d+$/) }),
    );

    // Replace the credential while the old PUT is still in flight; the reread answers with the new login's list.
    const nextRead = controlledRead<ExtensionAlertCategory[] | null>();
    alerts.load.mockImplementationOnce(() => nextRead.promise);
    toast.mockClear();
    await act(async () => setToken("test-token-b"));
    expect(switchNamed("Water reminders")).toBeNull(); // stale rows hidden immediately
    expect(alerts.load).toHaveBeenCalledTimes(2);

    // The old write refuses late: the fenced continuation must neither toast nor revert the new generation.
    await act(async () => settlePut(new Error("500 old login refused")));
    await flush();
    expect(toast).not.toHaveBeenCalled();

    await act(async () => nextRead.resolve(nextCategories));
    await flush();
    await vi.waitFor(() => expect(switchNamed("Water reminders (new)")).toBeTruthy());
    const newSwitch = switchNamed("Water reminders (new)")!;
    expect(newSwitch.getAttribute("aria-checked")).toBe(String(nextCategories[1].enabled));
    expect(newSwitch.disabled).toBe(false); // the old generation's pending key was cleared

    // A click on the replacement login's row saves the NEW category object through the contribution path, pinned to
    // the replacement token/generation captured with that list.
    alerts.set.mockResolvedValue(undefined);
    await act(async () => newSwitch.click());
    expect(alerts.set).toHaveBeenLastCalledWith(
      nextCategories[1],
      false,
      expect.objectContaining({ token: "test-token-b", tokenOwner: expect.stringMatching(/^credential-\d+$/) }),
    );
    await flush();
    expect(switchNamed("Water reminders (new)")?.getAttribute("aria-checked")).toBe("false");
  });
});
