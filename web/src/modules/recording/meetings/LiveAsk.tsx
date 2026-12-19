// Just me on the live meeting (docs/web/web.md "Meetings", Just me): a box to ask Persona privately (only the owner
// sees it, a lock says so), the last few questions with their answers read back from the main chat as they are written,
// a retry where one didn't go out, and a way to the main chat where the exchange stays.
import { useEffect, useState, useSyncExternalStore } from "react";
import { t } from "../../../i18n";
import { api, sessionPath } from "../../../lib/api";
import { navigate, routePath } from "../../../lib/router";
import { listenSession, useStore } from "../../../lib/store";
import type { ItemsPage } from "../../../lib/types";
import { Spinner } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { MEETING_CONVERSATION_FEATURE } from "../meeting-thread";
import { askJustMe, justMeAnswer, justMeAsks, justMeRecording, retryJustMe, subscribeJustMe, type JustMeAsk } from "./just-me";
import type { Recording } from "./recorder";

/** How many of the meeting's questions the card shows (the main chat keeps them all). */
const SHOWN = 3;
/** The main chat's newest turns read for an answer. */
const TURNS = "turns=20&fold_work=1&lazy_images=1";

/** Just me goes with the meeting conversation (`meeting_conversation`, phase 1): a hub without it has no `…/just-me`. */
export function useJustMeOn(): boolean {
  return useStore((s) => s.features.includes(MEETING_CONVERSATION_FEATURE));
}

export function LiveAsk({ rec }: { rec: Recording }) {
  const asks = useSyncExternalStore(subscribeJustMe, justMeAsks, justMeAsks);
  const [text, setText] = useState("");
  const mine = justMeRecording() === rec.id ? asks.slice(-SHOWN) : [];
  return (
    <div className="flex flex-col gap-2">
      {mine.map((a) => (
        <AskRow key={a.id} ask={a} />
      ))}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const q = text;
          setText("");
          void askJustMe(rec.id, q);
        }}
        className="flex items-center gap-2 rounded-control bg-field pl-3 pr-1"
      >
        <Icon name="lock" size={13} className="shrink-0 text-ink-3" />
        <input
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder={t("recording.meet_ask_placeholder")}
          aria-label={t("recording.meet_ask_placeholder")}
          data-testid="meeting-ask-input"
          maxLength={1000}
          disabled={rec.phase === "starting"}
          className="h-9 min-w-0 flex-1 bg-transparent text-meta text-ink outline-none placeholder:text-ink-3"
        />
        <button type="submit" disabled={!text.trim()} aria-label={t("recording.meet_ask_send")} title={t("recording.meet_ask_send")} className="flex size-7 shrink-0 items-center justify-center rounded-full text-ink-2 enabled:hover:bg-hover disabled:opacity-40">
          <Icon name="send" size={14} stroke={2.1} />
        </button>
      </form>
    </div>
  );
}

/** The answer to a question that went out, read from the main chat whenever its transcript grows, and every few
 *  seconds until the first words come (a chat on another manager may tell this page nothing). */
function useAnswer(ask: JustMeAsk): { text: string | null } | null {
  const [answer, setAnswer] = useState<{ text: string | null } | null>(null);
  const [tick, setTick] = useState(0);
  const mid = ask.conversation?.machine_id ?? "";
  const sid = ask.conversation?.session_id ?? "";
  const cmid = ask.clientMsgId ?? "";
  useEffect(() => {
    if (!mid || !sid) return;
    return listenSession(mid, sid, { rev: () => setTick((n) => n + 1) });
  }, [mid, sid]);
  const waiting = !answer?.text;
  useEffect(() => {
    if (!mid || !sid || !waiting) return;
    let n = 0;
    const id = setInterval(() => (++n > 40 ? clearInterval(id) : setTick((x) => x + 1)), 3000);
    return () => clearInterval(id);
  }, [mid, sid, waiting]);
  useEffect(() => {
    if (!mid || !sid || !cmid) return;
    let alive = true;
    api<ItemsPage>(`${sessionPath(mid, sid)}/items?${TURNS}`, { dedupe: false }).then(
      (p) => alive && setAnswer((was) => keptAnswer(was, justMeAnswer(p.items ?? [], cmid))),
      () => {},
    );
    return () => {
      alive = false;
    };
  }, [mid, sid, cmid, tick]);
  return answer;
}

/** A read's answer over the one shown: a read whose newest turns no longer hold the question (a busy main chat
 *  moved past it) keeps what was shown, as does one with fewer words than that. */
export function keptAnswer(was: { text: string | null } | null, read: { text: string | null } | null): { text: string | null } | null {
  if (!read) return was;
  if (was?.text && (!read.text || read.text.length < was.text.length)) return was;
  return read;
}

function AskRow({ ask }: { ask: JustMeAsk }) {
  const answer = useAnswer(ask);
  const conv = ask.conversation;
  return (
    <div data-testid="meeting-ask" data-state={ask.state === "sent" && answer?.text ? "answered" : ask.state} className="flex flex-col gap-1 rounded-control bg-inset px-3 py-2 text-meta">
      <p className="flex items-start gap-1.5 text-ink-2">
        <Icon name="lock" size={12} className="mt-1 shrink-0 text-ink-3" />
        <span className="min-w-0">{ask.text}</span>
      </p>
      {ask.state === "failed" ? (
        <button type="button" onClick={() => void retryJustMe(ask.id)} className="self-start text-label text-orange hover:underline">
          {t("recording.meet_ask_failed")}
        </button>
      ) : answer?.text ? (
        <p className="whitespace-pre-wrap text-ink">{answer.text}</p>
      ) : (
        <p className="flex items-center gap-2 text-label text-ink-3">
          <Spinner size={12} />
          {t("recording.meet_ask_thinking")}
        </p>
      )}
      {answer?.text && conv && (
        <button type="button" onClick={() => navigate(routePath({ name: "persona", sid: conv.session_id, mid: conv.machine_id }))} className="self-start text-label text-accent-ink hover:underline">
          {t("recording.meet_ask_open_chat")}
        </button>
      )}
    </div>
  );
}
