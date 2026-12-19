import { describe, expect, it } from "vitest";
import {
  displayInteractionTitle,
  isGenericInteractionTitle,
  realInteractionTitle,
  resolveInteractionFallbackTitle,
} from "./interaction-title";
import { interactionAgentTitle } from "./inbox-page";
import type { AssistantInfo, Interaction, Session } from "./types";
import type { Todo } from "./todos";

const makeIx = (extra: Partial<Interaction> = {}): Interaction => ({
  id: "ix_1",
  machine_id: "mac",
  session_id: "s1",
  session_title: "Persona",
  kind: "permission",
  ...extra,
});

const makeAssistant = (extra: Partial<AssistantInfo> = {}): AssistantInfo => ({
  machine_id: "mac",
  main: "main-chat",
  conversations: [
    { machine_id: "mac", session_id: "main-chat", title: "Stale main first message", cwd: "/home/u/.persona/assistant", status: "idle", assistant: true },
    { machine_id: "mac", session_id: "dir-1", title: "Stored conv title", cwd: "/home/u/.persona/assistant", status: "idle", assistant: true },
    { machine_id: "mac", session_id: "conv-1", title: "1117 | fix | Auth timeout", cwd: "/home/u/.persona/assistant", status: "idle", assistant: true },
    { machine_id: "mac", session_id: "health-1", title: "Private medical record", cwd: "/home/u/.persona/health", status: "idle", space: "health", assistant: true },
  ],
  ...extra,
});

