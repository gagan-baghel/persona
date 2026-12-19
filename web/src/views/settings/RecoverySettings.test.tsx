// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { ApiError } from "../../lib/api";
import type { RecoveryCheck, RecoveryOverview } from "../../lib/recovery";
import { dropToastsSaying, Toasts } from "../../ui/atoms";
import { settingsAt, settingsHref, itemIsPage } from "./nav";

const api = vi.hoisted(() => ({ overview: vi.fn(), inspect: vi.fn(), verify: vi.fn() }));
vi.mock("../../lib/recovery", async (original) => ({
  ...await original<typeof import("../../lib/recovery")>(),
  recoveryOverview: api.overview,
  inspectRecoveryBundle: api.inspect,
  verifyRecoveryBundle: api.verify,
}));
const { RecoverySettings } = await import("./RecoverySettings");

const bundle = { id: "a".repeat(64), revision: "revision-1", name: "synthetic.tar", archive_bytes: 8192, modified_at: "2026-01-02T03:04:05Z" };
const overview: RecoveryOverview = {
  capabilities: {
    inspect: { state: "supported" },
    verify: { state: "supported" },
    create: { state: "guided", reason: "writes_quiesced" },
    restore: { state: "unsupported", reason: "terminal_only" },
    download: { state: "unsupported", reason: "private_keys" },
  },
  discovery: { state: "supported" },
  history: { state: "unavailable", reason: "no_authoritative_source" },
  bundles: [bundle],
};
const inspection: RecoveryCheck = {
  kind: "offline_integrity", state: "passed", checked_at: "2026-01-03T03:04:05Z", bundle,
  report: {
    check: "offline_integrity", format: 1, created_at: "2026-01-02T03:04:05Z", archive_bytes: 8192, database_restore_verified: false,
    hub_dump: { files: 1, bytes: 100 }, manager_dump: { files: 1, bytes: 100 }, runtime: { files: 4, bytes: 200 },
    knowledge_base: { state: "included", location: "internal", files: 1, bytes: 50 },
  },
};

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  api.overview.mockReset(); api.inspect.mockReset(); api.verify.mockReset();
  api.overview.mockResolvedValue(overview);
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove(); document.documentElement.classList.remove("dark");
});
async function mount(language = "en") {
  await initI18n(language);
  await act(async () => root.render(<RecoverySettings onBack={() => {}} />));
}
function button(label: string): HTMLButtonElement {
  const found = [...host.querySelectorAll("button")].find((item) => item.textContent === label);
  expect(found, label).toBeDefined();
  return found!;
}

it("opens a Hub secondary page and never implies create, restore, or download", async () => {
  expect(settingsAt("?tab=hub&page=recovery").sub).toBe("recovery");
  expect(settingsHref("hub", "recovery", false)).toBe("/settings?tab=hub&page=recovery");
  expect(itemIsPage("hub")).toBe(true);
  await mount();
  expect(host.textContent).toContain("Recovery");
  expect(host.textContent).toContain("Persona server and built-in assistant databases");
  expect(host.textContent).toContain("Knowledge base");
  expect(host.textContent).toContain("TLS identity");
  expect(host.textContent).toContain("No authoritative restore or drill history");
  expect(host.textContent).toContain("--writes-quiesced");
  expect(host.textContent).toContain("stop the Persona server and built-in assistant");
  expect(api.inspect).not.toHaveBeenCalled(); expect(api.verify).not.toHaveBeenCalled();
  for (const label of ["Create backup", "Restore", "Download", "Export keys"]) {
    expect([...host.querySelectorAll("button")].some((item) => item.textContent === label)).toBe(false);
  }
});

it("inspects only on request and keeps database verification distinct", async () => {
  api.inspect.mockResolvedValue(inspection);
  await mount();
  await act(async () => button("Check integrity").click());
  expect(api.inspect).toHaveBeenCalledWith(bundle.id);
  expect(api.verify).not.toHaveBeenCalled();
  expect(host.textContent).toContain("Offline integrity passed");
  expect(host.textContent).toContain("Database restore not verified");
  expect(host.textContent).not.toContain("Database verification passed");
});

