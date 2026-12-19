// @vitest-environment jsdom
import { Blob as NodeBlob } from "node:buffer";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setToken } from "../../lib/api";

vi.mock("../../lib/artifacts-availability", async (original) => ({
  ...(await original<typeof import("../../lib/artifacts-availability")>()),
  useArtifactsEnabled: () => false,
}));

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) =>
      select({ ...real.getState(), machines: [{ id: "m1", name: "M1", online: true }] }),
  };
});

const { HtmlFileView } = await import("./HtmlFileView");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  setToken("secret-hub-token");
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setToken("");
  vi.unstubAllGlobals();
});

describe("HtmlFileView", () => {
  it("defaults scripts off, allows enabling scripts and network, and keeps hub tokens out of srcdoc links", async () => {
    const html = `<!doctype html><html><head><title>Prototype</title></head><body><div id="app"></div><a href="sub.html">Sub</a><a href="report.pdf">PDF</a><a href="../shared/data.json">Data</a><script>document.getElementById('app').textContent='ok';</script></body></html>`;
    const fetchMock = vi.fn(async () => ({
      ok: true,
      status: 200,
      headers: new Headers({ "Content-Type": "text/html" }),
      blob: async () => new NodeBlob([html], { type: "text/html" }),
    }) as unknown as Response);
    vi.stubGlobal("fetch", fetchMock);

    act(() => root.render(<HtmlFileView mid="m1" path="/reports/proto.html" onToggleSidebar={() => {}} />));
    await flush();

    expect(host.querySelector('[role="alert"]')?.textContent ?? "").toBe("");
    const beforeFrame = host.querySelector("iframe")!;
    expect(beforeFrame).not.toBeNull();
    expect(beforeFrame.getAttribute("sandbox")).toContain("allow-top-navigation-by-user-activation");
    expect(beforeFrame.getAttribute("sandbox")).not.toContain("allow-scripts");
    expect(beforeFrame.getAttribute("sandbox")).not.toContain("allow-same-origin");
    expect(beforeFrame.getAttribute("referrerpolicy")).toBe("no-referrer");
    expect(beforeFrame.getAttribute("srcdoc")).toContain("script-src 'none'");
    expect(beforeFrame.getAttribute("srcdoc")).toContain("/machines/m1/html?path=%2Freports%2Fsub.html");
    expect(beforeFrame.getAttribute("srcdoc")).toContain("/machines/m1/files?path=%2Freports&amp;file=%2Freports%2Freport.pdf");
    expect(beforeFrame.getAttribute("srcdoc")).toContain("/machines/m1/files?path=%2Fshared&amp;file=%2Fshared%2Fdata.json");
    expect(beforeFrame.getAttribute("srcdoc")).not.toContain("secret-hub-token");
    expect(beforeFrame.getAttribute("srcdoc")).not.toContain("token=");

    const banner = host.querySelector('[data-testid="html-scripts-blocked-banner"]');
    expect(banner).not.toBeNull();
    await act(async () => banner!.querySelector("button")!.click());
    await flush();

    const afterScripts = host.querySelector("iframe")!;
    expect(afterScripts).not.toBe(beforeFrame);
    expect(afterScripts.getAttribute("sandbox")).toContain("allow-scripts");
    expect(afterScripts.getAttribute("sandbox")).toContain("allow-top-navigation-by-user-activation");
    expect(afterScripts.getAttribute("sandbox")).not.toContain("allow-same-origin");
    expect(afterScripts.getAttribute("srcdoc")).toContain("script-src 'unsafe-inline' 'unsafe-eval'");
    expect(afterScripts.getAttribute("srcdoc")).not.toContain("secret-hub-token");
    expect(afterScripts.getAttribute("srcdoc")).not.toContain("token=");

    const networkBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("session-files-htmlpreview.network"))!;
    await act(async () => networkBtn.click());
    await flush();

    const afterNetwork = host.querySelector("iframe")!;
    expect(afterNetwork.getAttribute("srcdoc")).not.toContain("Content-Security-Policy");
    expect(afterNetwork.getAttribute("srcdoc")).not.toContain("secret-hub-token");
    expect(afterNetwork.getAttribute("srcdoc")).not.toContain("token=");

    const reloadBtn = host.querySelector(`button[aria-label="${t("session-files-htmlpreview.reload")}"]`) as HTMLButtonElement;
    await act(async () => reloadBtn.click());
    await flush();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
