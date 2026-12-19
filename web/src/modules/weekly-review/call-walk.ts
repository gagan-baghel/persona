// The weekly review meeting's walk on a call answered in the browser (docs/assistant/weekly-review.md "The call", "On
// the web"; the iPhone's WeeklyReviewCallWalk): Persona says what the meeting is and how to steer it, reads each page's
// script (its title and lead without one) and pauses 3 seconds; silence turns the page, "next", "back", "again" and
// "stop" do what they say, anything longer is a question for the call's conversation whose answer is read out. A turn
// on the page (a tap) shows it at once and cuts what is being said; the walk goes on from there. The voice (speaking,
// hearing, asking) is a CallVoice, so the walk is tested without a browser.
import { t } from "../../i18n";
import type { WeeklyReview, WeeklyReviewPage } from "../../lib/weekly-review-wire";

/** What the owner says in a pause: turn the page, hear it again, stop, or a question. */
export type CallCommand = { kind: "next" } | { kind: "back" } | { kind: "again" } | { kind: "stop" } | { kind: "question"; text: string };

// The words, i18n-ignore: they are matched against what the hub's dictation heard, not shown (the iPhone's lists).
const NEXT = ["下一页", "下一个", "继续", "跳过", "往下", "next", "skip", "go on", "continue", "move on", "次", "スキップ", "続けて"]; // i18n-ignore
const BACK = ["上一页", "前一页", "返回", "回去", "back", "previous", "go back", "前のページ", "戻って", "戻る"]; // i18n-ignore
const AGAIN = ["再讲一遍", "再说一遍", "重复", "没听清", "again", "repeat", "say that again", "もう一度", "繰り返して"]; // i18n-ignore
const STOP = ["先到这", "就到这", "到这里", "结束", "挂断", "挂了", "不用了", "stop", "that's enough", "hang up", "bye", "that's all", "ここまで", "終わり", "切って", "以上"]; // i18n-ignore

