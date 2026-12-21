// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import type { Session, UndeliveredMessage } from "../../lib/types";
import { canSteerFollowUp, followUpDeliveryMode, followUpSendPlan, isFollowUpSafetyGuarded } from "./follow-up-delivery";

const expired: UndeliveredMessage = {
  id: "old", text: "Earlier message", at: "2026-11-27T12:00:00Z", state: "failed", reason: "receipt_expired",
};
const row: Session = {
  machine_id: "hub", session_id: "chat", title: "Conversation", cwd: "", status: "idle", state: "needs_you",
  undelivered: [expired],
};
const workingAgent: Session = {
  machine_id: "hub", session_id: "agent-1", title: "Agent", cwd: "/repo", status: "working", state: "working",
  agent: "claude", capabilities: { send: true, queue_edit: true, queue_send_now: true },
};
const workingAssistant: Session = {
  machine_id: "hub", session_id: "main-1", title: "Persona", cwd: "/repo", status: "working", state: "working",
  assistant: true, agent: "agy", capabilities: { send: true, queue_send_now: true },
};
const options = { assistant: true, interject: false, backgroundEnded: false, heldBackground: false, cardWaits: false };
const agentOptions = { assistant: false, interject: false, backgroundEnded: false, heldBackground: false, cardWaits: false };

describe("follow-ups after delivery confirmation expires", () => {
  it("offers normal sending with either an idle row or an attention flag for expired history alone", () => {
    expect(followUpDeliveryMode({ ...row, state: "idle" }, options)).toBe("send");
    expect(followUpDeliveryMode(row, options)).toBe("send");
    expect(followUpDeliveryMode({ ...row, view: { phase: "needs_you", rank: 11 }, undelivered: [
      expired, { ...expired, id: "another" },
    ] }, options)).toBe("send");
  });

  it.each<[string, Partial<Session>]>([
    ["a real turn", { status: "working", state: "working" }],
    ["a terminal prompt", { status: "blocked", view: { phase: "needs_you", reason: { kind: "terminal_dialog" }, rank: 11 } }],
    ["a pending card", { view: { phase: "needs_you", reason: { kind: "cards", n: 1 }, rank: 10 } }],
    ["an interaction", { pending_interactions: 1 }],
    ["compaction", { compaction: { state: "running", started_at: expired.at } }],
    ["a switch", { pending_switch: { launcher: "other" } }],
    ["a queued message", { queued: ["Another message"] }],
    ["a pending receipt", { undelivered: [expired, { ...expired, id: "new", state: "waiting", reason: "awaiting_receipt" }] }],
    ["an unrelated failure", { undelivered: [{ ...expired, reason: undefined }] }],
    ["an unexplained attention flag", { undelivered: [] }],
  ])("keeps queue mode for %s", (_reason, patch) => {
    expect(followUpDeliveryMode({ ...row, ...patch }, options)).toBe("queue");
  });

  it("respects active waits that the chat supplies separately", () => {
    expect(followUpDeliveryMode(row, { ...options, cardWaits: true })).toBe("queue");
    expect(followUpDeliveryMode(row, { ...options, heldBackground: true })).toBe("queue");
  });
});

