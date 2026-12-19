// The review meeting's walk on a call answered in the browser (docs/assistant/weekly-review.md "On the web"; the
// iPhone's WeeklyReviewCallWalk): what the owner says in a pause as a command or a question, each page's line, and the
// walk itself on a voice that says and hears what a test hands it.
import { describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { WeeklyReview } from "../../lib/weekly-review-wire";
import { ANSWER_MAX, CallWalk, commandOf, lineOf, type CallVoice } from "./call-walk";

const review = {
  id: "2026-W49", state: "ready", title: "Week 49 review", from: "", to: "", version: 1, updated_at: "",
  pages: [
    { kind: "summary", title: "The week in numbers", lead: "12 to-dos done", script: "Twelve to-dos got done." },
    { kind: "done", title: "Done", lead: "The export shipped", script: "" },
    { kind: "next", title: "Next week", script: "Next week: the beta." },
  ],
} as unknown as WeeklyReview;

/** A voice that hears `heard` in turn (null: silence) and answers questions with `answers`. */
function voice(heard: (string | null)[], answers: (string | null)[] = []) {
  const said: string[] = [];
  const v = {
    say: vi.fn(async (text: string) => void said.push(text)),
    hear: vi.fn(async () => (heard.length ? heard.shift()! : null)),
    ask: vi.fn(async () => (answers.length ? answers.shift()! : null)),
    cut: vi.fn(),
  } satisfies CallVoice;
  return { v, said };
}

const pageLines = () => [t("weekly-review.call_open", { title: "Week 49 review" }), "Twelve to-dos got done.", "Done. The export shipped.", "Next week: the beta."];

describe("what the owner says in a pause", () => {
  it("is a command when short, in the three languages, and a question otherwise", () => {
    expect(commandOf("next")).toEqual({ kind: "next" });
    expect(commandOf("Go back.")).toEqual({ kind: "back" });
    expect(commandOf("下一页")).toEqual({ kind: "next" });
    expect(commandOf("再讲一遍")).toEqual({ kind: "again" });
    expect(commandOf("先到这吧")).toEqual({ kind: "stop" });
    expect(commandOf("もう一度")).toEqual({ kind: "again" });
    expect(commandOf("what's first up next week?")).toEqual({ kind: "question", text: "what's first up next week?" });
    expect(commandOf("下周第一件事是什么呢")).toEqual({ kind: "question", text: "下周第一件事是什么呢" });
    expect(commandOf("knows")).toEqual({ kind: "question", text: "knows" }); // "no" and "now" are whole words only
  });

  it("reads a page's script, else its title and lead as sentences", () => {
    expect(lineOf(review.pages![0]!, "en")).toBe("Twelve to-dos got done.");
    expect(lineOf(review.pages![1]!, "en")).toBe("Done. The export shipped.");
    expect(lineOf({ kind: "done", title: "完成", lead: "导出上线了" } as never, "zh-Hans")).toBe("完成。导出上线了。");
  });
});

describe("the walk", () => {
  it("reads each page, turns on silence, asks once more at the end and says goodbye", async () => {
    const { v, said } = voice([]);
    const walk = new CallWalk(review, v, "en");
    await walk.run();
    expect(said).toEqual([...pageLines(), t("weekly-review.call_last_questions"), t("weekly-review.call_goodbye")]);
    expect(walk.ended).toBe(true);
    expect(walk.index).toBe(2);
  });

  it("goes back, again and on as told, and stops when told", async () => {
    const { v, said } = voice([null, "back", "again", "next", "stop"]);
    const walk = new CallWalk(review, v, "en");
    await walk.run();
    const [open, p1, p2] = pageLines();
    expect(said).toEqual([open, p1, p2, p1, p1, p2, t("weekly-review.call_stopped")]);
    expect(walk.ended).toBe(true);
  });

  it("asks the conversation a question and reads its answer, or says where it will be", async () => {
    const long = "x".repeat(ANSWER_MAX + 50);
    const { v, said } = voice(["who owns the release notes this week?", null, "and when is the beta?"], [long, null]);
    const walk = new CallWalk(review, v, "en");
    await walk.run();
    expect(v.ask).toHaveBeenCalledWith("who owns the release notes this week?");
    expect(said.slice(2, 4)).toEqual([t("weekly-review.call_checking"), "x".repeat(ANSWER_MAX)]);
    expect(said).toContain(t("weekly-review.call_answer_later"));
    expect(walk.transcript().split("\n")).toContain(`${t("weekly-review.call_you")}: who owns the release notes this week?`);
    expect(walk.transcript().split("\n")[0]).toBe(`Persona: ${pageLines()[0]}`);
  });

  it("goes where the owner turns, cutting what is being said", async () => {
    const { v, said } = voice([]);
    const walk = new CallWalk(review, v, "en");
    v.say.mockImplementation(async (text: string) => {
      said.push(text);
      if (text === "Twelve to-dos got done.") walk.turn(2);
    });
    await walk.run();
    expect(v.cut).toHaveBeenCalled();
    expect(said.slice(1, 3)).toEqual(["Twelve to-dos got done.", "Next week: the beta."]);
  });

  it("stops where it is once ended (hung up, or out of time)", async () => {
    const { v, said } = voice([]);
    const walk = new CallWalk(review, v, "en");
    v.say.mockImplementation(async (text: string) => {
      said.push(text);
      if (said.length === 2) walk.end();
    });
    await walk.run();
    expect(said).toHaveLength(2);
    expect(walk.ended).toBe(true);
  });

  it("navigates to the tapped slide when the owner turns during the closing Q&A prompt", async () => {
    const { v, said } = voice([]);
    const walk = new CallWalk(review, v, "en");
    let turnedDuringFinish = false;
    v.hear.mockImplementation(async () => {
      if (!turnedDuringFinish && said.at(-1) === t("weekly-review.call_last_questions")) {
        turnedDuringFinish = true;
        walk.turn(0);
        return null;
      }
      return null;
    });
    await walk.run();
    const lastQuestionsAt = said.indexOf(t("weekly-review.call_last_questions"));
    expect(lastQuestionsAt).toBeGreaterThan(-1);
    // Turning to slide 0 during closing Q&A must read slide 0 instead of saying goodbye immediately.
    expect(said[lastQuestionsAt + 1]).toBe("Twelve to-dos got done.");
    expect(said.at(-1)).toBe(t("weekly-review.call_goodbye"));
    expect(walk.ended).toBe(true);
  });

  it("skips a stale answer and turns immediately when the owner taps another slide during ask", async () => {
    const { v, said } = voice(["who owns the release notes this week?"], ["Stale answer for slide 0"]);
    const walk = new CallWalk(review, v, "en");
    const hearPages: number[] = [];
    v.hear.mockImplementation(async () => {
      hearPages.push(walk.index);
      if (hearPages.length === 1) return "who owns the release notes this week?";
      return null;
    });
    v.ask.mockImplementation(async () => {
      walk.turn(2);
      return "Stale answer for slide 0";
    });
    await walk.run();
    expect(said).not.toContain("Stale answer for slide 0");
    // Must not pause on slide 0 again after turning to slide 2 during ask.
    expect(hearPages.slice(0, 2)).toEqual([0, 2]);
    const checkingAt = said.indexOf(t("weekly-review.call_checking"));
    expect(said[checkingAt + 1]).toBe("Next week: the beta.");
  });

  it("honors back and again voice commands during closing Q&A instead of hanging up", async () => {
    // Pages 0, 1, 2 advance on silence; during closing Q&A say "back" (returns to page 1),
    // advance through 1 -> 2, then during closing Q&A say "again" (repeats page 2), then finish.
    const { v, said } = voice([null, null, null, "back", null, null, "again", null, null]);
    const walk = new CallWalk(review, v, "en");
    await walk.run();
    const lastQ = t("weekly-review.call_last_questions");
    const firstFinish = said.indexOf(lastQ);
    expect(firstFinish).toBeGreaterThan(-1);
    expect(said[firstFinish + 1]).toBe("Done. The export shipped.");
    const secondFinish = said.indexOf(lastQ, firstFinish + 1);
    expect(secondFinish).toBeGreaterThan(firstFinish);
    expect(said[secondFinish + 1]).toBe("Next week: the beta.");
    expect(said.at(-1)).toBe(t("weekly-review.call_goodbye"));
    expect(walk.ended).toBe(true);
  });
});
