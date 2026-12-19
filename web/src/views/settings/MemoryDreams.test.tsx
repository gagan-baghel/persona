// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { credentialOwner, setToken } from "../../lib/api";
import { memoryDreamOperationID, type MemoryDreamRun, type MemoryDreamStatus } from "../../lib/memory-dream-wire";
import {
  memoryDreamProposalID, type MemoryDreamProposal, type MemoryDreamProposalsResponse,
} from "../../lib/memory-dream-proposals-wire";
import { MemoryDreams } from "./MemoryDreams";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {},
    addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const PATH = "/api/v1/assistant/memory/dreams";
const PROPOSALS_PATH = `${PATH}/proposals`;
const changeID = memoryDreamOperationID("preference-example");
const proposalID = memoryDreamProposalID("prop-style-1");
const boundaryID = memoryDreamProposalID("prop-boundary-1");
const source = "/persona/chat?machine=computer&manager=personal&at=message";
const convSource = "/persona/chat?machine=computer&manager=personal";
const started = "2026-01-02T12:00:00Z";
const updated: MemoryDreamRun = {
  id: changeID, kind: "preferences", state: "changed", started_at: started,
  change: {
    summary: "Keep project updates brief.",
    before: "Use detailed project updates.", after: "Keep project updates brief.",
    sources: [
      { href: source, kind: "message", label: "Project update preference" },
      { href: "//example.com/rejected", kind: "message", label: "External message" },
    ],
    undo: "available",
  },
};
const noChange: MemoryDreamRun = { id: memoryDreamOperationID("empty"), kind: "preferences", state: "no_change", started_at: started };
const failed: MemoryDreamRun = { id: memoryDreamOperationID("failed"), kind: "communication_style", state: "failed", reason: "memory", started_at: started };
const entityProposal: MemoryDreamProposal = {
  id: proposalID,
  scope: "entity_style",
  status: "pending",
  entity_key: "chats:lark-f_team",
  entity_label: "Release Chat",
  entity_kind: "chats",
  lang: "en",
  after: "1) Dear team → Hi team | 2) Hope this helps! → Done",
  pairs: [
    { before: "Dear team", after: "Hi team" },
    { before: "Hope this helps!", after: "Done" },
  ],
  summary: "2 compact tone examples for Release Chat (EN)",
  sources: [
    { href: convSource, kind: "conversation", label: "Release thread" },
    { href: "//example.com/evil", kind: "conversation", label: "Blocked link" },
  ],
  created_at: started,
};
const boundaryProposal: MemoryDreamProposal = {
  id: boundaryID,
  scope: "global_boundary",
  status: "pending",
  entity_key: "global:action_boundary",
  entity_label: "Global action boundaries",
  entity_kind: "global",
  lang: "en",
  boundary_pattern: "unprompted_commitment",
  after: "Avoid volunteering to edit others' assets unless explicitly requested.",
  pairs: [{ before: "Looks good. I'll update your doc now.", after: "Looks good." }],
  summary: "Avoid unprompted offers to edit others' assets",
  sources: [{ href: convSource, kind: "conversation" }],
  created_at: started,
};
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let host: HTMLElement;
let root: Root;
let status: MemoryDreamStatus;
let statusCode: number;
let proposalsState: unknown;
let proposalsCode: number;
let expectedManager: string;
let undoResponse: (() => Promise<Response>) | undefined;
let proposalDecision: ((id: string, action: string) => Promise<Response>) | undefined;
let writes: number;
let memoryChanged: ReturnType<typeof vi.fn<() => void>>;

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-memory-user");
  window.history.replaceState(null, "", "/settings?tab=persona");
  status = { current: { state: "off", reason: "disabled" }, history: [] };
  statusCode = 200;
  proposalsState = { proposals: [], regression_count: 0 } satisfies MemoryDreamProposalsResponse;
  proposalsCode = 200;
  expectedManager = "personal";
  undoResponse = undefined;
  proposalDecision = undefined;
  writes = 0;
  memoryChanged = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, request?: RequestInit) => {
    expect(new Headers(request?.headers).get("X-Persona-Manager")).toBe(expectedManager);
    expect(new Headers(request?.headers).get("Authorization")).toBe("Bearer synthetic-memory-user");
    const url = String(input);
    if (url.endsWith(PATH)) return json(statusCode === 200 ? status : { code: "not_found" }, statusCode);
    if (url.endsWith(PROPOSALS_PATH)) return json(proposalsCode === 200 ? proposalsState : { code: "not_found" }, proposalsCode);
    if (url.endsWith(`${PATH}/${changeID}/undo`) && request?.method === "POST") {
      writes++;
      if (undoResponse) return undoResponse();
    }
    const propMatch = url.match(/\/proposals\/([^/]+)\/(approve|reject)$/);
    if (propMatch && request?.method === "POST") {
      writes++;
      if (proposalDecision) return proposalDecision(propMatch[1], propMatch[2]);
    }
    throw new Error(`Unexpected request: ${input}`);
  }));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setToken("");
  vi.unstubAllGlobals();
});

