// @vitest-environment jsdom
// The composer's voice entry (docs/web/web.md "Voice chat"): a chat with a running protocol 2 voice extension offers a
// call; a meeting's room conversation (origin `meeting`, #3862) offers none, since the extension takes only the
// iPhone's meeting calls there and refuses an ordinary one (`meeting_room`). Where the button explains instead of
// starting, what its tap opens (VoiceCall.tsx, a chunk of its own) is fetched before the tap.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import type { LiveCall } from "../../../lib/live-calls-wire";
import type { Session } from "../../../lib/types";
import type { VoiceProbe } from "../support";
import { voiceCalls } from "../calls";
import { requestVoiceCall } from "../../../lib/voice-request";
import { useVoiceEntry, type VoiceOffer } from "./VoiceParts";
import { hangUp, useDialing } from "../dialing";

const probe: VoiceProbe = {
  extensions: [{ id: "voice", name: "Voice", kind: "voice", status: "running" }],
  info: { kind: "info", info: { protocol: 2, features: ["target", "runs", "meeting"], setup: [] } },
};
vi.mock("../support", async (orig) => ({ ...(await orig<typeof import("../support")>()), useVoiceProbe: () => probe }));
const away = vi.hoisted(() => ({ calls: [] as LiveCall[], ended: [] as string[] }));
vi.mock("../elsewhere", () => ({
  callsElsewhere: () => away.calls,
  deviceLabel: (c: LiveCall) => c.device.name ?? "your phone",
  endCallElsewhere: async (c: LiveCall) => void away.ended.push(c.id),
}));
const loaded = vi.hoisted(() => vi.fn());
vi.mock("./VoiceCall", async (original) => {
  loaded();
  return await original<typeof import("./VoiceCall")>();
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let offered: ReturnType<typeof useVoiceEntry>["offer"] | "unset";

/** The new-conversation page's entry (`starter.trailingAction`): no conversation, the page opens one for the call. */
function Starter({ open, off }: { open: (wanted: () => boolean) => Promise<{ machine_id: string; session_id: string } | null>; off?: boolean }) {
  const entry = useVoiceEntry({ mid: "", sid: "", owner: "starter", session: undefined, items: () => [], label: "Persona", off, opens: open });
  offered = entry.offer;
  return <>{entry.dialog}</>;
}

function Entry({ session }: { session: Session }) {
  const entry = useVoiceEntry({ mid: session.machine_id, sid: session.session_id, owner: "test", session, items: () => [], label: "Persona" });
  offered = entry.offer;
  return <>{entry.dialog}</>;
}

const chat = (extra: Partial<Session> = {}) => ({ machine_id: "server", session_id: "8a1d2c3e-0000-4000-8000-000000000002", assistant: true, title: "1112 | 会议 | Design review", ...extra }) as Session;

beforeEach(() => {
  // a secure page in a browser that can record: an ordinary chat offers the call itself
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("AudioWorkletNode", function AudioWorkletNode() {});
  Object.defineProperty(navigator, "mediaDevices", { configurable: true, value: { getUserMedia: async () => ({}) } });
  offered = "unset";
  away.calls = [];
  away.ended = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("the composer's voice entry", () => {
  it("offers a call in an ordinary conversation, its meeting's follow-up included", () => {
    for (const origin of [undefined, "meeting_followup"]) {
      act(() => root.render(<Entry session={chat({ origin })} />));
      expect(offered).toMatchObject({ mode: "start" });
    }
  });

  it("offers no call in a meeting's room conversation", () => {
    act(() => root.render(<Entry session={chat({ origin: "meeting", origin_ref: "8a1d2c3e-0000-4000-8000-000000000001" })} />));
    expect(offered).toBeUndefined();
  });

  it("drops the offer when the page moves from a chat to a room", () => {
    act(() => root.render(<Entry session={chat({ session_id: "a1f3c2d4-0000-4000-8000-000000000001", assistant: false })} />));
    expect(offered).toMatchObject({ mode: "start" });
    act(() => root.render(<Entry session={chat({ origin: "meeting" })} />));
    expect(offered).toBeUndefined();
  });

  it("fetches what the button opens before the tap where it explains, so the tap draws it at once", async () => {
    // the offers above fetched nothing
    expect(loaded).not.toHaveBeenCalled();
    // a plain-HTTP page: the microphone needs a secure context, so the button says why instead of starting
    vi.stubGlobal("isSecureContext", false);
    act(() => root.render(<Entry session={chat()} />));
    expect(offered).toMatchObject({ mode: "explain" });
    await vi.waitFor(() => expect(loaded).toHaveBeenCalledTimes(1));
    await act(async () => {
      await import("./VoiceCall");
    });
    act(() => (offered as VoiceOffer).onClick());
    expect(document.body.querySelector('[data-testid="voice-unavailable"]')).not.toBeNull();
  });

  // #20622: a call goes on while its conversation's page is away, so another chat's button may be tapped during it; as on
  // the iPhone, it asks before it ends that call, and its confirm starts this one inside its own click
  it("asks before ending a call live with another conversation, and calls at once when none is", async () => {
    const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
    act(() => root.render(<Entry session={chat()} />));
    act(() => (offered as VoiceOffer).onClick());
    expect(start).toHaveBeenCalledTimes(1);
    expect(start.mock.calls[0][0]).toMatchObject({ label: "Persona" });
    const live = vi.spyOn(voiceCalls, "liveLabel", "get").mockReturnValue("Codex");
    act(() => (offered as VoiceOffer).onClick());
    expect(start).toHaveBeenCalledTimes(1);
    await vi.waitFor(() => expect(document.body.querySelector('[data-testid="voice-replace"]')).not.toBeNull());
    expect(document.body.querySelector('[data-testid="voice-replace"]')!.textContent).toContain("Codex");
    const buttons = [...document.body.querySelectorAll("button")].filter((b) => b.closest('[role="dialog"]'));
    act(() => buttons.at(-1)!.click());
    expect(start).toHaveBeenCalledTimes(2);
    live.mockRestore();
    start.mockRestore();
  });

  it("asks before calling while another device is on a call (#21320), then calls here and asks that one to hang up", async () => {
    const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
    away.calls = [{ id: "voice-1", kind: "voice", device: { id: "dev_phone", name: "iPhone", kind: "phone" }, machine_id: "server", session_id: "main1", started_at: "2026-12-03T09:00:00Z" } as unknown as LiveCall];
    act(() => root.render(<Entry session={chat()} />));
    act(() => (offered as VoiceOffer).onClick());
    expect(start).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(document.body.querySelector('[data-testid="voice-replace"]')).not.toBeNull());
    expect(document.body.querySelector('[data-testid="voice-replace"]')!.textContent).toBe(t("voice.elsewhere_question", { device: "iPhone" }));
    const buttons = [...document.body.querySelectorAll("button")].filter((b) => b.closest('[role="dialog"]'));
    act(() => buttons.at(-1)!.click());
    expect(start).toHaveBeenCalledTimes(1); // inside the click
    expect(away.ended).toEqual(["voice-1"]);
    // one already being ended asks nothing
    away.calls = [{ ...away.calls[0]!, ending: true }];
    act(() => (offered as VoiceOffer).onClick());
    expect(start).toHaveBeenCalledTimes(2);
    start.mockRestore();
  });

  // #20818: an urgent call answered, or a missed one called back, asks for a call in its conversation from outside
  it("starts a call asked for from outside the page, once, in its own conversation only", () => {
    const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
    const c = chat();
    requestVoiceCall(c.machine_id, "another-conversation");
    act(() => root.render(<Entry session={c} />));
    expect(start).not.toHaveBeenCalled();
    act(() => requestVoiceCall(c.machine_id, c.session_id));
    expect(start).toHaveBeenCalledTimes(1);
    expect(start.mock.calls[0][0]).toMatchObject({ mid: c.machine_id, sid: c.session_id, label: "Persona" });
    act(() => root.render(<Entry session={chat({ title: "again" })} />));
    expect(start).toHaveBeenCalledTimes(1);
    start.mockRestore();
  });

  it("passes the picked voice extension's non-default manager to voiceCalls.start", () => {
    const prev = probe.extensions;
    probe.extensions = [{ id: "voice", name: "Voice", kind: "voice", status: "running", manager: "m-work" }];
    const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
    try {
      act(() => root.render(<Entry session={chat()} />));
      act(() => (offered as VoiceOffer).onClick());
      expect(start).toHaveBeenCalledTimes(1);
      expect(start.mock.calls[0][0]).toMatchObject({ extensionID: "voice", manager: "m-work" });
    } finally {
      start.mockRestore();
      probe.extensions = prev;
    }
  });

  // docs/assistant/voice.md 6.14: the new-conversation page offers the same call; its press keeps the audio it made
  // while the page opens the conversation, however long that takes, and the conversation's page starts the call with it
  describe("on the new-conversation page", () => {
    let dialingNow: ReturnType<typeof useDialing>;
    function Calling() {
      dialingNow = useDialing();
      return null;
    }
    beforeEach(() => {
      vi.stubGlobal("AudioContext", class { resume = async () => {}; close = async () => {}; });
    });
    afterEach(() => {
      hangUp();
      vi.useRealTimers();
    });

    it("offers the call with nothing to bind yet, and not while the page cannot start one", () => {
      act(() => root.render(<Starter open={async () => null} />));
      expect(offered).toMatchObject({ mode: "start", label: t("voice.call_new_hint", { name: "Persona" }) });
      act(() => root.render(<Starter open={async () => null} off />));
      expect(offered).toBeUndefined();
    });

    it("opens the conversation at the press and starts the call there with the press's audio, past a hand-off's 20 s", async () => {
      vi.useFakeTimers({ toFake: ["Date"] });
      const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
      let settle!: (c: { machine_id: string; session_id: string } | null) => void;
      const open = vi.fn((_wanted: () => boolean) => new Promise<{ machine_id: string; session_id: string } | null>((r) => (settle = r)));
      act(() => root.render(<><Starter open={open} /><Calling /></>));
      act(() => (offered as VoiceOffer).onClick());
      expect(open).toHaveBeenCalledTimes(1);
      expect(open.mock.calls[0]![0]()).toBe(true);
      expect(dialingNow).toMatchObject({ label: "Persona" });
      expect(start).not.toHaveBeenCalled();
      vi.setSystemTime(Date.now() + 45_000); // a slow first start of the conversation
      const c = chat();
      await act(async () => settle({ machine_id: c.machine_id, session_id: c.session_id }));
      expect(dialingNow).toBeNull(); // the new-conversation page shows it no more: the conversation's page does
      // the page moved to the conversation, whose row comes a moment later
      vi.setSystemTime(Date.now() + 5_000);
      act(() => root.render(<Entry session={c} />));
      expect(start).toHaveBeenCalledTimes(1);
      expect(start.mock.calls[0]![0]).toMatchObject({ mid: c.machine_id, sid: c.session_id, label: "Persona" });
      expect(start.mock.calls[0]![0].contexts).toBeDefined();
      start.mockRestore();
    });

    it("starts nothing when the call was cancelled while the conversation opened", async () => {
      const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
      let settle!: (c: { machine_id: string; session_id: string } | null) => void;
      let wanted!: () => boolean;
      const open = (w: () => boolean) => {
        wanted = w;
        return new Promise<{ machine_id: string; session_id: string } | null>((r) => (settle = r));
      };
      act(() => root.render(<><Starter open={open} /><Calling /></>));
      act(() => (offered as VoiceOffer).onClick());
      act(() => hangUp(dialingNow));
      // hanging up until the start is over: the hub may open the conversation all the same
      expect(dialingNow).toMatchObject({ ending: true });
      expect(wanted()).toBe(false);
      const c = chat();
      await act(async () => settle({ machine_id: c.machine_id, session_id: c.session_id }));
      expect(dialingNow).toBeNull();
      act(() => root.render(<Entry session={c} />));
      expect(start).not.toHaveBeenCalled();
      start.mockRestore();
    });

    // a call pressed on the new-conversation page, then the user goes to another conversation and calls it: that call
    // replaces the one on its way, which then neither moves the page away nor takes this call's place
    it("ends a call still on its way when a conversation's own call button is pressed", async () => {
      const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
      let settle!: (c: { machine_id: string; session_id: string } | null) => void;
      let wanted!: () => boolean;
      const open = (w: () => boolean) => {
        wanted = w;
        return new Promise<{ machine_id: string; session_id: string } | null>((r) => (settle = r));
      };
      act(() => root.render(<><Starter open={open} /><Calling /></>));
      act(() => (offered as VoiceOffer).onClick());
      expect(wanted()).toBe(true);
      act(() => root.render(<><Entry session={chat()} /><Calling /></>));
      act(() => (offered as VoiceOffer).onClick());
      expect(wanted()).toBe(false);
      expect(start).toHaveBeenCalledTimes(1);
      await act(async () => settle({ machine_id: "server", session_id: "opened-late" }));
      expect(dialingNow).toBeNull();
      start.mockRestore();
    });

    // an urgent call answered, or a missed one called back, while a call pressed on the new-conversation page is still on
    // its way: the call asked for from elsewhere replaces it, so that start neither moves the page away nor takes its place
    it("ends a call still on its way when a call asked for from elsewhere starts", async () => {
      const start = vi.spyOn(voiceCalls, "start").mockResolvedValue(null);
      let settle!: (c: { machine_id: string; session_id: string } | null) => void;
      let wanted!: () => boolean;
      const open = (w: () => boolean) => {
        wanted = w;
        return new Promise<{ machine_id: string; session_id: string } | null>((r) => (settle = r));
      };
      act(() => root.render(<><Starter open={open} /><Calling /></>));
      act(() => (offered as VoiceOffer).onClick());
      expect(wanted()).toBe(true);
      const c = chat();
      act(() => root.render(<><Entry session={c} /><Calling /></>));
      act(() => requestVoiceCall(c.machine_id, c.session_id));
      expect(start).toHaveBeenCalledTimes(1);
      expect(start.mock.calls[0]![0]).toMatchObject({ mid: c.machine_id, sid: c.session_id });
      expect(start.mock.calls[0]![0].contexts).toBeUndefined();
      expect(wanted()).toBe(false);
      await act(async () => settle({ machine_id: "server", session_id: "opened-late" }));
      expect(dialingNow).toBeNull();
      start.mockRestore();
    });
  });
});
