// @vitest-environment jsdom
import { beforeEach, expect, it } from "vitest";
import { setPairedToken, setToken } from "./api";
import { clearConversationDeletions, rememberConversationDeleted } from "./conversation-deleted";
import {
  addComposerPasted, getComposerPasted, moveComposerPasted, removeComposerPasted, takeComposerPasted,
} from "./composer-pasted";

const a = "hub/chat-a";
const b = "hub/chat-b";

beforeEach(() => {
  clearConversationDeletions();
  setPairedToken("draft-owner");
});

it("keeps exact paste contents and order in each conversation", () => {
  const first = addComposerPasted(a, " first\r\n第二行  ");
  const other = addComposerPasted(b, "other chat");
  const second = addComposerPasted(a, " second\n");
  expect(first?.text).toBe(" first\r\n第二行  ");
  expect(second?.text).toBe(" second\n");
  expect(addComposerPasted(a, "")).toBeNull();
  expect(getComposerPasted(a)).toEqual([first, second]);
  expect(getComposerPasted(b)).toEqual([other]);
  expect(first?.id).not.toBe(second?.id);
});

it("removes only the requested card from the specified conversation", () => {
  const first = addComposerPasted(a, "first")!;
  const second = addComposerPasted(a, "second")!;
  const other = addComposerPasted(b, "other")!;
  const snapshot = getComposerPasted(a);
  removeComposerPasted(a, other.id);
  expect(getComposerPasted(a)).toBe(snapshot);
  removeComposerPasted(a, first.id);
  expect(getComposerPasted(a)).toEqual([second]);
  expect(getComposerPasted(b)).toEqual([other]);
  removeComposerPasted(a, second.id);
  expect(getComposerPasted(a)).toBe(getComposerPasted("missing"));
});

it("moves cards in source order before the destination's own cards", () => {
  const first = addComposerPasted(a, "first");
  const second = addComposerPasted(a, "second");
  const other = addComposerPasted(b, "other");
  moveComposerPasted(a, a);
  expect(getComposerPasted(a)).toEqual([first, second]);
  moveComposerPasted(a, b);
  expect(getComposerPasted(a)).toEqual([]);
  expect(getComposerPasted(b)).toEqual([first, second, other]);
  moveComposerPasted(a, b);
  expect(getComposerPasted(b)).toEqual([first, second, other]);
});

it("takes only the sent snapshot and restores it ahead of later pastes once", () => {
  const first = addComposerPasted(a, "first")!;
  const second = addComposerPasted(a, "second")!;
  const unsent = addComposerPasted(a, "unsent");
  const settle = takeComposerPasted(a, [second, first]);
  expect(getComposerPasted(a)).toEqual([unsent]);
  const later = addComposerPasted(a, "later");
  settle(true);
  settle(true);
  expect(getComposerPasted(a)).toEqual([first, second, unsent, later]);
});

it("discards accepted cards even if a later call attempts restoration", () => {
  addComposerPasted(a, "sent");
  const settle = takeComposerPasted(a, getComposerPasted(a));
  expect(getComposerPasted(a)).toEqual([]);
  const later = addComposerPasted(a, "later");
  settle(false);
  settle(true);
  expect(getComposerPasted(a)).toEqual([later]);
});

it("clears deleted drafts and outstanding sends while preserving another conversation", () => {
  addComposerPasted(a, "in flight");
  const settle = takeComposerPasted(a, getComposerPasted(a));
  addComposerPasted(a, "live");
  const other = addComposerPasted(b, "other");
  rememberConversationDeleted("hub", "chat-a");
  expect(getComposerPasted(a)).toEqual([]);
  expect(addComposerPasted(a, "late paste")).toBeNull();
  moveComposerPasted(b, a);
  expect(getComposerPasted(b)).toEqual([other]);
  settle(true);
  expect(getComposerPasted(a)).toEqual([]);
});

it("clears live and in-flight cards on credential change, including a return to the same token", () => {
  addComposerPasted(a, "in flight");
  const settle = takeComposerPasted(a, getComposerPasted(a));
  addComposerPasted(a, "live");
  addComposerPasted(b, "other");
  setToken("replacement-owner");
  expect(getComposerPasted(a)).toEqual([]);
  expect(getComposerPasted(b)).toEqual([]);
  setToken("draft-owner");
  const fresh = addComposerPasted(a, "fresh paste");
  settle(true);
  expect(getComposerPasted(a)).toEqual([fresh]);
  expect(getComposerPasted(b)).toEqual([]);
});

it("isolates both live and in-flight cards across deletion scopes", () => {
  addComposerPasted(a, "in flight");
  const settle = takeComposerPasted(a, getComposerPasted(a));
  addComposerPasted(a, "live");
  clearConversationDeletions();
  expect(getComposerPasted(a)).toEqual([]);
  const fresh = addComposerPasted(a, "fresh paste");
  settle(true);
  expect(getComposerPasted(a)).toEqual([fresh]);
});
