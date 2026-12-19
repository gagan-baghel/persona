// @vitest-environment jsdom
// Async race tests for ChannelList (manager switches and stale refreshes) and BindSteps (in-flight poll after Cancel).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Channel, ChannelPrompt } from "../../lib/channels";

type Deferred<T> = { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void };
const defer = <T,>(): Deferred<T> => {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));

import { t } from "../../i18n";
import { bindScopedAssistant, ownedAssistant } from "../../lib/scoped-assistant-api";
import { getState } from "../../lib/store";
import { BindSteps, ChannelLink } from "./integrations/ChannelControls";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const initialFeatures = getState().features;

const settle = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const makeChannel = (id: string, name: string): Channel =>
  ({
    id,
    name,
    kind: "im",
    source: "builtin",
    installed: true,
    enabled: true,
    state: "connected",
    capabilities: { push: true },
    bind: "none",
  }) as Channel;

beforeEach(() => {
  getState().features = ["channels"];
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: false,
    media: query,
    addEventListener() {},
    removeEventListener() {},
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  getState().features = initialFeatures;
});

describe("channel link and binding races", () => {
  it("keeps the new assistant's channel link when the previous assistant's list arrives late", async () => {
    const alphaList = defer<{ channels: Channel[] }>();
    const betaList = defer<{ channels: Channel[] }>();
    const extension = { kind: "extension", id: "example-chat" };
    const alpha = { ...bindScopedAssistant(ownedAssistant("alpha"), extension), read: vi.fn().mockReturnValue(alphaList.promise) };
    const beta = { ...bindScopedAssistant(ownedAssistant("beta"), extension), read: vi.fn().mockReturnValue(betaList.promise) };
    const openAlpha = vi.fn();
    const openBeta = vi.fn();

    await act(async () => root.render(<ChannelLink id="chat" client={alpha} onOpen={openAlpha} />));
    expect(alpha.read).toHaveBeenCalledOnce();
    expect(alpha.read).toHaveBeenCalledWith("/channels", { signal: expect.any(AbortSignal) });

    await act(async () => root.render(<ChannelLink id="chat" client={beta} onOpen={openBeta} />));
    expect(beta.read).toHaveBeenCalledOnce();
    expect(beta.read).toHaveBeenCalledWith("/channels", { signal: expect.any(AbortSignal) });

    await act(async () => betaList.resolve({ channels: [makeChannel("chat", "Beta Slack")] }));
    expect(host.textContent).toContain("Beta Slack");
    await act(async () => alphaList.resolve({ channels: [makeChannel("chat", "Alpha Slack")] }));
    expect(host.textContent).toContain("Beta Slack");
    expect(host.textContent).not.toContain("Alpha Slack");

    await act(async () => host.querySelector("button")!.click());
    expect(openBeta).toHaveBeenCalledOnce();
    expect(openAlpha).not.toHaveBeenCalled();
  });

  it("prevents an in-flight BindSteps poll from resurrecting a cancelled QR flow or restarting polling", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const qrPrompt: ChannelPrompt = {
      step: "scan",
      kind: "qr",
      qr: { size: 2, rows: ["10", "01"] },
      interval: 1,
    };
    const bindRequests: Deferred<ChannelPrompt>[] = [];
    const bind = vi.fn(() => {
      const req = defer<ChannelPrompt>();
      bindRequests.push(req);
      return req.promise;
    });

    act(() =>
      root.render(
        <BindSteps
          c={{ name: "WeChat", bind: "qr" }}
          bind={bind}
          onDone={async () => {}}
        />,
      ),
    );
    await settle();

    // Start binding -> QR step appears.
    const startBtn = host.querySelector<HTMLButtonElement>("button")!;
    act(() => startBtn.click());
    await settle();
    expect(bindRequests).toHaveLength(1);
    await act(async () => bindRequests[0].resolve(qrPrompt));
    await settle();
    expect(host.querySelector('svg[role="img"]')).not.toBeNull();

    // Advance timer 1s so useStepPolling kicks off an in-flight poll request.
    await act(async () => { vi.advanceTimersByTime(1000); });
    await settle();
    expect(bindRequests).toHaveLength(2);

    // User cancels while the poll request is still in flight.
    const cancelBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("common.cancel"),
    )!;
    expect(cancelBtn).toBeTruthy();
    act(() => cancelBtn.click());
    await settle();
    expect(host.querySelector('svg[role="img"]')).toBeNull();

    // Stale in-flight poll resolves after Cancel: must not resurrect QR UI or schedule further polls.
    await act(async () => bindRequests[1].resolve(qrPrompt));
    await settle();
    expect(host.querySelector('svg[role="img"]')).toBeNull();

    await act(async () => { vi.advanceTimersByTime(5000); });
    await settle();
    expect(bind).toHaveBeenCalledTimes(2);
  });
});
