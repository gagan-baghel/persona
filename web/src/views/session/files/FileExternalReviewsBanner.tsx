import { useEffect, useRef, useState } from "react";
import { t } from "../../../i18n";
import { navigate } from "../../../lib/router";
import {
  getReviewShare,
  markReviewShareSeen,
  type ReviewExternalComment,
  type ReviewSnapshotSummary,
} from "../../../sharing/review-client";
import { refreshReviewsUnread } from "../../../sharing/review-unread";
import { Button, Loading, Pill } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";

function formatCommentTime(iso: string): string {
  const d = new Date(iso);
  return Number.isFinite(d.getTime()) ? d.toLocaleString() : iso;
}

export function FileExternalReviewsBanner({
  review,
  onManage,
}: {
  review: ReviewSnapshotSummary;
  onManage: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const [comments, setComments] = useState<ReviewExternalComment[] | null>(null);
  const [sectionTitles, setSectionTitles] = useState<Record<string, string>>({});
  const reqRef = useRef(0);

  useEffect(() => {
    reqRef.current++;
    setExpanded(false);
    setLoading(false);
    setComments(null);
    setSectionTitles({});
    setError(false);
  }, [review.id]);

  const toggleExpand = () => {
    const next = !expanded;
    setExpanded(next);
    if (!next) {
      reqRef.current++;
      setLoading(false);
      return;
    }
    const reqId = ++reqRef.current;
    const targetId = review.id;
    setLoading(true);
    setError(false);
    void getReviewShare(targetId)
      .then((res) => {
        if (reqRef.current !== reqId) return;
        setComments(res.comments ?? []);
        setSectionTitles(res.section_titles ?? {});
        void markReviewShareSeen(targetId)
          .then(() => {
            if (reqRef.current === reqId) void refreshReviewsUnread();
          })
          .catch(() => {});
      })
      .catch(() => {
        if (reqRef.current === reqId) setError(true);
      })
      .finally(() => {
        if (reqRef.current === reqId) setLoading(false);
      });
  };

  const unread = Math.max(0, Number(review.unread_comment_count) || 0);
  const openCount = Math.max(0, Number(review.open_comment_count) || 0);

  return (
    <section
      data-file-external-reviews
      className="mx-3 mt-3 mb-1 flex flex-col gap-3 rounded-card border border-line-strong bg-inset px-4 py-3 text-meta text-ink"
    >
      <div className="flex flex-wrap items-center gap-2">
        <Icon name="chat" size={15} className="shrink-0 text-accent-ink" />
        <strong className="text-meta font-semibold text-ink">{t("review-sharing.file_banner_title")}</strong>
        <span className="text-label text-ink-2">
          {t("review-sharing.file_banner_summary", { count: review.comment_count })}
        </span>
        {openCount > 0 && (
          <Pill size="sm" tone="orange">{t("review-sharing.center_open_count", { count: openCount })}</Pill>
        )}
        {unread > 0 && (
          <span
            data-file-external-unread
            className="rounded-full bg-status-needs/15 px-2 py-0.5 text-submeta font-semibold text-status-needs tabular-nums"
          >
            {t("review-sharing.file_banner_unread", { count: unread })}
          </span>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          <Button size="sm" tone={unread > 0 ? "primary" : "secondary"} onClick={toggleExpand}>
            {t(expanded ? "review-sharing.file_banner_collapse" : "review-sharing.file_banner_expand")}
          </Button>
          <Button size="sm" tone="secondary" onClick={() => navigate({ name: "review-center", id: review.id })}>
            {t("review-sharing.center_open")}
          </Button>
          <Button size="sm" tone="quiet" onClick={onManage}>
            {t("review-sharing.file_banner_manage")}
          </Button>
        </div>
      </div>

      {expanded && (
        <div className="flex flex-col gap-2 border-t border-line pt-2.5">
          {loading && !comments && <Loading label={t("review-sharing.comments_heading", { count: review.comment_count })} />}
          {error && <p className="text-label text-red">{t("review-sharing.error")}</p>}
          {comments && (
            <>
              <p role="note" className="text-submeta text-ink-3">
                {t("review-sharing.untrusted_warning")}
              </p>
              {comments.length === 0 ? (
                <p className="text-label text-ink-2">{t("review-sharing.comments_empty")}</p>
              ) : (
                comments.map((c) => {
                  const secTitle = c.section_label?.trim() || sectionTitles[c.section_key];
                  return (
                    <div
                      key={c.id}
                      data-file-external-comment
                      className="flex flex-col gap-1.5 rounded-control border border-line bg-surface px-3 py-2.5"
                    >
                      <div className="flex flex-wrap items-center gap-2 text-label">
                        <strong className="text-ink">{c.author_name}</strong>
                        {c.author_role === "owner" && (
                          <Pill size="sm" tone="accent">{t("review-sharing.owner_badge")}</Pill>
                        )}
                        {c.resolution_status && c.resolution_status !== "open" && (
                          <Pill size="sm" tone={c.resolution_status === "resolved" ? "green" : undefined}>
                            {t(`review-sharing.status_${c.resolution_status}`)}
                          </Pill>
                        )}
                        {c.invite_label && (
                          <span className="rounded-full bg-field px-2 py-0.5 text-submeta font-medium text-ink-2">
                            {t("review-sharing.comment_via_invite", { label: c.invite_label })}
                          </span>
                        )}
                        <span className="text-ink-2" title={secTitle ? c.section_key : undefined}>
                          {secTitle ? t("review-sharing.section_label", { section: secTitle }) : c.section_key}
                        </span>
                        <span className="ml-auto text-submeta text-ink-3">{formatCommentTime(c.created_at)}</span>
                      </div>
                      {c.quote_text && (
                        <blockquote className="border-l-2 border-accent-ink/60 pl-2.5 text-label text-ink-2 whitespace-pre-wrap">
                          {c.quote_text}
                        </blockquote>
                      )}
                      <div className="text-meta leading-relaxed text-ink whitespace-pre-wrap">{c.body}</div>
                    </div>
                  );
                })
              )}
            </>
          )}
        </div>
      )}
    </section>
  );
}