it("verifies databases only on request without calling it a restore drill", async () => {
  api.verify.mockResolvedValue({ ...inspection, kind: "database_restore", report: undefined });
  await mount();
  expect(api.verify).not.toHaveBeenCalled();
  await act(async () => button("Verify databases").click());
  expect(api.verify).toHaveBeenCalledWith(bundle.id);
  expect(api.inspect).not.toHaveBeenCalled();
  expect(host.textContent).toContain("Database verification passed");
  expect(host.textContent).toContain("This is not a restore drill");
});

it("fails closed for malformed bundles and unsupported verification", async () => {
  api.overview.mockResolvedValue({ ...overview, capabilities: { ...overview.capabilities,
    verify: { state: "unsupported", reason: "compose" } } });
  api.inspect.mockResolvedValue({ ...inspection, state: "failed", reason: "invalid_bundle", report: undefined });
  await mount();
  expect(button("Verify databases").disabled).toBe(true);
  expect(host.textContent).toContain("shipped Docker Compose deployment is not supported");
  await act(async () => button("Check integrity").click());
  expect(host.textContent).toContain("Integrity check failed");
  expect(host.textContent).not.toContain("Offline integrity passed");
  expect(host.textContent).not.toContain("Database verification passed");
});

it("drops a passing result when the bundle revision changes", async () => {
  api.inspect.mockResolvedValue(inspection);
  await mount();
  await act(async () => button("Check integrity").click());
  expect(host.textContent).toContain("Offline integrity passed");
  api.overview.mockResolvedValue({ ...overview, bundles: [{ ...bundle, revision: "revision-2", archive_bytes: 9000 }] });
  await act(async () => button("Refresh").click());
  expect(host.textContent).not.toContain("Offline integrity passed");
  expect(host.textContent).toContain("Not checked in this page");
});

it("keeps an old hub and a failed read honest", async () => {
  api.overview.mockRejectedValue(new ApiError(404, "not found", { error: "not found" }));
  await mount();
  expect(host.textContent).toContain("This Persona server does not offer Recovery reads yet");
  expect(host.textContent).not.toContain("Offline integrity passed");
  expect(host.textContent).toContain("--writes-quiesced");
});

it.each([
  ["en", "Recovery"], ["zh-Hans", "恢复"], ["ja", "復旧"],
])("uses the complete %s catalog and semantic tokens in light and dark", async (language, title) => {
  for (const dark of [false, true]) {
    document.documentElement.classList.toggle("dark", dark);
    await mount(language);
    expect(host.textContent).toContain(title);
    expect(host.querySelector(".bg-surface")).not.toBeNull();
    expect(host.querySelector(".text-ink")).not.toBeNull();
    expect(host.innerHTML).not.toMatch(/#[0-9a-fA-F]{6}/);
    if (dark) await act(async () => root.unmount());
    if (dark) { host.remove(); host = document.createElement("div"); document.body.append(host); root = createRoot(host); }
  }
});

it("does not show a false copied toast when copying a recovery command fails", async () => {
  await initI18n("en");
  dropToastsSaying("Copied");
  dropToastsSaying("Couldn't copy");
  const prevClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  const prevExecCommand = document.execCommand;
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: vi.fn(async () => { throw new Error("denied"); }) },
  });
  document.execCommand = vi.fn(() => false);
  try {
    await act(async () => root.render(<><RecoverySettings onBack={() => {}} /><Toasts /></>));
    const copyBtn = host.querySelector<HTMLButtonElement>('button[aria-label="Copy command"]');
    expect(copyBtn).not.toBeNull();
    await act(async () => {
      copyBtn!.click();
      await Promise.resolve();
    });
    const toasts = [...document.querySelectorAll('[aria-live="polite"] > div')].map((el) => el.textContent);
    expect(toasts).toEqual(["Couldn't copy"]);
  } finally {
    if (prevClipboard) Object.defineProperty(navigator, "clipboard", prevClipboard);
    else Reflect.deleteProperty(navigator, "clipboard");
    document.execCommand = prevExecCommand;
    act(() => {
      dropToastsSaying("Copied");
      dropToastsSaying("Couldn't copy");
    });
  }
});

