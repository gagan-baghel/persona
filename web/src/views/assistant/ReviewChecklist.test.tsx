// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { t } from "../../i18n";
import { applyLeadersEvent, resetDirectionNames } from "../../lib/direction-names";
import { getState } from "../../lib/store";
import { makeSessionLookup, type Todo } from "../../lib/todos";
import type { Session } from "../../lib/types";
import { ReviewChecklist } from "./ReviewChecklist";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = "2026-12-01T08:00:00Z";
const session = (id: string, fields: Partial<Session>) =>
  ({ machine_id: "m1", session_id: id, title: id, status: "idle", updated_at: at, ...fields }) as Session;
const seed = (patch: Partial<ReturnType<typeof getState>>) => Object.assign(getState(), patch);
const before = { ...getState() };

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  seed(before);
  resetDirectionNames();
});

it("renders readable evidence authors in ReviewChecklist and scopes lookups to the todo manager", async () => {
  await act(async () => {
    applyLeadersEvent([{ id: "dir-1", name: "Release Train" }]);
  });
  seed({
    assistant: {
      machine_id: "m1",
      main: "main-conv",
      conversations: [
        session("dir-1", { assistant: true, title: "Old Direction Title" }),
        session("conv-1", { assistant: true, title: "Weekly Triage" }),
      ],
    },
  });
  const lookup = makeSessionLookup([
    session("m1", { machine_id: "m1", session_id: "s2", title: "Fix login tests" }),
  ]);
  const baseSup = {
    supervisor: "dir-1",
    done_when: ["Direction check", "Conversation check", "Unknown supervisor", "Agent check", "Missing agent", "Judge check", "Unknown format"],
    criteria: [
      { criterion: "Direction check", state: "met" as const, evidence: "ok", by: "supervisor:dir-1" },
      { criterion: "Conversation check", state: "met" as const, evidence: "ok", by: "supervisor:conv-1" },
      { criterion: "Unknown supervisor", state: "met" as const, evidence: "ok", by: "supervisor:agy-231f5e13-secret" },
      { criterion: "Agent check", state: "met" as const, evidence: "ok", by: "agent:m1/s2" },
      { criterion: "Missing agent", state: "met" as const, evidence: "ok", by: "agent:m1/gone-session" },
      { criterion: "Judge check", state: "met" as const, evidence: "ok", by: "judge" },
      { criterion: "Unknown format", state: "met" as const, evidence: "ok", by: "raw:internal-999" },
    ],
  };
  const defaultTodo: Todo = { id: "tc", title: "Checklist", created_at: at, updated_at: at, supervision: baseSup };
  await act(async () => root.render(<ReviewChecklist todo={defaultTodo} lookup={lookup} />));
  const authors = () => [...host.querySelectorAll('[data-testid="review-evidence-author"]')].map((el) => el.textContent);
  expect(authors()).toEqual([
    "Release Train",
    "Weekly Triage",
    t("assistant-tasks.evidence_author_supervisor"),
    "Fix login tests",
    t("assistant-tasks.evidence_author_agent"),
    t("assistant-tasks.evidence_author_reviewer"),
    t("assistant-tasks.evidence_author_reviewer"),
  ]);
  expect(host.textContent).not.toContain("supervisor:");
  expect(host.textContent).not.toContain("agy-231f5e13");
  expect(host.textContent).not.toContain("agent:m1/");
  expect(host.textContent).not.toContain("gone-session");
  expect(host.textContent).not.toContain("internal-999");

  // Cross-manager todo must not leak the default manager's direction name, conversation title, or session title.
  const otherManagerTodo: Todo = { ...defaultTodo, manager: "other-mgr" };
  await act(async () => root.render(<ReviewChecklist todo={otherManagerTodo} lookup={lookup} />));
  expect(authors()).toEqual([
    t("assistant-tasks.evidence_author_supervisor"),
    t("assistant-tasks.evidence_author_supervisor"),
    t("assistant-tasks.evidence_author_supervisor"),
    t("assistant-tasks.evidence_author_agent"),
    t("assistant-tasks.evidence_author_agent"),
    t("assistant-tasks.evidence_author_reviewer"),
    t("assistant-tasks.evidence_author_reviewer"),
  ]);
});
