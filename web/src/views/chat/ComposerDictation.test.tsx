// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { setPairedToken, setToken } from "../../lib/api";
import { writeAssistantSnapshot } from "../../lib/assistant-snapshot";
import { applyAssistantDictationConfig, getDictationConfig, trackDefaultAssistantRead } from "../../lib/dictation-config";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { getState, refreshAssistant, reset } from "../../lib/store";
import { ComposerDictation } from "./ComposerDictation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const profile = {
  manager: "personal", machine_id: "hub", main: "main", conversations: [],
  dictation_transcription_mode: "hub", dictation_transcription_extension: "speech/live", dictation_transcription_ready: true,
} as const;
const ready = { mode: "hub", extension: "speech/live", ready: true, supported: true };
const empty = { mode: "auto", extension: "", ready: false, supported: false };
const device = { mode: "device", extension: "", ready: false, supported: true };
const draft = {
  key: "main", keyNow: { current: "main" }, docNow: { current: [] }, input: { current: null },
  canWrite: () => true, apply: () => {},
};
let root: Root;
let host: HTMLDivElement;
let reads: { header: string | null; reply: (value: unknown, status?: number) => void }[];
const headers = () => reads.map(read => read.header);
const flushWarmup = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });

beforeEach(() => {
  vi.useFakeTimers();
  setPairedToken("test-pairing");
  reads = [];
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query === "(pointer: fine)" }));
  vi.stubGlobal("fetch", vi.fn((url: string, init?: RequestInit) => {
    if (!url.endsWith("/api/v1/assistant")) return Promise.reject(new Error(`Unexpected request: ${url}`));
    return new Promise<Response>(resolve => reads.push({
      header: new Headers(init?.headers).get(MANAGER_HEADER),
      reply: (value, status) => resolve(Response.json(value, { status })),
    }));
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  resetManagerChoice();
  reset();
  setToken("");
  reads.forEach(read => read.reply(profile));
  await vi.advanceTimersByTimeAsync(0);
  localStorage.clear();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function mountDictation() {
  act(() => root.render(<ComposerDictation className="" draft={draft} onActive={() => {}} />));
  return flushWarmup();
}

it.each(["before mounting", "after mounting"])("shares the default read that completes %s", async when => {
  const read = refreshAssistant();
  if (when === "before mounting") {
    reads[0].reply(profile);
    expect(await read).toBe(true);
  }

  await mountDictation();
  expect(headers()).toEqual([null]);
  if (when === "after mounting") {
    expect(getDictationConfig()).toEqual(empty);
    await act(async () => { reads[0].reply(profile); expect(await read).toBe(true); });
  }
  expect(getDictationConfig()).toEqual(ready);
  await act(async () => setRosterDefault(profile.manager));
  await flushWarmup();
  expect(headers()).toEqual([null]);
  expect(getDictationConfig()).toEqual(ready);
});

it("shares the in-flight read when the roster first names its default", async () => {
  const read = refreshAssistant();
  await mountDictation();
  expect(getState().assistant).toBeNull();

  await act(async () => setRosterDefault(profile.manager));
  await flushWarmup();
  expect(headers()).toEqual([null]);
  expect(getDictationConfig()).toEqual(empty);

  await act(async () => {
    reads[0].reply(profile);
    expect(await read).toBe(true);
  });
  await flushWarmup();
  expect(getState().assistant?.manager).toBe(profile.manager);
  expect(getDictationConfig()).toEqual(ready);
  expect(headers()).toEqual([null]);
});

it("waits for fresh dictation data when the composer mounts on a restored default page", async () => {
  setRosterDefault(profile.manager);
  writeAssistantSnapshot("", profile.manager, { ...profile, conversations: [] });

  await mountDictation();
  expect(headers()).toEqual([]);
  const read = refreshAssistant();
  expect(getState().assistant?.main).toBe(profile.main);
  expect(getDictationConfig()).toEqual(empty);
  await act(async () => {
    reads[0].reply({ ...profile, dictation_transcription_ready: false });
    await read;
  });
  expect(headers()).toEqual([null]);
  expect(getDictationConfig()).toEqual({ ...ready, ready: false });
});

it("reads the default without a manager header while another manager is selected", async () => {
  setRosterDefault(profile.manager);
  chooseManager("work");
  await mountDictation();
  expect(headers()).toEqual(["work", null]);

  await act(async () => { reads[1].reply(profile); });
  expect(getDictationConfig()).toEqual(ready);
  await act(async () => {
    reads[0].reply({ ...profile, manager: "work", main: "work-main", dictation_transcription_mode: "device" });
  });
  expect(getState().assistant?.main).toBe("work-main");
  expect(getDictationConfig()).toEqual(ready);
  expect(headers()).toEqual(["work", null]);
});

it("waits for a pending default read before falling back after a page switch", async () => {
  setRosterDefault(profile.manager);
  const read = refreshAssistant();
  await mountDictation();
  await act(async () => chooseManager("work"));
  await flushWarmup();
  expect(headers()).toEqual([null, "work"]);

  await act(async () => {
    reads[0].reply(profile);
    expect(await read).toBe(false);
  });
  expect(headers()).toEqual([null, "work", null]);
  expect(getDictationConfig()).toEqual(empty);
  await act(async () => { reads[2].reply(profile); });
  expect(getDictationConfig()).toEqual(ready);
});

it("clears the config on re-pairing and ignores the previous credential's response", async () => {
  setRosterDefault(profile.manager);
  const first = refreshAssistant();
  reads[0].reply(profile);
  await first;
  expect(getDictationConfig()).toEqual(ready);

  const old = refreshAssistant();
  await mountDictation();
  await act(async () => setPairedToken("test-pairing"));
  expect(getDictationConfig()).toEqual(empty);
  await act(async () => {
    reads[1].reply(profile);
    expect(await old).toBe(false);
  });
  expect(getDictationConfig()).toEqual(empty);
  expect(headers()).toEqual([null, null]);
});

it("waits for the replacement when a no-header answer names the wrong default", async () => {
  setRosterDefault(profile.manager);
  const read = refreshAssistant();
  await mountDictation();
  await act(async () => {
    reads[0].reply({ ...profile, manager: "previous-default", dictation_transcription_mode: "device" });
    expect(await read).toBe(false);
  });
  expect(headers()).toEqual([null, null]);
  expect(getDictationConfig()).toEqual(empty);
  await act(async () => { reads[1].reply(profile); });
  expect(getDictationConfig()).toEqual(ready);
  expect(headers()).toEqual([null, null]);
});

it.each(["before the read", "during the read", "after the failure"])("recovers from a failed default store read when the composer warms %s", async when => {
  setRosterDefault(profile.manager);
  if (when === "before the read") await mountDictation();
  const read = refreshAssistant();
  if (when === "during the read") await mountDictation();
  expect(headers()).toEqual([null]);

  await act(async () => {
    reads[0].reply({ error: "assistant unavailable" }, 404);
    await expect(read).rejects.toThrow("assistant unavailable");
  });
  if (when === "after the failure") await mountDictation();
  expect(headers()).toEqual([null, null]);
  expect(getDictationConfig()).toEqual(empty);

  await act(async () => { reads[1].reply(profile); });
  await flushWarmup();
  expect(getDictationConfig()).toEqual(ready);
  expect(headers()).toEqual([null, null]);
});

it("warms the new default after the roster changes on another manager's page", async () => {
  setRosterDefault("previous-default");
  chooseManager("work");
  await mountDictation();
  await act(async () => setRosterDefault(profile.manager));
  await flushWarmup();
  expect(headers()).toEqual(["work", null, null]);

  await act(async () => { reads[1].reply({ ...profile, manager: "previous-default" }); });
  expect(getDictationConfig()).toEqual(empty);
  await act(async () => { reads[2].reply(profile); });
  applyAssistantDictationConfig({ manager: "previous-default", dictation_transcription_mode: "device" });
  expect(getDictationConfig()).toEqual(ready);
});

it("keeps an applied settings change when an older store read answers", async () => {
  const read = refreshAssistant();
  applyAssistantDictationConfig({ dictation_transcription_mode: "device" });
  reads[0].reply(profile);
  expect(await read).toBe(true);
  expect(getDictationConfig()).toEqual(device);
});

it.each([
  { manager: profile.manager, applied: false, expected: ready },
  { manager: "previous-default", applied: false, expected: empty },
  { manager: profile.manager, applied: true, expected: device },
])("validates a store callback across a default change (manager: $manager, applied: $applied)", async ({ manager, applied, expected }) => {
  setRosterDefault("previous-default");
  // Drive the callback directly to cover a default change where the store keeps its original request.
  let reply!: (manager: string) => void;
  const read = trackDefaultAssistantRead(accept => new Promise<void>(resolve => {
    reply = manager => { accept({ ...profile, manager }); resolve(); };
  }));
  setRosterDefault(profile.manager);
  if (applied) applyAssistantDictationConfig({ manager: profile.manager, dictation_transcription_mode: "device" });
  reply(manager);
  await read;
  expect(getDictationConfig()).toEqual(expected);
});
