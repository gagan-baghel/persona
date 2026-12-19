// What the desktop app's tray can start (#21379, lib/desktop-live.ts): Call Persona while the voice module is on, Start
// Meeting while the recording module is on, again as the modules change. Its own chunk: App.tsx loads it only in a
// desktop app that has setLive, so no browser's first screen carries it.
import { enabledModules, subscribeModules } from "../core/module-host";
import { conversationRoute } from "./conversation-page";
import { setDesktopOffers } from "./desktop-live";
import { mainConversationMachine } from "./feed-cache";
import { navigate } from "./router";
import { getState } from "./store";
import { requestVoiceCall } from "./voice-request";

/** Call Persona: the main conversation, which starts a call once its page can (the voice module takes the request). */
function callPersona() {
  const s = getState();
  const a = s.assistant;
  const mid = mainConversationMachine(a);
  if (!a?.main || !mid) return;
  navigate(conversationRoute(mid, a.main, s.sessions, a));
  requestVoiceCall(mid, a.main);
}

const act = { call: callPersona, "start-meeting": () => navigate("/meetings") };

/** Tells the app what the tray can start, now and as the modules change (sent only on a change: desktop-live.ts). */
export function startDesktopOffers(): () => void {
  const sync = () => {
    const on = new Set(enabledModules().map((m) => m.id));
    setDesktopOffers({ call: on.has("voice"), meeting: on.has("recording") }, act);
  };
  sync();
  return subscribeModules(sync);
}