describe("interaction-title", () => {
  it("recognizes generic placeholder titles and filters them", () => {
    for (const placeholder of ["", "  ", ".", "Persona", "persona", "Claude Code", "assistant"]) {
      expect(isGenericInteractionTitle(placeholder)).toBe(true);
      expect(realInteractionTitle(placeholder)).toBe("");
    }
    expect(isGenericInteractionTitle("Fix approval carousel")).toBe(false);
    expect(realInteractionTitle("  Fix approval carousel  ")).toBe("Fix approval carousel");
  });

  it("prioritizes direction > conversation/session > linked todo over generic Persona", () => {
    const assistant = makeAssistant();
    const sessions: Record<string, Session[]> = {
      mac: [
        { machine_id: "mac", session_id: "agent-1", title: "Refactor router", cwd: "/work/app", status: "working" },
        { machine_id: "mac", session_id: "agent-todo", title: "Claude Code", cwd: "/work/app", status: "working" },
      ],
    };
    const todos: Todo[] = [
      {
        id: "t1",
        title: "Ship web approval targeting",
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
        agents: [{ machine_id: "mac", session_id: "agent-todo", linked_at: "2026-12-01T00:00:00Z" }],
      },
    ];
    const directionNames = new Map([["dir-1", "Web UX Direction"]]);

    // 1. Direction name wins over stored conversation title and generic "Persona"
    const dirFallback = resolveInteractionFallbackTitle(makeIx({ session_id: "dir-1" }), {
      sessions, assistant, todos, directionNames,
    });
    expect(dirFallback).toBe("Web UX Direction");
    expect(interactionAgentTitle(makeIx({ session_id: "dir-1" }), dirFallback)).toBe("Web UX Direction");

    // 2. Stored conversation title beats generic "Persona"
    const convFallback = resolveInteractionFallbackTitle(makeIx({ session_id: "conv-1" }), {
      sessions, assistant, todos, directionNames,
    });
    expect(convFallback).toBe("1117 | fix | Auth timeout");
    expect(displayInteractionTitle(makeIx({ session_id: "conv-1" }), convFallback)).toBe("1117 | fix | Auth timeout");

    // 3. Live session title beats generic "Persona"
    const sessFallback = resolveInteractionFallbackTitle(makeIx({ session_id: "agent-1" }), {
      sessions, assistant, todos, directionNames,
    });
    expect(sessFallback).toBe("Refactor router");

    // 4. Linked todo title beats generic "Persona" and "Claude Code"
    const todoFallback = resolveInteractionFallbackTitle(makeIx({ session_id: "agent-todo" }), {
      sessions, assistant, todos, directionNames,
    });
    expect(todoFallback).toBe("Ship web approval targeting");

    // 5. Real session_title on interaction is kept without lookup
    const explicit = makeIx({ session_id: "dir-1", session_title: "Explicit real title" });
    expect(resolveInteractionFallbackTitle(explicit, { sessions, assistant, todos, directionNames })).toBe("");
    expect(interactionAgentTitle(explicit, "")).toBe("Explicit real title");
  });

  it("falls back to Persona when no real title exists and never leaks stale main chat title", () => {
    const assistant = makeAssistant();
    const mainIx = makeIx({ session_id: "main-chat", session_title: "Persona", cwd: "/home/u/.persona/assistant" });
    expect(resolveInteractionFallbackTitle(mainIx, { assistant })).toBe("");
    expect(interactionAgentTitle(mainIx, "")).toBe("Persona");
    expect(displayInteractionTitle(mainIx, "")).toBe("Persona");

    // Completely blank interaction with no real title falls back to "Agent" for Inbox AgentRow, "Persona" for displayInteractionTitle
    const bare = makeIx({ session_id: "unknown", session_title: "", cwd: "" });
    expect(interactionAgentTitle(bare, "")).toBe("Agent");
    expect(displayInteractionTitle(bare, "")).toBe("Persona");
  });

  it("respects private, health space, hidden directory, and cross-manager boundaries", () => {
    const assistant = makeAssistant();
    const sessions: Record<string, Session[]> = {
      mac: [
        { machine_id: "mac", session_id: "hidden-1", title: "Secret directory task", cwd: "/work/secret", status: "working", hidden_by_directory: true },
        { machine_id: "mac", session_id: "other-mgr", title: "Other tenant task", cwd: "/work/x", status: "working", manager: "mgr-b" },
      ],
    };
    const todos: Todo[] = [
      {
        id: "t-released",
        title: "Old released todo",
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
        agents: [{ machine_id: "mac", session_id: "released-1", linked_at: "2026-12-01T00:00:00Z", released_at: "2026-12-01T01:00:00Z" }],
      },
      {
        id: "t-other-mgr",
        title: "Other tenant todo",
        manager: "mgr-b",
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
        agents: [{ machine_id: "mac", session_id: "other-mgr", linked_at: "2026-12-01T00:00:00Z" }],
      },
    ];
    const directionNames = new Map([["conv-1", "Current Manager Direction"]]);

    // Private interaction never enriched
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "conv-1", private: true }), {
      sessions, assistant, todos, directionNames,
    })).toBe("");

    // Health space never enriched
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "health-1" }), {
      sessions, assistant, todos, directionNames,
    })).toBe("");

    // Directory-hidden session never enriched
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "hidden-1" }), {
      sessions, assistant, todos, directionNames,
    })).toBe("");

    // Cross-manager interaction never pulls another manager's session/todo/direction title
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "conv-1", manager: "mgr-b" }), {
      sessions, assistant, todos, directionNames,
    })).toBe("");
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "other-mgr", manager: "mgr-a" }), {
      sessions, assistant, todos, directionNames,
    })).toBe("");

    // Released todo agent is not matched
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "released-1" }), {
      sessions, assistant, todos, directionNames,
    })).toBe("");

    // Cross-manager ctx.session is rejected even when passed directly
    expect(resolveInteractionFallbackTitle(makeIx({ session_id: "other-mgr", manager: "mgr-a" }), {
      session: sessions.mac[1], assistant,
    })).toBe("");

    // displayInteractionTitle never leaks task_title or cwd on private, isolated, health, or generic Persona cards
    const privateWithMeta = makeIx({
      session_id: "conv-1", session_title: "Persona", private: true, task_title: "Secret task", cwd: "/work/secret-dir",
    });
    expect(displayInteractionTitle(privateWithMeta, "Leaked fallback")).toBe("Persona");
    expect(displayInteractionTitle({ ...privateWithMeta, session_title: "" }, "Leaked fallback")).toBe("Persona");

    const healthCwdCard = makeIx({
      session_id: "health-1", session_title: "Persona", task_title: "Medical notes", cwd: "/home/u/.persona/health",
    });
    expect(resolveInteractionFallbackTitle(healthCwdCard, { assistant })).toBe("");
    expect(displayInteractionTitle(healthCwdCard, "")).toBe("Persona");
    expect(displayInteractionTitle({ ...healthCwdCard, session_title: "" }, "")).toBe("Persona");

    const mainWithCwdAndTask = makeIx({
      session_id: "main-chat", session_title: "Persona", task_title: "Should not leak", cwd: "/work/private-repo",
    });
    expect(resolveInteractionFallbackTitle(mainWithCwdAndTask, { assistant })).toBe("");
    expect(displayInteractionTitle(mainWithCwdAndTask, "")).toBe("Persona");
  });
});
