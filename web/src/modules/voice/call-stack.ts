// What only a voice call runs (docs/web/web.md "Voice chat"): the call itself (conversation.ts, with its uplink and
// resampling) and the browser's side of it (audio.ts and the capture worklet's address, the cues, the pace check).
// calls.ts imports this with import() when the page's first call starts, so the first screen does not carry it; the
// first-screen modules import these only as types.
import { CLIENT_HTTP_HEADERS } from "../../lib/early-contract";
import { getToken } from "../../lib/api";
import { BASE } from "../../lib/base";
import { extRoot } from "../../lib/extension-api";
import { itemHeaders, withManager } from "../../lib/manager-choice";
import { getSession } from "../../lib/store";
import { openSignedSocket } from "../../lib/url-sign";
import { BrowserVoiceAudio } from "./audio";
import type { VoiceContexts } from "./audio-contexts";
import { probeAvatarCodecs } from "./avatar-probe";
import { AVATAR_POSTER_PATH } from "./avatar-wire";
import type { VoiceDeps } from "./conversation";
import { chosenVoice, resolveModel } from "./support";
import { avatarVideoSocketURL, voiceSocketURL } from "./frames";

export { endedByUser, VoiceConversation } from "./conversation";

/** The browser's side of a call: its socket on this page's origin with this page's credential, its audio, the hub.
 *  `contexts`: the ones the click that started the call made while this module was loading, for its first audio. */
export function browserDeps(mid: string, sid: string, extensionID: string, contexts?: VoiceContexts, manager?: string): VoiceDeps {
  let made = contexts;
  return {
    socketURL: () => {
      const token = getToken();
      return token ? voiceSocketURL(location, BASE, extRoot(), extensionID, manager) : null;
    },
    openSocket: (url) => openSignedSocket(url) as unknown as ReturnType<VoiceDeps["openSocket"]>,
    audio: (outputRate) => {
      // Continue and Retry make their own, inside their click
      const click = made;
      made = undefined;
      return new BrowserVoiceAudio(outputRate, click);
    },
    probe: async () => {
      try {
        // fetch, not api(): a 401 here is the call's to report, not a sign-out of the whole page
        const r = await fetch(`${BASE}/api/v1${extRoot()}/${encodeURIComponent(extensionID)}/info`, {
          headers: { ...CLIENT_HTTP_HEADERS, Authorization: `Bearer ${getToken()}`, ...itemHeaders(manager) },
        });
        return r.status;
      } catch {
        return null;
      }
    },
    resolveModel: () => resolveModel(extensionID, manager),
    voice: () => chosenVoice(extensionID, manager),
    session: () => getSession(mid, sid),
    now: () => Date.now(),
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (id) => clearTimeout(id as ReturnType<typeof setTimeout>),
    probeAvatar: () => probeAvatarCodecs(),
    avatarSocketURL: (callToken) => {
      const token = getToken();
      return token ? avatarVideoSocketURL(location, BASE, extRoot(), extensionID, callToken, manager) : null;
    },
    openAvatarSocket: (url) => openSignedSocket(url) as unknown as ReturnType<NonNullable<VoiceDeps["openAvatarSocket"]>>,
    avatarNow: () => performance.now(),
    fetchAvatarPoster: async () => {
      // fetch, not api(): a 401 here is no poster, not a sign-out of the whole page. The browser's cache revalidates
      // it with its ETag (the hub answers 304 for the same picture); `?manager=` (docs/assistant/voice.md 5.13) keys it
      // per manager.
      const url = withManager(`${BASE}/api/v1${extRoot()}/${encodeURIComponent(extensionID)}/${AVATAR_POSTER_PATH}`, manager);
      const r = await fetch(url, { headers: { ...CLIENT_HTTP_HEADERS, Authorization: `Bearer ${getToken()}` } });
      if (!r.ok) return null;
      const etag = r.headers.get("ETag");
      return { blob: await r.blob(), version: etag ? etag.replace(/^W\//, "").replaceAll('"', "") || null : null };
    },
  };
}
