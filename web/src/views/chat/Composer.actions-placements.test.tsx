// @vitest-environment jsdom
// Runtime projection and DOM regressions for `core/composer.actions` (#28869 Phase 3-a2):
// - Default zero-change on old Hub / unadopted baseline and on fresh defaults
// - Visibility (pinned / more / hidden) and reordering across Composer toolbar, + menu (ComposerPanel), and ContextMeter
// - Host-protected Send, Stop, Input, and Paste main path can never be hidden
// - Strictly decoupled from assistant-private `core/composer.saved-prompts` (lazy saved-prompts.ts + fill_draft intact)
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setPairedToken } from "../../lib/api";
import { UI_PLACEMENTS_FEATURE } from "../../lib/early-contract";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { resetSavedPrompts } from "../../lib/saved-prompts";
import { connect, reset as resetStore } from "../../lib/store";
import type { Session } from "../../lib/types";
import type { PrivatePlacements, PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementOwnerRef,
} from "../../lib/ui-placements-wire";
import { Composer, type Outgoing } from "../shell/chat/Composer";
import {
  COMPOSER_ACTIONS_DEFAULTS,
  COMPOSER_ACTIONS_ENTRY_IDS,
  COMPOSER_ACTIONS_REGION,
} from "./composer-actions-placements";
import { isMenuAction, resolveComposerLayout } from "./composer-layout/resolve";
import { ComposerLayout, ComposerStatus } from "../shell/chat/composer-layout/host";
import * as panel from "../../lib/panel";
import { AgentStatusLine } from "../shell/chat/AgentStatusLine";
import { COMPOSER_SAVED_PROMPTS_REGION, savedPromptPlacementID } from "./composer-saved-prompt-placements";
import { ContextMeter } from "./ContextMeter";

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
  hub_scope: "hub-composer-actions",
  manager_id: uIPlacementManagerID("assistant-a"),
};

function composerDefaultEntries(): NonNullable<UIPlacementBucket["entries"]> {
  return COMPOSER_ACTIONS_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: COMPOSER_ACTIONS_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
}

function makePublicSnapshot(opts?: {
  revision?: string;
  adopted?: boolean;
  overrides?: UIPlacementBucket[];
  limit?: number;
}): PublicPlacements {
  const rev = opts?.revision ?? "rev-1";
  const recBucket: UIPlacementBucket = {
    scope: uIPlacementScope("global"),
    region_id: COMPOSER_ACTIONS_REGION,
    ...(opts?.limit !== undefined ? { limit: opts.limit } : {}),
    entries: composerDefaultEntries(),
  };
  const headerOnlyBucket: UIPlacementBucket = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID("core/conversation.header"),
    entries: [{ id: uIPlacementID("core/conversation.tasks"), visibility: "pinned", binding: { hosts: ["web"] } }],
  };
  return {
    layout: {
      owner: PUBLIC_OWNER,
      revision: uIPlacementRevision(rev),
      baseline: opts?.adopted === false ? [headerOnlyBucket] : [headerOnlyBucket, recBucket],
      overrides: opts?.overrides ?? [],
    },
    recommendation: {
      digest: `digest-${rev}`,
      baseline: [headerOnlyBucket, recBucket],
    },
  };
}

function makePrivatePinnedPromptSnapshot(promptId: string): PrivatePlacements {
  const entry = {
    id: savedPromptPlacementID(promptId),
    visibility: "more" as const,
    binding: { hosts: ["web"] },
  };
  return {
    layout: {
      owner: {
        kind: "assistant_private",
        hub_scope: PUBLIC_OWNER.hub_scope,
        manager_id: uIPlacementManagerID("assistant-a"),
      },
      revision: uIPlacementRevision("priv-1"),
      baseline: [{ scope: uIPlacementScope("global"), region_id: COMPOSER_SAVED_PROMPTS_REGION, entries: [entry] }],
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: COMPOSER_SAVED_PROMPTS_REGION,
          entries: [{ id: savedPromptPlacementID(promptId), visibility: "pinned" }],
        },
      ],
    },
    recommendation: {
      digest: "priv-digest-1",
      baseline: [{ scope: uIPlacementScope("global"), region_id: COMPOSER_SAVED_PROMPTS_REGION, entries: [entry] }],
    },
  };
}

