import { test } from "node:test";
import assert from "node:assert/strict";
import { grantDisplay, pickScreen, screenSound } from "../src/display-capture.js";
import { allowHubPermission, parseHubAddress } from "../src/urls.js";

// Sharing the screen from the hub's page (#21411): only the hub's own top document, inside a click, gets a screen, the
// primary one; the system's sound comes with it on Windows only; the display-capture permission is the hub's top
// document's alone.

const hub = parseHubAddress("https://hub.example/persona/");

test("only the hub's own top document, inside a click, gets the screen", () => {
  const ok = { topFrame: true, origin: "https://hub.example", userGesture: true };
  assert.equal(grantDisplay(ok, hub), true);
  assert.equal(grantDisplay({ ...ok, topFrame: false }, hub), false, "an embedded frame");
  assert.equal(grantDisplay({ ...ok, userGesture: false }, hub), false, "no click");
  assert.equal(grantDisplay({ ...ok, origin: "https://elsewhere.example" }, hub), false, "another origin");
  assert.equal(grantDisplay({ ...ok, origin: "" }, hub), false);
  assert.equal(grantDisplay(ok, undefined), false, "no hub yet");
});

test("the primary display's screen, else the first; the system's sound on Windows only", () => {
  const sources = [{ id: "screen:1", display_id: "11" }, { id: "screen:2", display_id: "22" }];
  assert.equal(pickScreen(sources, "22")?.id, "screen:2");
  assert.equal(pickScreen(sources, "33")?.id, "screen:1");
  assert.equal(pickScreen([], "22"), undefined);
  assert.equal(screenSound("win32"), true);
  assert.equal(screenSound("darwin"), false);
  assert.equal(screenSound("linux"), false);
});

test("the display-capture permission is the hub's top document's alone", () => {
  assert.equal(allowHubPermission(hub, "display-capture", true, "https://hub.example/persona/meetings"), true);
  assert.equal(allowHubPermission(hub, "display-capture", false, "https://hub.example/persona/meetings"), false);
  assert.equal(allowHubPermission(hub, "display-capture", true, "https://elsewhere.example/"), false);
});