it("clears stale action errors on refresh and drops prior passing check on 404 bundle_missing", async () => {
  api.inspect.mockResolvedValue(inspection);
  api.verify.mockRejectedValue(new ApiError(404, "not found", { error: "not found" }));
  await mount();
  await act(async () => button("Check integrity").click());
  expect(host.textContent).toContain("Offline integrity passed");

  await act(async () => button("Verify databases").click());
  expect(host.textContent).toContain("That bundle is no longer listed");
  expect(host.textContent).not.toContain("Offline integrity passed");

  api.overview.mockResolvedValue({ ...overview, bundles: [] });
  await act(async () => button("Refresh").click());
  expect(host.textContent).not.toContain("That bundle is no longer listed");
  expect(host.textContent).toContain("No bundles found");
});

it("drops a prior passing check when a subsequent check detects bundle_changed", async () => {
  api.inspect.mockResolvedValue(inspection);
  api.verify.mockResolvedValue({
    ...inspection,
    kind: "database_restore",
    bundle: { ...bundle, revision: "revision-2" },
    report: undefined,
  });
  await mount();
  await act(async () => button("Check integrity").click());
  expect(host.textContent).toContain("Offline integrity passed");

  await act(async () => button("Verify databases").click());
  expect(host.textContent).toContain("The bundle changed during the check");
  expect(host.textContent).not.toContain("Offline integrity passed");
});

it("ignores stale overview responses when an older load settles after a newer mount", async () => {
  const deferred = <T,>() => {
    let resolve!: (value: T) => void;
    const promise = new Promise<T>((r) => { resolve = r; });
    return { promise, resolve };
  };
  const first = deferred<RecoveryOverview>();
  const second = deferred<RecoveryOverview>();
  const bundleV2 = { ...bundle, revision: "revision-2", name: "newer.tar" };
  api.overview.mockImplementationOnce(() => first.promise).mockImplementationOnce(() => second.promise);

  await initI18n("en");
  // Simulate StrictMode double-mount: first mount triggers load #1, unmounts, second mount triggers load #2.
  const StrictMode = (await import("react")).StrictMode;
  await act(async () => {
    root.render(<StrictMode><RecoverySettings onBack={() => {}} /></StrictMode>);
  });
  expect(api.overview).toHaveBeenCalledTimes(2);

  // Newer request resolves first with newer.tar.
  await act(async () => {
    second.resolve({ ...overview, bundles: [bundleV2] });
    await Promise.resolve();
  });
  expect(host.textContent).toContain("newer.tar");

  // Older request resolves later with synthetic.tar and must not clobber newer.tar.
  await act(async () => {
    first.resolve(overview);
    await Promise.resolve();
  });
  expect(host.textContent).toContain("newer.tar");
  expect(host.textContent).not.toContain("synthetic.tar");
});

it("keeps loading active when a stale overview request settles while a newer load is in flight", async () => {
  const deferred = <T,>() => {
    let resolve!: (value: T) => void;
    const promise = new Promise<T>((r) => { resolve = r; });
    return { promise, resolve };
  };
  const first = deferred<RecoveryOverview>();
  const second = deferred<RecoveryOverview>();
  const bundleV2 = { ...bundle, revision: "revision-2", name: "fresh.tar" };
  api.overview.mockImplementationOnce(() => first.promise).mockImplementationOnce(() => second.promise);

  await initI18n("en");
  const StrictMode = (await import("react")).StrictMode;
  await act(async () => {
    root.render(<StrictMode><RecoverySettings onBack={() => {}} /></StrictMode>);
  });

  // Older request settles first; loading state must stay active until the newer request settles.
  await act(async () => {
    first.resolve(overview);
    await Promise.resolve();
  });
  expect(button("Refresh").disabled).toBe(true);
  expect(host.textContent).not.toContain("synthetic.tar");

  await act(async () => {
    second.resolve({ ...overview, bundles: [bundleV2] });
    await Promise.resolve();
  });
  expect(button("Refresh").disabled).toBe(false);
  expect(host.textContent).toContain("fresh.tar");
});
