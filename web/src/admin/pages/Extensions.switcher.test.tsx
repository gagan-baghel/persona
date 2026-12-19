// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia;
  Element.prototype.scrollIntoView ??= function () {};
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { resetExtensionRoot, setCsrf, setTransport } from "../api";
import type { AdminExtension, AdminManager } from "../types";
import { Extensions } from "./Extensions";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
};

const makeExt = (id: string, name: string): AdminExtension => ({
  id,
  name,
  kind: "connectors",
  source: "installed",
  status: "running",
  enabled: true,
  permissions: [],
});

const MULTI_MANAGERS: AdminManager[] = [
  { id: "assistant", name: "Persona", online: true, default: true, builtin: true, host: "home-server" },
  { id: "work-mac", name: "Work", online: true, host: "work-mac.local" },
  { id: "work-linux", name: "Work", online: true, host: "dev-box.local" },
  { id: "lab", name: "Lab", online: false, host: "lab-nas.local", last_seen: new Date(Date.now() - 120 * 60_000).toISOString() },
];

interface Harness {
  managers?: AdminManager[] | "404";
  defaultId?: string;
  extensions?: Record<string, AdminExtension[]>;
}

function setupTransport(cfg: Harness) {
  const calls: { path: string; assistant: string | null }[] = [];
  const exts = cfg.extensions ?? {
    assistant: [makeExt("home-ext", "Home Notes")],
    "work-mac": [makeExt("work-ext", "Work Calendar")],
    "work-linux": [makeExt("linux-ext", "Build Notify")],
  };
  setTransport(async (path, init) => {
    const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    const assistant = new Headers(init.headers).get("X-Persona-Manager");
    calls.push({ path, assistant });
    if (path === "/api/v1/admin/managers") {
      if (cfg.managers === "404") return reply({ error: "not found" }, 404);
      const list = cfg.managers ?? MULTI_MANAGERS;
      return reply({ managers: list, default: cfg.defaultId ?? list.find((m) => m.default)?.id ?? "assistant" });
    }
    if (path.startsWith("/api/v1/admin/extensions")) {
      if (assistant !== null) {
        if (!assistant || !/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/.test(assistant)) {
          return reply({ error: "expected a single valid manager ID", code: "invalid_manager" }, 400);
        }
        const list = cfg.managers === "404" ? [] : (cfg.managers ?? MULTI_MANAGERS);
        const found = list.find((m) => m.id === assistant);
        if (!found) return reply({ error: `no such manager: ${assistant}`, code: "no_manager" }, 404);
        if (!found.online) return reply({ error: `${found.name} is offline`, code: "assistant_offline" }, 503);
      }
      const target = assistant ?? (cfg.defaultId ?? "assistant");
      if (path === "/api/v1/admin/extensions") {
        return reply({ can_install: true, upload_most: 200 << 20, extensions: exts[target] ?? [] });
      }
      if (path.includes("metrics") || path.includes("markets") || path.includes("catalog")) {
        return reply({ error: "not found" }, 404);
      }
    }
    return reply({ extensions: [], items: [] });
  });
  return calls;
}

const render = async (url = "/admin/extensions") => {
  history.replaceState(null, "", url);
  await act(async () => root.render(<Extensions />));
  await flush();
};

const scopeBar = () => host.querySelector<HTMLElement>("[data-assistant-scope-bar]");
const radios = () => [...host.querySelectorAll<HTMLButtonElement>('[data-assistant-scope-bar] [role="radio"]')];
const nonDefaultNotice = () => host.querySelector<HTMLElement>("[data-assistant-non-default]");

beforeEach(() => {
  resetExtensionRoot();
  setCsrf("tok");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  document.body.innerHTML = "";
  history.replaceState(null, "", "/");
  setTransport((path, init) => fetch(path, init));
  resetExtensionRoot();
  setCsrf("");
});

