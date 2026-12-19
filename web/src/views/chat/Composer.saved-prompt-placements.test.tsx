// @vitest-environment jsdom
// Assistant-private Composer Saved Prompts (`core/composer.saved-prompts`, #28869 Phase 2-c2):
// - Default (`more`) keeps Composer visually untouched and keeps `lib/saved-prompts.ts` lazily unloaded
// - Pinned (`pinned`) entries render restrained quick chips in order, honoring limit & form factor
// - Clicking executes `fill_draft` only (never sends), validating active assistant generation & editable target
// - Cross-assistant switching isolates placements and prompt text; deleted/hidden prompts exit safely
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setPairedToken } from "../../lib/api";
import { UI_PLACEMENTS_FEATURE } from "../../lib/early-contract";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { resetSavedPrompts } from "../../lib/saved-prompts";
import { connect, reset as resetStore } from "../../lib/store";
import type { PrivatePlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementOwnerRef,
} from "../../lib/ui-placements-wire";
import { Composer, type Outgoing } from "../shell/chat/Composer";
import {
  COMPOSER_SAVED_PROMPTS_REGION,
  projectPinnedComposerSavedPrompts,
  savedPromptPlacementID,
} from "./composer-saved-prompt-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  static last: FakeSocket;
  readyState = FakeSocket.OPEN;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  sent: string[] = [];
  constructor() { FakeSocket.last = this; }
  send(message: string) { this.sent.push(message); }
  close() { this.readyState = 3; }
  push(message: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(message) }); }
}

const PUBLIC_OWNER: UIPlacementOwnerRef = {
  kind: "hub_public",
  hub_scope: "hub-composer",
  manager_id: uIPlacementManagerID("assistant-a"),
};

function makePrivateState(
  manager: string,
  revision: string,
  opts: {
    recommended: string[];
    baselineEntries?: UIPlacementBucket["entries"];
    overrides?: UIPlacementBucket[];
  },
): PrivatePlacements {
  const recEntries = opts.recommended.map((id) => ({
    id: savedPromptPlacementID(id),
    binding: { hosts: ["web"] },
    visibility: "more" as const,
  }));
  return {
    layout: {
      owner: {
        kind: "assistant_private",
        hub_scope: PUBLIC_OWNER.hub_scope,
        manager_id: uIPlacementManagerID(manager),
      },
      revision: uIPlacementRevision(revision),
      baseline: opts.baselineEntries
        ? [{ region_id: COMPOSER_SAVED_PROMPTS_REGION, scope: uIPlacementScope("global"), entries: opts.baselineEntries }]
        : [{ region_id: COMPOSER_SAVED_PROMPTS_REGION, scope: uIPlacementScope("global"), entries: recEntries }],
      overrides: opts.overrides ?? [],
    },
    recommendation: {
      digest: `digest-${manager}-${revision}`,
      baseline: [{ region_id: COMPOSER_SAVED_PROMPTS_REGION, scope: uIPlacementScope("global"), entries: recEntries }],
    },
  };
}

let host: HTMLDivElement;
let root: Root;
let phoneMode = false;
const mediaListeners = new Set<() => void>();
const setPhoneMode = (next: boolean) => {
  phoneMode = next;
  mediaListeners.forEach((fn) => fn());
};

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 5));
    });
  }
};

