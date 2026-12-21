// @vitest-environment jsdom
// MeetingsPage UI tests: verifies browser/Chrome-shell hub gating stays unchanged when no desktop meeting bridge
// exists, and verifies the Mac on-device transcription selector, mic-only constraint, hub-unready bypass, and live view.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DesktopBridge, DesktopMeetingTranscriptionEvent } from "../../../lib/desktop-types";

const apiMock = vi.hoisted(() => ({
  ready: false as boolean | undefined,
  uploads: [] as Array<{ path: string; body: Record<string, unknown> }>,
  livePosts: [] as Array<{ path: string; body: Record<string, unknown> }>,
  /** The hub's speech setup answer (#23457); null: a hub without the route. */
  setup: null as Record<string, unknown> | null,
  setupPosts: [] as Array<Record<string, unknown>>,
  /** What the setup route answers a post: the next answer, or a refusal's words. */
  setupAnswer: null as Record<string, unknown> | string | null,
}));

vi.mock("../../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../../lib/api")>()),
  api: vi.fn(async (path: string, init?: { method?: string; json?: Record<string, unknown> }) => {
    if (path === "/assistant") return { meeting_transcription_ready: apiMock.ready };
    if (path === "/extensions/-/speech-setup") {
      if (!apiMock.setup) throw new Error("404 page not found");
      return apiMock.setup;
    }
    if (path === "/extensions/-/speech-setup/meetings" && init?.method === "POST") {
      apiMock.setupPosts.push(init.json ?? {});
      if (typeof apiMock.setupAnswer === "string") throw new Error(apiMock.setupAnswer);
      return apiMock.setupAnswer;
    }
    if (path === "/kb/recordings") return { items: [] };
    if (path === "/recordings") return { now: [] };
    if (path.startsWith("/recordings/") && path.endsWith("/live") && init?.method === "POST") {
      apiMock.livePosts.push({ path, body: init.json ?? {} });
      const segs = Array.isArray(init.json?.segments) ? init.json.segments : [];
      const from = typeof init.json?.from === "number" ? init.json.from : 0;
      return { next: from + segs.length, attendance: "notes", fed: 0 };
    }
    if (path.startsWith("/recordings/") && init?.method === "PUT") {
      apiMock.uploads.push({ path, body: init.json ?? {} });
      return { transcription: init.json?.transcription ?? "device" };
    }
    return {};
  }),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

function stubDesktopBridge(supported: boolean) {
  let listener: ((event: DesktopMeetingTranscriptionEvent) => void) | null = null;
  const startFn = vi.fn(async () => ({ ok: true as const }));
  const cancelFn = vi.fn();
  const bridge: Partial<DesktopBridge> = {
    version: 1,
    platform: "darwin",
    deviceName: "Persona desktop",
    meetingTranscribeSupported: () => supported,
    startMeetingTranscription: startFn,
    pauseMeetingTranscription: vi.fn(),
    stopMeetingTranscription: vi.fn(),
    cancelMeetingTranscription: cancelFn,
    onMeetingTranscriptionEvent: vi.fn((cb: (event: DesktopMeetingTranscriptionEvent) => void) => {
      listener = cb;
      return () => {
        if (listener === cb) listener = null;
      };
    }),
    setLive: vi.fn(),
    onLiveAction: vi.fn(() => () => {}),
  };
  Object.defineProperty(window, "personaDesktop", { value: bridge, configurable: true, writable: true });
  return {
    startFn,
    cancelFn,
    emit: (event: DesktopMeetingTranscriptionEvent) => listener?.(event),
  };
}

beforeEach(() => {
  vi.resetModules();
  localStorage.clear();
  apiMock.ready = false;
  apiMock.uploads = [];
  apiMock.livePosts = [];
  apiMock.setup = null;
  apiMock.setupPosts = [];
  apiMock.setupAnswer = null;
  delete (window as { personaDesktop?: unknown }).personaDesktop;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  delete (window as { personaDesktop?: unknown }).personaDesktop;
});

