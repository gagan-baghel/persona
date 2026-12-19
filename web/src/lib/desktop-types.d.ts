export type { DesktopBridge, DesktopIsland, DesktopIslandRow, DesktopIslandState, DesktopLive, DesktopLiveAction, DesktopLiveCall, DesktopLiveRecording, DesktopMeetingTranscriptionErrorCode, DesktopMeetingTranscriptionEvent, DesktopNotification, DesktopRing, DesktopRingAction, DesktopPresence, DesktopSurfaceStyle, DesktopThemeSource, DesktopWindowChrome } from "../../../spec/desktop-bridge.d.ts";

declare global {
  interface Window { readonly personaDesktop?: DesktopBridge }
}

export {};
