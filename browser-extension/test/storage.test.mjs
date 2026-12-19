import test from "node:test";
import assert from "node:assert/strict";
import {
  clearPairing,
  clearPendingPairing,
  readPendingPairing,
  readState,
  saveHubUrl,
  savePairing,
  savePendingPairing,
  saveShowSelectionButton,
  saveContextMenusEnabled,
  saveUrlRules,
  toggleShowSelectionButton,
} from "../lib/storage.js";

function memoryArea() {
  const data = new Map();
  return {
    async get(keys) {
      const out = {};
      for (const k of keys) {
        if (data.has(k)) out[k] = data.get(k);
      }
      return out;
    },
    async set(patch) {
      for (const [k, v] of Object.entries(patch)) data.set(k, v);
    },
    async remove(keys) {
      for (const k of keys) data.delete(k);
    },
  };
}

test("storage defaults, pairing persistence, unrevoked tracking, and toggle preference", async () => {
  const area = memoryArea();
  assert.deepEqual(await readState(area), {
    hubUrl: "",
    hubName: "",
    token: "",
    deviceId: "",
    unrevokedDeviceId: "",
    showSelectionButton: false,
    annotateEnabled: false,
    inPageHotkeys: false,
    contextMenusEnabled: false,
    urlRulesMode: "blacklist",
    urlRules: "",
  });

  await saveHubUrl("https://hub.example.com", area);
  await savePairing(
    { hubUrl: "https://hub.example.com", hubName: "Home", token: "tok1", deviceId: "dev1" },
    area,
  );
  await saveShowSelectionButton(false, area);

  let state = await readState(area);
  assert.equal(state.token, "tok1");
  assert.equal(state.deviceId, "dev1");
  assert.equal(state.showSelectionButton, false);

  await clearPairing({ unrevokedDeviceId: "dev1" }, area);
  state = await readState(area);
  assert.equal(state.token, "");
  assert.equal(state.deviceId, "");
  assert.equal(state.hubUrl, "https://hub.example.com");
  assert.equal(state.unrevokedDeviceId, "dev1");

  await savePairing(
    { hubUrl: "https://hub.example.com", hubName: "Home", token: "tok2", deviceId: "dev2" },
    area,
  );
  state = await readState(area);
  assert.equal(state.unrevokedDeviceId, "");
  assert.equal(state.token, "tok2");
});

test("pending pairing persistence, expiration cleanup, and clearing on completion", async () => {
  const area = memoryArea();
  assert.equal(await readPendingPairing(area), null);

  await savePendingPairing(
    {
      hubUrl: "https://hub.example.com",
      hubName: "Home",
      id: "req-1",
      secret: "sec-1",
      qr: { size: 2, rows: ["10", "01"] },
      expiresAt: "2026-12-03T18:00:00.000Z",
    },
    area,
  );

  const active = await readPendingPairing(area, Date.parse("2026-12-03T17:58:00.000Z"));
  assert.deepEqual(active, {
    hubUrl: "https://hub.example.com",
    hubName: "Home",
    id: "req-1",
    secret: "sec-1",
    qr: { size: 2, rows: ["10", "01"] },
    expiresAt: "2026-12-03T18:00:00.000Z",
  });

  // Expired challenge is automatically cleared and ignored.
  assert.equal(await readPendingPairing(area, Date.parse("2026-12-03T18:00:01.000Z")), null);
  assert.equal(await readPendingPairing(area, Date.parse("2026-12-03T17:58:00.000Z")), null);

  await savePendingPairing({ hubUrl: "https://hub.example.com", id: "req-2", secret: "sec-2" }, area);
  assert.equal((await readPendingPairing(area))?.id, "req-2");
  await clearPendingPairing(area);
  assert.equal(await readPendingPairing(area), null);

  await savePendingPairing({ hubUrl: "https://hub.example.com", id: "req-3", secret: "sec-3" }, area);
  await savePairing({ hubUrl: "https://hub.example.com", hubName: "Home", token: "tok3", deviceId: "dev3" }, area);
  assert.equal(await readPendingPairing(area), null);
});

test("upgrades honor stored choices without backfilling new keys or changing site rules", async () => {
  const area = memoryArea();
  const legacy = {
    "persona.showSelectionButton": true,
    "persona.annotateEnabled": false,
    "persona.inPageHotkeys": true,
    "persona.urlRulesMode": "whitelist",
    "persona.urlRulesList": "docs.example.com",
  };
  await area.set(legacy);
  const state = await readState(area);
  assert.equal(state.showSelectionButton, true);
  assert.equal(state.annotateEnabled, false);
  assert.equal(state.inPageHotkeys, true);
  assert.equal(state.contextMenusEnabled, false);
  assert.deepEqual(await area.get([...Object.keys(legacy), "persona.contextMenusEnabled"]), legacy);

  await saveContextMenusEnabled(true, area);
  assert.deepEqual(await readState(area), { ...state, contextMenusEnabled: true });
  await saveContextMenusEnabled(false, area);
  assert.deepEqual(await readState(area), state);
  await area.set({ "persona.annotateEnabled": true, "persona.inPageHotkeys": "true" });
  assert.equal((await readState(area)).annotateEnabled, true);
  assert.equal((await readState(area)).inPageHotkeys, false);
});

test("toggleShowSelectionButton flips and persists the global enable flag", async () => {
  const area = memoryArea();
  assert.equal((await readState(area)).showSelectionButton, false);
  assert.equal(await toggleShowSelectionButton(area), true);
  assert.equal((await readState(area)).showSelectionButton, true);
  assert.equal(await toggleShowSelectionButton(area), false);
  assert.equal((await readState(area)).showSelectionButton, false);
});

test("url rules default to blacklist and persist mode plus raw rule text", async () => {
  const area = memoryArea();
  assert.equal((await readState(area)).urlRulesMode, "blacklist");
  assert.equal((await readState(area)).urlRules, "");

  await saveUrlRules({ mode: "whitelist", rulesText: "docs.example.com/*\n*.allowed.org" }, area);
  let state = await readState(area);
  assert.equal(state.urlRulesMode, "whitelist");
  assert.equal(state.urlRules, "docs.example.com/*\n*.allowed.org");

  // Partial updates and invalid mode fall back to blacklist.
  await saveUrlRules({ rulesText: "only-rules.example" }, area);
  state = await readState(area);
  assert.equal(state.urlRulesMode, "whitelist");
  assert.equal(state.urlRules, "only-rules.example");

  await saveUrlRules({ mode: "sideways" }, area);
  assert.equal((await readState(area)).urlRulesMode, "blacklist");
});