describe("MeetingsPage on-device transcription gating and UI", () => {
  it("keeps hub-only gating unchanged when no desktop bridge is present (browser / Chrome app)", async () => {
    apiMock.ready = false;
    const { MeetingsPage } = await import("./MeetingsPage");
    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});

    expect(host.querySelector('[data-testid="meeting-transcribe-mode"]')).toBeNull();
    const startBtn = host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement;
    expect(startBtn).not.toBeNull();
    expect(startBtn.disabled).toBe(true);
    expect(host.textContent).toContain("hub");
  });

  it("offers Mac on-device mode when desktop bridge is available, allows starting even when hub is not ready, and shows live lines", async () => {
    apiMock.ready = false;
    localStorage.setItem("persona.meetings.consented.device", "1");
    const bridge = stubDesktopBridge(true);
    const { MeetingsPage } = await import("./MeetingsPage");
    const { clearRecording } = await import("./recorder");

    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});

    const modeBtn = host.querySelector('[data-testid="meeting-transcribe-mode"]') as HTMLButtonElement;
    expect(modeBtn).not.toBeNull();
    const startBtn = host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement;
    expect(startBtn.disabled).toBe(false);

    // Start meeting in device mode
    await act(async () => {
      startBtn.click();
    });
    await act(async () => {});

    expect(apiMock.uploads).toHaveLength(1);
    expect(apiMock.uploads[0].body).toMatchObject({
      device: "computer",
      kind: "meeting",
      transcription: "device",
      room: { attendance: "notes" },
      complete: false,
    });
    expect(bridge.startFn).toHaveBeenCalledOnce();

    // Helper emits ready, interim, and finalized line -> rendered in LiveMeeting and posted to /live
    await act(async () => {
      bridge.emit({ type: "ready" });
      bridge.emit({ type: "interim", start: 0.5, end: 1.2, text: "正在识别" });
    });
    expect(host.querySelector('[data-testid="meeting-live"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="meeting-captions"]')?.textContent).toContain("正在识别");

    await act(async () => {
      bridge.emit({ type: "line", start: 0.5, end: 2.3, text: "这是本机端上转写测试。" });
    });
    await act(async () => {});
    expect(host.querySelector('[data-testid="meeting-captions"]')?.textContent).toContain("这是本机端上转写测试。");
    expect(apiMock.livePosts).toHaveLength(1);
    expect(apiMock.livePosts[0].body).toEqual({
      from: 0,
      segments: [{ start: 0.5, end: 2.3, text: "这是本机端上转写测试。" }],
    });

    // Clean up active session
    await act(async () => {
      bridge.emit({ type: "error", code: "failed" });
    });
    clearRecording();
  });

  it("disables Start when user switches back to hub mode while hub is not ready", async () => {
    apiMock.ready = false;
    localStorage.setItem("persona.meetings.transcribe", "hub");
    stubDesktopBridge(true);
    const { MeetingsPage } = await import("./MeetingsPage");

    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});

    const startBtn = host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement;
    expect(startBtn.disabled).toBe(true);
  });

  it("asks for the on-device consent when only the legacy hub consent key exists, then remembers the device key", async () => {
    apiMock.ready = false;
    // A returning user consented to the old hub/cloud copy; the new device privacy copy needs its own agreement.
    localStorage.setItem("persona.meetings.consented", "1");
    const bridge = stubDesktopBridge(true);
    const { MeetingsPage } = await import("./MeetingsPage");

    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});

    const startBtn = host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement;
    await act(async () => {
      startBtn.click();
    });
    await act(async () => {});

    // The consent dialog is portaled to document.body; nothing must have started yet.
    const consentOk = document.body.querySelector('[data-testid="meeting-consent-ok"]') as HTMLButtonElement | null;
    expect(consentOk).not.toBeNull();
    expect(apiMock.uploads).toHaveLength(0);
    expect(bridge.startFn).not.toHaveBeenCalled();

    await act(async () => {
      consentOk!.click();
    });
    await act(async () => {});

    expect(localStorage.getItem("persona.meetings.consented.device")).toBe("1");
    expect(apiMock.uploads).toHaveLength(1);
    expect(bridge.startFn).toHaveBeenCalledOnce();
  });

  it("offers a Cancel action while the device helper is starting and returns to Quick Start", async () => {
    apiMock.ready = false;
    localStorage.setItem("persona.meetings.consented.device", "1");
    const bridge = stubDesktopBridge(true);
    const { MeetingsPage } = await import("./MeetingsPage");

    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});

    const startBtn = host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement;
    await act(async () => {
      startBtn.click();
    });
    await act(async () => {});

    expect(host.querySelector('[data-testid="meeting-live"]')).not.toBeNull();
    const cancelStart = host.querySelector('[data-testid="meeting-cancel-start"]') as HTMLButtonElement | null;
    expect(cancelStart).not.toBeNull();
    // During device starting the blocked Stop button is replaced by the explicit Cancel action.
    expect(host.querySelector('[data-testid="meeting-stop"]')).toBeNull();

    await act(async () => {
      cancelStart!.click();
    });
    await act(async () => {});

    expect(bridge.cancelFn).toHaveBeenCalledOnce();
    expect(host.querySelector('[data-testid="meeting-quick-start"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="meeting-live"]')).toBeNull();
  });
});

