import { useCallback, useEffect, useId, useMemo, useState } from "react";
import { t } from "../i18n";
import { navigate } from "../lib/router";
import { Button, Dialog, Pill, Spinner, Switch, writeClipboard, type PillTone } from "../ui/atoms";
import { askConfirm } from "../ui/confirm";
import { DisclosureSection } from "../ui/DisclosureSection";
import { Empty } from "../ui/Empty";
import { Icon } from "../ui/icons";
import { ListLoading } from "../ui/ListError";
import { MarkdownOnDemand } from "../ui/MarkdownOnDemand";
import { ShareSize } from "../ui/share-tokens";
import "../ui/share-tokens.css";
import { TabPanel, Tabs } from "../ui/Tabs";
import { Field, inputClass } from "../views/assistant/parts";
import { defaultReviewTitle, resolveLocalReviewAssets, type ResolvedReviewAsset } from "./review-assets";
import {
  createReviewInvite,
  createReviewShare,
  getReviewShare,
  listReviewInvites,
  listReviewShares,
  markReviewShareSeen,
  revokeReviewInvite,
  revokeReviewShare,
  triggerReviewDigest,
  updateReviewShare,
  type ReviewAssetInfo,
  type ReviewExternalComment,
  type ReviewInviteSummary,
  type ReviewSnapshotDetail,
  type ReviewSnapshotSummary,
} from "./review-client";
import { refreshReviewsUnread, setReviewsUnreadCount, sumUnreadReviewComments } from "./review-unread";
import { absoluteReviewURL, REVIEW_EXPIRY_HOURS, ReviewInvites, reviewExpiryLabel, reviewTime, type NewReviewInvite } from "./ReviewInvites";
import { ShareChoice } from "./ShareChoice";
import "./review-share.css";

// The review snapshot dialog (#25936, restyled in #29513 on the Share dialog's pattern, DESIGN_SYSTEM 4.9): publish a
// frozen copy of a Markdown document for outside review (a title, the rendered opening of the document, its link
// settings folded, one solid Publish), the new link as a row that is copied as it is made, and the published snapshots
// as rows.

export interface ReviewDraftInput {
  markdown: string;
  mid?: string;
  sid?: string;
  cwd?: string;
  itemId?: string;
  defaultTitle?: string;
  supersedesSnapshotId?: string;
}

const label = (key: string, params?: Record<string, string | number>) => t(`review-sharing.${key}`, params);

const EXPIRY_HOURS = REVIEW_EXPIRY_HOURS;
const expiryLabel = reviewExpiryLabel;
const formatTime = reviewTime;
const absoluteURL = absoluteReviewURL;

/** The opening of the document for the preview card: whole blocks up to about 1,200 characters, never a cut line. */
export function reviewExcerpt(markdown: string, limit = 1200): string {
  if (markdown.length <= limit) return markdown;
  const blocks = markdown.split(/\n{2,}/);
  let out = "";
  for (const b of blocks) {
    if (out && out.length + b.length + 2 > limit) break;
    out = out ? `${out}\n\n${b}` : b;
  }
  return out.length > limit * 2 ? out.slice(0, limit) : out;
}

export function snapshotTone(status: ReviewSnapshotSummary["status"]): PillTone | undefined {
  if (status === "active") return "green";
  if (status === "locked") return "orange";
  if (status === "revoked") return "red";
  return undefined;
}

type Stage = "publish" | "created" | "list" | "detail";