async function render() {
  await act(async () => root.render(<MemoryDreams manager="personal" owner={credentialOwner()}
    saving={false} readOnly={false} onMemoryChanged={memoryChanged} />));
}

async function refresh() {
  await act(async () => window.dispatchEvent(new Event("focus")));
}

function button(scope: ParentNode, name: string): HTMLButtonElement {
  const result = [...scope.querySelectorAll("button")].find((candidate) => candidate.textContent?.includes(name));
  if (!result) throw new Error(`Missing button ${name}`);
  return result;
}

it("shows current and last outcomes, and keeps earlier runs behind a disclosure", async () => {
  await render();
  expect(host.textContent).toContain("Off");
  expect(host.textContent).toContain("Persona hasn’t organized memory yet.");
  status = { current: { state: "waiting", reason: "conversation_busy" }, last: noChange, history: [noChange] };
  await refresh();
  expect(host.textContent).toContain("Waiting");
  expect(host.textContent).toContain("Persona will check again when your main chat is idle.");
  expect(host.textContent).toContain("No changes");
  status = { current: { state: "running", reason: "checking" }, last: updated, history: [updated, failed, noChange] };
  await refresh();
  expect(host.textContent).toContain("Organizing");
  expect(host.textContent).toContain("Updated");
  expect(host.textContent).not.toContain("Failed");
  await act(async () => button(host, "Earlier runs").click());
  expect(host.textContent).toContain("Failed");
  expect(host.textContent).toContain("Persona couldn’t read or save the memory.");
});

it.each([403, 404])("keeps the history absent if this hub or login cannot read it (HTTP %s)", async (code) => {
  statusCode = code;
  await render();
  expect(host.textContent).toBe("");
});

it.each(["undone", "conflict"] as const)("reviews the diff and a source, then shows the hub's %s result", async (undo) => {
  status = { current: { state: "waiting" }, last: updated, history: [updated] };
  let respond!: (response: Response) => void;
  undoResponse = () => new Promise((resolve) => { respond = resolve; });
  await render();
  await act(async () => button(host, "Last run").click());
  const dialog = document.querySelector('[role="dialog"]')!;
  expect(dialog.textContent).toContain("Use detailed project updates.");
  expect(dialog.textContent).toContain("Keep project updates brief.");
  const sourceLink = [...dialog.querySelectorAll("a")].find((link) => link.textContent === "Project update preference");
  expect(sourceLink?.getAttribute("href")).toEqual(expect.stringContaining(source));
  expect(dialog.textContent).not.toContain("External message");
  const undoButton = button(dialog, "Undo change");
  await act(async () => { undoButton.click(); undoButton.click(); });
  expect(writes).toBe(1);
  expect(dialog.textContent).toContain("Undoing…");
  const settled = { ...updated, change: { ...updated.change!, undo } };
  status = { ...status, last: settled, history: [settled] };
  await act(async () => respond(json(status, undo === "conflict" ? 409 : 200)));
  expect(dialog.textContent).toContain(undo === "conflict" ? "Persona kept the newer version." : "Change undone.");
  expect(dialog.textContent).not.toContain("Undo change");
  expect(memoryChanged).toHaveBeenCalledTimes(undo === "conflict" ? 0 : 1);
});

