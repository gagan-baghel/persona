// @vitest-environment jsdom
// A connector's page while its program starts: only the newest read of its status lands. An older answer arriving
// late, or one for a page already left, never puts the page back to "starting" or shows another connector's status.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubConnector } from "../../lib/connectors";

import { t } from "../../i18n";
import { IntegrationDetail } from "./IntegrationDetail";
import { legacyDetailModel } from "./integrations/compat/legacy-catalog-adapter";

type Read = { resolve: (list: HubConnector[]) => void; reject: (error: Error) => void };
const reads: Read[] = [];
const readConnectors = () => new Promise<HubConnector[]>((resolve, reject) => reads.push({ resolve, reject }));
const manager = "assistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const starting = (id: string): HubConnector => ({ id, name: `示例 ${id}`, status: "not_signed_in", enabled: true, capabilities: [] });
const running = (id: string): HubConnector => ({ id, name: `示例 ${id}`, status: "ok", account: `账号 ${id}`, enabled: true, capabilities: ["read"] });

let host: HTMLDivElement;
let root: Root;
const text = () => host.textContent ?? "";
const draw = async (id: string) => {
  const model = {
    ...legacyDetailModel({ kind: "connector", id, manager }, true, () => {}, false),
    readConnectors,
  };
  await act(async () => root.render(<IntegrationDetail target={{ kind: "builtin", id, connectorId: id, manager }} model={model} />));
};
const answer = async (n: number, list: HubConnector[]) => act(async () => reads[n].resolve(list));
const tick = async (ms = 1000) => act(async () => void vi.advanceTimersByTime(ms));

beforeEach(() => {
  vi.useFakeTimers();
  reads.length = 0;
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ bindings: [] }))));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("a connector's page while it starts", () => {
  it("keeps the newest status when an older read answers last, and stops polling", async () => {
    await draw("x");
    await answer(0, [starting("x")]);
    expect(text()).toContain(t("settings-hubconnector.starting", { name: starting("x").name }));

    await tick(); // the poll's first read, still on its way
    expect(reads).toHaveLength(2);
    await tick(3000); // ticks skipped while it hasn't answered
    expect(reads).toHaveLength(2);

    const recheck = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-integrations.refresh")}"]`)!;
    await act(async () => recheck.click());
    expect(reads).toHaveLength(3);
    await answer(2, [running("x")]); // the newer read: signed in
    await answer(1, [starting("x")]); // the older one, late
    expect(text()).toContain("已连接");
    expect(text()).toContain("账号 x");
    expect(text()).not.toContain(t("settings-hubconnector.starting", { name: starting("x").name }));

    await tick(20_000);
    expect(reads).toHaveLength(3); // no longer starting: no more polling
  });

  it("drops a read for the connector opened before", async () => {
    await draw("a");
    expect(reads).toHaveLength(1);
    await draw("b"); // another connector while a's read is on its way
    expect(reads).toHaveLength(2);
    await answer(1, [running("b")]);
    await answer(0, [starting("a")]); // a's list has no b: applied to b it would say "not on hub"
    expect(text()).toContain("账号 b");
    expect(text()).toContain("已连接");
    expect(text()).not.toContain("hub 上没有这个连接器");
  });

  it("applies nothing once the page is gone", async () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    await draw("x");
    act(() => root.unmount());
    root = createRoot(host);
    await answer(0, [running("x")]);
    expect(text()).toBe("");
    expect(errors).not.toHaveBeenCalled();
    errors.mockRestore();
  });

  it("polls starting connectors every 3 seconds calmly until ready, without masking read failures", async () => {
    const startingWithError: HubConnector = {
      id: "extchat",
      name: "Extension Chat",
      status: "starting",
      error: "正在准备运行环境，第一次要一两分钟。",
      guide: ["检查进程日志"],
      enabled: true,
      capabilities: ["status", "login"],
    };
    await draw("extchat");
    await answer(0, [startingWithError]);
    expect(text()).toContain("正在启动");
    expect(text()).toContain("正在准备运行环境，第一次要一两分钟。");
    expect(host.querySelector(".bg-red")).toBeNull();
    expect(host.querySelector(".text-red")).toBeNull();
    expect(text()).not.toContain("修复方式");

    await tick(2900);
    expect(reads).toHaveLength(1);
    await tick(100);
    expect(reads).toHaveLength(2);

    await answer(1, [{ ...startingWithError, status: "ok", account: "User A", error: undefined, guide: undefined }]);
    expect(text()).toContain("已连接");
    await tick(10_000);
    expect(reads).toHaveLength(2);
  });

  it("keeps read failure text red even when last known connector status was starting", async () => {
    await draw("extchat");
    await answer(0, [{
      id: "extchat",
      name: "Extension Chat",
      status: "starting",
      error: "正在准备运行环境，第一次要一两分钟。",
      enabled: true,
      capabilities: ["status"],
    }]);
    expect(host.querySelector(".text-red")).toBeNull();

    await tick(3000);
    await act(async () => reads[1].reject(new Error("Connector read failed")));
    const readError = host.querySelector('[role="alert"]');
    expect(readError?.textContent).toContain("Connector read failed");
    expect(text()).toContain("正在启动");
  });
});
