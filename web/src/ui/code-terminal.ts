// Put in terminal on a reply's shell code blocks (docs/web/web.md "Put in terminal"; docs/design/DESIGN_SYSTEM.md §3.11).
// Only a chat offers it (views/shell/chat/ChatView.tsx provides this context around its transcript), so a code block anywhere
// else that draws Markdown (the Inbox, a file, a knowledge page) never does. The Markdown cache keeps element trees keyed
// without their components (ui/markdown-cache.ts), so the action comes through a context, read when the cached elements
// render, never through `components`. Kept tiny: every code block reads it; the button and its rules load on their own.
import { createContext, type ComponentType } from "react";

/** What the chat's action gets from a code block: its text as drawn, the fence's language, and the element under the
 *  bar where it may say what happened (none until it is mounted). */
export interface CodeTerminalProps {
  chat: CodeTerminalChat;
  text: string;
  lang: string;
  notice: HTMLElement | null;
}

/** The chat a code block is in: the assistant's, or an Agent's (`sid` on its computer `mid`), and the action it offers. */
export interface CodeTerminalChat {
  assistant: boolean;
  mid: string;
  sid: string;
  Action: ComponentType<CodeTerminalProps>;
}

export const CodeTerminal = createContext<CodeTerminalChat | null>(null);

/** The fence languages that hold a POSIX shell's commands (fish's too): the blocks that offer Put in terminal. */
const SHELL_LANGUAGES = new Set(["bash", "sh", "zsh", "fish", "shell", "console", "shell-session", "shellsession", "terminal"]);

export const isShellLanguage = (lang: string): boolean => SHELL_LANGUAGES.has(lang.toLowerCase());