it("marks a deleted source in both run rows and hides stale private text in the review", async () => {
  await initI18n("zh-Hans");
  const deleted: MemoryDreamRun = {
    ...updated,
    change: {
      ...updated.change!, before: "Old private text", after: "New private text", summary: "Private summary",
      source_deleted: true, sources: [],
    },
  };
  status = { current: { state: "waiting" }, last: deleted, history: [{ ...deleted, id: memoryDreamOperationID("earlier-example") }] };
  await render();
  await act(async () => button(host, "更早的整理").click());
  const explanations = [...host.querySelectorAll("[data-row-hint]")].map((node) => node.textContent);
  expect(explanations.filter((text) => text?.includes("原对话已删除"))).toHaveLength(2);
  expect(host.textContent).not.toContain("Private summary");

  await act(async () => button(host, "上一次整理").click());
  const dialog = document.querySelector('[role="dialog"]')!;
  expect(dialog.textContent).toContain("原对话已删除");
  for (const text of ["Old private text", "New private text", "Private summary", "整理前", "整理后"]) {
    expect(dialog.textContent).not.toContain(text);
  }
  expect(dialog.querySelector("a")).toBeNull();
  expect(button(dialog, "撤销更改").disabled).toBe(false);
});

it("keeps other sources and an undo receipt when one source was deleted", async () => {
  const deleted: MemoryDreamRun = { ...updated, change: { ...updated.change!, source_deleted: true, undo: "undone" } };
  status = { current: { state: "waiting" }, last: deleted, history: [] };
  await render();
  await act(async () => button(host, "Last run").click());
  const dialog = document.querySelector('[role="dialog"]')!;
  expect(dialog.textContent).toContain("Original conversation deleted");
  expect(dialog.textContent).toContain("Change undone.");
  expect(dialog.textContent).not.toContain("Keep project updates brief.");
  expect([...dialog.querySelectorAll("a")].map((link) => link.textContent)).toEqual(["Project update preference"]);
});

it("does not call an unavailable source deleted without the hub's confirmation", async () => {
  const unavailable: MemoryDreamRun = { ...updated, change: { ...updated.change!, sources: [] } };
  status = { current: { state: "waiting" }, last: unavailable, history: [] };
  await render();
  await act(async () => button(host, "Last run").click());
  const dialog = document.querySelector('[role="dialog"]')!;
  expect(dialog.querySelector("a")).toBeNull();
  expect(dialog.textContent).not.toContain("Original conversation deleted");
  expect(dialog.textContent).toContain("Keep project updates brief.");
});

