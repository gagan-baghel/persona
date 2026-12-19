import { contextBridge, ipcRenderer } from "electron";

// The island page's fixed operations (#7669): what to draw comes in; the pointer's presence, a clicked row's route and a
// live row's action go out. No hub, token, path or other IPC.
const island = Object.freeze({
  onView(callback: (view: unknown) => void): void {
    ipcRenderer.on("island:view", (_event: Electron.IpcRendererEvent, view: unknown) => callback(view));
  },
  hover(inside: boolean) { ipcRenderer.send("island:hover", inside === true); },
  open(route: string) { ipcRenderer.send("island:open", String(route)); },
  // a live row's button or words (#21418): answer, decline, mute, unmute, hang-up, pause-recording, resume-recording,
  // stop-recording or open
  live(action: string) { ipcRenderer.send("island:live", String(action)); },
});

contextBridge.exposeInMainWorld("islandShell", island);
