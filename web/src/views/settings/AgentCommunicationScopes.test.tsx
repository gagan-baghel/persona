// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { AgentCommunicationScopes } from "./AgentCommunicationScopes";

const scopeView = vi.hoisted(() => vi.fn());
vi.mock("./StandingAuthorizations", () => ({ StandingAuthorizations: (props: unknown) => { scopeView(props); return <div>Scoped permissions</div>; } }));

it("loads reusable scope/revoke UI only when opened and passes the exact task context", async () => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  await initI18n("en");
  const host = document.createElement("div"); document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () => root.render(<AgentCommunicationScopes manager="example-manager" todoId="example-todo" />));
    expect(scopeView).not.toHaveBeenCalled();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-agent-communication-scopes] button[aria-expanded]")!.click());
    expect(scopeView).toHaveBeenCalledWith({ manager: "example-manager", context: { todoId: "example-todo" } });
    expect(host.textContent).toContain("Scoped permissions");
  } finally {
    await act(async () => root.unmount()); host.remove(); await initI18n("zh-Hans");
  }
});