it("renders pending proposals, approves with immediate history refresh, rejects, and recovers on error", async () => {
  status = { current: { state: "waiting" }, history: [] };
  proposalsState = { proposals: [entityProposal, boundaryProposal], regression_count: 3 };

  const appliedRun: MemoryDreamRun = {
    id: memoryDreamOperationID("style-run-1"),
    kind: "communication_style",
    state: "changed",
    started_at: started,
    change: {
      summary: entityProposal.summary,
      after: entityProposal.after,
      sources: [{ href: convSource, kind: "conversation" }],
      undo: "available",
    },
  };

  proposalDecision = async (id, action) => {
    if (id === proposalID && action === "approve") {
      proposalsState = { proposals: [boundaryProposal], regression_count: 3 };
      status = { current: { state: "waiting" }, last: appliedRun, history: [appliedRun] };
      return json({ proposal: { ...entityProposal, status: "approved" }, applied_run: appliedRun });
    }
    if (id === boundaryID && action === "reject") {
      proposalsState = { proposals: [], regression_count: 3 };
      return json({ proposal: { ...boundaryProposal, status: "rejected" } });
    }
    return json({ code: "conflict" }, 409);
  };

  await render();
  const proposalsBox = host.querySelector('[data-testid="memory-dream-proposals"]')!;
  expect(proposalsBox.textContent).toContain("Pending suggestions");
  expect(proposalsBox.textContent).toContain("Release Chat");
  expect(proposalsBox.textContent).toContain("Dear team");
  expect(proposalsBox.textContent).toContain("Hi team");
  expect(proposalsBox.textContent).toContain("Global boundary");
  expect(host.querySelector('[data-testid="memory-dream-regression-note"]')?.textContent).toContain("3 factual edits");

  // Expand provenance sources and verify external href is stripped.
  const entityCard = host.querySelector(`[data-testid="memory-dream-proposal-${proposalID}"]`)!;
  await act(async () => button(entityCard, "Sources (1)").click());
  expect(entityCard.textContent).toContain("Release thread");
  expect(entityCard.textContent).not.toContain("Blocked link");

  // Approve entity proposal -> updates history & clears from pending, notifies onMemoryChanged.
  await act(async () => button(entityCard, "Approve").click());
  expect(memoryChanged).toHaveBeenCalledTimes(1);
  expect(host.querySelector(`[data-testid="memory-dream-proposal-${proposalID}"]`)).toBeNull();
  expect(host.textContent).toContain(entityProposal.summary);

  // Reject global boundary proposal -> clears from pending without triggering onMemoryChanged.
  const boundaryCard = host.querySelector(`[data-testid="memory-dream-proposal-${boundaryID}"]`)!;
  await act(async () => button(boundaryCard, "Reject").click());
  expect(memoryChanged).toHaveBeenCalledTimes(1);
  expect(host.querySelector(`[data-testid="memory-dream-proposal-${boundaryID}"]`)).toBeNull();

  // Error recovery: 409 conflict displays inline alert banner and refreshes list.
  proposalsState = { proposals: [entityProposal], regression_count: 3 };
  await refresh();
  proposalDecision = async () => json({ code: "conflict" }, 409);
  const retryCard = host.querySelector(`[data-testid="memory-dream-proposal-${proposalID}"]`)!;
  await act(async () => button(retryCard, "Approve").click());
  expect(host.querySelector('[role="alert"]')?.textContent).toContain("changed before you confirmed");
});

it("guards against null pairs, shows legacy style replacement diff, localizes cards, and resets on manager change", async () => {
  status = { current: { state: "waiting" }, history: [] };
  // Malformed payload with pairs: null must not throw or crash rendering.
  proposalsState = {
    proposals: [{ ...boundaryProposal, pairs: null }],
    regression_count: 1,
  };
  await render();
  expect(host.querySelector('[data-testid="memory-dream-proposals"]')).toBeNull();

  // Switch to another manager -> resets proposalsUnsupported ref and loads valid proposals cleanly.
  expectedManager = "work";
  const legacyEntityProposal: MemoryDreamProposal = {
    ...entityProposal,
    before: "Keep replies warm and thorough.",
  };
  proposalsState = { proposals: [legacyEntityProposal, boundaryProposal], regression_count: 1 };
  await act(async () => root.render(<MemoryDreams manager="work" owner={credentialOwner()}
    saving={false} readOnly={false} onMemoryChanged={memoryChanged} />));

  // Singular regression note for count === 1.
  expect(host.querySelector('[data-testid="memory-dream-regression-note"]')?.textContent)
    .toBe("1 factual edit kept separate from writing style.");

  // Legacy before style diff is explicitly rendered on the entity proposal card.
  const replaceDiff = host.querySelector('[data-testid="memory-dream-proposal-replace-diff"]')!;
  expect(replaceDiff.textContent).toContain("Keep replies warm and thorough.");
  expect(replaceDiff.textContent).toContain(legacyEntityProposal.after);

  // Global boundary card shows distinct pattern title + single Global boundary pill and omits EN pill.
  const bCard = host.querySelector(`[data-testid="memory-dream-proposal-${boundaryID}"]`)!;
  expect(bCard.textContent).toContain("Unprompted offers");
  expect(bCard.textContent?.match(/Global boundary/g)).toHaveLength(1);
  expect([...bCard.querySelectorAll("span")].some((el) => el.textContent === "EN")).toBe(false);

  // Localization in zh-Hans renders localized titles, guidance, and summaries without hardcoded English.
  await initI18n("zh-Hans");
  await act(async () => root.render(<MemoryDreams manager="work" owner={credentialOwner()}
    saving={false} readOnly={false} onMemoryChanged={memoryChanged} />));
  const bCardZh = host.querySelector(`[data-testid="memory-dream-proposal-${boundaryID}"]`)!;
  expect(bCardZh.textContent).toContain("避免主动承诺");
  expect(bCardZh.textContent).toContain("除非对方明确要求");
  const eCardZh = host.querySelector(`[data-testid="memory-dream-proposal-${proposalID}"]`)!;
  expect(eCardZh.textContent).toContain("Release Chat 的 2 条语气示例");
});