describe("unified Queue vs Steer follow-up delivery across Assistant and Agents", () => {
  it("keeps Queue as the default across busy Agents and Assistant when interject is false", () => {
    expect(followUpDeliveryMode(workingAgent, agentOptions)).toBe("queue");
    expect(followUpDeliveryMode({ ...workingAgent, agent: "codex", space_kind: "codex_app" }, agentOptions)).toBe("queue");
    expect(followUpDeliveryMode({ ...workingAgent, agent: "agy", source_kind: "runtime" }, agentOptions)).toBe("queue");
    expect(followUpDeliveryMode(workingAssistant, options)).toBe("queue");
    expect(followUpDeliveryMode({ ...workingAssistant, agent: "codex", source_kind: "runtime" }, options)).toBe("queue");
    expect(followUpDeliveryMode({ ...workingAssistant, agent: "claude", runtime: "agentsdk" }, options)).toBe("queue");
  });

  it("preserves direct Codex peer immediate delivery when no queue is advertised and interject is false", () => {
    const directCodex: Session = {
      ...workingAgent, agent: "codex", source_kind: "codex_app_server", capabilities: { send: true },
    };
    expect(followUpDeliveryMode(directCodex, agentOptions)).toBe("immediate");
    expect(followUpSendPlan(directCodex, agentOptions)).toEqual({ queueing: false });
  });

  it.each<[string, Session]>([
    ["Claude Code Agent", workingAgent],
    ["Codex app-server Agent", { ...workingAgent, agent: "codex", space_kind: "codex_app" }],
    ["Antigravity Agent", { ...workingAgent, agent: "agy", source_kind: "runtime" }],
    ["generic runtime Agent", { ...workingAgent, agent: "opencode", source_kind: "runtime", capabilities: { send: true } }],
  ])("predicts immediate steer for busy %s when interject is enabled", (_label, session) => {
    const steerOpts = { ...agentOptions, interject: true };
    expect(canSteerFollowUp(session, steerOpts)).toBe(true);
    expect(followUpDeliveryMode(session, steerOpts)).toBe("immediate");
    expect(followUpSendPlan(session, steerOpts)).toEqual({ queueing: false, steer: true });
  });

  it.each<[string, Session]>([
    ["Antigravity Assistant", workingAssistant],
    ["native Claude Assistant", { ...workingAssistant, agent: "claude", source_kind: undefined }],
    ["Agent SDK Assistant", { ...workingAssistant, agent: "claude", runtime: "agentsdk" }],
    ["Codex Assistant", { ...workingAssistant, agent: "codex", source_kind: "runtime" }],
    ["other runtime Assistant", { ...workingAssistant, agent: "other", source_kind: "runtime" }],
  ])("predicts immediate steer for busy %s when interject is enabled", (_label, session) => {
    const steerOpts = { ...options, interject: true };
    expect(canSteerFollowUp(session, steerOpts)).toBe(true);
    expect(followUpDeliveryMode(session, steerOpts)).toBe("immediate");
    expect(followUpSendPlan(session, steerOpts)).toEqual({ queueing: false, steer: true });
  });

  it("supports single-message Cmd/Ctrl+Enter reverse overrides between Queue and Steer", () => {
    // Queue mode + Cmd/Ctrl+Enter -> single-message Steer (steer: true)
    expect(followUpSendPlan(workingAgent, { ...agentOptions, override: "immediate" })).toEqual({ queueing: false, steer: true });
    expect(followUpSendPlan(workingAssistant, { ...options, override: "immediate" })).toEqual({ queueing: false, steer: true });

    // Steer mode + Cmd/Ctrl+Enter -> single-message Queue (steer: false)
    expect(followUpSendPlan(workingAgent, { ...agentOptions, interject: true, override: "queue" })).toEqual({ queueing: true, steer: false });
    expect(followUpSendPlan(workingAssistant, { ...options, interject: true, override: "queue" })).toEqual({ queueing: true, steer: false });
  });

  it.each<[string, Partial<Session>, Partial<typeof options>]>([
    ["needs_you state", { status: "blocked", state: "needs_you" }, {}],
    ["cardWaits active", {}, { cardWaits: true }],
    ["pending_interactions", { pending_interactions: 1 }, {}],
    ["pending_switch", { pending_switch: { launcher: "codex" } }, {}],
    ["bypass_pending", { bypass_pending: true }, {}],
    ["heldBackground", {}, { heldBackground: true }],
    ["compaction running", { compaction: { state: "running", started_at: "2026-11-27T12:00:00Z" } }, {}],
  ])("enforces strict safety guard during %s (never steers even with interject or override)", (_label, patch, optPatch) => {
    for (const [base, baseOpts] of [[workingAgent, agentOptions], [workingAssistant, options]] as const) {
      const guardedSession = { ...base, ...patch };
      const guardedOpts = { ...baseOpts, ...optPatch, interject: true };
      expect(isFollowUpSafetyGuarded(guardedSession, guardedOpts)).toBe(true);
      expect(canSteerFollowUp(guardedSession, guardedOpts)).toBe(false);
      expect(followUpDeliveryMode(guardedSession, guardedOpts)).toBe("queue");
      expect(followUpSendPlan(guardedSession, guardedOpts)).toEqual({ queueing: true });
      expect(followUpSendPlan(guardedSession, { ...guardedOpts, override: "immediate" })).toEqual({ queueing: true });
    }
  });

  it("keeps queued and omits steer for native queues ahead, Assistant turn option changes, guest/inbox chats, and control/edit sends", () => {
    const queuedAhead = { ...workingAgent, queued: ["First follow-up"] };
    expect(followUpDeliveryMode(queuedAhead, { ...agentOptions, interject: true })).toBe("queue");
    expect(followUpSendPlan(queuedAhead, { ...agentOptions, interject: true })).toEqual({ queueing: true });

    const modelChange = { ...options, interject: true, next: { launcher: "agy", model: "model-b" } };
    expect(followUpDeliveryMode({ ...workingAssistant, model: "model-a" }, modelChange)).toBe("queue");
    expect(followUpSendPlan({ ...workingAssistant, model: "model-a" }, modelChange)).toEqual({ queueing: true });

    expect(followUpDeliveryMode({ ...workingAssistant, guest: true }, { ...options, interject: true })).toBe("queue");
    expect(followUpDeliveryMode({ ...workingAssistant, origin: "inbox" }, { ...options, interject: true })).toBe("queue");

    expect(followUpSendPlan(workingAgent, { ...agentOptions, interject: true, controlOrEdit: true })).toEqual({ queueing: false });
    expect(followUpSendPlan({ ...workingAgent, status: "idle", state: "idle" }, { ...agentOptions, interject: true })).toEqual({ queueing: false });
  });
});