// The hub's offer while it can't transcribe (#23457): its words, steps and console links; the button asks for the key
// here and posts it, and the hub's next answer takes the offer away and lets the meeting start. A refused key stays in
// the dialog with the hub's words.
const OFFER = {
  extension: "volc", name: "Volcengine Speech", title: "Transcribe meetings with Volcengine", summary: "Add one key.",
  steps: [
    { title: "Turn on the speech service", description: "In the console.", url: "https://console.example.com/speech", link_label: "Open console" },
    { title: "Copy the API key", description: "On the keys page.", url: "https://console.example.com/keys", link_label: "Open" },
    { title: "Paste it into Persona", description: "Paste and save." },
  ],
  action: "Add API Key", asks_key: true, key_title: "Volcengine API Key", note: "Audio goes to Volcengine.",
};

describe("MeetingsPage speech setup offer", () => {
  async function open() {
    apiMock.setup = { meetings: { ready: false, offer: OFFER }, calls: { ready: false } };
    const { MeetingsPage } = await import("./MeetingsPage");
    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});
  }
  const typeKey = async (value: string) => {
    const input = document.querySelector('[data-testid="speech-setup-key"]') as HTMLInputElement;
    expect(input).not.toBeNull();
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      set.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => (document.querySelector('[data-testid="speech-setup-save"]') as HTMLButtonElement).click());
    await act(async () => {});
  };

  it("shows the hub's steps and links, and a key saved through it lets the meeting start", async () => {
    await open();
    const offer = host.querySelector('[data-testid="speech-setup-offer"]')!;
    expect(offer.textContent).toContain(OFFER.title);
    expect(offer.querySelectorAll("li")).toHaveLength(3);
    // each link twice: under the words on a phone, beside them on a wider screen
    expect([...new Set([...offer.querySelectorAll("a")].map((a) => a.getAttribute("href")))]).toEqual([OFFER.steps[0].url, OFFER.steps[1].url]);
    expect((host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement).disabled).toBe(true);

    apiMock.setupAnswer = { meetings: { ready: true }, calls: { ready: false } };
    await act(async () => (host.querySelector('[data-testid="speech-setup-action"]') as HTMLButtonElement).click());
    expect(document.body.textContent).toContain(OFFER.note);
    await typeKey("test-key-0123");
    expect(apiMock.setupPosts).toEqual([{ key: "test-key-0123" }]);
    expect(host.querySelector('[data-testid="speech-setup-offer"]')).toBeNull();
    expect(document.querySelector('[data-testid="speech-setup-key"]')).toBeNull();
    expect((host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement).disabled).toBe(false);
  });

  it("keeps a refused key in the dialog with the hub's words", async () => {
    await open();
    apiMock.setupAnswer = "Volcengine refused this key.";
    await act(async () => (host.querySelector('[data-testid="speech-setup-action"]') as HTMLButtonElement).click());
    await typeKey("wrong-key");
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("Volcengine refused this key.");
    expect((document.querySelector('[data-testid="speech-setup-key"]') as HTMLInputElement).value).toBe("wrong-key");
    expect(host.querySelector('[data-testid="speech-setup-offer"]')).not.toBeNull();
  });

  it("asks for nothing when the key is already saved, and keeps the old words on a hub without the offer", async () => {
    apiMock.setup = { meetings: { ready: false, offer: { ...OFFER, steps: [], asks_key: false, action: "Turn On" } }, calls: { ready: false } };
    apiMock.setupAnswer = { meetings: { ready: true }, calls: { ready: false } };
    const { MeetingsPage } = await import("./MeetingsPage");
    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});
    await act(async () => (host.querySelector('[data-testid="speech-setup-action"]') as HTMLButtonElement).click());
    await act(async () => {});
    expect(apiMock.setupPosts).toEqual([{}]);
    expect(host.querySelector('[data-testid="speech-setup-offer"]')).toBeNull();
  });

  it("offers a subtle secondary action to open Settings › Integrations for another speech service", async () => {
    window.history.replaceState(null, "", "/meetings");
    await open();
    const otherBtn = host.querySelector('[data-testid="speech-setup-other-service"]') as HTMLButtonElement | null;
    expect(otherBtn).not.toBeNull();
    await act(async () => {
      otherBtn!.click();
    });
    expect(window.location.pathname + window.location.search).toBe("/settings?tab=integrations");
  });
});