it("displays original-message preference evidence, opens the linked review dialog, and handles unavailable evidence", async () => {
  status = { current: { state: "waiting" }, last: updated, history: [updated] };
  proposalsState = {
    proposals: [],
    regression_count: 0,
    preference_evidence: {
      status: "verified",
      run_id: changeID,
      source_message_count: 2,
    },
  } satisfies MemoryDreamProposalsResponse;

  await render();
  const banner = host.querySelector('[data-testid="memory-dream-preference-evidence"]')!;
  expect(banner.textContent).toContain("Original messages verified");
  expect(banner.textContent).toContain("verified against 2 original messages");

  // Clicking "View change" opens the linked DreamReview dialog with quote verification & message link.
  await act(async () => button(banner, "View change").click());
  const dialog = document.querySelector('[role="dialog"]')!;
  expect(dialog.querySelector('[data-testid="dream-review-preference-evidence"]')?.textContent).toContain(
    "Original messages verified",
  );
  expect(dialog.textContent).toContain("Project update preference");
  await act(async () => button(dialog, "Close").click());

  // Unavailable evidence renders pending quote-check state cleanly.
  proposalsState = {
    proposals: [],
    regression_count: 0,
    preference_evidence: {
      status: "unavailable",
      source_message_count: 0,
    },
  } satisfies MemoryDreamProposalsResponse;
  await refresh();
  const unavailableBanner = host.querySelector('[data-testid="memory-dream-preference-evidence"]')!;
  expect(unavailableBanner.textContent).toContain("Quote check pending");
  expect(unavailableBanner.textContent).toContain("No verified original-message quotes");
});

