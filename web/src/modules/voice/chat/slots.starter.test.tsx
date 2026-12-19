// @vitest-environment jsdom
// The new-conversation page's call (`starter.trailingAction`, docs/assistant/voice.md 6.14): the button offered there
// dials; "Calling…" shows over the box while the page opens the conversation; and when the page can no longer start one
// meanwhile (a first message typed and sent goes instead), the call still waiting for its conversation is hung up, so
// the page does not move to it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ComposerAction, StarterPageProps } from "../../../core/module-host";
import type { VoiceProbe } from "../support";
import { hangUp } from "../dialing";
import { chat } from "./slots";

const probe: VoiceProbe = {
  extensions: [{ id: "voice", name: "Voice", kind: "voice", status: "running" }],
  info: { kind: "info", info: { protocol: 2, features: ["target", "runs"], setup: [] } },
};
vi.mock("../support", async (orig) => ({ ...(await orig<typeof import("../support")>()), useVoiceProbe: () => probe }));
vi.mock("../elsewhere", () => ({ callsElsewhere: () => [], deviceLabel: () => "", endCallElsewhere: async () => {} }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const Entry = chat["starter.trailingAction"]!;
let host: HTMLDivElement;
let root: Root;
let offered: ComposerAction | undefined;
const offer = (a: ComposerAction | undefined) => void (offered = a);

beforeEach(() => {
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("AudioWorkletNode", function AudioWorkletNode() {});
  vi.stubGlobal("AudioContext", class { resume = async () => {}; close = async () => {}; });
  Object.defineProperty(navigator, "mediaDevices", { configurable: true, value: { getUserMedia: async () => ({}) } });
  offered = undefined;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  hangUp();
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("the call on the new-conversation page", () => {
  it("offers the call beside Send, shows Calling… at the press, and hangs up when the page can no longer start one", async () => {
    let wanted: (() => boolean) | undefined;
    let finish: ((c: null) => void) | undefined;
    const open: StarterPageProps["open"] = (w) => {
      wanted = w;
      return new Promise((r) => (finish = r)); // still opening
    };
    const calling = vi.fn();
    act(() => root.render(<Entry label="Persona" canStart open={open} calling={calling} offer={offer} />));
    expect(calling).toHaveBeenLastCalledWith(null);
    expect(offered).toMatchObject({ icon: "call", primary: true, attributes: { "data-testid": "composer-voice", "data-voice-mode": "start" } });
    act(() => offered!.onClick());
    expect(wanted?.()).toBe(true);
    expect(host.querySelector('[data-testid="voice-dialing"]')).not.toBeNull();
    expect(offered).toBeUndefined(); // the button gives way while it calls
    // the page goes offline meanwhile: it can no longer start one for the call, which hangs up until the start is over
    expect(calling).toHaveBeenLastCalledWith("opening"); // the page holds its box
    act(() => root.render(<Entry label="Persona" canStart={false} open={open} calling={calling} offer={offer} />));
    expect(wanted?.()).toBe(false);
    expect(calling).toHaveBeenLastCalledWith("ending"); // the page may take a first message again (not on the main page)
    expect(host.querySelector('[data-testid="voice-dialing"]')?.getAttribute("data-voice-dialing")).toBe("ending");
    expect(host.querySelector('[data-testid="voice-dialing-cancel"]')).toBeNull();
    // the start is over: nothing is left calling
    await act(async () => finish?.(null));
    expect(host.querySelector('[data-testid="voice-dialing"]')).toBeNull();
    expect(calling).toHaveBeenLastCalledWith(null);
  });

  it("lets go of the page's box when its part goes while the call is on its way (the module switched off)", () => {
    const calling = vi.fn();
    act(() => root.render(<Entry label="Persona" canStart open={() => new Promise(() => {})} calling={calling} offer={offer} />));
    act(() => offered!.onClick());
    expect(calling).toHaveBeenLastCalledWith("opening");
    act(() => root.render(<></>));
    expect(calling).toHaveBeenLastCalledWith(null);
  });

  it("offers nothing while the page cannot start a conversation", () => {
    act(() => root.render(<Entry label="Persona" canStart={false} open={async () => null} calling={() => {}} offer={offer} />));
    expect(offered).toBeUndefined();
  });
});