const ASCII = /^[\x00-\x7f]*$/;
const normalized = (s: string) => s.toLowerCase().replace(/[\s\p{P}]/gu, "");
const escaped = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** Whether `said` has one of `words`: a word in Latin letters as a whole word, any other within the words, spaces and
 *  punctuation aside (the iPhone's UrgentCallReply.says). */
export function says(said: string, words: readonly string[]): boolean {
  const lower = said.toLowerCase();
  const heard = normalized(said);
  return words.some((w) => (ASCII.test(w) ? new RegExp(`\\b${escaped(w)}\\b`).test(lower) : heard.includes(normalized(w))));
}

/** Few enough words to be a command: four in Latin letters, eight characters otherwise. */
function isShort(text: string): boolean {
  return ASCII.test(text) ? text.split(/\s+/).filter(Boolean).length <= 4 : normalized(text).length <= 8;
}

/** What the owner said, as a command; a longer phrase with a command's word in it is a question. */
export function commandOf(said: string): CallCommand {
  const text = said.trim();
  if (!isShort(text)) return { kind: "question", text };
  if (says(text, STOP)) return { kind: "stop" };
  if (says(text, AGAIN)) return { kind: "again" };
  if (says(text, BACK)) return { kind: "back" };
  if (says(text, NEXT)) return { kind: "next" };
  return { kind: "question", text };
}

/** What Persona says for a page: its script, else its title and lead as sentences. */
export function lineOf(page: WeeklyReviewPage, language: string): string {
  const script = page.script?.trim();
  if (script) return script;
  const spaced = !(language.startsWith("zh") || language.startsWith("ja"));
  const end = (s: string) => (/[.!?。！？]$/.test(s) ? s : s + (spaced ? "." : "。")); // i18n-ignore: punctuation, as the iPhone's sentence()
  return [page.title, page.lead ?? ""].map((s) => s.trim()).filter(Boolean).map(end).join(spaced ? " " : "");
}

/** The call's voice: what the walk needs of it. */
export interface CallVoice {
  /** Says `text`; settles once said, or cut. */
  say(text: string): Promise<void>;
  /** The owner's words if they start speaking within `withinMs` (and once they stop), else null. */
  hear(withinMs: number): Promise<string | null>;
  /** Asks the call's conversation `question`; its answer once it stops growing, null if none came in time. */
  ask(question: string): Promise<string | null>;
  /** Stops what is being said or heard now. */
  cut(): void;
}

/** One line of the call, for its page and the transcript the hub keeps. */
export interface CallLine {
  who: "persona" | "owner";
  text: string;
}

/** The pause after a page that waits for the owner to start speaking. */
export const PAUSE_MS = 3000;
/** The longest answer read out; the rest is in the conversation. */
export const ANSWER_MAX = 600;

export class CallWalk {
  index = 0;
  lines: CallLine[] = [];
  /** Over: the walk finished, the owner stopped it, hung up, or the time ran out. */
  ended = false;
  private turned: number | null = null;
  private readonly listeners = new Set<() => void>();

  constructor(
    private readonly review: WeeklyReview,
    private readonly voice: CallVoice,
    private readonly language: string,
  ) {}

  get pages(): WeeklyReviewPage[] {
    return this.review.pages ?? [];
  }

  subscribe(l: () => void): () => void {
    this.listeners.add(l);
    return () => void this.listeners.delete(l);
  }

  private changed() {
    this.listeners.forEach((l) => l());
  }

  /** The owner turned to `page`: shown at once, and the walk goes there (what is being said stops). */
  turn(page: number): void {
    if (this.ended || page < 0 || page >= this.pages.length || page === this.index) return;
    this.index = page;
    this.turned = page;
    this.changed();
    this.voice.cut();
  }

  /** Ends the walk where it is (the owner hung up, or the time ran out). */
  end(): void {
    if (this.ended) return;
    this.ended = true;
    this.changed();
    this.voice.cut();
  }

  /** The transcript as the hub keeps it: "Persona: …" and the owner's lines. */
  transcript(): string {
    return this.lines.map((l) => `${l.who === "persona" ? "Persona" : t("weekly-review.call_you")}: ${l.text}`).join("\n");
  }

  private async say(text: string) {
    if (this.ended) return;
    this.lines = [...this.lines, { who: "persona", text }];
    this.changed();
    await this.voice.say(text);
  }

  private heard(text: string) {
    this.lines = [...this.lines, { who: "owner", text }];
    this.changed();
  }

  private take(): number | null {
    const page = this.turned;
    this.turned = null;
    return page;
  }

  /** Walks the review: settles once done, stopped or ended. */
  async run(): Promise<void> {
    const pages = this.pages;
    if (!pages.length) return;
    await this.say(t("weekly-review.call_open", { title: this.review.title }));
    let i = this.take() ?? 0;
    while (!this.ended) {
      pages: while (i < pages.length) {
        if (this.ended) return;
        this.index = i;
        this.changed();
        await this.say(lineOf(pages[i]!, this.language));
        const turnedWhileSaying = this.take();
        if (turnedWhileSaying !== null) {
          i = turnedWhileSaying;
          continue;
        }
        while (!this.ended) {
          const heard = await this.voice.hear(PAUSE_MS);
          const turned = this.take();
          if (turned !== null) {
            i = turned;
            continue pages;
          }
          if (this.ended) return;
          if (!heard) {
            i += 1;
            continue pages;
          }
          this.heard(heard);
          const c = commandOf(heard);
          if (c.kind === "next") {
            i += 1;
            continue pages;
          }
          if (c.kind === "back") {
            i = Math.max(0, i - 1);
            continue pages;
          }
          if (c.kind === "again") continue pages;
          if (c.kind === "stop") {
            await this.say(t("weekly-review.call_stopped"));
            this.ended = true;
            this.changed();
            return;
          }
          await this.ask(c.text);
          const turnedWhileAsking = this.take();
          if (turnedWhileAsking !== null) {
            i = turnedWhileAsking;
            continue pages;
          }
        }
        return;
      }
      const turnedInFinish = await this.finish();
      if (turnedInFinish === null) return;
      i = turnedInFinish;
    }
  }

  /** The last page is done: one more chance to ask, then goodbye. Returns a slide index if the owner turned back. */
  private async finish(): Promise<number | null> {
    await this.say(t("weekly-review.call_last_questions"));
    const turnedAfterPrompt = this.take();
    if (turnedAfterPrompt !== null) return turnedAfterPrompt;
    for (let n = 0; n < 3 && !this.ended; n++) {
      const heard = await this.voice.hear(PAUSE_MS * 2);
      const turned = this.take();
      if (turned !== null) return turned;
      if (!heard || this.ended) break;
      this.heard(heard);
      const c = commandOf(heard);
      if (c.kind === "back") return Math.max(0, this.index - 1);
      if (c.kind === "again") return this.index;
      if (c.kind !== "question") break;
      await this.ask(c.text);
      const turnedAfterAsk = this.take();
      if (turnedAfterAsk !== null) return turnedAfterAsk;
      await this.say(t("weekly-review.call_anything_else"));
      const turnedAfterFollow = this.take();
      if (turnedAfterFollow !== null) return turnedAfterFollow;
    }
    if (this.ended) return null;
    await this.say(t("weekly-review.call_goodbye"));
    const turnedAfterGoodbye = this.take();
    if (turnedAfterGoodbye !== null) return turnedAfterGoodbye;
    this.ended = true;
    this.changed();
    return null;
  }

  /** Passes the question to the call's conversation and reads its answer out, or says where it will be. */
  private async ask(question: string) {
    await this.say(t("weekly-review.call_checking"));
    if (this.ended || this.turned !== null) return;
    const reply = await this.voice.ask(question);
    if (this.ended || this.turned !== null) return;
    if (reply?.trim()) await this.say(reply.trim().slice(0, ANSWER_MAX));
    else await this.say(t("weekly-review.call_answer_later"));
  }
}