describe("Admin Extensions assistant switcher (#29506)", () => {
  it("hides the switcher on single-assistant hubs when no ?assistant= is set", async () => {
    setupTransport({ managers: [MULTI_MANAGERS[0]] });
    await render("/admin/extensions");
    expect(scopeBar()).toBeNull();
    expect(host.textContent).toContain("Home Notes");
  });

  it("degrades gracefully when an older hub returns 404 for GET /api/v1/admin/managers", async () => {
    setupTransport({ managers: "404" });
    await render("/admin/extensions");
    expect(scopeBar()).toBeNull();
    expect(host.textContent).toContain("Home Notes");
    expect(host.textContent).not.toContain("无法加载数据");
  });

  it("shows multi-assistant switcher with disambiguation, switches assistants, clears stale params, and reacts to popstate", async () => {
    const calls = setupTransport({});
    await render("/admin/extensions?mock=app&extension=home-ext#network");

    expect(scopeBar()).not.toBeNull();
    expect(nonDefaultNotice()).toBeNull();
    const btns = radios();
    expect(btns).toHaveLength(4);
    expect(btns[0].getAttribute("aria-checked")).toBe("true");
    expect(btns[0].textContent).toContain("Persona");
    expect(btns[0].textContent).toContain("默认");
    // Same-name "Work" assistants are disambiguated by host.
    expect(btns[1].textContent).toContain("Work");
    expect(btns[1].textContent).toContain("work-mac.local");
    expect(btns[2].textContent).toContain("Work");
    expect(btns[2].textContent).toContain("dev-box.local");
    expect(btns[3].textContent).toContain("Lab");
    expect(btns[3].textContent).toContain("离线");
    expect(host.textContent).toContain("Home Notes");

    // Switch to non-default "Work (work-mac.local)".
    await act(async () => btns[1].click());
    await flush();

    expect(location.search).toBe("?mock=app&assistant=work-mac");
    expect(location.hash).toBe("");
    expect(radios()[1].getAttribute("aria-checked")).toBe("true");
    expect(nonDefaultNotice()).not.toBeNull();
    expect(nonDefaultNotice()!.textContent).toContain("Work");
    expect(nonDefaultNotice()!.textContent).toContain("work-mac.local · work-mac");
    expect(host.textContent).toContain("Work Calendar");
    expect(host.textContent).not.toContain("Home Notes");
    expect(calls.some((c) => c.path === "/api/v1/admin/extensions" && c.assistant === "work-mac")).toBe(true);

    // Browser back (popstate) returns to default assistant and reloads its extensions.
    history.replaceState(null, "", "/admin/extensions?mock=app");
    await act(async () => {
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    await flush();

    expect(radios()[0].getAttribute("aria-checked")).toBe("true");
    expect(nonDefaultNotice()).toBeNull();
    expect(host.textContent).toContain("Home Notes");
  });

  it("fails closed on offline assistant (503 assistant_offline), shows last seen, and lets admin retry or switch", async () => {
    const calls = setupTransport({});
    await render("/admin/extensions?assistant=lab");

    // Never silently falls back to default.
    expect(location.search).toBe("?assistant=lab");
    expect(scopeBar()).not.toBeNull();
    expect(radios()[3].getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).toContain("「Lab」当前离线");
    expect(host.textContent).toContain("上次在线：");
    expect(host.textContent).not.toContain("Home Notes");
    expect([...host.querySelectorAll("button")].find((b) => b.textContent?.includes("安装扩展"))).toBeUndefined();

    // Retry re-queries both roster and extensions.
    const beforeManagers = calls.filter((c) => c.path === "/api/v1/admin/managers").length;
    const retryBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("重试"))!;
    await act(async () => retryBtn.click());
    await flush();
    expect(calls.filter((c) => c.path === "/api/v1/admin/managers").length).toBeGreaterThan(beforeManagers);

    // One-click switch to default assistant recovers cleanly.
    const switchBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("切回默认（Persona）"))!;
    await act(async () => switchBtn.click());
    await flush();
    expect(location.search).toBe("?assistant=assistant");
    expect(host.textContent).toContain("Home Notes");
  });

  it("fails closed on unknown assistant (404 no_manager) and keeps switcher usable", async () => {
    setupTransport({});
    await render("/admin/extensions?assistant=ghost");

    expect(location.search).toBe("?assistant=ghost");
    expect(scopeBar()).not.toBeNull();
    expect(radios().every((r) => r.getAttribute("aria-checked") === "false")).toBe(true);
    expect(host.textContent).toContain("找不到助手「ghost」");
    expect(host.textContent).not.toContain("Home Notes");

    const switchBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("切回默认（Persona）"))!;
    await act(async () => switchBtn.click());
    await flush();
    expect(location.search).toBe("?assistant=assistant");
    expect(host.textContent).toContain("Home Notes");
  });

  it.each(["?assistant=", "?assistant=a&assistant=b"])("fails closed on invalid selector %s (400 invalid_manager) and recovers on click", async (search) => {
    setupTransport({});
    await render(`/admin/extensions${search}`);

    expect(scopeBar()).not.toBeNull();
    expect(radios().every((r) => r.getAttribute("aria-checked") === "false")).toBe(true);
    expect(host.textContent).toContain("地址中的助手参数无效");
    expect(host.textContent).not.toContain("Home Notes");

    const switchBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("切回默认（Persona）"))!;
    await act(async () => switchBtn.click());
    await flush();
    expect(location.search).toBe("?assistant=assistant");
    expect(host.textContent).toContain("Home Notes");
  });
});
