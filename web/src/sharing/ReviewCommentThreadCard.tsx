import { useEffect, useState } from "react";
import { formatDate, t } from "../i18n";
import { Button, cx, Pill, type PillTone } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { Field, inputClass, Segmented, textareaClass } from "../views/assistant/parts";
import "./review-share.css";
import {
  createOwnerReviewComment,
  updateReviewCommentResolution,
  type ReviewCommentEvent,
  type ReviewExternalComment,
  type ReviewResolutionStatus,
  type ReviewSnapshotSummary,
} from "./review-client";

const lbl = (key: string, vars?: Record<string, string | number>) => t(`review-sharing.${key}`, vars);

function fmtTime(iso?: string | null): string {
  if (!iso) return "";
  return formatDate(iso, { dateStyle: "medium", timeStyle: "short" }) || iso;
}

const STATUS_TONE: Record<ReviewResolutionStatus, PillTone | undefined> = {
  open: "orange",
  in_progress: "accent",
  resolved: "green",
  wontfix: undefined,
};

export function effectiveCommentSectionLabel(
  c: Pick<ReviewExternalComment, "section_key" | "section_label">,
  sectionTitles?: Record<string, string>,
): string {
  return c.section_label?.trim() || sectionTitles?.[c.section_key]?.trim() || c.section_key;
}

