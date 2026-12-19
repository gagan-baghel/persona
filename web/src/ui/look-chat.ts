// The chat reading-width setters and hooks: Settings reads them, so they live apart from ui/look.ts, which the first
// screen loads. The header keeps its own tiny copy, so this module has one lazy importer and stays out of startup.
import { useSyncExternalStore } from "react";
import {
  CHAT_COMPOSER_WIDTH_KEY, CHAT_WIDTH_KEY, CHAT_WIDTHS, chatWidths, saveLook, subscribe,
  type ChatComposerWidth, type ChatWidth,
} from "./look";

export const chatWidth = () => chatWidths()[0];
export const chatComposerWidth = () => chatWidths()[1];

export function setChatWidth(width: ChatWidth) {
  saveLook(CHAT_WIDTH_KEY, width === "comfort" ? null : width);
}

/** The next preset in the row, for the chat header's one-press toggle: focus → comfort → wide → focus. */
export function cycleChatWidth() {
  setChatWidth(CHAT_WIDTHS[(CHAT_WIDTHS.indexOf(chatWidth()) + 1) % CHAT_WIDTHS.length]);
}

export const useChatWidth = () => useSyncExternalStore(subscribe, chatWidth);

export function setChatComposerWidth(width: ChatComposerWidth) {
  saveLook(CHAT_COMPOSER_WIDTH_KEY, width === "match" ? null : width);
}

export const useChatComposerWidth = () => useSyncExternalStore(subscribe, chatComposerWidth);