describe("MeetingsPage hub recorder failure rollback and unmount completion", () => {
  it("exits live view with an error alert when audio.start fails, then starts normally on retry", async () => {
    apiMock.ready = true;
    localStorage.setItem("persona.meetings.consented.hub", "1");

    const { MeetingsPage } = await import("./MeetingsPage");
    const recorder = await import("./recorder");

    let failStart = true;
    const closeSpy = vi.fn();
    const sock = {
      binaryType: "",
      readyState: 1,
      onopen: null as ((e: unknown) => void) | null,
      onmessage: null as ((e: { data: unknown }) => void) | null,
      onclose: null as ((e: unknown) => void) | null,
      send: vi.fn(),
      close: vi.fn(),
    };
    const emptyKept = {
      save: async () => {},
      add: async () => {},
      read: async () => [],
      bounds: async () => null,
      drop: async () => {},
      remove: async () => {},
      forget: async () => {},
      meetings: async () => [],
    };
    recorder.setRecorderDeps({
      openAudio: async () => ({
        shared: false,
        start: async () => {
          if (failStart) throw new Error("audio_worklet_failed");
        },
        pause: () => {},
        onShareEnded: () => {},
        close: closeSpy,
      }),
      openSocket: () => sock,
      upload: async () => ({ transcription: "hub" }),
      kept: emptyKept,
      locks: null,
      setTimer: () => 0,
      clearTimer: () => {},
    });

    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});

    // Attempt 1: audio.start rejects -> must return to QuickStart with alert, never stay in fake live view.
    await act(async () => {
      (host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement).click();
    });
    await act(async () => {});

    expect(closeSpy).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-testid="meeting-live"]')).toBeNull();
    expect(host.querySelector('[data-testid="meeting-quick-start"]')).not.toBeNull();
    const alert = host.querySelector('[data-testid="meeting-failed"]');
    expect(alert).not.toBeNull();
    expect(alert?.textContent?.trim().length).toBeGreaterThan(0);

    // Attempt 2: audio.start succeeds -> transitions cleanly to LiveMeeting in recording phase.
    failStart = false;
    await act(async () => {
      (host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement).click();
    });
    await act(async () => {});

    const live = host.querySelector('[data-testid="meeting-live"]');
    expect(live).not.toBeNull();
    expect(live?.getAttribute("data-phase")).toBe("recording");
    expect(host.querySelector('[data-testid="meeting-failed"]')).toBeNull();

    await act(async () => {
      await recorder.stopRecording();
      recorder.clearRecording();
    });
    await act(async () => {});
  });

  it("keeps finishing state intact when MeetingsPage unmounts while a complete upload is in flight", async () => {
    apiMock.ready = true;
    localStorage.setItem("persona.meetings.consented.hub", "1");

    const { MeetingsPage } = await import("./MeetingsPage");
    const recorder = await import("./recorder");

    const rows = new Map<string, unknown>();
    const forgetSpy = vi.fn(async (id: string) => void rows.delete(id));
    let resolveComplete!: (v: { transcription: string }) => void;
    let completeStarted = false;
    const sock = {
      binaryType: "",
      readyState: 1,
      onopen: null as ((e: unknown) => void) | null,
      onmessage: null as ((e: { data: unknown }) => void) | null,
      onclose: null as ((e: unknown) => void) | null,
      send: vi.fn(),
      close: vi.fn(),
    };
    recorder.setRecorderDeps({
      openAudio: async () => ({
        shared: false,
        start: async () => {},
        pause: () => {},
        onShareEnded: () => {},
        close: () => {},
      }),
      openSocket: () => sock,
      upload: async (_id, body) => {
        if (body.complete) {
          completeStarted = true;
          return await new Promise((res) => (resolveComplete = res));
        }
        return { transcription: "hub" };
      },
      uploadAudio: async () => ({ gaps: [] }),
      kept: {
        save: async (m) => void rows.set(m.id, m),
        add: async () => {},
        read: async () => [],
        bounds: async () => null,
        drop: async () => {},
        remove: async () => {},
        forget: forgetSpy,
        meetings: async () => [...rows.values()] as never,
      },
      locks: null,
      setTimer: () => 0,
      clearTimer: () => {},
    });

    await act(async () => root.render(<MeetingsPage />));
    await act(async () => {});
    await act(async () => {
      (host.querySelector('[data-testid="meeting-start"]') as HTMLButtonElement).click();
    });
    await act(async () => {});
    expect(recorder.recording()?.phase).toBe("recording");

    let stopping!: Promise<void>;
    await act(async () => {
      stopping = recorder.stopRecording();
    });
    expect(completeStarted).toBe(true);
    expect(forgetSpy).not.toHaveBeenCalled();

    // Switching pages unmounts MeetingsPage while complete upload is still pending.
    act(() => root.unmount());
    root = createRoot(host);
    expect(forgetSpy).not.toHaveBeenCalled();
    expect(rows.size).toBe(1);

    resolveComplete({ transcription: "hub" });
    await stopping;
    expect(forgetSpy).toHaveBeenCalledTimes(1);
    expect(rows.size).toBe(0);
    expect(recorder.recording()?.phase).toBe("ended");
    recorder.clearRecording();
  });
});