let host: HTMLDivElement;
let root: Root;
let phoneMode = false;
let touchTabletMode = false;
const mediaListeners = new Set<() => void>();

const setPhoneMode = (next: boolean) => {
  phoneMode = next;
  mediaListeners.forEach((fn) => fn());
};
const setTouchTabletMode = (next: boolean) => {
  touchTabletMode = next;
  mediaListeners.forEach((fn) => fn());
};

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await vi.dynamicImportSettled();
      await new Promise((r) => setTimeout(r, 5));
    });
  }
};

function installMockHub(opts: {
  getPublic: () => PublicPlacements;
  getPrivate?: () => PrivatePlacements;
  savedPrompts?: { id: string; name: string; text: string }[];
  onFetch?: (path: string) => void;
}) {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const path = new URL(url, "http://localhost").pathname;
    opts.onFetch?.(path);
    if (path === "/api/v1/navigation/placements") {
      return new Response(JSON.stringify(opts.getPublic()), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (path === "/api/v1/managers/assistant-a/navigation/placements" && opts.getPrivate) {
      return new Response(JSON.stringify(opts.getPrivate()), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (path === "/api/v1/assistant/saved-prompts") {
      return new Response(JSON.stringify({ prompts: opts.savedPrompts ?? [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response("{}", { status: 404 });
  }));
}

async function connectHub(withPlacements = true) {
  setPairedToken("composer-actions-token");
  setRosterDefault("assistant-a");
  chooseManager("assistant-a");
  connect();
  FakeSocket.last.onopen?.();
  FakeSocket.last.push({
    type: "hello",
    features: withPlacements ? [UI_PLACEMENTS_FEATURE] : [],
    ...(withPlacements ? { ui_placements_owner: PUBLIC_OWNER } : {}),
  });
  await flush();
}

const sampleSession: Session = {
  machine_id: "m1",
  session_id: "s1",
  agent: "claude",
  status: "idle",
  title: "Test Session",
  cwd: "/repo",
  model: "claude-sonnet-4-5",
  context_tokens: 42_000,
  context_window: 200_000,
};

beforeEach(async () => {
  await initI18n("en");
  phoneMode = false;
  touchTabletMode = false;
  mediaListeners.clear();
  localStorage.clear();
  resetManagerChoice();
  resetStore();
  resetSavedPrompts();
  vi.stubGlobal("WebSocket", FakeSocket);
  // Enable browser SpeechRecognition so ComposerDictation renders and starts cleanly when permitted by placement.
  vi.stubGlobal("isSecureContext", true);
  class MockSpeechRecognition {
    onstart?: () => void;
    onend?: () => void;
    start() { this.onstart?.(); }
    stop() { this.onend?.(); }
    abort() {}
  }
  vi.stubGlobal("SpeechRecognition", MockSpeechRecognition);
  vi.stubGlobal("matchMedia", (q: string) => ({
    get matches() {
      if (q === "(max-width: 639px)") return phoneMode;
      if (q.includes("(hover: none) and (max-width: 1023px)")) return phoneMode || touchTabletMode;
      if (q.includes("max-width: 639px")) return phoneMode;
      return q.includes("fine") && !phoneMode && !touchTabletMode;
    },
    media: q,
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

describe("resolveComposerLayout (pure projection)", () => {
  it("falls back to bundled defaults when snapshot is missing or unadopted", () => {
    for (const resolved of [
      resolveComposerLayout(undefined, "regular"),
      resolveComposerLayout(makePublicSnapshot({ adopted: false }), "regular"),
    ]) {
      expect(resolved.live).toBe(false);
      expect(resolved.needsOverflowTrigger).toBe(true);
      expect(resolved.bottomBar.some(({ id }) => id === "core/composer.context-meter")).toBe(true);
      expect(resolved.inComposer.map(({ id }) => id).filter((id) => id !== "core/composer.open-attachments" && id !== "core/composer.permission-mode")).toEqual(["core/composer.model", "module/voice/dictation"]);
      expect(resolved.inComposer.filter(({ id }) => isMenuAction(id))).toEqual([]);
    }
  });

  it("isolates web:regular and web:compact overrides and respects ordering", () => {
    const snapshot = makePublicSnapshot({
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: COMPOSER_ACTIONS_REGION,
          order: [
            uIPlacementID("core/composer.attach-plan"),
            uIPlacementID("module/voice/dictation"),
            uIPlacementID("core/composer.model"),
          ],
          entries: [
            { id: uIPlacementID("core/composer.attach-plan"), visibility: "pinned" },
            { id: uIPlacementID("core/composer.open-attachments"), visibility: "hidden" },
            { id: uIPlacementID("core/composer.context-meter"), visibility: "hidden" },
          ],
        },
      ],
    });

    const regular = resolveComposerLayout(snapshot, "regular");
    expect(regular.needsOverflowTrigger).toBe(false);
    expect(regular.bottomBar.some(({ id }) => id === "core/composer.context-meter")).toBe(false);
    expect(regular.inComposer.map(({ id }) => id).filter((id) => id !== "core/composer.open-attachments" && id !== "core/composer.permission-mode")).toEqual([
      "core/composer.attach-plan",
      "module/voice/dictation",
      "core/composer.model",
    ]);

    const compact = resolveComposerLayout(snapshot, "compact");
    expect(compact.needsOverflowTrigger).toBe(true);
    expect(compact.bottomBar.some(({ id }) => id === "core/composer.context-meter")).toBe(true);
    expect(compact.inComposer.map(({ id }) => id).filter((id) => id !== "core/composer.open-attachments" && id !== "core/composer.permission-mode")).toEqual(["core/composer.model", "module/voice/dictation"]);
  });

  it("keeps + reachable when open-attachments is more and routes toolbar entries set to more into overflowToolbarOrder", () => {
    const openMore = resolveComposerLayout(
      makePublicSnapshot({
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            entries: [{ id: uIPlacementID("core/composer.open-attachments"), visibility: "more" }],
          },
        ],
      }),
      "regular",
    );
    expect(openMore.needsOverflowTrigger).toBe(true);

    const openMoreEmpty = resolveComposerLayout(
      makePublicSnapshot({
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            entries: [
              { id: uIPlacementID("core/composer.open-attachments"), visibility: "more" },
              { id: uIPlacementID("core/composer.attach-local"), visibility: "hidden" },
              { id: uIPlacementID("core/composer.attach-plan"), visibility: "hidden" },
              { id: uIPlacementID("core/composer.reference-file"), visibility: "hidden" },
              { id: uIPlacementID("core/composer.reference-session"), visibility: "hidden" },
              { id: uIPlacementID("core/composer.reference-skill"), visibility: "hidden" },
            ],
          },
        ],
      }),
      "regular",
    );
    expect(openMoreEmpty.needsOverflowTrigger).toBe(false);

    const toolbarInMore = resolveComposerLayout(
      makePublicSnapshot({
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            order: [
              uIPlacementID("core/composer.context-meter"),
              uIPlacementID("module/voice/dictation"),
              uIPlacementID("core/composer.model"),
            ],
            entries: [
              { id: uIPlacementID("core/composer.open-attachments"), visibility: "hidden" },
              { id: uIPlacementID("core/composer.model"), visibility: "more" },
              { id: uIPlacementID("module/voice/dictation"), visibility: "more" },
              { id: uIPlacementID("core/composer.context-meter"), visibility: "more" },
            ],
          },
        ],
      }),
      "regular",
    );
    expect(toolbarInMore.needsOverflowTrigger).toBe(true);
    expect(toolbarInMore.bottomBar.some(({ id }) => id === "core/composer.context-meter")).toBe(false);
    expect(toolbarInMore.inComposer.map(({ id }) => id).filter((id) => id !== "core/composer.open-attachments" && id !== "core/composer.permission-mode")).toEqual([]);
    expect(toolbarInMore.overflow.filter(({ id }) => !isMenuAction(id)).map(({ id }) => id)).toEqual([
      "core/composer.context-meter",
      "module/voice/dictation",
      "core/composer.model",
    ]);
  });
});

describe("Composer + ComposerPanel + ContextMeter live `core/composer.actions` integration", () => {
  it("keeps default state 100% visually unchanged and keeps saved-prompts lazily unloaded", async () => {
    const fetched: string[] = [];
    installMockHub({
      getPublic: () => makePublicSnapshot(),
      onFetch: (path) => fetched.push(path),
    });
    await connectHub(true);

    await act(async () => {
      root.render(
        <>
          <Composer
            draftKey="m1/s1"
            placeholder="Message…"
            machineId="m1"
            trailing={<span data-testid="model-pill">Sonnet</span>}
            planMode={{ on: false, toggle: vi.fn() }}
            mention={{ self: "m1/s1", files: () => ["/repo/a.ts"] }}
            onSend={async () => true}
          />
          <AgentStatusLine session={sampleSession} assistant />
        </>,
      );
    });
    await flush();

    expect(host.querySelector("[data-composer-plus]")).not.toBeNull();
    expect(host.querySelector('[data-testid="model-pill"]')).not.toBeNull();
    expect(host.querySelector("[data-dictation-control]")).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.attach-local"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.attach-plan"]')).toBeNull();
    expect(fetched).not.toContain("/api/v1/assistant/saved-prompts");
  });

  it("applies pinning, reordering, and hiding across Composer toolbar, + menu, and ContextMeter", async () => {
    const planToggle = vi.fn();
    let current = makePublicSnapshot({
      revision: "rev-2",
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: COMPOSER_ACTIONS_REGION,
          order: [
            uIPlacementID("core/composer.attach-plan"),
            uIPlacementID("module/voice/dictation"),
            uIPlacementID("core/composer.model"),
            uIPlacementID("core/composer.reference-session"),
            uIPlacementID("core/composer.reference-file"),
          ],
          entries: [
            { id: uIPlacementID("core/composer.attach-plan"), visibility: "pinned" },
            { id: uIPlacementID("core/composer.context-meter"), visibility: "hidden" },
            { id: uIPlacementID("core/composer.reference-file"), visibility: "hidden" },
          ],
        },
      ],
    });
    installMockHub({ getPublic: () => current });
    await connectHub(true);

    await act(async () => {
      root.render(
        <>
          <Composer
            draftKey="m1/s1"
            placeholder="Message…"
            machineId="m1"
            trailing={<span data-testid="model-pill">Sonnet</span>}
            planMode={{ on: false, toggle: planToggle }}
            mention={{ self: "m1/s1", cwd: "/repo", files: () => ["/repo/a.ts"] }}
            onSend={async () => true}
          />
          <AgentStatusLine session={sampleSession} assistant />
        </>,
      );
    });
    await flush();

    // ContextMeter hidden on desktop (`web:regular`).
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).toBeNull();

    // Promoted Plan button sits before Dictation which sits before ModelPill.
    const planBtn = host.querySelector<HTMLButtonElement>('[data-ui-placement="core/composer.attach-plan"]')!;
    const dictationBtn = host.querySelector<HTMLButtonElement>("[data-dictation-control]")!;
    const modelPill = host.querySelector<HTMLElement>('[data-testid="model-pill"]')!;
    expect(planBtn).not.toBeNull();
    expect(planBtn.compareDocumentPosition(dictationBtn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(dictationBtn.compareDocumentPosition(modelPill) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    act(() => planBtn.click());
    expect(planToggle).toHaveBeenCalledTimes(1);

    // Open + menu: promoted `attach-plan` is not duplicated, hidden `reference-file` is omitted, `attach-local` remains.
    act(() => host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click());
    await flush();
    expect(host.querySelector('[data-panel-action="attach"]')).not.toBeNull();
    expect(host.querySelector('[data-panel-action="plan"]')).toBeNull();
    expect(host.textContent).not.toContain("a.ts");

    // Switching to phone (`web:compact`) restores ContextMeter (web:regular override stays isolated).
    act(() => setPhoneMode(true));
    await flush();
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).not.toBeNull();

    // Live hide of `attach-local` in `web:compact` removes it from + menu.
    current = makePublicSnapshot({
      revision: "rev-3",
      overrides: [
        {
          scope: uIPlacementScope("web:compact"),
          region_id: COMPOSER_ACTIONS_REGION,
          entries: [{ id: uIPlacementID("core/composer.attach-local"), visibility: "hidden" }],
        },
      ],
    });
    FakeSocket.last.push({ type: "ui_placements_changed", owner: PUBLIC_OWNER });
    await flush();
    expect(host.querySelector('[data-panel-action="attach"]')).toBeNull();
  });

  it("never hides Send, Stop, Input, or Paste even when all 9 public actions are hidden, and keeps private Saved Prompts decoupled", async () => {
    const sent: Outgoing[] = [];
    const onStop = vi.fn();
    installMockHub({
      getPublic: () => makePublicSnapshot({
        revision: "rev-all-hidden",
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            entries: COMPOSER_ACTIONS_ENTRY_IDS.map((id) => ({ id: uIPlacementID(id), visibility: "hidden" as const })),
          },
        ],
      }),
      getPrivate: () => makePrivatePinnedPromptSnapshot("sp-1"),
      savedPrompts: [{ id: "sp-1", name: "daily-brief", text: "Summarize today's changes." }],
    });
    await connectHub(true);

    await act(async () => {
      root.render(
        <>
          <Composer
            draftKey="m1/protected"
            placeholder="Write a message…"
            machineId="m1"
            working
            onStop={onStop}
            trailing={<span data-testid="model-pill">Sonnet</span>}
            onSend={async (m) => { sent.push(m); return true; }}
          />
          <AgentStatusLine session={sampleSession} assistant />
        </>,
      );
    });
    await flush();

    // All 9 optional public controls are hidden.
    expect(host.querySelector("[data-composer-plus]")).toBeNull();
    expect(host.querySelector('[data-testid="model-pill"]')).toBeNull();
    expect(host.querySelector("[data-dictation-control]")).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).toBeNull();

    // Private Saved Prompt chip remains completely independent and executes fill_draft only.
    const promptChip = host.querySelector<HTMLButtonElement>('[data-testid="composer-saved-prompt-sp-1"]')!;
    expect(promptChip).not.toBeNull();
    act(() => promptChip.click());
    await flush(3);
    const textarea = host.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(textarea.value).toBe("Summarize today's changes.");
    expect(sent).toHaveLength(0);

    // Host-protected Stop and Send buttons remain present and functional.
    const stopBtn = host.querySelector<HTMLButtonElement>('[data-testid="composer-stop"]')!;
    const sendBtn = host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!;
    expect(stopBtn).not.toBeNull();
    expect(sendBtn).not.toBeNull();
    expect(sendBtn.disabled).toBe(false);
    expect(sendBtn.getAttribute("aria-label")).toBe(t("chat-composer.send"));

    act(() => stopBtn.click());
    expect(onStop).toHaveBeenCalledTimes(1);

    await act(async () => sendBtn.click());
    expect(sent).toHaveLength(1);
    expect(sent[0]?.text).toBe("Summarize today's changes.");
  });

  it("uses the shared 640px PHONE breakpoint across Composer, ComposerPanel, and ContextMeter on 640-1023px touch tablets", async () => {
    setTouchTabletMode(true);
    installMockHub({
      getPublic: () => makePublicSnapshot({
        revision: "rev-tablet-scope",
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            entries: [
              { id: uIPlacementID("core/composer.attach-plan"), visibility: "pinned" },
              { id: uIPlacementID("core/composer.model"), visibility: "pinned" },
              { id: uIPlacementID("core/composer.context-meter"), visibility: "pinned" },
            ],
          },
          {
            scope: uIPlacementScope("web:compact"),
            region_id: COMPOSER_ACTIONS_REGION,
            entries: [
              { id: uIPlacementID("core/composer.attach-plan"), visibility: "more" },
              { id: uIPlacementID("core/composer.model"), visibility: "hidden" },
              { id: uIPlacementID("core/composer.context-meter"), visibility: "hidden" },
            ],
          },
        ],
      }),
    });
    await connectHub(true);

    await act(async () => {
      root.render(
        <>
          <Composer
            draftKey="m1/s1"
            placeholder="Message…"
            machineId="m1"
            trailing={<span data-testid="model-pill">Sonnet</span>}
            planMode={{ on: false, toggle: vi.fn() }}
            mention={{ self: "m1/s1", cwd: "/repo", files: () => ["/repo/a.ts"] }}
            onSend={async () => true}
          />
          <AgentStatusLine session={sampleSession} assistant />
        </>,
      );
    });
    await flush();

    // 640-1023px touch tablet matches COMPACT_COMPOSER, NOT PHONE (<= 639px): all three stay on web:regular.
    expect(host.querySelector('[data-ui-placement="core/composer.attach-plan"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="model-pill"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).not.toBeNull();

    // Crossing below 640px switches Composer and ContextMeter together to web:compact.
    act(() => setPhoneMode(true));
    await flush();
    expect(host.querySelector('[data-ui-placement="core/composer.attach-plan"]')).toBeNull();
    expect(host.querySelector('[data-testid="model-pill"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).toBeNull();
  });

  it("opens Git from + when a moved workspace is the only reachable action", async () => {
    const source = makePublicSnapshot();
    source.effective = [{ scope: uIPlacementScope("web:regular"), region_id: COMPOSER_ACTIONS_REGION, entries: [
      ...COMPOSER_ACTIONS_ENTRY_IDS.map((id) => ({ id: uIPlacementID(id), binding: { hosts: ["web"] }, visibility: "hidden" as const })),
      { id: uIPlacementID("core/composer.status-workspace"), binding: { hosts: ["web"] }, visibility: "more" },
    ] }];
    const session = { ...sampleSession, assistant: false, repo_root: "/repo", cwd: "/repo", branch: "main" };
    const openGit = vi.spyOn(panel, "togglePanel").mockImplementation(() => {});
    await act(async () => root.render(
      <ComposerLayout.Provider value={resolveComposerLayout(source, "regular")}>
        <ComposerStatus.Provider value={(entry) => <AgentStatusLine session={session} entry={entry} />}>
          <Composer draftKey="m1/s1" placeholder="Message…" onSend={async () => true} />
        </ComposerStatus.Provider>
      </ComposerLayout.Provider>,
    ));
    act(() => host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click());
    await flush();
    expect(host.querySelector("[data-panel-action]")).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-composer-overflow] [data-ui-placement="core/composer.status-workspace"]')!.click());
    expect(openGit).toHaveBeenCalledWith(expect.objectContaining({ kind: "git", cwd: "/repo" }));
  });

  it.each(["hidden", "more", "pinned"] as const)("projects the busy-turn switch exactly once when enabled (%s)", async (visibility) => {
    const id = uIPlacementID("core/composer.follow-up-mode");
    installMockHub({ getPublic: () => makePublicSnapshot({ overrides: [{
      scope: uIPlacementScope("web:regular"), region_id: COMPOSER_ACTIONS_REGION, entries: [{ id, visibility }],
    }] }) });
    await connectHub(true);
    const onToggle = vi.fn();
    await act(async () => root.render(
      <Composer draftKey="m1/s1" placeholder="Message…" onSend={async () => true} working deliveryMode="queue"
        followUpMode={{ steer: false, onToggle }} />,
    ));
    await flush();
    const selector = `[data-ui-placement="${id}"]`;
    expect(host.querySelectorAll(selector)).toHaveLength(visibility === "pinned" ? 1 : 0);
    act(() => host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click());
    await flush();
    expect(host.querySelectorAll(selector)).toHaveLength(visibility === "hidden" ? 0 : 1);
    expect(host.querySelectorAll(`[data-composer-overflow] ${selector}`)).toHaveLength(visibility === "more" ? 1 : 0);
    if (visibility === "more") {
      act(() => host.querySelector<HTMLButtonElement>(selector)!.click());
      expect(onToggle).toHaveBeenCalledOnce();
    }
  });

  it("opens the model picker through + when every other action is hidden", async () => {
    installMockHub({ getPublic: () => makePublicSnapshot({ overrides: [{
      scope: uIPlacementScope("web:regular"), region_id: COMPOSER_ACTIONS_REGION,
      entries: COMPOSER_ACTIONS_ENTRY_IDS.map((id) => ({
        id: uIPlacementID(id), visibility: id === "core/composer.model" ? "more" : "hidden",
      })),
    }] }) });
    await connectHub(true);
    const openModel = vi.fn();
    await act(async () => root.render(
      <Composer draftKey="m1/s1" placeholder="Message…" onSend={async () => true}
        trailing={<button type="button" data-testid="model-pill" onClick={openModel}>Sonnet</button>} />,
    ));
    await flush();
    expect(host.querySelector('[data-testid="model-pill"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click());
    await flush();
    expect(host.querySelector("[data-panel-action]")).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-composer-overflow] [data-testid="model-pill"]')!.click());
    expect(openModel).toHaveBeenCalledOnce();
  });

  it("keeps open-attachments, model, dictation, and context-meter reachable inside + overflow when set to more", async () => {
    installMockHub({
      getPublic: () => makePublicSnapshot({
        revision: "rev-more-overflow",
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            order: [
              uIPlacementID("core/composer.context-meter"),
              uIPlacementID("module/voice/dictation"),
              uIPlacementID("core/composer.model"),
            ],
            entries: [
              { id: uIPlacementID("core/composer.open-attachments"), visibility: "more" },
              { id: uIPlacementID("core/composer.model"), visibility: "more" },
              { id: uIPlacementID("module/voice/dictation"), visibility: "more" },
              { id: uIPlacementID("core/composer.context-meter"), visibility: "more" },
            ],
          },
        ],
      }),
    });
    await connectHub(true);

    await act(async () => {
      root.render(
        <ComposerStatus.Provider value={() => <ContextMeter session={sampleSession} renderPopover={({ onClose }) => (
          <button type="button" data-testid="context-insights-popover" onClick={onClose}>Close</button>
        )} />}>
          <Composer
            draftKey="m1/s1"
            placeholder="Message…"
            machineId="m1"
            trailing={<button type="button" data-ui-placement="core/composer.model" data-testid="model-pill">Sonnet</button>}
            planMode={{ on: false, toggle: vi.fn() }}
            mention={{ self: "m1/s1", cwd: "/repo", files: () => ["/repo/a.ts"] }}
            onSend={async () => true}
          />
        </ComposerStatus.Provider>,
      );
    });
    await flush();

    // None of the three moved controls render inline on the bar/status line, while + remains reachable.
    const plusBtn = host.querySelector<HTMLButtonElement>("[data-composer-plus]")!;
    expect(plusBtn).not.toBeNull();
    expect(host.querySelector('[data-testid="model-pill"]')).toBeNull();
    expect(host.querySelector("[data-dictation-control]")).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/composer.context-meter"]')).toBeNull();

    // Opening + surfaces all three in projected order alongside regular + entries.
    act(() => plusBtn.click());
    await flush();
    expect(host.querySelector('[data-panel-action="attach"]')).not.toBeNull();
    expect(host.querySelector('[data-panel-action="plan"]')).not.toBeNull();
    const overflow = host.querySelector<HTMLElement>("[data-composer-overflow]")!;
    expect(overflow).not.toBeNull();
    const overflowIds = [...overflow.querySelectorAll<HTMLElement>("[data-ui-placement]")].map(
      (el) => el.dataset.uiPlacement,
    );
    expect(overflowIds).toEqual([
      "core/composer.context-meter",
      "module/voice/dictation",
      "core/composer.model",
    ]);
    expect(overflow.querySelector('[data-testid="model-pill"]')).not.toBeNull();

    // Clicking the overflow context-meter opens ContextMeter's insights popover.
    act(() => overflow.querySelector<HTMLButtonElement>('[data-ui-placement="core/composer.context-meter"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="context-insights-popover"]')).not.toBeNull();

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="context-insights-popover"]')!.click());
    await flush();
    const overflowAgain = host.querySelector<HTMLElement>("[data-composer-overflow]")!;
    act(() => overflowAgain.querySelector<HTMLButtonElement>('[data-ui-placement="module/voice/dictation"]')!.click());
    await flush();
    expect(host.querySelector("[data-composer-panel]")).toBeNull();
    expect(host.querySelector("[data-dictation-control]")).not.toBeNull();
  });

  it("projects core/composer.permission-mode across unadopted pinned, more overflow, and hidden (#28869 Phase 8-2)", async () => {
    const permNode = <button type="button" data-ui-placement="core/composer.permission-mode" data-testid="permission-picker">Default</button>;

    // 1. Unadopted fallback keeps permission-mode pinned on the composer bar.
    await act(async () => {
      root.render(
        <Composer
          draftKey="m1/s-perm"
          placeholder="Message…"
          machineId="m1"
          leading={permNode}
          onSend={async () => true}
        />,
      );
    });
    expect(host.querySelector('[data-testid="permission-picker"]')).not.toBeNull();

    // 2. Setting permission-mode to `more` moves it from the bar into `+` overflow.
    const withPermBaseline = (vis: "pinned" | "more" | "hidden") => {
      const base = makePublicSnapshot({
        revision: `rev-perm-${vis}`,
        overrides: [
          {
            scope: uIPlacementScope("web:regular"),
            region_id: COMPOSER_ACTIONS_REGION,
            entries: [{ id: uIPlacementID("core/composer.permission-mode"), visibility: vis }],
          },
        ],
      });
      const permEntry = {
        id: uIPlacementID("core/composer.permission-mode"),
        visibility: "pinned" as const,
        binding: { hosts: ["web"] },
      };
      base.layout.baseline[0].entries = [...(base.layout.baseline[0].entries ?? []), permEntry];
      base.recommendation.baseline[0].entries = [...(base.recommendation.baseline[0].entries ?? []), permEntry];
      return base;
    };

    installMockHub({ getPublic: () => withPermBaseline("more") });
    await connectHub(true);
    await act(async () => {
      root.render(
        <Composer
          draftKey="m1/s-perm"
          placeholder="Message…"
          machineId="m1"
          leading={permNode}
          onSend={async () => true}
        />,
      );
    });
    await flush();
    expect(host.querySelector('[data-testid="permission-picker"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click());
    await flush();
    expect(host.querySelector('[data-composer-overflow] [data-ui-placement="core/composer.permission-mode"]')).not.toBeNull();

    // 3. Setting permission-mode to `hidden` omits it from both bar and `+` overflow while Send stays reachable.
    installMockHub({ getPublic: () => withPermBaseline("hidden") });
    await connectHub(true);
    await act(async () => {
      root.render(
        <Composer
          draftKey="m1/s-perm"
          placeholder="Message…"
          machineId="m1"
          leading={permNode}
          onSend={async () => true}
        />,
      );
    });
    await flush();
    expect(host.querySelector('[data-testid="permission-picker"]')).toBeNull();
    expect(host.querySelector('[data-testid="composer-send"]')).not.toBeNull();
  });
});
