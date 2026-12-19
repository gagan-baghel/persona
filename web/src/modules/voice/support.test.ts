// @vitest-environment jsdom
// Multi-manager routing for web voice (#21994): when the picked voice extension runs on a non-default manager,
// /info, /models, /voices, /model-config/purposes/plugin.<id>, and /info probe carry X-Persona-Manager, and
// the /ws WebSocket carries ?manager=<id>. When it runs on the default manager, neither header nor query is sent.
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../../lib/api";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault, settleRosterDefault } from "../../lib/manager-choice";
import { getState, reset } from "../../lib/store";
import { browserDeps } from "./call-stack";
import { chooseVoice, chosenVoice, listVoices, refreshVoice, resetVoiceProbe, resolveModel, useVoiceProbe } from "./support";

interface RecordedCall {
  url: string;
  manager: string | null;
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: RecordedCall[];

function stubFetch(handler: (url: string, manager: string | null) => Response) {
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const manager = new Headers(init?.headers).get(MANAGER_HEADER);
    calls.push({ url, manager });
    return handler(url, manager);
  }));
}

beforeEach(() => {
  localStorage.clear();
  reset();
  resetManagerChoice();
  resetVoiceProbe();
  setToken("jd_test_token");
  Object.assign(getState(), { features: ["extensions"] });
});

afterEach(() => {
  vi.unstubAllGlobals();
  resetVoiceProbe();
  resetManagerChoice();
  reset();
  localStorage.clear();
});

