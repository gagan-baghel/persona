// @vitest-environment jsdom
// Review finding 10 / G21: /persona/new (fresh one-off chat) shows the neutral New conversation status and never
// renders the main chat runtime badge.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import { setToken } from "../lib/api";
import { resetManagerChoice } from "../lib/manager-choice";
import { resetRoster } from "../lib/managers";
import { reset } from "../lib/store";
import { PersonaAssistant } from "./shell/overlays/PersonaAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.hoisted(() => {
  Object.assign(globalThis, {
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } },
  });
});
vi.mock("./shell/chat/ChatView", () => ({ ChatView: () => <div data-chat-view /> }));
vi.mock("./assistant/Persona", async (load) => ({
  ...await load<typeof import("./assistant/Persona")>(), usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null,
}));
vi.mock("./assistant/Readiness", () => ({
  useReadinessGate: () => ({ readiness: null }), ReadinessCard: () => null, ChatOnlyNote: () => null, FailureCard: () => null,
}));

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  resetRoster();
  resetManagerChoice();
  reset();
  setToken("test-credential");
  vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>(() => {})));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

it("renders the New conversation status on /persona/new without the main runtime badge", async () => {
  await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
  await act(async () => { await vi.dynamicImportSettled(); });

  const status = host.querySelector("[data-new-chat-status]");
  expect(status).not.toBeNull();
  expect(status?.textContent).toContain(t("personaassistant.new_chat_status"));
  expect(host.querySelector("[data-main-runtime]")).toBeNull();
});
