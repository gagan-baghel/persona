// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("./ModelProfiles", () => ({ ModelProfiles: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }, { id: "work", name: "Work" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
  managerOf: () => null,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));

import { initI18n, t } from "../../i18n";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { Toasts } from "../../ui/atoms";
import { AssistantSettings } from "./AssistantSettings";
import {
  customRetentionHours,
  resolveWorkspaceCleanupRetention,
  WorkspaceCleanupRetentionRow,
} from "./WorkspaceCleanupRetention";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

beforeAll(async () => {
  await import("../../ui/WorkspaceNaming");
});

beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=persona");
  resetManagerChoice();
  setRosterDefault("assistant");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

describe("WorkspaceCleanupRetentionRow", () => {
  it("falls back to 24h when value is omitted or blank", () => {
    expect(resolveWorkspaceCleanupRetention(undefined)).toBe("24h");
    expect(resolveWorkspaceCleanupRetention("")).toBe("24h");
    expect(resolveWorkspaceCleanupRetention("   ")).toBe("24h");
    expect(customRetentionHours("48h")).toBe(48);
    expect(customRetentionHours("0h")).toBeNull();
    expect(customRetentionHours("048h")).toBeNull();
    expect(customRetentionHours("off")).toBeNull();

    act(() => {
      root.render(<WorkspaceCleanupRetentionRow value={undefined} onChange={() => {}} />);
    });

    const row = host.querySelector('[data-settings-row="workspace-cleanup-retention"]');
    expect(row).not.toBeNull();
    const select = row!.querySelector<HTMLSelectElement>("select")!;
    expect(select.value).toBe("24h");
    expect([...select.options].map((o) => o.value)).toEqual(["off", "immediate", "12h", "24h", "72h", "168h"]);
  });

  it.each([
    ["en", "1h", "1 hour (custom)"],
    ["en", "48h", "48 hours (custom)"],
    ["zh-Hans", "48h", "48 小时（自定义）"],
    ["ja", "336h", "336 時間（カスタム）"],
  ])("renders legacy custom hours %s in %s without resetting", async (lang, value, expectedLabel) => {
    await initI18n(lang);
    act(() => {
      root.render(<WorkspaceCleanupRetentionRow value={value} onChange={() => {}} />);
    });

    const select = host.querySelector<HTMLSelectElement>('[data-settings-row="workspace-cleanup-retention"] select')!;
    expect(select.value).toBe(value);
    expect(select.selectedOptions[0]?.textContent).toBe(expectedLabel);
    expect([...select.options].map((o) => o.value)).toEqual([value, "off", "immediate", "12h", "24h", "72h", "168h"]);
  });

  it("renders unexpected non-hour custom values without resetting", () => {
    act(() => {
      root.render(<WorkspaceCleanupRetentionRow value="30d" onChange={() => {}} />);
    });

    const select = host.querySelector<HTMLSelectElement>('[data-settings-row="workspace-cleanup-retention"] select')!;
    expect(select.value).toBe("30d");
    expect(select.selectedOptions[0]?.textContent).toBe("30d (custom)");
  });
});

describe("AssistantSettings workspace cleanup retention", () => {
  const retentionSelect = () =>
    host.querySelector<HTMLSelectElement>('[data-settings-row="workspace-cleanup-retention"] select')!;

  async function selectRetention(value: string) {
    await act(async () => {
      const node = retentionSelect();
      node.value = value;
      node.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
  }

  it("switches presets, persists per manager, and preserves legacy custom values across manager switches", async () => {
    const retentions: Record<string, string | undefined> = { assistant: undefined, work: "48h" };
    const writes: { manager: string; body: Record<string, unknown> }[] = [];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      const manager = new Headers(init?.headers).get("X-Persona-Manager")!;
      if (path.endsWith("/assistant")) {
        if (init?.method === "PUT") {
          const body = JSON.parse(String(init.body)) as Record<string, unknown>;
          writes.push({ manager, body });
          if (typeof body.workspace_cleanup_retention === "string") {
            retentions[manager] = body.workspace_cleanup_retention;
          }
        }
        return json({
          manager,
          workspace_naming_version: "workspace-naming/v1",
          task_workspace_preference: "prefer-existing",
          ...(retentions[manager] !== undefined ? { workspace_cleanup_retention: retentions[manager] } : {}),
        });
      }
      if (path.endsWith("/tasks")) return json({ tasks: [] });
      if (path.endsWith("/memory")) return json({ files: [] });
      return json({});
    }));

    await act(async () => {
      root.render(<><AssistantSettings /><Toasts /></>);
    });
    await flush();

    // Missing field defaults to 24h
    expect(retentionSelect().value).toBe("24h");

    // Switch through presets
    await selectRetention("off");
    expect(retentionSelect().value).toBe("off");
    await selectRetention("immediate");
    expect(retentionSelect().value).toBe("immediate");
    await selectRetention("168h");
    expect(retentionSelect().value).toBe("168h");

    // Switch to another manager with a legacy custom 48h setting
    await act(async () => chooseManager("work"));
    await flush();
    expect(retentionSelect().value).toBe("48h");
    expect(retentionSelect().selectedOptions[0]?.textContent).toBe("48 hours (custom)");

    // Switch back to assistant: confirmed value stays 168h
    await act(async () => chooseManager("assistant"));
    await flush();
    expect(retentionSelect().value).toBe("168h");

    expect(writes).toEqual([
      { manager: "assistant", body: { workspace_cleanup_retention: "off" } },
      { manager: "assistant", body: { workspace_cleanup_retention: "immediate" } },
      { manager: "assistant", body: { workspace_cleanup_retention: "168h" } },
    ]);
  });

  it("rolls back and shows an error toast on HTTP failure or unconfirmed echo, keeping legacy custom values intact", async () => {
    let mode: "fail" | "unconfirmed" = "fail";

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      const manager = new Headers(init?.headers).get("X-Persona-Manager")!;
      if (path.endsWith("/assistant")) {
        if (init?.method === "PUT") {
          if (mode === "fail") return json({ error: "server unavailable" }, 503);
          return json({ manager, workspace_cleanup_retention: "48h" });
        }
        return json({
          manager,
          workspace_naming_version: "workspace-naming/v1",
          task_workspace_preference: "prefer-existing",
          workspace_cleanup_retention: "48h",
        });
      }
      if (path.endsWith("/tasks")) return json({ tasks: [] });
      if (path.endsWith("/memory")) return json({ files: [] });
      return json({});
    }));

    await act(async () => {
      root.render(<><AssistantSettings /><Toasts /></>);
    });
    await flush();

    expect(retentionSelect().value).toBe("48h");

    await selectRetention("off");
    expect(retentionSelect().value).toBe("48h");
    expect(document.body.textContent).toContain("Couldn't save:");

    mode = "unconfirmed";
    await selectRetention("168h");
    expect(retentionSelect().value).toBe("48h");
    expect(document.body.textContent).toContain(t("settings-assistantsettings.workspace_cleanup_retention_unconfirmed"));
  });

  it("disables the selector when an older hub omits manager identity", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/assistant")) return json({ notes: "legacy hub" });
      if (path.endsWith("/tasks")) return json({ tasks: [] });
      if (path.endsWith("/memory")) return json({ files: [] });
      return json({});
    }));

    await act(async () => {
      root.render(<AssistantSettings />);
    });
    await flush();

    expect(retentionSelect().disabled).toBe(true);
    expect(retentionSelect().value).toBe("24h");
  });
});
