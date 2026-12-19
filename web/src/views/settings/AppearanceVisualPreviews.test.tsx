// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { t } from "../../i18n";
import { SidebarConversationTreeRow } from "./LookSettings";
import { CompactRowHints } from "./SettingsParts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

it("updates the sidebar preview immediately from the Appearance switch", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const preview = () => host.querySelector("[data-sidebar-conversation-tree-preview]");
  localStorage.clear();
  try {
    await act(async () => root.render(<CompactRowHints.Provider value><SidebarConversationTreeRow /></CompactRowHints.Provider>));
    const switchButton = host.querySelector<HTMLButtonElement>('[data-settings-row="sidebar-conversation-tree"] [role="switch"]')!;
    const hint = host.querySelector('[data-settings-row="sidebar-conversation-tree"] [data-row-hint]');
    expect(hint?.textContent).toBe(t("ui-look.sidebar_conversation_tree_hint"));
    expect(hint?.hasAttribute("data-compact-hint")).toBe(false);
    expect(switchButton.getAttribute("aria-describedby")).toBe(hint?.id);
    expect(switchButton.getAttribute("aria-label")).toBe(t("ui-look.sidebar_conversation_tree"));
    expect(switchButton.getAttribute("aria-checked")).toBe("false");
    expect(preview()?.getAttribute("data-sidebar-conversation-tree-preview")).toBe("off");
    expect(preview()?.querySelector("[data-persona-orbit]")).toBeNull();
    expect(preview()?.querySelectorAll('[data-conversation-preview-slot="collapsed"]')).toHaveLength(1);
    expect(preview()?.querySelector("[data-conversation-preview-children]")).toBeNull();

    await act(async () => switchButton.click());
    expect(switchButton.getAttribute("aria-checked")).toBe("true");
    expect(preview()?.getAttribute("data-sidebar-conversation-tree-preview")).toBe("on");
    expect(preview()?.querySelector("[data-persona-orbit]")).not.toBeNull();
    expect(preview()?.querySelector('[data-conversation-preview-children="main"]')?.textContent).toContain(t("ui-look.sidebar_conversation_tree_preview_task"));
    expect(preview()?.querySelector('[data-conversation-preview-children="recent"] [data-conversation-preview-agent]')?.textContent).toContain(t("ui-look.sidebar_conversation_tree_preview_agent"));
    expect(preview()?.querySelector('[data-conversation-preview-slot="spacer"]')).not.toBeNull();

    await act(async () => switchButton.click());
    expect(switchButton.getAttribute("aria-checked")).toBe("false");
    expect(preview()?.querySelector("[data-persona-orbit]")).toBeNull();
    expect(preview()?.querySelector("[data-conversation-preview-children]")).toBeNull();
  } finally {
    await act(async () => root.unmount());
    localStorage.clear();
  }
});
