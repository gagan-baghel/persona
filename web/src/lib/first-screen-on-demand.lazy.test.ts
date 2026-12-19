/// <reference types="node" />
// What the first screen draws without until a view needs it (#18057): the approval rules of a "Needs you" row, the
// vendor and engine tables of an Agent's avatar, the layout of a single Agent's menu (lib/on-demand.ts), and the Agent
// and connector marks, which are files of their own. A static import from a first-screen file puts any of them back on
// every first screen (FIRST_SCREEN_BUDGET), so these files read them only through their loaders.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const valueImport = (module: string) => new RegExp(`^import\\s+(?!type\\b)[^;]*from\\s+["'][./]*(?:lib/|views/|ui/)?${module}["']`, "m");

describe("first-screen code loaded on demand", () => {
  it("keeps selection tools and side questions behind their loaders", () => {
    for (const file of ["../views/chat/CommentMarks.tsx", "../views/chat/CommentBarOverlay.tsx"]) {
      expect(read(file), file).not.toMatch(valueImport("CommentBar"));
      expect(read(file), file).not.toMatch(valueImport("selection-snapshot"));
    }
    expect(read("../views/chat/CommentBarOverlay.tsx")).toContain('lazyPage(() => import("./CommentBar")');
    expect(read("../views/shell/overlays/side-panel-chunks.ts")).toContain('lazyPage(() => import("../../chat/SideQuestionPanel")');
    expect(read("./side-chat.ts")).not.toMatch(valueImport("side-question-tabs"));
  });

  it("keeps the approval rules out of the Overview's and the chat's imports", () => {
    for (const file of ["../views/Home.tsx", "./quick-answers.ts", "../views/chat/Interactions.tsx", "./approval-impact-load.ts"]) {
      expect(read(file), file).not.toMatch(valueImport("approval-impact"));
    }
  });

  it("keeps the avatar's tables out of the rows' and the chat header's imports", () => {
    for (const file of ["../ui/CodingAgentAvatar.tsx", "../views/shell/chat/ChatView.tsx", "../views/shell/navigation/SidebarRows.tsx", "./coding-agent-letter.ts"]) {
      expect(read(file), file).not.toMatch(valueImport("coding-agent-avatar"));
      expect(read(file), file).not.toMatch(valueImport("coding-agent-avatar-parts"));
    }
  });

  it("keeps the single Agent menu's layout out of the row's and the chat header's imports", () => {
    for (const file of ["../views/AgentMenus.tsx", "../views/shell/chat/ChatView.tsx"]) {
      expect(read(file), file).not.toMatch(valueImport("agent-menu-layout"));
    }
  });

  it("keeps conversation-row actions behind the existing menu-intent chunk", () => {
    for (const file of ["../views/ConversationMenu.tsx", "../views/shell/navigation/Sidebar.tsx", "../views/assistant/AssistantChat.tsx", "../views/shell/chat/ChatView.tsx"]) {
      expect(read(file), file).not.toMatch(valueImport("ConversationMenuItems"));
    }
    // its own chunk, fetched when the pointer reaches the rows (#23823)
    expect(read("../views/shell/navigation/Sidebar.tsx")).toContain('lazyPage(() => import("../../ConversationRowMenu")');
    expect(read("../views/ConversationRowMenu.tsx")).toMatch(valueImport("ConversationMenuItems"));
  });

  it("loads every Agent and connector mark as a file of its own", () => {
    for (const file of ["../ui/AgentMark.tsx", "../ui/BrandMark.tsx"]) {
      const marks = [...read(file).matchAll(/from\s+"\.\/brands\/[\w-]+\.svg(\?[\w-]+)?"/g)];
      expect(marks.length, file).toBeGreaterThan(0);
      expect(marks.filter((m) => m[1] !== "?no-inline").map((m) => m[0]), file).toEqual([]);
    }
  });
});