describe("web voice multi-manager routing", () => {
  it("sends X-Persona-Manager on /info when the picked voice extension runs on a non-default manager", async () => {
    stubFetch((url, manager) => {
      if (url.endsWith("/api/v1/extensions")) {
        return json({
          extensions: [
            { id: "voice", name: "Default Voice", kind: "voice", status: "disabled", manager: "assistant" },
            { id: "voice", name: "Work Voice", kind: "voice", status: "running", manager: "m-work" },
          ],
        });
      }
      if (url.endsWith("/api/v1/extensions/voice/info")) {
        return manager === "m-work"
          ? json({ protocol: 2, features: ["target"] })
          : json({ error: "not found" }, 404);
      }
      return json({ error: "unexpected" }, 500);
    });

    await refreshVoice();

    const infoCall = calls.find((c) => c.url.endsWith("/api/v1/extensions/voice/info"));
    expect(infoCall).toEqual({ url: "/api/v1/extensions/voice/info", manager: "m-work" });
  });

  it("omits X-Persona-Manager on /info when the picked voice extension runs on the default manager", async () => {
    stubFetch((url) => {
      if (url.endsWith("/api/v1/extensions")) {
        return json({
          extensions: [{ id: "voice", name: "Voice", kind: "voice", status: "running", manager: "assistant" }],
        });
      }
      if (url.endsWith("/api/v1/extensions/voice/info")) {
        return json({ protocol: 2, features: ["target"] });
      }
      return json({ error: "unexpected" }, 500);
    });

    await refreshVoice();

    const infoCall = calls.find((c) => c.url.endsWith("/api/v1/extensions/voice/info"));
    expect(infoCall).toEqual({ url: "/api/v1/extensions/voice/info", manager: null });
  });

  it("re-probes /info when the roster default moves so manager headers stay aligned", async () => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    stubFetch((url, manager) => {
      if (url.endsWith("/api/v1/extensions")) {
        return json({
          extensions: [{ id: "voice", name: "Voice", kind: "voice", status: "running", manager: "assistant" }],
        });
      }
      if (url.endsWith("/api/v1/extensions/voice/info")) {
        return manager === "assistant"
          ? json({ protocol: 2, features: ["target"] })
          : json({ error: "not found" }, 404);
      }
      return json({ error: "unexpected" }, 500);
    });

    let lastInfo: unknown;
    function ProbeView() {
      lastInfo = useVoiceProbe().info;
      return null;
    }
    const host = document.createElement("div");
    const root = createRoot(host);
    try {
      await act(async () => root.render(createElement(ProbeView)));
      await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/api/v1/extensions/voice/info"))).toBe(true));
      // Before roster default settled to m-work, assistant looked like the default (no header -> 404).
      expect(calls.filter((c) => c.url.endsWith("/api/v1/extensions/voice/info"))).toEqual([
        { url: "/api/v1/extensions/voice/info", manager: null },
      ]);
      expect(lastInfo).toEqual({ kind: "missing" });

      // Once roster default settles to m-work, support re-probes with X-Persona-Manager: assistant and recovers.
      act(() => setRosterDefault("m-work"));
      await vi.waitFor(() => expect(lastInfo).toEqual({ kind: "info", info: { protocol: 2, features: ["target"], setup: [] } }));
      expect(calls.filter((c) => c.url.endsWith("/api/v1/extensions/voice/info")).at(-1)).toEqual({
        url: "/api/v1/extensions/voice/info",
        manager: "assistant",
      });
    } finally {
      act(() => root.unmount());
    }
  });

  it("follows roster default changes on /models, /model-config/purposes, and /voices", async () => {
    stubFetch((url, manager) => {
      if (url.includes("/model-config/purposes/plugin.voice")) {
        return manager === "m-work" ? json({ purpose: { effective: { model: "rt/m1" } } }) : json({ error: "not found" }, 404);
      }
      if (url.endsWith("/api/v1/extensions/voice/models")) {
        return manager === "m-work" ? json({ models: [{ id: "rt/m1" }] }) : json({ error: "not found" }, 404);
      }
      if (url.includes("/api/v1/extensions/voice/voices")) {
        return manager === "m-work" ? json({ voices: [{ id: "warm", name: "Warm" }], default: "warm" }) : json({ error: "not found" }, 404);
      }
      return json({ error: "unexpected" }, 500);
    });

    const pick = await resolveModel("voice", "m-work");
    expect(pick).toEqual({ ok: true, model: "rt/m1" });
    expect(calls.find((c) => c.url.includes("/model-config/purposes/plugin.voice"))?.manager).toBe("m-work");
    expect(calls.find((c) => c.url.endsWith("/api/v1/extensions/voice/models"))?.manager).toBe("m-work");

    const voices = await listVoices("voice", "rt/m1", "m-work");
    expect(voices).toEqual({ voices: [{ id: "warm", name: "Warm" }], default: "warm" });
    expect(calls.find((c) => c.url.includes("/api/v1/extensions/voice/voices"))?.manager).toBe("m-work");

    // Once m-work becomes the roster default, requests to m-work omit the header and requests to assistant include it.
    setRosterDefault("m-work");
    calls.length = 0;
    await listVoices("voice", "rt/m1", "m-work");
    expect(calls[0]?.manager).toBeNull();
    await listVoices("voice", "rt/m1", "assistant");
    expect(calls[1]?.manager).toBe("assistant");
  });

  it("routes browserDeps socketURL (?manager=) and probe (X-Persona-Manager) to a non-default manager", async () => {
    stubFetch((url, manager) => {
      if (url.endsWith("/api/v1/extensions/voice/info")) {
        return manager === "m-work" ? json({ protocol: 2 }) : json({ error: "not found" }, 404);
      }
      return json({ error: "unexpected" }, 500);
    });

    const depsOther = browserDeps("m1", "s1", "voice", undefined, "m-work");
    expect(depsOther.socketURL()).toContain("/api/v1/extensions/voice/ws?manager=m-work");
    expect(depsOther.socketURL()).not.toContain("token=");
    expect(await depsOther.probe()).toBe(200);
    expect(calls[0]).toEqual({ url: "/api/v1/extensions/voice/info", manager: "m-work" });

    const depsDefault = browserDeps("m1", "s1", "voice", undefined, "assistant");
    expect(depsDefault.socketURL()).toMatch(/\/api\/v1\/extensions\/voice\/ws$/);
    await depsDefault.probe();
    expect(calls[1]).toEqual({ url: "/api/v1/extensions/voice/info", manager: null });
  });

  it("keeps picked voice timbre isolated per non-default manager without moving the default key", () => {
    chooseVoice("voice", "alloy", "assistant");
    chooseVoice("voice", "warm", "m-work");
    expect(chosenVoice("voice", "assistant")).toBe("alloy");
    expect(chosenVoice("voice")).toBe("alloy");
    expect(chosenVoice("voice", "m-work")).toBe("warm");
    expect(localStorage.getItem("persona.voice.timbre.voice")).toBe("alloy");
  });

  it("keeps direct standby-member default-manager voice working without X-Persona-Manager or ?manager=", async () => {
    // Simulate a standby member whose primary is unreachable: /api/v1/managers failed (settleRosterDefault),
    // another assistant may have been chosen in the sidebar, and /model-config/purposes returns 503 center_unreachable
    // while /extensions, /info, /models, /voices, and /ws fall back to the member's local default-manager voice.
    chooseManager("m-sidebar");
    settleRosterDefault();
    stubFetch((url, manager) => {
      if (url.endsWith("/api/v1/extensions")) {
        return json({
          extensions: [{ id: "voice", name: "Voice", kind: "voice", status: "running", manager: "assistant" }],
        });
      }
      if (url.includes("/model-config/purposes/plugin.voice")) {
        return json({ code: "center_unreachable", error: "center unreachable" }, 503);
      }
      if (url.endsWith("/api/v1/extensions/voice/info")) {
        return manager === null ? json({ protocol: 2, features: ["target"] }) : json({ error: "unexpected manager" }, 400);
      }
      if (url.endsWith("/api/v1/extensions/voice/models")) {
        return manager === null ? json({ models: [{ id: "rt/local-1" }], default: "rt/local-1" }) : json({ error: "unexpected manager" }, 400);
      }
      if (url.includes("/api/v1/extensions/voice/voices")) {
        return manager === null ? json({ voices: [{ id: "alloy", name: "Alloy" }], default: "alloy" }) : json({ error: "unexpected manager" }, 400);
      }
      return json({ error: "unexpected" }, 500);
    });

    await refreshVoice();
    const pick = await resolveModel("voice", "assistant");
    expect(pick).toEqual({ ok: true });
    const voices = await listVoices("voice", undefined, "assistant");
    expect(voices).toEqual({ voices: [{ id: "alloy", name: "Alloy" }], default: "alloy" });

    for (const manager of ["assistant", undefined] as const) {
      const deps = browserDeps("m1", "s1", "voice", undefined, manager);
      expect(deps.socketURL()).toMatch(/\/api\/v1\/extensions\/voice\/ws$/);
      expect(await deps.probe()).toBe(200);
    }

    // Every voice request to the default manager omitted X-Persona-Manager.
    expect(calls.length).toBeGreaterThanOrEqual(6);
    expect(calls.every((c) => c.manager === null)).toBe(true);
  });
});
