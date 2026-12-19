import { contextBridge, ipcRenderer } from "electron";

// Minimal isolated preload for detached Tier 1 HTML cards (side_panel / fullscreen).
// Exposes only a frozen read-only `window.persona` bridge; no Node access, no hub IPC, no tokens.
const host = Object.freeze({
  bridgeVersion: "1.1",
  displayModes: Object.freeze(["inline", "side_panel", "fullscreen"] as const),
  tier: "tier1" as const,
  mcpAppsReady: false,
});

const persona = Object.freeze({
  host,
  reply(text: unknown): void {
    if (typeof text !== "string") return;
    ipcRenderer.send("html-sandbox:bridge", { kind: "reply", text });
  },
  open(url: unknown): void {
    if (typeof url !== "string") return;
    ipcRenderer.send("html-sandbox:bridge", { kind: "open", url });
  },
  resize(height: unknown): void {
    if (typeof height !== "number" || !Number.isFinite(height)) return;
    ipcRenderer.send("html-sandbox:bridge", { kind: "resize", height });
  },
});

contextBridge.exposeInMainWorld("persona", persona);