export function ReviewCommentThreadCard({
  reviewId,
  comment,
  replies,
  events,
  sectionTitles,
  siblingSnapshots = [],
  highlighted = false,
  onCommentAdded,
  onResolutionUpdated,
  onSelectSection,
  onHandoffComment,
}: {
  reviewId: string;
  comment: ReviewExternalComment;
  replies: ReviewExternalComment[];
  events: ReviewCommentEvent[];
  sectionTitles?: Record<string, string>;
  siblingSnapshots?: ReviewSnapshotSummary[];
  highlighted?: boolean;
  onCommentAdded?: (c: ReviewExternalComment) => void;
  onResolutionUpdated?: (c: ReviewExternalComment, ev: ReviewCommentEvent) => void;
  onSelectSection?: (sectionKey: string, comment: ReviewExternalComment) => void;
  onHandoffComment?: (c: ReviewExternalComment, sectionLabel: string) => void;
}) {
  const status: ReviewResolutionStatus = comment.resolution_status ?? "open";
  const secLabel = effectiveCommentSectionLabel(comment, sectionTitles);

  const [replyOpen, setReplyOpen] = useState(false);
  const [replyBody, setReplyBody] = useState("");
  const [replyVisibility, setReplyVisibility] = useState<"public" | "internal">("public");
  const [replyBusy, setReplyBusy] = useState(false);

  const [fixOpen, setFixOpen] = useState(false);
  const [draftStatus, setDraftStatus] = useState<ReviewResolutionStatus>(status);
  const [draftNote, setDraftNote] = useState(comment.resolution_note ?? "");
  const [draftSnapshotID, setDraftSnapshotID] = useState(comment.resolved_in_snapshot_id ?? "");
  const [fixBusy, setFixBusy] = useState(false);
  const [eventsOpen, setEventsOpen] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");

  useEffect(() => {
    setDraftStatus(comment.resolution_status ?? "open");
    setDraftNote(comment.resolution_note ?? "");
    setDraftSnapshotID(comment.resolved_in_snapshot_id ?? "");
  }, [comment.id, comment.resolution_status, comment.resolution_note, comment.resolved_in_snapshot_id]);

  const handleReplySubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = replyBody.trim();
    if (!trimmed || replyBusy) return;
    setReplyBusy(true);
    setErrorMsg("");
    try {
      const res = await createOwnerReviewComment(reviewId, {
        parent_id: comment.id,
        section_key: comment.section_key,
        body: trimmed,
        author_name: lbl("author_default"),
        visibility: replyVisibility,
      });
      setReplyBody("");
      setReplyOpen(false);
      onCommentAdded?.(res.comment);
    } catch {
      setErrorMsg(lbl("error"));
    } finally {
      setReplyBusy(false);
    }
  };

  const handleSaveResolution = async (e: React.FormEvent) => {
    e.preventDefault();
    if (fixBusy) return;
    setFixBusy(true);
    setErrorMsg("");
    try {
      const res = await updateReviewCommentResolution(reviewId, comment.id, {
        resolution_status: draftStatus,
        resolution_note: draftNote.trim(),
        resolved_in_snapshot_id: draftSnapshotID,
        actor_name: lbl("author_default"),
      });
      setFixOpen(false);
      onResolutionUpdated?.(res.comment, res.event);
    } catch {
      setErrorMsg(lbl("error"));
    } finally {
      setFixBusy(false);
    }
  };

  const otherSnapshots = siblingSnapshots.filter((s) => s.id !== reviewId);

  return (
    <article
      data-review-thread-id={comment.id}
      data-highlighted={highlighted || undefined}
      className={cx("review-thread flex flex-col gap-1.5 px-3 py-3 text-meta", highlighted && "review-thread-highlighted")}
    >
      {/* who, when and where the thread stands: one line, the state at its end (as the public page draws it) */}
      <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-label">
        <strong className="text-ink">{comment.author_name}</strong>
        {comment.author_role === "owner" && <Pill size="sm" tone="accent">{lbl("owner_badge")}</Pill>}
        {comment.invite_label && comment.invite_label !== comment.author_name && (
          <Pill size="sm" tone="outline" data-review-invite-badge="">{lbl("comment_via_invite", { label: comment.invite_label })}</Pill>
        )}
        <span className="text-submeta text-ink-3 tabular-nums">{fmtTime(comment.created_at)}</span>
        <Pill size="sm" tone={STATUS_TONE[status]} className="ml-auto">{lbl(`status_${status}`)}</Pill>
      </div>

      {/* the quoted words as one line (all of them once the thread is the one in focus); a click shows them in the text */}
      {comment.quote_text ? (
        <button
          type="button"
          className={cx("review-center-quote", highlighted && "review-center-quote-open")}
          title={secLabel}
          onClick={() => onSelectSection?.(comment.section_key, comment)}
          data-review-comment-quote
        >
          {comment.quote_text}
        </button>
      ) : null}
      {onSelectSection ? (
        <button
          type="button"
          className="w-fit max-w-full truncate text-left text-submeta text-ink-3 hover:text-accent-ink"
          title={comment.section_key}
          onClick={() => onSelectSection(comment.section_key, comment)}
        >
          {lbl("section_label", { section: secLabel })}
        </button>
      ) : (
        <span className="truncate text-submeta text-ink-3" title={comment.section_key}>{lbl("section_label", { section: secLabel })}</span>
      )}

      <div className="whitespace-pre-wrap [overflow-wrap:anywhere] text-meta leading-relaxed text-ink">{comment.body}</div>

      {(comment.resolution_note || comment.resolved_in_snapshot_id) && (
        <div className="review-center-note">
          <Icon name="check" size={13} />
          <div className="min-w-0">
          {comment.resolution_note && <p className="whitespace-pre-wrap">{comment.resolution_note}</p>}
          {comment.resolved_in_snapshot_id && (
            <div className="text-submeta text-ink-3">
              {lbl("fix_snapshot_label")}:{" "}
              {otherSnapshots.find((s) => s.id === comment.resolved_in_snapshot_id)?.title ?? comment.resolved_in_snapshot_id}
            </div>
          )}
          </div>
        </div>
      )}

      {replies.length > 0 && (
        <div className="flex flex-col gap-2.5 border-l-2 border-line pl-3">
          {replies.map((rep) => (
            <div key={rep.id} className="flex flex-col gap-0.5 text-tree-row">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-submeta">
                <strong className="text-ink">{rep.author_name}</strong>
                {rep.author_role === "owner" && <Pill size="sm" tone="accent">{lbl("owner_badge")}</Pill>}
                {rep.visibility === "internal" && <Pill size="sm">{lbl("visibility_internal_badge")}</Pill>}
                {rep.invite_label && <Pill size="sm" tone="outline">{lbl("comment_via_invite", { label: rep.invite_label })}</Pill>}
                <span className="ml-auto text-submeta text-ink-3 tabular-nums">{fmtTime(rep.created_at)}</span>
              </div>
              <div className="whitespace-pre-wrap [overflow-wrap:anywhere] text-ink">{rep.body}</div>
            </div>
          ))}
        </div>
      )}

      {errorMsg && <p role="alert" className="text-label text-red">{errorMsg}</p>}

      <div className="-ml-1.5 flex flex-wrap items-center gap-0.5">
        <Button size="sm" tone="quiet" icon="cornerUpLeft" expanded={replyOpen} onClick={() => { setReplyOpen((v) => !v); setFixOpen(false); }}>
          {lbl("reply_action")}
        </Button>
        <Button size="sm" tone="quiet" icon="check" expanded={fixOpen} onClick={() => { setFixOpen((v) => !v); setReplyOpen(false); }}>
          {lbl("status_label")}
        </Button>
        {onHandoffComment && (
          <Button size="sm" tone="quiet" icon="spark" onClick={() => onHandoffComment(comment, secLabel)}>
            {lbl("handoff_to_ai")}
          </Button>
        )}
        {events.length > 0 && (
          <Button size="sm" tone="quiet" icon="history" expanded={eventsOpen} onClick={() => setEventsOpen((v) => !v)} className="ml-auto">
            {lbl("events_toggle", { count: events.length })}
          </Button>
        )}
      </div>

      {replyOpen && (
        <form onSubmit={(e) => void handleReplySubmit(e)} className="flex flex-col gap-2 rounded-control bg-inset p-2.5">
          <Segmented
            value={replyVisibility}
            onChange={setReplyVisibility}
            label={lbl("reply_action")}
            compact
            wrap
            options={[
              { v: "public", label: lbl("visibility_public_short") },
              { v: "internal", label: lbl("visibility_internal_short") },
            ]}
          />
          <p className="text-submeta text-ink-3">{lbl(replyVisibility === "public" ? "visibility_public_label" : "visibility_internal_label")}</p>
          <textarea
            className={cx(textareaClass, "min-h-16")}
            placeholder={lbl("reply_placeholder")}
            value={replyBody}
            maxLength={4000}
            disabled={replyBusy}
            onChange={(e) => setReplyBody(e.target.value)}
          />
          <div className="flex items-center justify-end gap-1.5">
            <Button type="button" size="sm" tone="quiet" onClick={() => setReplyOpen(false)} disabled={replyBusy}>
              {lbl("cancel")}
            </Button>
            <Button type="submit" size="sm" tone="primary" busy={replyBusy} disabled={!replyBody.trim()}>
              {lbl("reply_submit")}
            </Button>
          </div>
        </form>
      )}

      {fixOpen && (
        <form onSubmit={(e) => void handleSaveResolution(e)} className="flex flex-col gap-2 rounded-control bg-inset p-2.5">
          <Segmented
            value={draftStatus}
            onChange={setDraftStatus}
            label={lbl("status_label")}
            compact
            wrap
            options={(["open", "in_progress", "resolved", "wontfix"] as const).map((st) => ({ v: st, label: lbl(`status_${st}`) }))}
          />
          <textarea
            className={cx(textareaClass, "min-h-14")}
            placeholder={lbl("fix_note_placeholder")}
            value={draftNote}
            maxLength={4000}
            disabled={fixBusy}
            onChange={(e) => setDraftNote(e.target.value)}
          />
          {otherSnapshots.length > 0 && (
            <Field label={lbl("fix_snapshot_label")}>
              <select className={inputClass} value={draftSnapshotID} disabled={fixBusy} onChange={(e) => setDraftSnapshotID(e.target.value)}>
                <option value="">{lbl("fix_snapshot_none")}</option>
                {otherSnapshots.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.title} ({fmtTime(s.created_at)})
                  </option>
                ))}
              </select>
            </Field>
          )}
          <div className="flex items-center justify-end gap-1.5">
            <Button type="button" size="sm" tone="quiet" onClick={() => setFixOpen(false)} disabled={fixBusy}>
              {lbl("cancel")}
            </Button>
            <Button type="submit" size="sm" tone="primary" busy={fixBusy}>
              {fixBusy ? lbl("saving_resolution") : lbl("save_resolution")}
            </Button>
          </div>
        </form>
      )}

      {eventsOpen && events.length > 0 && (
        <ul className="flex flex-col divide-y divide-line rounded-control bg-inset px-2.5 text-submeta text-ink-2">
          {events.map((ev) => (
            <li key={ev.id} className="flex flex-wrap items-baseline gap-1.5 py-1.5">
              <strong className="text-ink">{ev.actor_name}</strong>
              <span>{lbl(`event_kind_${ev.event_kind}`)}</span>
              {ev.from_status && ev.to_status && ev.from_status !== ev.to_status && (
                <span className="text-ink">
                  {lbl(`status_${ev.from_status}`)} → {lbl(`status_${ev.to_status}`)}
                </span>
              )}
              {ev.note && <span className="text-ink-2">· {ev.note}</span>}
              <span className="ml-auto text-ink-3 tabular-nums">{fmtTime(ev.created_at)}</span>
            </li>
          ))}
        </ul>
      )}
    </article>
  );
}