export default function ReviewShareDialog({
  draft,
  initialReviewId,
  onClose,
}: {
  draft?: ReviewDraftInput;
  initialReviewId?: string;
  onClose: () => void;
}) {
  const [stage, setStage] = useState<Stage>(draft ? "publish" : "list");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  // Publish state
  const [title, setTitle] = useState(() => (draft ? defaultReviewTitle(draft.markdown, draft.defaultTitle) : ""));
  const [passcode, setPasscode] = useState("");
  const [expiryHours, setExpiryHours] = useState<number>(168);
  const [assets, setAssets] = useState<ResolvedReviewAsset[]>([]);
  const [assetsLoading, setAssetsLoading] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [createdURL, setCreatedURL] = useState("");
  const [createdReviewID, setCreatedReviewID] = useState<string | null>(null);
  const [createdURLsById, setCreatedURLsById] = useState<Record<string, string>>({});
  const [copyState, setCopyState] = useState<"copied" | "failed" | null>(null);

  // Published snapshots
  const [reviews, setReviews] = useState<ReviewSnapshotSummary[]>([]);
  const [listLoaded, setListLoaded] = useState(false);
  const [listBusy, setListBusy] = useState(false);
  const [listError, setListError] = useState("");
  const [selected, setSelected] = useState<{
    review: ReviewSnapshotDetail;
    assets: ReviewAssetInfo[];
    comments: ReviewExternalComment[];
    invites: ReviewInviteSummary[];
    sectionTitles: Record<string, string>;
  } | null>(null);

  // Invite & digest state
  const [baseURLInputs, setBaseURLInputs] = useState<Record<string, string>>({});
  const [digestBusy, setDigestBusy] = useState(false);
  const [digestResult, setDigestResult] = useState<{
    digested_count: number;
    total_comments: number;
    summary: string;
    notified: boolean;
  } | null>(null);

  const tabsID = useId();
  const passID = useId();
  const lockID = useId();

  useEffect(() => {
    if (!draft) return;
    const ac = new AbortController();
    setAssetsLoading(true);
    void resolveLocalReviewAssets(draft.markdown, draft.mid, draft.cwd, ac.signal)
      .then((res) => {
        if (!ac.signal.aborted) setAssets(res);
      })
      .finally(() => {
        if (!ac.signal.aborted) setAssetsLoading(false);
      });
    return () => ac.abort();
  }, [draft]);

  const loadList = useCallback(async () => {
    setListBusy(true);
    setListError("");
    try {
      const res = await listReviewShares(
        draft?.mid && draft?.sid ? { source_machine: draft.mid, source_session: draft.sid } : undefined,
      );
      const list = res.reviews ?? [];
      setReviews(list);
      if (!draft?.mid && !draft?.sid) {
        setReviewsUnreadCount(sumUnreadReviewComments(list));
      }
    } catch {
      setListError(label("error"));
    } finally {
      setListBusy(false);
      setListLoaded(true);
    }
  }, [draft?.mid, draft?.sid]);

  const openDetail = useCallback(async (id: string) => {
    setBusy(true);
    setError("");
    setDigestResult(null);
    try {
      const res = await getReviewShare(id);
      const invites = Array.isArray(res.invites)
        ? res.invites
        : (await listReviewInvites(id).catch(() => ({ invites: [] }))).invites ?? [];
      setSelected({
        review: res.review,
        assets: res.assets,
        comments: res.comments,
        invites,
        sectionTitles: res.section_titles ?? {},
      });
      setStage("detail");
      void markReviewShareSeen(id)
        .then((seen) => {
          setReviews((prev) =>
            prev.map((r) => (r.id === id ? { ...r, ...seen.review, unread_comment_count: 0 } : r)),
          );
          setSelected((cur) =>
            cur && cur.review.id === id
              ? { ...cur, review: { ...cur.review, ...seen.review, unread_comment_count: 0 } }
              : cur,
          );
          void refreshReviewsUnread();
        })
        .catch(() => {});
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => {
    if (initialReviewId) {
      void openDetail(initialReviewId);
    }
  }, [initialReviewId, openDetail]);

  useEffect(() => {
    if (stage === "list") void loadList();
  }, [stage, loadList]);
  // With a document to publish, the published list is read as the dialog opens too, so its tab can say how many.
  useEffect(() => {
    if (draft) void loadList();
  }, [draft, loadList]);

  const readyAssets = useMemo(() => assets.filter((a) => a.status === "ready"), [assets]);
  const missingAssets = useMemo(() => assets.filter((a) => a.status !== "ready"), [assets]);
  const passcodeShort = passcode !== "" && passcode.length < 4;
  /** Why Publish can't be pressed yet, said beside it (DESIGN_SYSTEM 4.9: a disabled main button always says why). */
  const blocker = !draft ? null : title.trim().length === 0 ? "blocker_title" : passcodeShort ? "passcode_too_short" : assetsLoading ? "assets_loading" : null;
  const canPublish = Boolean(draft && !busy && !blocker);

  const close = () => {
    if (!busy) onClose();
  };

  const handlePublish = async () => {
    if (!draft || !canPublish) return;
    setBusy(true);
    setError("");
    setCopyState(null);
    try {
      // Pressing Publish is the go-ahead (DESIGN_SYSTEM 4.9: an optional preview, no checkboxes).
      const res = await createReviewShare({
        title: title.trim(),
        markdown: draft.markdown,
        source_machine: draft.mid,
        source_session: draft.sid,
        source_item_id: draft.itemId,
        supersedes_snapshot_id: draft.supersedesSnapshotId,
        passcode: passcode || undefined,
        expires_in_hours: expiryHours || undefined,
        confirmed: true,
        assets: readyAssets.map((a) => ({
          original_ref: a.originalRef,
          filename: a.filename,
          mime_type: a.mimeType,
          data_base64: a.dataBase64,
        })),
      });
      const fullURL = absoluteURL(res.public_url);
      setCreatedURL(fullURL);
      setCreatedReviewID(res.review.id);
      setCreatedURLsById((prev) => ({ ...prev, [res.review.id]: fullURL }));
      setPreviewOpen(false);
      setStage("created");
      // The link is shown only once: it is copied as it is made, the click that made it being the one that asked for it.
      setCopyState((await writeClipboard(fullURL)) ? "copied" : "failed");
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const handleCopy = async () => {
    if (!createdURL) return;
    setCopyState((await writeClipboard(createdURL)) ? "copied" : "failed");
  };

  const handleCreateInvite = async (reviewId: string, input: NewReviewInvite): Promise<boolean> => {
    setError("");
    try {
      const res = await createReviewInvite(reviewId, input);
      setSelected((cur) => (cur ? { ...cur, invites: [res.invite, ...cur.invites] } : cur));
      return true;
    } catch {
      setError(label("error"));
      return false;
    }
  };

  const handleRevokeInvite = async (reviewId: string, inviteId: string) => {
    setError("");
    try {
      const res = await revokeReviewInvite(reviewId, inviteId);
      setSelected((cur) =>
        cur
          ? {
              ...cur,
              invites: cur.invites.map((inv) => (inv.id === inviteId ? res.invite : inv)),
            }
          : cur,
      );
    } catch {
      setError(label("error"));
    }
  };

  const handleSendDigest = async (reviewId: string) => {
    if (digestBusy || busy) return;
    setDigestBusy(true);
    setError("");
    try {
      const res = await triggerReviewDigest(reviewId);
      setDigestResult(res);
    } catch {
      setError(label("error"));
    } finally {
      setDigestBusy(false);
    }
  };

  const handleToggleLock = async (rev: ReviewSnapshotDetail, nextLocked: boolean) => {
    setBusy(true);
    setError("");
    try {
      const res = await updateReviewShare(rev.id, { locked: nextLocked });
      setSelected((cur) => (cur ? { ...cur, review: { ...cur.review, ...res.review } } : cur));
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const handleRevoke = async (id: string) => {
    const ok = await askConfirm({ title: label("confirm_revoke"), message: label("revoke_help"), confirmLabel: label("revoke"), destructive: true });
    if (!ok) return;
    setBusy(true);
    setError("");
    try {
      const res = await revokeReviewShare(id);
      setSelected((cur) => (cur ? { ...cur, review: { ...cur.review, ...res.review } } : cur));
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const backToList = () => {
    setSelected(null);
    setDigestResult(null);
    setStage("list");
  };

  const knownCreatedURL = selected ? createdURLsById[selected.review.id] ?? "" : "";
  const pastedBaseURL = selected ? baseURLInputs[selected.review.id] ?? "" : "";

  const activeReviews = reviews.filter((r) => r.status === "active" || r.status === "locked");
  const pastReviews = reviews.filter((r) => r.status !== "active" && r.status !== "locked");
  const showTabs = Boolean(draft) && (stage === "publish" || stage === "list");
  const tab = stage === "list" ? "list" : "publish";

  const notice = (text: string, retry?: () => void) => text ? (
    <div role="alert" className="share-alert">
      <Icon name="alertCircle" size={16} />
      <p className="share-text">{text}</p>
      {retry && <Button size="sm" disabled={busy || listBusy} onClick={retry}>{label("retry")}</Button>}
    </div>
  ) : null;
  const errorNotice = notice(error);

  const publishPanel = draft && (
    <div className="share-stack" data-review-publish-form>
      {errorNotice}
      <Field label={label("doc_title")}>
        <input
          className={inputClass}
          value={title}
          maxLength={200}
          disabled={busy}
          placeholder={label("doc_title_placeholder")}
          onChange={(e) => setTitle(e.target.value)}
          data-review-title-input
        />
      </Field>

      <section className="share-summary-card" aria-label={label("markdown_preview")} data-review-preview>
        <div className="review-share-excerpt share-markdown">
          <MarkdownOnDemand text={reviewExcerpt(draft.markdown)} small mid={draft.mid} cwd={draft.cwd} readOnly />
        </div>
        {assetsLoading ? (
          <p role="status" className="share-label share-checking"><Spinner />{label("assets_loading")}</p>
        ) : assets.length > 0 ? (
          <div className="share-summary-meta">
            <span className="inline-flex items-center gap-1"><Icon name="image" size={13} />{label("stat_images", { count: readyAssets.length })}</span>
          </div>
        ) : null}
        {missingAssets.length > 0 && (
          <ul className="review-share-issues" data-review-missing-assets>
            <li className="share-label">{label("assets_missing", { count: missingAssets.length })}</li>
            {missingAssets.map((a) => (
              <li key={a.originalRef} className="review-share-issue" title={a.originalRef}>
                <Icon name="alertCircle" size={13} />
                <span className="review-share-issue-name">{a.filename || a.originalRef}</span>
                <span className="share-label">{label(`asset_${a.status}`)}</span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <DisclosureSection
        className="share-settings"
        headerClassName="share-fold-header"
        bodyClassName="share-stack share-settings-body"
        headerTestId="review-link-settings"
        defaultOpen={false}
        header={
          <span className="share-fold-title">
            <strong>{label("link_settings")}</strong>
            <span className="share-label">
              {[expiryHours ? label("summary_expiry", { value: expiryLabel(expiryHours) }) : label("expiry_never"), passcode ? label("passcode_on") : label("summary_no_passcode")].join(" · ")}
            </span>
          </span>
        }
      >
        <div className="share-stack share-setting" data-review-expiry>
          <strong>{label("expiry_label")}</strong>
          <ShareChoice label={label("expiry_label")} value={String(expiryHours)} disabled={busy}
            options={EXPIRY_HOURS.map((h) => ({ v: String(h), label: expiryLabel(h) }))}
            onChange={(v) => setExpiryHours(Number(v))} />
        </div>
        <div className="share-stack share-setting">
          <strong><label htmlFor={passID}>{label("passcode_label")}</label></strong>
          <input
            id={passID}
            type="password"
            className={inputClass}
            value={passcode}
            maxLength={128}
            disabled={busy}
            autoComplete="new-password"
            placeholder={label("passcode_placeholder")}
            aria-invalid={passcodeShort || undefined}
            onChange={(e) => setPasscode(e.target.value)}
          />
          {passcodeShort && <p className="share-error share-label">{label("passcode_too_short")}</p>}
        </div>
      </DisclosureSection>
    </div>
  );

  const createdPanel = (
    <div className="share-stack" data-review-created>
      <div className="share-link-card">
        <div className="share-link-row" data-sharing-created>
          <p className="share-created" role="status">
            <Icon name="check" size={14} />
            {label(copyState === "copied" ? "created_copied" : "created_title")}
          </p>
          <div className="share-link-bar">
            <span className="share-link share-link-box" title={createdURL}>
              <Icon name="link" size={14} className="share-link-icon" />
              <span className="share-link-text" data-review-share-link>{createdURL}</span>
            </span>
            <div className="share-link-actions">
              <Button icon={copyState === "copied" ? "check" : "copy"} onClick={() => void handleCopy()}>
                {label(copyState === "copied" ? "copied_short" : "copy")}
              </Button>
              <Button tone="quiet" icon="external" href={createdURL}>{label("open_link")}</Button>
            </div>
          </div>
          {copyState === "failed" && <p role="status" className="share-error share-label">{label("copy_failed")}</p>}
          <p className="share-warning share-label" role="note">{label("created_once")}</p>
        </div>
      </div>
    </div>
  );

  const listPanel = (
    <div className="share-stack share-links" data-review-list>
      {errorNotice}
      {notice(listError, () => void loadList())}
      {listBusy && reviews.length === 0 && <ListLoading />}
      {listLoaded && !listBusy && !listError && reviews.length === 0 && (
        <div className="share-box review-share-empty">
          <Empty icon="share" title={label("empty_list")} detail={label("empty_detail")} />
        </div>
      )}
      {activeReviews.map((rev) => <SnapshotRow key={rev.id} review={rev} disabled={busy} onOpen={() => void openDetail(rev.id)} />)}
      {pastReviews.length > 0 && (
        <DisclosureSection header={<span className="share-label">{label("past_snapshots", { count: pastReviews.length })}</span>} className="share-past"
          headerClassName="share-fold-header" bodyClassName="share-stack share-links" lazy>
          {pastReviews.map((rev) => <SnapshotRow key={rev.id} review={rev} disabled={busy} onOpen={() => void openDetail(rev.id)} />)}
        </DisclosureSection>
      )}
    </div>
  );

  const detailPanel = stage === "detail" && selected && (
    <div className="share-stack" data-review-detail>
      {errorNotice}
      <div className="share-link-card">
        <div className="share-link-row">
          <div className="review-share-row-head">
            <strong className="review-share-row-title">{selected.review.title}</strong>
            {selected.review.status !== "active" && <Pill tone={snapshotTone(selected.review.status)}>{label(`status_${selected.review.status}`)}</Pill>}
          </div>
          <span className="share-label">
            {label("meta_summary", { comments: selected.comments.length, assets: selected.assets.length })}
            {" · "}
            {selected.review.expires_at ? label("expires_on", { date: formatTime(selected.review.expires_at) }) : label("expiry_never")}
          </span>
          {selected.review.status !== "revoked" && selected.review.status !== "expired" && (
            <>
              <div className="share-toggle review-share-toggle">
                <div id={lockID}>
                  <strong>{label("lock_toggle")}</strong>
                  <p className="share-label">{label("lock_help")}</p>
                </div>
                <Switch
                  label={label("lock_toggle")}
                  describedBy={lockID}
                  on={selected.review.locked}
                  disabled={busy}
                  onChange={(next) => void handleToggleLock(selected.review, next)}
                />
              </div>
              <div className="share-link-meta">
                <Button
                  size="sm"
                  icon="arrowUpRight"
                  onClick={() => {
                    const id = selected.review.id;
                    onClose();
                    navigate({ name: "review-center", id });
                  }}
                  disabled={busy}
                >
                  {label("center_open")}
                </Button>
                <Button size="sm" tone="quiet" className="share-stop" onClick={() => void handleRevoke(selected.review.id)} disabled={busy}>
                  {label("revoke")}
                </Button>
              </div>
            </>
          )}
        </div>
      </div>

      <section className="share-stack">
        <h3>{label("invites_heading", { count: selected.invites.length })}</h3>
        <ReviewInvites
          status={selected.review.status}
          invites={selected.invites}
          knownBaseURL={knownCreatedURL || undefined}
          pastedBaseURL={pastedBaseURL}
          onPasteBaseURL={(val) => {
            const revID = selected.review.id;
            setBaseURLInputs((prev) => ({ ...prev, [revID]: val }));
          }}
          disabled={busy}
          onCreate={(input) => handleCreateInvite(selected.review.id, input)}
          onRevoke={(inviteId) => handleRevokeInvite(selected.review.id, inviteId)}
        />
      </section>

      <section className="share-stack">
        <div className="share-section-head">
          <h3>{label("comments_heading", { count: selected.comments.length })}</h3>
          <Button size="sm" tone="quiet" busy={digestBusy} onClick={() => void handleSendDigest(selected.review.id)} disabled={busy}>
            {label(digestBusy ? "digest_sending" : "send_digest")}
          </Button>
        </div>
        {digestResult && (
          <div role="status" className="share-box share-stack" data-review-digest-result>
            <span className="share-label">
              {label(digestResult.notified ? "digest_sent" : "digest_prepared", {
                digested: digestResult.digested_count,
                total: digestResult.total_comments,
              })}
            </span>
            {digestResult.summary && <p className="share-text share-label">{digestResult.summary}</p>}
          </div>
        )}
        <p role="note" className="review-share-untrusted share-label">
          <Icon name="shield" size={13} />
          <span>{label("untrusted_warning")}</span>
        </p>
        {selected.comments.length === 0 ? (
          <p className="share-label">{label("comments_empty")}</p>
        ) : (
          selected.comments.map((c) => {
            const secTitle = c.section_label?.trim() || selected.sectionTitles[c.section_key];
            return (
              <div key={c.id} className="share-link-card">
                <div className="share-link-row">
                  <div className="review-share-row-head">
                    <strong>{c.author_name}</strong>
                    {c.author_role === "owner" && <Pill tone="accent">{label("owner_badge")}</Pill>}
                    {c.invite_label && (
                      <Pill tone="outline" data-review-invite-badge="">
                        {label("comment_via_invite", { label: c.invite_label })}
                      </Pill>
                    )}
                    <span className="share-label review-share-row-end">{formatTime(c.created_at)}</span>
                  </div>
                  <span className="share-label" title={secTitle ? c.section_key : undefined}>
                    {secTitle ? label("section_label", { section: secTitle }) : c.section_key}
                  </span>
                  {c.quote_text && (
                    <blockquote className="review-share-quote share-text" data-review-comment-quote>
                      {c.quote_text}
                    </blockquote>
                  )}
                  <div className="share-text">{c.body}</div>
                </div>
              </div>
            );
          })
        )}
      </section>
    </div>
  );

  const footer =
    stage === "publish" ? (
      <div className="share-footer">
        {blocker
          ? <p className="share-label share-footer-note" role="status" data-review-blocker={blocker}>{label(blocker)}</p>
          : <p className="share-label share-footer-note" role="note">{label("publish_scope")}</p>}
        <div className="share-buttons">
          <Button onClick={() => setPreviewOpen(true)} disabled={!draft}>{label("preview")}</Button>
          <Button tone="primary" busy={busy} disabled={!canPublish} onClick={() => void handlePublish()} testId="review-publish">
            {label("publish")}
          </Button>
        </div>
      </div>
    ) : stage === "created" ? (
      <div className="share-footer"><div className="share-buttons">
        {createdReviewID && (
          <Button tone="quiet" onClick={() => void openDetail(createdReviewID)} disabled={busy}>
            {label("manage_invites")}
          </Button>
        )}
        <Button onClick={close} disabled={busy}>{label("done")}</Button>
      </div></div>
    ) : stage === "detail" ? (
      <div className="share-footer"><div className="share-buttons">
        <Button icon="chevronLeft" onClick={backToList} disabled={busy}>{label("back")}</Button>
        <Button onClick={close} disabled={busy}>{label("done")}</Button>
      </div></div>
    ) : (
      <div className="share-footer"><div className="share-buttons">
        <Button onClick={close} disabled={busy}>{label("done")}</Button>
      </div></div>
    );

  return (
    <>
      <Dialog open onClose={close} title={label("title")} width={ShareSize.dialog} footer={footer}>
        <div className="share-stack" data-review-share-dialog>
          {showTabs && (
            <Tabs
              idBase={tabsID}
              label={label("title")}
              value={tab}
              onChange={(id) => setStage(id)}
              items={[
                { id: "publish", label: label("publish_tab") },
                { id: "list", label: label("manage_tab"), count: listLoaded ? reviews.length : undefined, disabled: busy },
              ]}
            />
          )}
          {showTabs ? (
            <TabPanel idBase={tabsID} id={tab}>{tab === "publish" ? publishPanel : listPanel}</TabPanel>
          ) : stage === "publish" ? publishPanel : stage === "created" ? createdPanel : stage === "list" ? listPanel : detailPanel}
        </div>
      </Dialog>
      {previewOpen && draft && (
        <Dialog
          open
          onClose={() => setPreviewOpen(false)}
          title={title.trim() || label("preview_title")}
          width={ShareSize.sheet}
          footer={
            <div className="share-footer"><div className="share-buttons">
              <Button onClick={() => setPreviewOpen(false)} disabled={busy}>{label("back")}</Button>
              <Button tone="primary" busy={busy} disabled={!canPublish} onClick={() => void handlePublish()}>{label("publish")}</Button>
            </div></div>
          }
        >
          <div className="share-stack" data-review-full-preview>
            <p className="share-label">{label("preview_note")}</p>
            <div className="review-share-preview share-markdown">
              <MarkdownOnDemand text={draft.markdown} mid={draft.mid} cwd={draft.cwd} readOnly />
            </div>
          </div>
        </Dialog>
      )}
    </>
  );
}

/** One published snapshot: its title and state, what it holds, and when it ends; the row opens it. */
function SnapshotRow({ review: rev, disabled, onOpen }: { review: ReviewSnapshotSummary; disabled: boolean; onOpen: () => void }) {
  const unread = Math.max(0, Number(rev.unread_comment_count) || 0);
  const meta = [
    label("meta_summary", { comments: rev.comment_count, assets: rev.asset_count }),
    rev.expires_at ? label("expires_on", { date: formatTime(rev.expires_at) }) : label("expiry_never"),
    rev.has_passcode ? label("passcode_on") : "",
  ].filter(Boolean).join(" · ");
  return (
    <button type="button" className="share-link-card review-share-snapshot" onClick={onOpen} disabled={disabled} data-review-snapshot={rev.id}>
      <span className="share-link-row">
        <span className="review-share-row-head">
          <strong className="review-share-row-title">{rev.title}</strong>
          {unread > 0 && <Pill tone="orange" data-review-unread-badge="">{label("unread_comments", { count: unread })}</Pill>}
          {rev.status !== "active" && <Pill tone={snapshotTone(rev.status)}>{label(`status_${rev.status}`)}</Pill>}
          <Icon name="chevronRight" size={14} className="review-share-row-chevron" />
        </span>
        <span className="share-label">{meta}</span>
      </span>
    </button>
  );
}
