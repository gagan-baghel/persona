// The browser's voice for a review meeting call (docs/assistant/weekly-review.md "On the web"): Persona speaks with the
// browser's own speech (speechSynthesis, in the interface language, a sentence at a time, as the iPhone speaks with the
// system's), the owner is heard through the hub's dictation (the composer's, views/chat/dictation-hub.ts) only in the
// pauses between what Persona says, so its own voice is never taken for the owner's, and a question goes to the call's
// conversation as the owner's message, its answer read from the conversation's new items once it stops growing.
import { api, sessionPath } from "../../lib/api";
import { queueToSession } from "../../lib/outbox";
import type { Item, ItemsPage } from "../../lib/types";
import { HubDictationSession } from "../../views/chat/dictation-hub";
import type { CallVoice } from "./call-walk";

/** How long the conversation has to answer a question, and how often it is read meanwhile. */
const ANSWER_WAIT_MS = 45_000;
const ANSWER_POLL_MS = 1500;
/** The owner has stopped speaking once the dictation's words stand this long; a turn lasts at most HEAR_MAX_MS. */
const SPOKEN_MS = 1300;
const HEAR_MAX_MS = 30_000;

/** The interface language as speech wants it. */
function speechLang(language: string): string {
  if (language.startsWith("zh")) return "zh-CN";
  if (language.startsWith("ja")) return "ja-JP";
  return "en-US";
}

/** `text` in sentences short enough for every browser's speech (a long one is cut off in some). */
export function sentences(text: string): string[] {
  const parts = text.match(/[^.!?。！？\n]+[.!?。！？]*\s*/g) ?? [text];
  return parts.map((s) => s.trim()).filter(Boolean);
}

/** The assistant's words among `items`, in order (the iPhone's replyText). */
export function replyText(items: Item[]): string {
  return items
    .filter((i) => i.role === "assistant" && i.kind === "text" && !i.narration)
    .map((i) => i.text?.trim() ?? "")
    .filter(Boolean)
    .join("\n");
}

export interface BrowserVoice extends CallVoice {
  /** Stops speaking and hearing for good. */
  close(): void;
}

export function browserVoice(o: { machineId?: string; conversationId?: string; language: string; muted: () => boolean }): BrowserVoice {
  const synth = typeof speechSynthesis === "undefined" ? null : speechSynthesis;
  const lang = speechLang(o.language);
  let closed = false;
  let cutCount = 0;
  let speaking: (() => void) | null = null;
  let hearing: (() => void) | null = null;
  let asking: (() => void) | null = null;

  const waitPoll = (ms: number) =>
    new Promise<void>((resolve) => {
      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        if (asking === done) asking = null;
        resolve();
      };
      const timer = setTimeout(done, ms);
      asking = done;
    });

  const speakOne = (text: string) =>
    new Promise<void>((resolve) => {
      let settled = false;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const done = () => {
        if (settled) return;
        settled = true;
        if (timer !== undefined) clearTimeout(timer);
        if (speaking === done) speaking = null;
        resolve();
      };
      speaking = done;
      if (!synth) {
        // no speech here: as long as reading it takes, so the page still follows
        timer = setTimeout(done, Math.min(20_000, Math.max(1200, text.length * 70)));
        return;
      }
      const u = new SpeechSynthesisUtterance(text);
      u.lang = lang;
      const voice = synth.getVoices().find((v) => v.lang.toLowerCase().startsWith(lang.slice(0, 2).toLowerCase()));
      if (voice) u.voice = voice;
      u.onend = done;
      u.onerror = done;
      synth.speak(u);
    });

  return {
    async say(text) {
      const cut = cutCount;
      for (const s of sentences(text)) {
        if (closed || cut !== cutCount) return;
        await speakOne(s);
      }
    },

    hear(withinMs) {
      if (closed) return Promise.resolve(null);
      if (o.muted()) {
        return new Promise<string | null>((resolve) => {
          let settled = false;
          const done = () => {
            if (settled) return;
            settled = true;
            clearTimeout(timer);
            if (hearing === done) hearing = null;
            resolve(null);
          };
          const timer = setTimeout(done, withinMs);
          hearing = done;
        });
      }
      return new Promise<string | null>((resolve) => {
        let words = "";
        let changedAt = 0;
        let readyAt = 0;
        let stopping = false;
        let settled = false;
        const startedAt = Date.now();
        const finish = (text: string | null) => {
          if (settled) return;
          settled = true;
          clearInterval(watch);
          if (hearing === cancelHearing) hearing = null;
          resolve(text && text.trim() ? text.trim() : null);
        };
        const session = new HubDictationSession({
          ready: () => (readyAt = Date.now()),
          text: (t) => {
            words = t;
            changedAt = Date.now();
          },
          level: () => {},
          error: () => finish(null),
          done: () => finish(words),
        });
        const watch = setInterval(() => {
          const now = Date.now();
          if (o.muted()) {
            session.cancel();
            finish(null);
          } else if (stopping) {
            if (now - startedAt > HEAR_MAX_MS) {
              session.cancel();
              finish(words);
            }
          } else if (words.trim() && now - changedAt > SPOKEN_MS) {
            stopping = true;
            session.stop(); // done hands the words over
          } else if (now - startedAt > HEAR_MAX_MS) {
            if (words.trim()) {
              stopping = true;
              session.stop();
            } else {
              session.cancel();
              finish(null);
            }
          } else if (!words.trim() && readyAt && now - readyAt > withinMs) {
            session.cancel();
            finish(null);
          }
        }, 200);
        const cancelHearing = () => {
          session.cancel();
          finish(null);
        };
        hearing = cancelHearing;
        void session.start();
      });
    },

    async ask(question) {
      const mid = o.machineId;
      const sid = o.conversationId;
      if (!mid || !sid || closed) return null;
      const cut = cutCount;
      const path = `${sessionPath(mid, sid)}/items`;
      let since = 0;
      try {
        const latest = await api<ItemsPage>(`${path}?turns=1&lazy_images=1`, { dedupe: false });
        since = latest.to_seq ?? Math.max(0, ...(latest.items ?? []).map((i) => i.seq));
      } catch {
        return null;
      }
      if (closed || cut !== cutCount) return null;
      const { sent } = queueToSession(mid, sid, { text: question });
      if (!(await sent.catch(() => false)) || closed || cut !== cutCount) return null;
      const deadline = Date.now() + ANSWER_WAIT_MS;
      let last = "";
      while (Date.now() < deadline && !closed && cut === cutCount) {
        await waitPoll(ANSWER_POLL_MS);
        if (closed || cut !== cutCount) return null;
        let said = "";
        try {
          said = replyText((await api<ItemsPage>(`${path}?after_seq=${since}&lazy_images=1`, { dedupe: false })).items ?? []);
        } catch {
          continue;
        }
        if (closed || cut !== cutCount) return null;
        if (said && said === last) return said;
        last = said;
      }
      if (closed || cut !== cutCount) return null;
      return last || null;
    },

    cut() {
      cutCount++;
      synth?.cancel();
      speaking?.();
      hearing?.();
      asking?.();
    },

    close() {
      closed = true;
      cutCount++;
      synth?.cancel();
      speaking?.();
      hearing?.();
      asking?.();
    },
  };
}
