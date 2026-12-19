// The review meeting under the presenter's pages (docs/assistant/weekly-review.md "Meeting", #19126): the times the hub
// offers as buttons, "Just the document" and "Skip this week"; once booked, the time and Change. A pick is one tap: the
// hub books (or moves) the meeting's to-do and answers the review, which replaces the one shown. Once booked, what came
// of the booked time's call (#19127): Persona calling, on the call, missed, held; and Call Me Now while no call rings or
// is on and the meeting was not held (`choice: "call"`, the iPhone's WeeklyReviewMeeting). While one rings or is on, the review is read again every
// few seconds so the bar follows the call.
import { useEffect, useRef, useState } from "react";
import { formatLocale, t } from "../../i18n";
import { credentialOwner, errorText } from "../../lib/api";
import { Button } from "../../ui/atoms";
import { parseWeeklyReviewMeetingState, type WeeklyReview, type WeeklyReviewMeeting, type WeeklyReviewMeetingPick } from "../../lib/weekly-review-wire";
import { pickMeeting } from "./api";

/** A meeting time as the owner reads it: the weekday, the date and the time, in the interface language. */
export function meetingTime(at: string): string {
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return at;
  return new Intl.DateTimeFormat(formatLocale(), { weekday: "short", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }).format(d);
}

/** How often the review is read again while its call rings or is on. */
const CALL_POLL_MS = 5000;

/** Persona rings, or the owner is on the call: no second call. */
function onCall(m: WeeklyReviewMeeting | undefined): boolean {
  return m?.call === "ringing" || m?.call === "answered";
}

/** Call Me Now while no call rings or is on, and not once the meeting was held (its to-do is done: the hub refuses). */
function canCallNow(m: WeeklyReviewMeeting | undefined): boolean {
  return !onCall(m) && m?.call !== "ended";
}

/** A booked meeting's line, with what came of its call. */
function bookedLead(m: WeeklyReviewMeeting, at: string): string {
  const time = meetingTime(at);
  switch (m.call) {
    case "ringing":
      return t("weekly-review.meeting_call_ringing");
    case "answered":
      return t("weekly-review.meeting_call_answered");
    case "missed":
      return t("weekly-review.meeting_call_missed", { time });
    case "ended":
      return t("weekly-review.meeting_call_ended", { time });
    default:
      return t("weekly-review.meeting_booked", { time });
  }
}

export function MeetingBar({ review, manager, onReview, onStale }: {
  review: WeeklyReview; manager?: string; onReview: (r: WeeklyReview) => void; onStale: () => void;
}) {
  const [busyState, setBusyState] = useState<{ id: string; key: string } | null>(null);
  const [failedState, setFailedState] = useState<{ id: string; message: string } | null>(null);
  const [changingId, setChangingId] = useState<string | null>(null);
  const epochRef = useRef(0);
  const sendingRef = useRef(false);
  useEffect(() => {
    const epoch = ++epochRef.current;
    sendingRef.current = false;
    return () => {
      if (epochRef.current === epoch) epochRef.current++;
      sendingRef.current = false;
    };
  }, [review.id]);
  const calling = onCall(review.meeting);
  useEffect(() => {
    if (!calling) return;
    const id = setInterval(onStale, CALL_POLL_MS);
    return () => clearInterval(id);
  }, [calling, onStale]);
  const busy = busyState?.id === review.id ? busyState.key : null;
  const failed = failedState?.id === review.id ? failedState.message : null;
  const changing = changingId === review.id;
  const m = review.meeting;
  if (!m) return null;
  const state = parseWeeklyReviewMeetingState(m.state);
  if (typeof state !== "string") return null; // a newer state: nothing this app can offer
  const slots = m.slots ?? [];
  const send = (key: string, pick: WeeklyReviewMeetingPick) => {
    if (sendingRef.current) return;
    const reviewId = review.id;
    const epoch = epochRef.current;
    const owner = credentialOwner();
    const current = () => epochRef.current === epoch && credentialOwner() === owner;
    sendingRef.current = true;
    setBusyState({ id: reviewId, key });
    setFailedState(null);
    pickMeeting(reviewId, pick, manager).then((r) => {
      if (!current()) return;
      onReview(r);
      setChangingId(null);
    }, (e: unknown) => {
      if (!current()) return;
      setFailedState({ id: reviewId, message: errorText(e) });
      onStale(); // a time taken meanwhile: read the times free now
    }).finally(() => {
      if (epochRef.current === epoch) {
        sendingRef.current = false;
        setBusyState((cur) => (cur?.id === reviewId ? null : cur));
      }
    });
  };
  const picking = state !== "booked" || changing;
  const lead = state === "booked" && m.at ? bookedLead(m, m.at)
    : state === "document" ? t("weekly-review.meeting_document_lead")
    : state === "skipped" ? t("weekly-review.meeting_skipped_lead")
    : slots.length > 0 ? t("weekly-review.meeting_offer") : t("weekly-review.meeting_none");
  return (
    <section aria-label={t("weekly-review.meeting")} className="shrink-0 px-5 pb-2 sm:px-12" data-testid="weekly-review-meeting">
      <div className="mx-auto flex w-full max-w-3xl flex-wrap items-center gap-2 rounded-2xl border border-line bg-surface px-4 py-3">
        <p className="mr-1 text-meta text-ink-2">{changing ? t("weekly-review.meeting_offer") : lead}</p>
        {picking && slots.map((at) => (
          <Button key={at} size="sm" busy={busy === at} disabled={busy !== null} onClick={() => send(at, { choice: "slot", at })}>
            {meetingTime(at)}
          </Button>
        ))}
        {state === "booked" && !changing && canCallNow(m) && (
          <Button size="sm" testId="weekly-review-call-now" busy={busy === "call"} disabled={busy !== null} onClick={() => send("call", { choice: "call" })}>
            {t("weekly-review.meeting_call_now")}
          </Button>
        )}
        {state === "booked" && !changing && slots.length > 0 && (
          <Button size="sm" tone="quiet" onClick={() => setChangingId(review.id)}>{t("weekly-review.meeting_change")}</Button>
        )}
        {(state === "offered" || state === "booked") && picking && (
          <>
            <Button size="sm" tone="quiet" busy={busy === "document"} disabled={busy !== null} onClick={() => send("document", { choice: "document" })}>
              {t("weekly-review.meeting_document")}
            </Button>
            <Button size="sm" tone="quiet" busy={busy === "skip"} disabled={busy !== null} onClick={() => send("skip", { choice: "skip" })}>
              {t("weekly-review.meeting_skip")}
            </Button>
          </>
        )}
        {changing && <Button size="sm" tone="quiet" onClick={() => setChangingId(null)}>{t("weekly-review.meeting_keep")}</Button>}
        {failed && <p role="alert" className="w-full text-meta text-danger">{failed}</p>}
      </div>
    </section>
  );
}
