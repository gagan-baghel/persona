// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest";
import { watchStageCover } from "./chat-stage-cover";

afterEach(() => { document.body.innerHTML = ""; });
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

// #35633: the cover's rules key on this attribute instead of a :has() on [data-chat-call].
it("marks the conversation covered while its stage cover holds anything", async () => {
  const call = document.createElement("div");
  call.setAttribute("data-chat-call", "");
  const cover = document.createElement("div");
  call.append(document.createElement("div"), cover);
  document.body.append(call);
  const stop = watchStageCover(cover)!;
  expect(call.hasAttribute("data-chat-covered")).toBe(false);
  const stage = document.createElement("div");
  cover.append(stage);
  await settle();
  expect(call.hasAttribute("data-chat-covered")).toBe(true);
  stage.remove();
  await settle();
  expect(call.hasAttribute("data-chat-covered")).toBe(false);
  cover.append(document.createElement("div"));
  await settle();
  stop();
  expect(call.hasAttribute("data-chat-covered")).toBe(false);
});

it("does nothing outside a conversation", () => {
  expect(watchStageCover(null)).toBeUndefined();
  expect(watchStageCover(document.createElement("div"))).toBeUndefined();
});
