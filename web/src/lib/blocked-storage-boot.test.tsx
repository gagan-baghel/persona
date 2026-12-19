// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

const origLocal = Object.getOwnPropertyDescriptor(window, "localStorage");
const origSession = Object.getOwnPropertyDescriptor(window, "sessionStorage");

function blockStorage() {
  const deny = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  Object.defineProperty(window, "localStorage", { get: deny, configurable: true });
  Object.defineProperty(window, "sessionStorage", { get: deny, configurable: true });
}

function restoreStorage() {
  if (origLocal) Object.defineProperty(window, "localStorage", origLocal);
  if (origSession) Object.defineProperty(window, "sessionStorage", origSession);
}

afterEach(() => {
  restoreStorage();
  vi.resetModules();
});

describe("booting with blocked browser storage (Safari strict privacy / sandboxed WebView)", () => {
  it("loads startup modules and renders root provider without throwing SecurityError", async () => {
    blockStorage();
    vi.resetModules();

    const compat = await import("./compatibility");
    expect(compat.storedCredentials()).toEqual({ token: "", tokenId: "" });
    expect(compat.storedValue("persona.theme")).toBeNull();
    expect(() => compat.storeValue("persona.theme", "dark")).not.toThrow();
    expect(() => compat.removeStoredValue("persona.theme")).not.toThrow();
    expect(() => compat.storeCredentials("tok", "dev")).not.toThrow();

    const hubs = await import("./hubs");
    expect(hubs.loadHubs()).toEqual([]);
    expect(() => hubs.rememberHub("https://hub.example.com")).not.toThrow();

    const hubUpdate = await import("./hub-update");
    expect(hubUpdate.dismissedHubNotices()).toEqual([]);
    expect(() => hubUpdate.dismissHubNotice("n1")).not.toThrow();

    const recentChats = await import("./recent-chats");
    expect(recentChats.loadRecentChats()).toEqual([]);
    expect(() => recentChats.noteChatShown("j:main")).not.toThrow();

    const recentSetups = await import("./recent-setups");
    expect(recentSetups.loadRecentSetups()).toEqual([]);
    expect(() => recentSetups.clearRecentSetups()).not.toThrow();

    const sessionView = await import("./session-view");
    expect(sessionView.readView("m1", "s1")).toBeUndefined();
    expect(() => sessionView.rememberView("m1", "s1", "term")).not.toThrow();

    const sidebarApi = await import("./sidebar-api");
    expect(() => sidebarApi.setAgentsFolded(false)).not.toThrow();

    const terminalList = await import("./terminal-list");
    expect(terminalList.readListView()).toBe("sessions");
    expect(() => terminalList.rememberListView("terminals")).not.toThrow();

    const translate = await import("./translate");
    expect(translate.getTranslatePrefs().enabled).toBe(false);
    expect(() => translate.setTranslatePrefs({ enabled: true })).not.toThrow();

    const avatarStyle = await import("./agent-avatar-style");
    expect(avatarStyle.agentIconBackdrop()).toBe("none");
    expect(avatarStyle.agentEngineBadgeShown()).toBe(true);
    expect(() => avatarStyle.setAgentIconBackdrop("circle")).not.toThrow();
    expect(() => avatarStyle.setAgentEngineBadgeShown(false)).not.toThrow();

    const topicsBar = await import("./conversation-topics-bar");
    expect(topicsBar.conversationTopicsBarShown()).toBe(false);
    topicsBar.setConversationTopicsBarShown(true);
    expect(topicsBar.conversationTopicsBarShown()).toBe(true);
    topicsBar.setConversationTopicsBarShown(false);
    expect(topicsBar.conversationTopicsBarShown()).toBe(false);

    const compare = await import("./compare-runs");
    expect(compare.loadGroups()).toEqual([]);

    const feedCache = await import("./feed-cache");
    expect(feedCache.containsCredential("anything")).toBe(false);

    // Module top-level init for agents, shortcuts, notify must never throw SecurityError.
    await expect(import("./agents")).resolves.toBeDefined();
    await expect(import("./shortcuts")).resolves.toBeDefined();
    await expect(import("./notify")).resolves.toBeDefined();
    await expect(import("./composer-files")).resolves.toBeDefined();

    const { useFolded } = await import("./use-folded");
    function FoldProbe() {
      const [folded] = useFolded("probe");
      return <span data-folded={String(folded)} />;
    }
    const { ExtensionThemeProvider } = await import("../ui/extension-theme-provider");
    const html = renderToStaticMarkup(
      <ExtensionThemeProvider>
        <FoldProbe />
        <div data-testid="booted">ok</div>
      </ExtensionThemeProvider>,
    );
    expect(html).toContain('data-testid="booted"');
    expect(html).toContain('data-folded="false"');
  });
});
