// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { IconButton, Menu, useMenu } from "../../ui/atoms";
import { uIPlacementEntryVariantID, uIPlacementID, uIPlacementRegionID, uIPlacementScope } from "../../lib/ui-placements-wire";
import { fixedChatKeys } from "./fixed-chat-placements";
import { ChatHeaderActions } from "../shell/chat/ChatHeaderActions";
import {
  CONVERSATION_CLEAR,
  CONVERSATION_FILES,
  CONVERSATION_HEADER_REGION,
  CONVERSATION_LOCATE_IN_SIDEBAR,
  CONVERSATION_NEW_CHAT,
  CONVERSATION_SESSION_OVERVIEW,
  CONVERSATION_SHARE,
  CONVERSATION_TASKS,
  CONVERSATION_TERMINAL,
  projectHeaderBucket,
  resolveChatHeaderPlacement,
  resolveConversationHeaderPlacements,
  type PlacementID,
} from "./conversation-header-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Preview({ width, onEdit }: { width: number; onEdit: (id: PlacementID) => void }) {
  const menu = useMenu();
  const { toolbar, overflow } = resolveChatHeaderPlacement(width, { id: CONVERSATION_TASKS, checked: false, onSelect: onEdit });
  return (
    <>
      <ChatHeaderActions action={toolbar} />
      {overflow.length > 0 && <IconButton icon="more" label={t("chat-chatview.more_actions")} onClick={menu.open} />}
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} items={overflow} />}
    </>
  );
}

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it.each([{ width: 390, compact: true }, { width: 800, compact: false }])("only selects the placement for editing in a $width px preview", async ({ width, compact }) => {
  const onEdit = vi.fn<(id: PlacementID) => void>();
  const request = vi.fn();
  vi.stubGlobal("fetch", request);
  const send = vi.spyOn(WebSocket.prototype, "send");
  const save = vi.spyOn(Storage.prototype, "setItem");
  const label = t("sidepanel.conversation_tasks");

  await act(async () => root.render(<Preview width={width} onEdit={onEdit} />));
  const more = host.querySelector<HTMLButtonElement>(`[aria-label="${t("chat-chatview.more_actions")}"]`);
  expect(Boolean(more)).toBe(compact);
  if (more) await act(async () => more.click());
  expect(onEdit).not.toHaveBeenCalled();
  const choice = more
    ? [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((row) => row.textContent === label)
    : host.querySelector<HTMLButtonElement>(`[aria-label="${label}"]`);
  expect(choice).toBeTruthy();
  await act(async () => choice!.click());

  expect(onEdit).toHaveBeenCalledExactlyOnceWith(CONVERSATION_TASKS);
  expect(request).not.toHaveBeenCalled();
  expect(send).not.toHaveBeenCalled();
  expect(save).not.toHaveBeenCalled();
});

it("renders multi-action toolbar order, custom tooltip, and overview badge with zero side effects", async () => {
  const selected: PlacementID[] = [];
  const request = vi.fn();
  vi.stubGlobal("fetch", request);
  const send = vi.spyOn(WebSocket.prototype, "send");
  const save = vi.spyOn(Storage.prototype, "setItem");

  const { toolbar } = resolveConversationHeaderPlacements(1024, [
    {
      id: CONVERSATION_LOCATE_IN_SIDEBAR,
      title: null,
      testId: "chat-locate-in-sidebar",
      tooltip: { text: t("chat-chatview.locate_in_sidebar"), testId: "chat-locate-in-sidebar-tip" },
      onSelect: () => selected.push(CONVERSATION_LOCATE_IN_SIDEBAR),
    },
    {
      id: CONVERSATION_SESSION_OVERVIEW,
      overviewTrigger: true,
      pressed: false,
      badgeCount: 3,
      onSelect: () => selected.push(CONVERSATION_SESSION_OVERVIEW),
    },
    {
      id: CONVERSATION_FILES,
      active: true,
      onSelect: () => selected.push(CONVERSATION_FILES),
    },
    {
      id: CONVERSATION_TASKS,
      pressed: false,
      onSelect: () => selected.push(CONVERSATION_TASKS),
    },
  ]);

  await act(async () => root.render(<ChatHeaderActions actions={toolbar} />));
  const buttons = [...host.querySelectorAll<HTMLButtonElement>("button")];
  expect(buttons.map((b) => b.getAttribute("aria-label"))).toEqual([
    t("chat-chatview.locate_in_sidebar"),
    t("chat-chatview.session_overview"),
    t("chat-chatview.files"),
    t("sidepanel.conversation_tasks"),
  ]);
  expect(host.querySelector('[data-testid="chat-locate-in-sidebar-tip"]')?.textContent).toBe(t("chat-chatview.locate_in_sidebar"));
  expect(host.querySelector("[data-background-count]")?.textContent).toBe("3");

  await act(async () => {
    buttons[0].click();
    buttons[1].click();
  });
  expect(selected).toEqual([CONVERSATION_LOCATE_IN_SIDEBAR, CONVERSATION_SESSION_OVERVIEW]);
  expect(request).not.toHaveBeenCalled();
  expect(send).not.toHaveBeenCalled();
  expect(save).not.toHaveBeenCalled();
});

it("gives pinned icons one delayed hover hint and immediate keyboard feedback without native titles", async () => {
  const onIntent = vi.fn();
  const pinned: PlacementID[] = [CONVERSATION_CLEAR, CONVERSATION_FILES, CONVERSATION_TERMINAL, CONVERSATION_SESSION_OVERVIEW];
  const { toolbar } = resolveConversationHeaderPlacements(1024, [
    { id: CONVERSATION_CLEAR, title: "Clear history", onSelect: vi.fn() },
    { id: CONVERSATION_FILES, onSelect: vi.fn(), onIntent },
    { id: CONVERSATION_TERMINAL, attentionDot: { title: "Needs you", terminalWaits: true }, onSelect: vi.fn() },
    { id: CONVERSATION_SESSION_OVERVIEW, overviewTrigger: true, badgeCount: 2, onSelect: vi.fn() },
  ], {
    regular: { entries: pinned.map((id) => ({ id, visibility: "pinned" })) },
    compact: { entries: [] },
  });
  await act(async () => root.render(<ChatHeaderActions actions={toolbar} />));
  const buttons = [...host.querySelectorAll("button")];
  expect(buttons).toHaveLength(4);
  expect(host.querySelector("[title]")).toBeNull();
  const hints = buttons.map((button) => {
    expect(button.classList.contains("peer/header")).toBe(true);
    const hint = button.parentElement!.querySelector(".bg-tooltip-bg")!;
    expect(hint.getAttribute("aria-hidden")).toBe("true");
    expect(hint.classList).toContain("pointer-events-none");
    expect(hint.classList).toContain("peer-hover/header:delay-300");
    expect(hint.classList).toContain("peer-focus-visible/header:visible");
    expect(hint.classList).toContain("peer-focus-visible/header:transition-none");
    return hint.textContent;
  });
  expect(hints).toEqual(["Clear history", t("chat-chatview.files"), "Needs you", t("chat-chatview.session_overview")]);
  expect(host.querySelector("[data-terminal-waits]")).not.toBeNull();
  expect(host.querySelector("[data-background-count]")?.textContent).toBe("2");
  buttons[1].focus();
  expect(onIntent).toHaveBeenCalledOnce();
});

it("renders icon-label variants for the 6 high-frequency header actions, falls back on unknown/unlisted variants, and keeps overflow native", async () => {
  const bucket = projectHeaderBucket({
    scope: uIPlacementScope("web:regular"),
    region_id: uIPlacementRegionID(CONVERSATION_HEADER_REGION),
    limit: 6,
    entries: [
      { id: uIPlacementID(CONVERSATION_TASKS), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
      { id: uIPlacementID(CONVERSATION_LOCATE_IN_SIDEBAR), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
      { id: uIPlacementID(CONVERSATION_SESSION_OVERVIEW), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
      { id: uIPlacementID(CONVERSATION_FILES), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
      { id: uIPlacementID(CONVERSATION_NEW_CHAT), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
      { id: uIPlacementID(CONVERSATION_TERMINAL), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
      { id: uIPlacementID(CONVERSATION_SHARE), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("icon-label") },
    ],
  });
  // Unlisted action (share) ignores icon-label; spilled past limit stays clean in overflow.
  expect(bucket.entries.find((e) => e.id === CONVERSATION_SHARE)?.variant).toBeUndefined();

  const { toolbar, overflow } = resolveConversationHeaderPlacements(
    1024,
    [
      { id: CONVERSATION_TASKS, pressed: false, onSelect: () => {} },
      {
        id: CONVERSATION_LOCATE_IN_SIDEBAR,
        title: null,
        testId: "chat-locate-in-sidebar",
        tooltip: { text: t("chat-chatview.locate_in_sidebar"), testId: "chat-locate-in-sidebar-tip" },
        onSelect: () => {},
      },
      { id: CONVERSATION_SESSION_OVERVIEW, overviewTrigger: true, pressed: false, badgeCount: 2, onSelect: () => {} },
      { id: CONVERSATION_FILES, active: true, onSelect: () => {} },
      { id: CONVERSATION_NEW_CHAT, onSelect: () => {} },
      { id: CONVERSATION_TERMINAL, attentionDot: { title: "Needs you", terminalWaits: true }, onSelect: () => {} },
      { id: CONVERSATION_SHARE, onSelect: () => {} },
    ],
    { regular: bucket, compact: { entries: [] } },
  );

  expect(toolbar).toHaveLength(6);
  expect(toolbar.every((a) => a.variant === "icon-label")).toBe(true);
  expect(overflow.map((a) => a.key)).toEqual([CONVERSATION_SHARE]);
  expect(overflow[0].variant).toBeUndefined();

  await act(async () => root.render(<ChatHeaderActions actions={toolbar} />));
  const labels = [...host.querySelectorAll<HTMLElement>("[data-header-action-label]")];
  expect(labels.map((el) => el.textContent)).toEqual([
    t("sidepanel.conversation_tasks"),
    t("chat-chatview.locate_in_sidebar"),
    t("chat-chatview.session_overview"),
    t("chat-chatview.files"),
    t("chat-chatview.new_chat"),
    t("lib-terminals.terminal"),
  ]);
  expect(host.querySelector("[title]")).toBeNull();
  const tips = [...host.querySelectorAll(".bg-tooltip-bg")];
  expect(tips).toHaveLength(labels.length);
  expect(tips.every((tip) => tip.classList.contains("@min-[680px]:hidden"))).toBe(true);
  expect(labels.every((el) => el.className.includes("@max-[680px]:hidden"))).toBe(true);
  expect(host.querySelectorAll('[data-ui-variant="icon-label"]')).toHaveLength(6);
  expect(host.querySelector("[data-background-count]")?.textContent).toBe("2");
  expect(host.querySelector('[data-testid="chat-locate-in-sidebar-tip"]')).not.toBeNull();
  expect(host.querySelector("[data-terminal-waits]")).not.toBeNull();

  // Unknown variant safely falls back to pure icon without label span or variant marker.
  const unknownBucket = projectHeaderBucket({
    scope: uIPlacementScope("web:regular"),
    region_id: uIPlacementRegionID(CONVERSATION_HEADER_REGION),
    entries: [
      { id: uIPlacementID(CONVERSATION_TASKS), visibility: "pinned", binding: { hosts: ["web"] }, variant: uIPlacementEntryVariantID("mega-pill") },
    ],
  });
  const fallback = resolveConversationHeaderPlacements(1024, [{ id: CONVERSATION_TASKS, onSelect: () => {} }], {
    regular: unknownBucket,
    compact: { entries: [] },
  });
  await act(async () => root.render(<ChatHeaderActions actions={fallback.toolbar} />));
  expect(host.querySelector("[data-header-action-label]")).toBeNull();
  expect(host.querySelector("[data-ui-variant]")).toBeNull();
});

it("rejects unregistered offers before projection and at the toolbar", () => {
  const id = "core/conversation.future" as PlacementID;
  const onSelect = vi.fn();
  const result = resolveConversationHeaderPlacements(860, [{ id, onSelect }]);
  expect(result.toolbar).toEqual([]);
  expect(result.overflow).toEqual([]);
  act(() => root.render(<ChatHeaderActions action={{ key: id, label: "Future", icon: "more", onSelect }} />));
  expect(host.querySelector("button")).toBeNull();
});

it("keeps a fixed registration without a shipped position hidden until explicitly adopted on Web", () => {
  const binding = {
    region: "core/conversation.header-actions",
    entries: { "core/conversation.team": { key: "team", defaultVisibility: "hidden" } },
  } as const;
  expect(fixedChatKeys([], binding).size).toBe(0);
  const sheet = (host: "web" | "ios") => [{
    scope: uIPlacementScope("web:compact"), region_id: uIPlacementRegionID(binding.region),
    entries: [{ id: uIPlacementID("core/conversation.team"), visibility: "pinned" as const, binding: { hosts: [host] } }],
  }];
  expect(fixedChatKeys(sheet("ios"), binding).size).toBe(0);
  expect(fixedChatKeys(sheet("web"), binding)).toEqual(new Set(["team"]));
});
