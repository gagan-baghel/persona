// @vitest-environment jsdom
// A message's send time (#5285): a hover shows it for your own bubbles (the side bar) and for a turn's last reply
// (ReplyBar), and the chat's last message keeps it on screen.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { clock } from "../../lib/format";
import { beginMessageSend, observeMessageItems, resetMessageFeedback } from "../../lib/message-send";
import { chatLines, segments } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { LatestMessageTime } from "./latest-message-time";
import { ChatLineView } from "./Lines";
import { MessageActions } from "../shell/chat/MessageActions";
import { ReplyBar } from "../shell/chat/ReplyBar";
import { SegmentView } from "./SegmentView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ts = "2026-11-12T09:59:01Z";
const earlier = "2026-11-12T09:58:01Z";

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  vi.useFakeTimers({ now: new Date("2026-11-12T10:00:00Z") });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetMessageFeedback();
  vi.useRealTimers();
});

const own = (latest?: string) =>
  renderToStaticMarkup(
    <LatestMessageTime.Provider value={latest}>
      <MessageActions text="my message" isUser ts={ts} side messageId="u1">
        <p>my message</p>
      </MessageActions>
    </LatestMessageTime.Provider>,
  );

const count = (html: string, s: string) => html.split(s).length - 1;

async function replyBar(pinned?: boolean) {
  await act(async () => root.render(<ReplyBar text="All done." ts={ts} more={[]} pinned={pinned} />));
  const bar = host.querySelector<HTMLElement>("[data-reply-bar]")!;
  return { bar, time: bar.querySelector("time")! };
}

describe("message send time", () => {
  it("your own message shows its time in the side hover bar", () => {
    const html = own(earlier);
    expect(count(html, `>${clock(ts)}<`)).toBe(1);
    expect(html).not.toContain("data-latest-time");
  });

  it("your own last message keeps its time under the bubble, not in the bar", () => {
    expect(count(own(ts), `>${clock(ts)}<`)).toBe(0);
    const item: Item = { id: "u1#0", seq: 1, role: "user", kind: "text", text: "check CI", client_msg_id: "c1", ts };
    const seg = segments([item])[0];
    const view = (latest?: string) =>
      renderToStaticMarkup(
        <LatestMessageTime.Provider value={latest}>
          <SegmentView seg={seg} live={false} mid="m" sid="s" expandFold={async () => {}} />
        </LatestMessageTime.Provider>,
      );
    expect(view(ts)).toContain("data-latest-time");
    expect(view(earlier)).not.toContain("data-latest-time");
    expect(view(undefined)).not.toContain("data-latest-time");
  });

  it("a last reply that is not the chat's last shows its time only with the bar", async () => {
    const { bar, time } = await replyBar();
    expect(time.textContent).toBeTruthy();
    expect(bar.classList.contains("opacity-0")).toBe(true);
  });

  it("the chat's last reply keeps its time on screen with its actions", async () => {
    const { bar, time } = await replyBar(true);
    expect(time.closest(".opacity-0")).toBeNull();
    expect(bar.querySelector("button")?.closest(".opacity-0")).toBeNull();
  });

  it("the pinned time updates on its own clock across hover changes", async () => {
    const { bar, time } = await replyBar(true);
    const before = time.textContent;
    act(() => void vi.advanceTimersByTime(5_000)); // crosses the minute mark before the next timer tick
    act(() => void bar.parentElement!.dispatchEvent(new MouseEvent("mouseenter")));
    expect(time.textContent).toBe(before);
    act(() => void bar.parentElement!.dispatchEvent(new MouseEvent("mouseleave")));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(25_000);
    });
    expect(time.textContent).not.toBe(before);
  });
});

describe("messages sent during a running turn", () => {
  const turn: Item[] = [
    { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Open the plan.", ts: earlier },
    { id: "a2#0", seq: 2, role: "assistant", kind: "text", text: "The plan is open.", ts: earlier },
    { id: "u3#0", seq: 3, role: "user", kind: "text", text: "Compare the routes.", ts },
    { id: "a4#0", seq: 4, role: "assistant", kind: "text", text: "I am checking the timetable.", ts: "2026-11-12T09:59:40Z", model: "claude-sonnet-5-5" },
    { id: "u5#0", seq: 5, role: "user", kind: "text", text: "Include the train.", ts: "2026-11-12T09:59:45Z", queued: true, client_msg_id: "train" },
    { id: "u6#0", seq: 6, role: "user", kind: "text", text: "Include the bus too.", ts: "2026-11-12T09:59:49Z", queued: true, client_msg_id: "bus" },
  ];
  const transcript = (items: Item[], live: boolean) => (
    <LatestMessageTime.Provider value={items.at(-1)?.ts}>
      {chatLines(items, { live }).map((line) => (
        <ChatLineView key={line.id} line={line} mid="m" sid="s" assistant expandFold={async () => {}} />
      ))}
    </LatestMessageTime.Provider>
  );
  const section = (id: string) => host.querySelector(`[data-comment-turn="${id}#0"]`)!;

  it("reserves completion actions, time and model details for finished replies", async () => {
    const draw = async (items: Item[], live: boolean) => {
      await act(async () => root.render(transcript(items, live)));
      await act(async () => {
        await vi.dynamicImportSettled();
        await vi.advanceTimersByTimeAsync(0);
      });
    };
    await draw(turn, true);
    expect(section("u1").querySelector("[data-reply-bar] time")).not.toBeNull();
    const progress = section("u3");
    expect(progress.querySelector("[data-answer]")?.textContent).toContain("I am checking the timetable.");
    expect({
      actions: Boolean(progress.querySelector("[data-reply-bar]")),
      time: progress.querySelector("[data-reply-bar] time")?.textContent,
      model: Boolean(progress.querySelector("[data-reply-model]")),
    }).toEqual({ actions: false, time: undefined, model: false });

    await draw([...turn, { id: "a7#0", seq: 7, role: "assistant", kind: "text", text: "The train is faster.", ts: "2026-11-12T09:59:55Z" }], false);
    expect(section("u6").querySelector("[data-reply-bar] time")).not.toBeNull();
  });

  it("gives both delivered interjections the waiting label after receipts clear", async () => {
    const train = beginMessageSend("m", "s", "train");
    const bus = beginMessageSend("m", "s", "bus");
    observeMessageItems("m", "s", turn);
    train.finish("queued");
    bus.finish("queued");
    const label = t("chat-segmentview.queued");
    await act(async () => root.render(transcript(turn, true)));
    expect(section("u3").querySelector("[data-user-bubble]")?.textContent).not.toContain(label);
    for (const id of ["u5", "u6"]) {
      expect(section(id).querySelector("[data-user-bubble]")?.textContent).toContain(label);
      expect(section(id).querySelector("[data-latest-time]")).toBeNull();
    }

    await act(async () => root.render(transcript(turn, false)));
    expect(host.textContent).not.toContain(label);
    expect(section("u6").querySelector("[data-latest-time]")?.textContent).toBe(clock(turn.at(-1)?.ts));
  });
});
