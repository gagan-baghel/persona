// @vitest-environment jsdom
// Lifecycle and isolation of Feishu message display hooks (lib/lark-display.ts):
// overlapping mounts keep live settings_changed pushes working when one unmounts,
// and credential or default-manager changes immediately hide retained content.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hubListeners = vi.hoisted(() => new Map<string, Set<(msg: Record<string, unknown>) => void>>());
vi.mock("./store", () => ({
  onHubEvent: (type: string, listener: (msg: Record<string, unknown>) => void) => {
    let set = hubListeners.get(type);
    if (!set) {
      set = new Set();
      hubListeners.set(type, set);
    }
    set.add(listener);
    return () => {
      hubListeners.get(type)?.delete(listener);
    };
  },
}));

import { setToken } from "./api";
import { resetManagerChoice, setRosterDefault } from "./manager-choice";
import { HIDDEN_DISPLAY, useLarkDisplay, useLarkDisplayState, type LarkDisplayState, type LarkMessageDisplay } from "./lark-display";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function emitHub(type: string, msg: Record<string, unknown>) {
  for (const listener of [...(hubListeners.get(type) ?? [])]) listener(msg);
}

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

let primaryState: LarkDisplayState | null = null;
let policySeen: LarkMessageDisplay = HIDDEN_DISPLAY;

function PrimaryScreen() {
  primaryState = useLarkDisplayState();
  policySeen = useLarkDisplay();
  return null;
}

function SecondaryScreen() {
  useLarkDisplayState();
  return null;
}

function Shell({ showSecondary }: { showSecondary: boolean }) {
  return (
    <>
      <PrimaryScreen />
      {showSecondary && <SecondaryScreen />}
    </>
  );
}

describe("useLarkDisplayState and useLarkDisplay lifecycle", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    hubListeners.clear();
    primaryState = null;
    policySeen = HIDDEN_DISPLAY;
    resetManagerChoice();
    setToken("tok-a");
    host = document.createElement("div");
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    vi.unstubAllGlobals();
    resetManagerChoice();
    setToken("");
    hubListeners.clear();
  });

  it("keeps live settings_changed pushes working after one of two mounted callers unmounts, and detaches cleanly on the last", async () => {
    let server: LarkMessageDisplay = { account_id: "acct-a", anti_recall: false, show_edit_history: false };
    let reads = 0;
    vi.stubGlobal("fetch", vi.fn(async () => {
      reads++;
      return json({ ...server });
    }));

    await act(async () => root.render(<Shell showSecondary />));
    expect(policySeen).toEqual({ account_id: "acct-a", anti_recall: false, show_edit_history: false });
    expect(hubListeners.get("lark")?.size).toBe(1);

    // Push while both screens are mounted triggers a single refresh, not two.
    server = { account_id: "acct-a", anti_recall: true, show_edit_history: false };
    const beforeDualPush = reads;
    await act(async () => emitHub("lark", { settings_changed: true }));
    expect(reads - beforeDualPush).toBe(1);
    expect(policySeen.anti_recall).toBe(true);

    // Unmounting the secondary screen must not detach the hub listener while PrimaryScreen stays mounted.
    await act(async () => root.render(<Shell showSecondary={false} />));
    expect(hubListeners.get("lark")?.size).toBe(1);

    server = { account_id: "acct-a", anti_recall: true, show_edit_history: true };
    const beforeSinglePush = reads;
    await act(async () => emitHub("lark", { settings_changed: true }));
    expect(reads - beforeSinglePush).toBe(1);
    expect(policySeen.show_edit_history).toBe(true);

    // Unmounting the last mounted caller detaches the listener completely.
    act(() => root.unmount());
    expect(hubListeners.get("lark")?.size ?? 0).toBe(0);
  });

  it("immediately hides retained content on credential switch and drops late reads from the previous credential", async () => {
    const pending: Array<{ auth: string | null; resolve: (r: Response) => void }> = [];
    vi.stubGlobal("fetch", vi.fn((_url: string, init?: RequestInit) => new Promise<Response>((resolve) => {
      pending.push({ auth: new Headers(init?.headers).get("Authorization"), resolve });
    })));
    try {
      await act(async () => root.render(<PrimaryScreen />));
      expect(pending).toHaveLength(1);
      expect(pending[0].auth).toBe("Bearer tok-a");
      await act(async () => pending[0].resolve(json({ account_id: "acct-a", anti_recall: true, show_edit_history: true })));
      expect(policySeen).toEqual({ account_id: "acct-a", anti_recall: true, show_edit_history: true });

      // Start another read under tok-a that will resolve late, after switching to tok-b.
      await act(async () => emitHub("lark", { settings_changed: true }));
      expect(pending).toHaveLength(2);
      expect(pending[1].auth).toBe("Bearer tok-a");

      // Switching credentials must immediately revert to HIDDEN_DISPLAY and fetch under tok-b.
      await act(async () => setToken("tok-b"));
      expect(policySeen).toEqual(HIDDEN_DISPLAY);
      expect(primaryState?.snapshot).toBeUndefined();
      expect(pending).toHaveLength(3);
      expect(pending[2].auth).toBe("Bearer tok-b");

      // Late response from tok-a must not leak into tok-b.
      await act(async () => pending[1].resolve(json({ account_id: "acct-a", anti_recall: true, show_edit_history: true })));
      expect(policySeen).toEqual(HIDDEN_DISPLAY);
      expect(primaryState?.snapshot).toBeUndefined();

      // tok-b's own response lands normally.
      await act(async () => pending[2].resolve(json({ account_id: "acct-b", anti_recall: false, show_edit_history: true })));
      expect(policySeen).toEqual({ account_id: "acct-b", anti_recall: false, show_edit_history: true });
    } finally {
      for (const p of pending) p.resolve(json({ account_id: "acct-cleanup", anti_recall: false, show_edit_history: false }));
    }
  });

  it("clears and refreshes default-scoped display settings when the roster default manager changes", async () => {
    const pending: Array<{ resolve: (r: Response) => void }> = [];
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((resolve) => {
      pending.push({ resolve });
    })));

    await act(async () => root.render(<PrimaryScreen />));
    expect(pending).toHaveLength(1);
    await act(async () => pending[0].resolve(json({ account_id: "acct-old", anti_recall: true, show_edit_history: true })));
    expect(policySeen.anti_recall).toBe(true);

    await act(async () => setRosterDefault("m-primary"));
    expect(policySeen).toEqual(HIDDEN_DISPLAY);
    expect(primaryState?.snapshot).toBeUndefined();
    expect(pending).toHaveLength(2);

    await act(async () => pending[1].resolve(json({ account_id: "acct-new", anti_recall: false, show_edit_history: false })));
    expect(policySeen).toEqual({ account_id: "acct-new", anti_recall: false, show_edit_history: false });
  });
});
