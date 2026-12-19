// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { clearExecutionCatalogCache, type DiscoveredToolsResponse } from "../../lib/execution";
import { DiscoveredToolsCard } from "./DiscoveredToolsCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const json = (body: unknown, code = 200) =>
  new Response(JSON.stringify(body), { status: code, headers: { "content-type": "application/json" } });

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(async () => {
  clearExecutionCatalogCache();
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("DiscoveredToolsCard", () => {
  it("hides cleanly on 404 for older hubs", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ error: "not found" }, 404)));
    await act(async () => root.render(<DiscoveredToolsCard />));
    await flush();
    expect(host.innerHTML).toBe("");
  });

  it("renders per-machine external tools, source badges, references, auto-grandfathered notice, and toggles opt-in state", async () => {
    let state: DiscoveredToolsResponse = {
      version: 1,
      entries: [
        { key: "runtime:dsh:dsh", machine: "box-1", source: "dsh", launcher: "dsh", enabled: true, auto_grandfathered: true, reason: "referenced by task:rt_1" },
      ],
      tools: [],
      machines: [
        {
          machine: "box-1",
          name: "Office Mac",
          online: true,
          tools: [
            {
              key: "runtime:dsh:dsh",
              machine: "box-1",
              machine_name: "Office Mac",
              online: true,
              launcher: "dsh",
              source: "dsh",
              source_kind: "runtime_socket",
              enabled: true,
              auto_grandfathered: true,
              reason: "referenced by task:rt_1",
              references: ["task:rt_1"],
            },
            {
              key: "shell:zshrc:pi",
              machine: "box-1",
              machine_name: "Office Mac",
              online: true,
              launcher: "pi",
              source: "zshrc",
              source_kind: "shell_path",
              enabled: false,
            },
          ],
        },
      ],
    };

    const calls: { method: string; url: string; body?: unknown }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      if (method === "GET" && url.endsWith("/execution/discovered")) {
        return json(state);
      }
      if (method === "PUT" && url.endsWith("/execution/discovered")) {
        state = {
          ...state,
          ok: true,
          machines: state.machines.map((m) => ({
            ...m,
            tools: m.tools.map((tool) =>
              tool.machine === body.machine && tool.launcher === body.launcher
                ? { ...tool, enabled: body.enabled, auto_grandfathered: false }
                : tool,
            ),
          })),
        };
        return json(state);
      }
      return json({ error: "not found" }, 404);
    }));

    await act(async () => root.render(<DiscoveredToolsCard />));
    await flush();

    expect(host.textContent).toContain(t("execution.discovered_title"));
    expect(host.textContent).toContain("Office Mac");
    expect(host.textContent).toContain(t("execution.discovered_source_runtime"));
    expect(host.textContent).toContain(t("execution.discovered_source_shell"));
    expect(host.textContent).toContain(t("execution.discovered_grandfathered"));
    expect(host.textContent).toContain("task:rt_1");

    const piRow = host.querySelector('[data-discovered-tool="box-1:pi"]')!;
    const piSwitch = piRow.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(piSwitch.getAttribute("aria-checked")).toBe("false");

    await act(async () => {
      piSwitch.click();
    });
    await flush();

    expect(calls.some((c) => c.method === "PUT" && c.url.endsWith("/execution/discovered"))).toBe(true);
    const put = calls.find((c) => c.method === "PUT")!;
    expect(put.body).toEqual({ machine: "box-1", source: "zshrc", launcher: "pi", enabled: true });
    expect(piSwitch.getAttribute("aria-checked")).toBe("true");

    // Turning off a grandfathered tool sends enabled=false and clears the auto-grandfathered badge.
    const dshRow = host.querySelector('[data-discovered-tool="box-1:dsh"]')!;
    const dshSwitch = dshRow.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(dshSwitch.getAttribute("aria-checked")).toBe("true");
    await act(async () => {
      dshSwitch.click();
    });
    await flush();
    expect(dshSwitch.getAttribute("aria-checked")).toBe("false");
    expect(dshRow.textContent).not.toContain(t("execution.discovered_grandfathered"));
  });

  it("shows empty hint when no external tools are discovered", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ version: 1, tools: [], machines: [], entries: [] })));
    await act(async () => root.render(<DiscoveredToolsCard />));
    await flush();
    expect(host.textContent).toContain(t("execution.discovered_empty"));
  });

  it("hides core auto-enabled cursor entries while keeping external tools toggleable", async () => {
    const state: DiscoveredToolsResponse = {
      version: 1,
      entries: [],
      tools: [],
      machines: [
        {
          machine: "box-1",
          name: "Office Mac",
          online: true,
          tools: [
            {
              key: "shell:zshrc:cursor",
              machine: "box-1",
              machine_name: "Office Mac",
              online: true,
              launcher: "cursor",
              display_name: "Cursor",
              agent: "cursor",
              source: "zshrc",
              source_kind: "shell_path",
              enabled: false,
            },
            {
              key: "shell:zshrc:pi",
              machine: "box-1",
              machine_name: "Office Mac",
              online: true,
              launcher: "pi",
              source: "zshrc",
              source_kind: "shell_path",
              enabled: false,
            },
          ],
        },
      ],
    };
    vi.stubGlobal("fetch", vi.fn(async () => json(state)));
    await act(async () => root.render(<DiscoveredToolsCard />));
    await flush();
    expect(host.querySelector('[data-discovered-tool="box-1:cursor"]')).toBeNull();
    expect(host.querySelector('[data-discovered-tool="box-1:pi"]')).not.toBeNull();
  });
});