beforeEach(() => {
  phoneMode = false;
  mediaListeners.clear();
  localStorage.clear();
  resetManagerChoice();
  resetStore();
  resetSavedPrompts();
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("matchMedia", (q: string) => ({
    get matches() { return phoneMode ? q.includes("max-width: 639px") : q.includes("fine"); },
    addEventListener(_ev: string, fn: () => void) { mediaListeners.add(fn); },
    removeEventListener(_ev: string, fn: () => void) { mediaListeners.delete(fn); },
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetSavedPrompts();
  resetManagerChoice();
  resetStore();
  localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("Web Composer assistant-private Saved Prompts (`core/composer.saved-prompts`)", () => {
  it("keeps default (`more`) state visually untouched and keeps saved-prompts library unloaded until focused or pinned", async () => {
    setRosterDefault("assistant-a");
    setPairedToken("tok-default");
    const requestedPaths: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), window.location.origin).pathname;
      requestedPaths.push(path);
      if (path === "/api/v1/managers/assistant-a/navigation/placements") {
        return Response.json(makePrivateState("assistant-a", "rev-1", { recommended: ["sp1", "sp2"] }));
      }
      if (path === "/api/v1/assistant/saved-prompts") {
        return Response.json({ prompts: [{ id: "sp1", name: "review", text: "Review diff." }] });
      }
      return Response.json({});
    }));

    connect();
    FakeSocket.last.onopen!();
    FakeSocket.last.push({ type: "hello", features: [UI_PLACEMENTS_FEATURE], ui_placements_owner: PUBLIC_OWNER });

    await act(async () => {
      root.render(<Composer draftKey="c-default" placeholder="Ask anything" onSend={async () => true} />);
    });
    await flush();

    // Default state (`more`): zero quick prompt bar rendered AND `/assistant/saved-prompts` not fetched eagerly!
    expect(host.querySelector('[data-testid="composer-saved-prompts"]')).toBeNull();
    expect(requestedPaths).toContain("/api/v1/managers/assistant-a/navigation/placements");
    expect(requestedPaths).not.toContain("/api/v1/assistant/saved-prompts");
  });

  it("renders pinned `fill_draft` shortcuts in projected order, honors limit & form factor, fills draft without sending, and rejects non-fill_draft IDs", async () => {
    setRosterDefault("assistant-a");
    setPairedToken("tok-pinned");
    const onSend = vi.fn(async (_: Outgoing) => true);

    const state = makePrivateState("assistant-a", "rev-2", {
      recommended: ["sp1", "sp2", "sp3"],
      overrides: [
        {
          region_id: COMPOSER_SAVED_PROMPTS_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: savedPromptPlacementID("sp1"), visibility: "pinned" },
            { id: savedPromptPlacementID("sp2"), visibility: "pinned" },
            { id: savedPromptPlacementID("sp3"), visibility: "pinned" },
          ],
          order: [savedPromptPlacementID("sp2"), savedPromptPlacementID("sp1"), savedPromptPlacementID("sp3")],
          limit: 2,
        },
        {
          region_id: COMPOSER_SAVED_PROMPTS_REGION,
          scope: uIPlacementScope("web:compact"),
          entries: [{ id: savedPromptPlacementID("sp1"), visibility: "more" }],
        },
      ],
    });
    // Non-fill_draft placement IDs must always be rejected by projection
    state.layout.baseline[0].entries!.push({
      id: uIPlacementID("saved-prompt/send/sp-evil"),
      binding: { hosts: ["web"] },
      visibility: "pinned",
    });
    state.recommendation.baseline[0].entries!.push({
      id: uIPlacementID("saved-prompt/send/sp-evil"),
      binding: { hosts: ["web"] },
      visibility: "pinned",
    });
    expect(projectPinnedComposerSavedPrompts(state, "regular", "assistant-a").map((e) => e.promptId)).toEqual(["sp2", "sp1"]);

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), window.location.origin).pathname;
      if (path === "/api/v1/managers/assistant-a/navigation/placements") return Response.json(state);
      if (path === "/api/v1/assistant/saved-prompts") {
        return Response.json({
          prompts: [
            { id: "sp1", name: "review", text: "Review this PR carefully." },
            { id: "sp2", name: "standup", text: "Draft today's standup." },
            { id: "sp3", name: "release", text: "Write release notes." },
          ],
        });
      }
      return Response.json({});
    }));

    connect();
    FakeSocket.last.onopen!();
    FakeSocket.last.push({ type: "hello", features: [UI_PLACEMENTS_FEATURE], ui_placements_owner: PUBLIC_OWNER });

    await act(async () => {
      root.render(<Composer draftKey="c-pinned" placeholder="Ask anything" onSend={onSend} />);
    });
    await flush(12);

    const bar = host.querySelector<HTMLElement>('[data-testid="composer-saved-prompts"]');
    expect(bar).not.toBeNull();
    const buttons = [...bar!.querySelectorAll<HTMLButtonElement>("button[data-ui-placement]")];
    // Order [sp2, sp1], capped at limit=2 (sp3 omitted), non-fill_draft rejected
    expect(buttons.map((b) => b.textContent?.trim())).toEqual(["standup", "review"]);
    expect(buttons.every((b) => b.dataset.uiAction === "fill_draft")).toBe(true);

    // Click fills the editable draft box and NEVER sends!
    await act(async () => { buttons[0].click(); });
    await flush();
    expect(host.querySelector("textarea")!.value).toBe("Draft today's standup.");
    expect(onSend).not.toHaveBeenCalled();

    // Compact phone scope keeps prompts unpinned -> bar disappears on compact viewport
    await act(async () => {
      setPhoneMode(true);
    });
    await flush();
    expect(host.querySelector('[data-testid="composer-saved-prompts"]')).toBeNull();
  });

  it("isolates pinned prompts across assistant switches, filters deleted/hidden prompts safely, and never fills when disabled or in editor mode", async () => {
    setRosterDefault("assistant-a");
    setPairedToken("tok-iso");
    const onSend = vi.fn(async (_: Outgoing) => true);

    let promptsA = [
      { id: "sp-a1", name: "alpha", text: "Alpha secret prompt." },
      { id: "sp-a2", name: "hidden-one", text: "Still in library." },
    ];
    let stateA = makePrivateState("assistant-a", "rev-a1", {
      recommended: ["sp-a1", "sp-a2"],
      overrides: [{
        region_id: COMPOSER_SAVED_PROMPTS_REGION,
        scope: uIPlacementScope("web:regular"),
        entries: [
          { id: savedPromptPlacementID("sp-a1"), visibility: "pinned" },
          { id: savedPromptPlacementID("sp-a2"), visibility: "hidden" },
        ],
      }],
    });
    const promptsB = [{ id: "sp-b1", name: "beta", text: "Beta assistant prompt." }];
    const stateB = makePrivateState("assistant-b", "rev-b1", {
      recommended: ["sp-b1"],
      overrides: [{
        region_id: COMPOSER_SAVED_PROMPTS_REGION,
        scope: uIPlacementScope("web:regular"),
        entries: [{ id: savedPromptPlacementID("sp-b1"), visibility: "pinned" }],
      }],
    });

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), window.location.origin).pathname;
      const mgr = new Headers(init?.headers).get("X-Persona-Manager") || "assistant-a";
      if (path === "/api/v1/managers/assistant-a/navigation/placements") return Response.json(stateA);
      if (path === "/api/v1/managers/assistant-b/navigation/placements") return Response.json(stateB);
      if (path === "/api/v1/assistant/saved-prompts") {
        return Response.json({ prompts: mgr === "assistant-b" ? promptsB : promptsA });
      }
      return Response.json({});
    }));

    connect();
    FakeSocket.last.onopen!();
    FakeSocket.last.push({ type: "hello", features: [UI_PLACEMENTS_FEATURE], ui_placements_owner: PUBLIC_OWNER });

    await act(async () => {
      root.render(<Composer draftKey="c-iso" placeholder="Ask" onSend={onSend} />);
    });
    await flush(12);

    // Only pinned sp-a1 shows (sp-a2 is hidden, NOT deleted)
    expect(host.querySelector('[data-testid="composer-saved-prompt-sp-a1"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="composer-saved-prompt-sp-a2"]')).toBeNull();

    // Switch to assistant B -> A's pinned prompt disappears and B's appears
    await act(async () => { chooseManager("assistant-b"); });
    await flush(12);
    expect(host.querySelector('[data-testid="composer-saved-prompt-sp-a1"]')).toBeNull();
    const betaBtn = host.querySelector<HTMLButtonElement>('[data-testid="composer-saved-prompt-sp-b1"]');
    expect(betaBtn).not.toBeNull();
    await act(async () => { betaBtn!.click(); });
    await flush();
    expect(host.querySelector("textarea")!.value).toBe("Beta assistant prompt.");
    expect(onSend).not.toHaveBeenCalled();

    // Switch back to A and delete sp-a1 -> safely filtered out
    await act(async () => { chooseManager(null); });
    await flush(12);
    expect(host.querySelector('[data-testid="composer-saved-prompt-sp-a1"]')).not.toBeNull();
    promptsA = [{ id: "sp-a2", name: "hidden-one", text: "Still in library." }];
    stateA = makePrivateState("assistant-a", "rev-a1", {
      recommended: ["sp-a2"],
      baselineEntries: stateA.layout.baseline[0].entries,
      overrides: stateA.layout.overrides,
    });
    await act(async () => {
      FakeSocket.last.push({ type: "assistant_saved_prompts", manager: "assistant-a" });
    });
    await flush(12);
    expect(host.querySelector('[data-testid="composer-saved-prompts"]')).toBeNull();

    // Editor mode hides pinned composer shortcuts; disabled Composer prevents filling
    await act(async () => { chooseManager("assistant-b"); });
    await flush(12);
    await act(async () => {
      root.render(<Composer draftKey="c-disabled" placeholder="Ask" disabled onSend={onSend} />);
    });
    await flush();
    const disabledBtn = host.querySelector<HTMLButtonElement>('[data-testid="composer-saved-prompt-sp-b1"]');
    expect(disabledBtn?.disabled).toBe(true);

    await act(async () => {
      root.render(
        <Composer
          draftKey="c-editor"
          placeholder="Prompt"
          editor={{ text: "existing", refs: [], onChange: () => {}, label: "Prompt" }}
        />,
      );
    });
    await flush();
    expect(host.querySelector('[data-testid="composer-saved-prompts"]')).toBeNull();
  });
});
