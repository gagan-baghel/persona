// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { Session } from "../../lib/types";
import { SessionInfoDialog } from "./SessionInfoDialog";

const scopes = vi.hoisted(() => vi.fn());
vi.mock("../settings/AgentCommunicationScopes", () => ({ AgentCommunicationScopes: (props: unknown) => { scopes(props); return null; } }));

it("binds the Agent info entry to its exact manager and session, never to an assistant", async () => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  await initI18n("en");
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const host = document.createElement("div"); document.body.append(host);
  const root = createRoot(host);
  const agent = { machine_id: "example-machine", session_id: "example-session", manager: "example-manager", agent: "codex", title: "Example Agent", status: "idle" } as Session;
  try {
    await act(async () => root.render(<SessionInfoDialog session={agent} machineName="Example computer" open info={{}} renderDelegated={() => null} onClose={() => {}} />));
    expect(scopes).toHaveBeenCalledWith({ manager: "example-manager", machineId: agent.machine_id, sessionId: agent.session_id });
    scopes.mockClear();
    await act(async () => root.render(<SessionInfoDialog session={{ ...agent, assistant: true }} machineName="Example computer" open info={{}} renderPermissions={() => null} onClose={() => {}} />));
    expect(scopes).not.toHaveBeenCalled();
  } finally { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); await initI18n("zh-Hans"); }
});