it("renders style regression gate statuses, blocks non-ready approval while allowing rejection, and surfaces 422/403 errors", async () => {
  status = { current: { state: "waiting" }, history: [] };
  const readyProposal: MemoryDreamProposal = {
    ...entityProposal,
    id: memoryDreamProposalID("prop-ready"),
    regression: {
      status: "ready",
      pass: 20,
      fail: 0,
      unverified: 0,
      executable: 20,
      hard_block: 0,
      required_executable: 20,
    },
  };
  const failedProposal: MemoryDreamProposal = {
    ...entityProposal,
    id: memoryDreamProposalID("prop-failed"),
    entity_label: "Ops Updates",
    regression: {
      status: "failed",
      pass: 17,
      fail: 3,
      unverified: 0,
      executable: 20,
      hard_block: 1,
      required_executable: 20,
    },
  };
  const missingProposal: MemoryDreamProposal = {
    ...entityProposal,
    id: memoryDreamProposalID("prop-missing"),
    entity_label: "Design Review",
    regression: {
      status: "missing",
      pass: 0,
      fail: 0,
      unverified: 0,
      executable: 0,
      hard_block: 0,
      required_executable: 20,
    },
  };
  const staleProposal: MemoryDreamProposal = {
    ...entityProposal,
    id: memoryDreamProposalID("prop-stale"),
    entity_label: "Support Chat",
    regression: {
      status: "stale",
      pass: 20,
      fail: 0,
      unverified: 0,
      executable: 20,
      hard_block: 0,
      required_executable: 20,
    },
  };
  const unverifiedProposal: MemoryDreamProposal = {
    ...entityProposal,
    id: memoryDreamProposalID("prop-unverified"),
    entity_label: "Planning Chat",
    regression: {
      status: "unverified",
      pass: 12,
      fail: 0,
      unverified: 8,
      executable: 12,
      hard_block: 0,
      required_executable: 20,
    },
  };
  proposalsState = {
    proposals: [readyProposal, failedProposal, missingProposal, staleProposal, unverifiedProposal],
    regression_count: 20,
  } satisfies MemoryDreamProposalsResponse;

  await render();

  // Ready proposal allows approval.
  const readyCard = host.querySelector('[data-testid="memory-dream-proposal-prop-ready"]')!;
  expect(readyCard.querySelector('[data-testid="memory-dream-proposal-regression"]')?.textContent).toContain("Replay check passed");
  expect(button(readyCard, "Approve").disabled).toBe(false);

  // Failed proposal shows safety block reason, disables Approve with aria-describedby, keeps Reject enabled.
  const failedCard = host.querySelector('[data-testid="memory-dream-proposal-prop-failed"]')!;
  const failedGate = failedCard.querySelector('[data-testid="memory-dream-proposal-regression"]')!;
  expect(failedGate.textContent).toContain("Blocked by replay check");
  expect(failedGate.textContent).toContain("3 replay checks failed");
  expect(failedGate.textContent).toContain("1 triggered a safety block");
  const failedApprove = button(failedCard, "Approve");
  expect(failedApprove.disabled).toBe(true);
  expect(failedApprove.getAttribute("aria-describedby")).toBeTruthy();
  expect(button(failedCard, "Reject").disabled).toBe(false);

  // Missing, stale, and unverified proposals pause approval with tailored explanations.
  const missingCard = host.querySelector('[data-testid="memory-dream-proposal-prop-missing"]')!;
  expect(missingCard.textContent).toContain("Replay check needed");
  expect(missingCard.textContent).toContain("20 checks required");
  expect(button(missingCard, "Approve").disabled).toBe(true);

  const staleCard = host.querySelector('[data-testid="memory-dream-proposal-prop-stale"]')!;
  expect(staleCard.textContent).toContain("Replay check outdated");
  expect(button(staleCard, "Approve").disabled).toBe(true);

  const unverifiedCard = host.querySelector('[data-testid="memory-dream-proposal-prop-unverified"]')!;
  expect(unverifiedCard.textContent).toContain("Replay check incomplete");
  expect(unverifiedCard.textContent).toContain("12 of 20 required");
  expect(button(unverifiedCard, "Approve").disabled).toBe(true);

  // 422 from approve surfaces regression gate denial; 403 surfaces read-only notice.
  proposalDecision = async () => json({ error: "denied" }, 422);
  await act(async () => button(readyCard, "Approve").click());
  expect(host.querySelector('[role="alert"]')?.textContent).toContain("blocked by the style replay check");

  proposalDecision = async () => json({ error: "answer_only" }, 403);
  await act(async () => button(readyCard, "Approve").click());
  expect(host.querySelector('[role="alert"]')?.textContent).toContain("read-only access");

  // Localized Chinese and Japanese gate labels render cleanly.
  await initI18n("zh-Hans");
  await render();
  expect(host.textContent).toContain("回放检查已通过");
  expect(host.textContent).toContain("已被回放门禁拦截");

  await initI18n("ja");
  await render();
  expect(host.textContent).toContain("リプレイ確認済み");
  expect(host.textContent).toContain("リプレイ確認でブロック");
});
