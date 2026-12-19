// Storage wrapper over chrome.storage.local for revocable device credentials and user preferences.
// Never stores plaintext master tokens or reads hub.json.

export const STORAGE_KEYS = Object.freeze({
  hubUrl: "persona.hubUrl",
  hubName: "persona.hubName",
  token: "persona.deviceToken",
  deviceId: "persona.deviceId",
  unrevokedDeviceId: "persona.unrevokedDeviceId",
  showSelectionButton: "persona.showSelectionButton",
  annotateEnabled: "persona.annotateEnabled",
  inPageHotkeys: "persona.inPageHotkeys",
  contextMenusEnabled: "persona.contextMenusEnabled",
  pendingPairing: "persona.pendingPairing",
  urlRulesMode: "persona.urlRulesMode",
  urlRulesList: "persona.urlRulesList",
});

export const URL_RULES_MODES = Object.freeze({ blacklist: "blacklist", whitelist: "whitelist" });

function defaultArea() {
  if (typeof chrome !== "undefined" && chrome.storage?.local) {
    return chrome.storage.local;
  }
  throw new Error("chrome.storage.local is unavailable");
}

export async function readState(area = defaultArea()) {
  const keys = Object.values(STORAGE_KEYS);
  const raw = await area.get(keys);
  return {
    hubUrl: typeof raw[STORAGE_KEYS.hubUrl] === "string" ? raw[STORAGE_KEYS.hubUrl] : "",
    hubName: typeof raw[STORAGE_KEYS.hubName] === "string" ? raw[STORAGE_KEYS.hubName] : "",
    token: typeof raw[STORAGE_KEYS.token] === "string" ? raw[STORAGE_KEYS.token] : "",
    deviceId: typeof raw[STORAGE_KEYS.deviceId] === "string" ? raw[STORAGE_KEYS.deviceId] : "",
    unrevokedDeviceId: typeof raw[STORAGE_KEYS.unrevokedDeviceId] === "string" ? raw[STORAGE_KEYS.unrevokedDeviceId] : "",
    // Only a saved opt-in can add tools to pages or browser menus.
    showSelectionButton: raw[STORAGE_KEYS.showSelectionButton] === true,
    annotateEnabled: raw[STORAGE_KEYS.annotateEnabled] === true,
    inPageHotkeys: raw[STORAGE_KEYS.inPageHotkeys] === true,
    contextMenusEnabled: raw[STORAGE_KEYS.contextMenusEnabled] === true,
    urlRulesMode: raw[STORAGE_KEYS.urlRulesMode] === URL_RULES_MODES.whitelist ? URL_RULES_MODES.whitelist : URL_RULES_MODES.blacklist,
    urlRules: typeof raw[STORAGE_KEYS.urlRulesList] === "string" ? raw[STORAGE_KEYS.urlRulesList] : "",
  };
}

export async function saveHubUrl(hubUrl, area = defaultArea()) {
  await area.set({ [STORAGE_KEYS.hubUrl]: hubUrl });
}

export async function savePairing({ hubUrl, hubName = "", token, deviceId }, area = defaultArea()) {
  await area.set({
    [STORAGE_KEYS.hubUrl]: hubUrl,
    [STORAGE_KEYS.hubName]: hubName,
    [STORAGE_KEYS.token]: token,
    [STORAGE_KEYS.deviceId]: deviceId,
  });
  await area.remove([STORAGE_KEYS.unrevokedDeviceId, STORAGE_KEYS.pendingPairing]);
}

export async function clearPairing({ unrevokedDeviceId = "" } = {}, area = defaultArea()) {
  await area.remove([STORAGE_KEYS.token, STORAGE_KEYS.deviceId, STORAGE_KEYS.pendingPairing]);
  if (unrevokedDeviceId) {
    await area.set({ [STORAGE_KEYS.unrevokedDeviceId]: unrevokedDeviceId });
  } else {
    await area.remove([STORAGE_KEYS.unrevokedDeviceId]);
  }
}

export async function savePendingPairing(
  { hubUrl, hubName = "", id, secret, qr = null, expiresAt = "" },
  area = defaultArea(),
) {
  await area.set({
    [STORAGE_KEYS.pendingPairing]: { hubUrl, hubName, id, secret, qr, expiresAt },
  });
}

export async function readPendingPairing(area = defaultArea(), nowMs = Date.now()) {
  const raw = await area.get([STORAGE_KEYS.pendingPairing]);
  const pending = raw[STORAGE_KEYS.pendingPairing];
  if (!pending || typeof pending !== "object") return null;
  if (typeof pending.hubUrl !== "string" || !pending.hubUrl || typeof pending.id !== "string" || !pending.id || typeof pending.secret !== "string" || !pending.secret) {
    return null;
  }
  if (typeof pending.expiresAt === "string" && pending.expiresAt) {
    const exp = Date.parse(pending.expiresAt);
    if (Number.isFinite(exp) && nowMs >= exp) {
      await clearPendingPairing(area);
      return null;
    }
  }
  return {
    hubUrl: pending.hubUrl,
    hubName: typeof pending.hubName === "string" ? pending.hubName : "",
    id: pending.id,
    secret: pending.secret,
    qr: pending.qr && Array.isArray(pending.qr.rows) ? pending.qr : null,
    expiresAt: typeof pending.expiresAt === "string" ? pending.expiresAt : "",
  };
}

export async function clearPendingPairing(area = defaultArea()) {
  await area.remove([STORAGE_KEYS.pendingPairing]);
}

export async function saveShowSelectionButton(enabled, area = defaultArea()) {
  await area.set({ [STORAGE_KEYS.showSelectionButton]: Boolean(enabled) });
}

/** Flips the global on-page enable flag and persists the new value; returns it. */
export async function toggleShowSelectionButton(area = defaultArea()) {
  const current = await readState(area);
  const next = !current.showSelectionButton;
  await saveShowSelectionButton(next, area);
  return next;
}

export async function saveAnnotateEnabled(enabled, area = defaultArea()) {
  await area.set({ [STORAGE_KEYS.annotateEnabled]: Boolean(enabled) });
}

export async function saveInPageHotkeys(enabled, area = defaultArea()) {
  await area.set({ [STORAGE_KEYS.inPageHotkeys]: Boolean(enabled) });
}

export async function saveContextMenusEnabled(enabled, area = defaultArea()) {
  await area.set({ [STORAGE_KEYS.contextMenusEnabled]: Boolean(enabled) });
}

export async function saveUrlRules({ mode, rulesText }, area = defaultArea()) {
  const patch = {};
  if (mode !== undefined) {
    patch[STORAGE_KEYS.urlRulesMode] = mode === URL_RULES_MODES.whitelist
      ? URL_RULES_MODES.whitelist
      : URL_RULES_MODES.blacklist;
  }
  if (rulesText !== undefined) {
    patch[STORAGE_KEYS.urlRulesList] = String(rulesText ?? "");
  }
  await area.set(patch);
}
