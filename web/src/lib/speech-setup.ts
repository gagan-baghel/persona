// Speech setup (#23457, docs/extensions/volcengine-speech.md "Recommending it"): the hub says whether meetings and calls
// have the speech service they need and, when not, which service it recommends with its steps. The page only shows
// it; the offer's button posts to the hub, which turns the service on, checks and saves the key and uses it.
import { api } from "./api";
import type { SpeechSetup } from "./speech-setup-wire";

export type { SpeechSetup, SpeechSetupOffer, SpeechSetupStep } from "./speech-setup-wire";

export const SPEECH_SETUP_PATH = "/extensions/-/speech-setup";

/** The hub's answer; rejects on a hub without the route (older than #23457) or an answer of another shape, where the
 *  page keeps its old words. */
export async function readSpeechSetup(): Promise<SpeechSetup> {
  const s = await api<Partial<SpeechSetup> | null>(SPEECH_SETUP_PATH);
  if (!s || typeof s.meetings?.ready !== "boolean") throw new Error("no speech setup on this hub");
  return s as SpeechSetup;
}

/** The calls offer's button: the key when the offer asks for one. The hub turns Volcengine Speech and the voice
 *  extension on (#1229). Rejects with the hub's words (a refused key). */
export function setUpCallsSpeech(key?: string): Promise<SpeechSetup> {
  return api<SpeechSetup>(`${SPEECH_SETUP_PATH}/calls`, { method: "POST", json: key ? { key } : {} });
}

/** The meetings offer's button: with the key when the offer asks for one. Rejects with the hub's words (a refused key). */
export function setUpMeetingsSpeech(key?: string): Promise<SpeechSetup> {
  return api<SpeechSetup>(`${SPEECH_SETUP_PATH}/meetings`, { method: "POST", json: key ? { key } : {} });
}
