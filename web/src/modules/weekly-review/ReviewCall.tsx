// The review meeting's call page (#19127; docs/assistant/weekly-review.md "On the web"): the presenter on the page
// Persona is on, turning with it, and under it the call's bar: its name and clock, the last line said, Mute and Hang Up.
// A tap on the arrows or dots turns the page, cutting what is being said; the walk goes on from there. The call ends
// when the walk does, on Hang Up, on leaving the page, at its time (Persona says so first), or when another of the
// owner's devices ends it (the live_calls message names it, #21320), and the hub hears how it went
// (`POST …/calls/{id}/state` `ended` with its seconds and transcript). Then the review shows as it is.
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { currentLanguage, t } from "../../i18n";
import { api } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { navigate } from "../../lib/router";
import { onHubEvent } from "../../lib/store";
import type { WeeklyReview } from "../../lib/weekly-review-wire";
import { cx, toast, useNow } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { reviewPath } from "./api";
import { forgetReviewCall, type ReviewCall as Call } from "./call";
import { browserVoice } from "./call-voice";
import { CallWalk } from "./call-walk";
import { Presenter } from "./Presenter";

/** mm:ss, then h:mm:ss. */
function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const two = (n: number) => String(n).padStart(2, "0");
  const rest = `${two(Math.floor((s % 3600) / 60))}:${two(s % 60)}`;
  return s >= 3600 ? `${Math.floor(s / 3600)}:${rest}` : rest;
}

export function ReviewCall({ review, call, manager, onToggleSidebar }: { review: WeeklyReview; call: Call; manager?: string; onToggleSidebar?: () => void }) {
  const muted = useRef(false);
  const [mutedShown, setMuted] = useState(false);
  const [session] = useState(() => {
    const voice = browserVoice({ machineId: call.machineId, conversationId: call.conversationId, language: currentLanguage(), muted: () => muted.current });
    return { voice, walk: new CallWalk(review, voice, currentLanguage()) };
  });
  const { walk, voice } = session;
  const snapshot = useSyncExternalStore(
    (l) => walk.subscribe(l),
    () => `${walk.index}:${walk.lines.length}:${walk.ended}`,
  );
  const now = useNow(1000);
  const seconds = (now - call.answeredAt) / 1000;
  const over = useRef(false);
  const timingOut = useRef(false);
  const backToReview = reviewPath(review.id, manager);

  // the call ends once: the hub hears its length and what was said, and the review shows as it is
  const endCall = useRef(() => {});
  endCall.current = () => {
    if (over.current) return;
    over.current = true;
    walk.end();
    voice.close();
    const length = Math.round((Date.now() - call.answeredAt) / 1000);
    void api(`/assistant/calls/${encodeURIComponent(call.id)}/state`, {
      headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
      method: "POST", json: { state: "ended", seconds: length, transcript: walk.transcript().slice(0, 20_000) },
    }).catch(() => {});
    forgetReviewCall(call.id);
  };

  const mounted = useRef(false);
  const started = useRef(false);
  useEffect(() => {
    mounted.current = true;
    if (!started.current) {
      started.current = true;
      void walk.run().then(() => {
        if (!mounted.current || over.current || timingOut.current) return;
        endCall.current();
        navigate(backToReview);
      });
    }
    return () => {
      mounted.current = false;
      // leaving the page hangs up; development's StrictMode mounts the page again at once, which keeps the call
      setTimeout(() => {
        if (!mounted.current) endCall.current();
      }, 0);
    };
  }, [walk, backToReview]);

  // the owner's ten minutes: Persona says the time is up, then hangs up
  const timeUp = seconds >= call.maxSeconds;
  useEffect(() => {
    if (!timeUp || over.current || timingOut.current || walk.ended) return;
    timingOut.current = true;
    walk.end();
    void voice.say(t("weekly-review.call_time_up")).then(() => {
      if (!mounted.current || over.current) return;
      endCall.current();
      navigate(backToReview);
    });
  }, [timeUp, walk, voice, backToReview]);

  // another of the owner's devices asked this call to end (the calls going on now, #21320): it hangs up at once
  useEffect(
    () =>
      onHubEvent("live_calls", (m) => {
        if (!Array.isArray(m.end) || !m.end.includes(call.id) || over.current) return;
        endCall.current();
        toast(t("weekly-review.call_ended_elsewhere"));
        navigate(backToReview);
      }),
    [call.id, backToReview],
  );

  const hangUp = () => {
    endCall.current();
    navigate(backToReview);
  };
  const said = [...walk.lines].reverse().find((l) => l.who === "persona")?.text ?? "";
  void snapshot;
  const bar = (
    <section aria-label={t("weekly-review.call_title")} className="shrink-0 px-5 pb-2 sm:px-12" data-testid="weekly-review-call">
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-2 rounded-2xl border border-line bg-surface px-4 py-3">
        <div className="flex min-w-0 items-center gap-2 text-meta">
          <span className="size-2 shrink-0 rounded-full bg-green" />
          <span className="min-w-0 flex-1 truncate font-semibold text-ink">{t("weekly-review.call_title")}</span>
          <span className="shrink-0 tabular-nums text-ink-3">{clock(seconds)}</span>
        </div>
        <p data-testid="weekly-review-call-said" className="line-clamp-2 min-h-10 text-meta leading-relaxed text-ink-2">{said}</p>
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            data-testid="weekly-review-call-mute"
            aria-pressed={mutedShown}
            onClick={() => {
              muted.current = !muted.current;
              setMuted(muted.current);
            }}
            className={cx("flex h-9 items-center gap-1.5 rounded-full px-3 text-meta font-medium", mutedShown ? "bg-orange-tint text-orange" : "bg-field text-ink-2 hover:bg-hover")}
          >
            <Icon name={mutedShown ? "micOff" : "mic"} size={15} stroke={2} />
            {mutedShown ? t("weekly-review.call_unmute") : t("weekly-review.call_mute")}
          </button>
          <button type="button" data-testid="weekly-review-call-hang-up" onClick={hangUp} className="flex h-9 items-center gap-1.5 rounded-full bg-red px-3 text-meta font-medium text-surface hover:opacity-90">
            <Icon name="hangUp" size={15} stroke={2} />
            {t("weekly-review.call_hang_up")}
          </button>
        </div>
      </div>
    </section>
  );
  return <Presenter review={review} manager={manager} onToggleSidebar={onToggleSidebar} page={walk.index} onTurn={(n) => walk.turn(n)} callBar={bar} />;
}
