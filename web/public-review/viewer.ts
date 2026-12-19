import {
  createPublicComment,
  fetchPublicReview,
  ReviewApiError,
  unlockPublicReview,
  updatePublicProfile,
  type CreatePublicCommentInput,
  type PublicReviewPayload,
  type ReviewCommentItem,
  type ReviewDocumentData,
  type ReviewViewerInfo,
} from "./api";

export type ViewerPhase =
  | "loading"
  | "passcode"
  | "ready"
  | "expired"
  | "revoked"
  | "unavailable"
  | "error";

export interface SelectedQuote {
  sectionKey: string;
  text: string;
  prefix?: string;
  suffix?: string;
  start?: number;
  end?: number;
}

export interface PendingCommentSubmit {
  sectionKey: string;
  parentId: string | null;
  body: string;
  quote?: SelectedQuote | null;
}

export interface ReviewViewerState {
  phase: ViewerPhase;
  busy: boolean;
  errorCode: string;
  review: ReviewDocumentData | null;
  comments: ReviewCommentItem[];
  viewer: ReviewViewerInfo;
  activeSection: string | null;
  replyToId: string | null;
  selectedQuote: SelectedQuote | null;
  activeHighlightCommentId: string | null;
  draftCommentBody: string;
  draftReplyBody: string;
  nicknamePrompt: { open: boolean; pendingSubmit?: PendingCommentSubmit };
}

function buildCommentInput(
  sectionKey: string,
  parentId: string | null,
  body: string,
  quote?: SelectedQuote | null,
  displayName?: string,
): CreatePublicCommentInput {
  const input: CreatePublicCommentInput = {
    section_key: sectionKey,
    parent_id: parentId,
    body,
  };
  if (displayName) {
    input.display_name = displayName;
  }
  if (quote && quote.sectionKey === sectionKey && !parentId) {
    input.quote_text = quote.text;
    if (quote.prefix !== undefined) input.quote_prefix = quote.prefix;
    if (quote.suffix !== undefined) input.quote_suffix = quote.suffix;
    if (quote.start !== undefined) input.quote_start = quote.start;
    if (quote.end !== undefined) input.quote_end = quote.end;
  }
  return input;
}

export class ReviewViewerController {
  state: ReviewViewerState = {
    phase: "loading",
    busy: false,
    errorCode: "",
    review: null,
    comments: [],
    viewer: { display_name: "", has_name: false },
    activeSection: null,
    replyToId: null,
    selectedQuote: null,
    activeHighlightCommentId: null,
    draftCommentBody: "",
    draftReplyBody: "",
    nicknamePrompt: { open: false },
  };

  constructor(
    private readonly token: string,
    private readonly onChange: (state: ReviewViewerState) => void,
    private readonly inviteToken?: string,
  ) {}

  private emit() {
    this.onChange({ ...this.state });
  }

  async load(): Promise<void> {
    if (!this.token) {
      this.state.phase = "unavailable";
      this.emit();
      return;
    }
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      const payload = await fetchPublicReview(this.token, this.inviteToken);
      this.applyPayload(payload);
    } catch (err) {
      this.applyError(err);
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }

  private applyPayload(payload: PublicReviewPayload) {
    this.state.viewer = payload.viewer ?? { display_name: "", has_name: false };
    if (payload.status === "passcode_required" || !payload.unlocked) {
      this.state.phase = "passcode";
      this.state.review = null;
      this.state.comments = [];
      return;
    }
    this.state.phase = "ready";
    this.state.review = payload.review ?? null;
    this.state.comments = payload.comments ?? [];
  }

  private applyError(err: unknown) {
    if (err instanceof ReviewApiError) {
      if (err.code === "expired") {
        this.state.phase = "expired";
      } else if (err.code === "revoked") {
        this.state.phase = "revoked";
      } else if (err.code === "not_found" || err.status === 404) {
        this.state.phase = "unavailable";
      } else if (err.code === "invalid_passcode" || err.code === "rate_limited") {
        this.state.errorCode = err.code;
      } else {
        this.state.phase = "error";
        this.state.errorCode = err.code;
      }
      return;
    }
    this.state.phase = "error";
    this.state.errorCode = "network_error";
  }

  async unlock(passcode: string): Promise<void> {
    if (!passcode || this.state.busy) return;
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      await unlockPublicReview(this.token, passcode, this.inviteToken);
      const payload = await fetchPublicReview(this.token, this.inviteToken);
      this.applyPayload(payload);
    } catch (err) {
      this.applyError(err);
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }

  selectSection(sectionKey: string | null) {
    this.state.activeSection = sectionKey;
    this.state.replyToId = null;
    this.state.errorCode = "";
    if (!sectionKey || (this.state.selectedQuote && this.state.selectedQuote.sectionKey !== sectionKey)) {
      this.state.selectedQuote = null;
    }
    if (!sectionKey) {
      this.state.activeHighlightCommentId = null;
    } else if (this.state.activeHighlightCommentId) {
      const active = this.state.comments.find((c) => c.id === this.state.activeHighlightCommentId);
      if (!active || active.section_key !== sectionKey) {
        this.state.activeHighlightCommentId = null;
      }
    }
    this.emit();
  }

  setQuoteSelection(quote: SelectedQuote | null) {
    if (!quote) {
      this.clearQuoteSelection();
      return;
    }
    this.state.selectedQuote = quote;
    this.state.activeSection = quote.sectionKey;
    this.state.replyToId = null;
    this.state.activeHighlightCommentId = null;
    this.state.errorCode = "";
    this.emit();
  }

  clearQuoteSelection() {
    this.state.selectedQuote = null;
    this.emit();
  }

  selectQuoteComment(sectionKey: string, commentId: string) {
    this.state.activeSection = sectionKey;
    this.state.activeHighlightCommentId = commentId;
    this.state.replyToId = null;
    this.state.errorCode = "";
    this.emit();
  }

  setReplyTo(commentId: string | null) {
    this.state.replyToId = commentId;
    if (!commentId) this.state.draftReplyBody = "";
    this.emit();
  }

  setDraftBody(parentId: string | null, value: string) {
    if (parentId) this.state.draftReplyBody = value;
    else this.state.draftCommentBody = value;
  }

  openNicknameModal(pending?: PendingCommentSubmit) {
    this.state.nicknamePrompt = { open: true, pendingSubmit: pending };
    this.emit();
  }

  closeNicknameModal() {
    this.state.nicknamePrompt = { open: false };
    this.emit();
  }

  /** Saves the reviewer's name, then posts the comment that waited for it; true once both are done. */
  async saveNickname(name: string): Promise<boolean> {
    const trimmed = name.trim();
    if (!trimmed || this.state.busy) return false;
    const pending = this.state.nicknamePrompt.pendingSubmit;
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      const { viewer } = await updatePublicProfile(this.token, trimmed, this.inviteToken);
      this.state.viewer = viewer;
      this.state.comments = this.state.comments.map((c) => (c.is_mine ? { ...c, author_name: viewer.display_name } : c));
      this.state.nicknamePrompt = { open: false };
      if (pending) {
        const res = await createPublicComment(
          this.token,
          buildCommentInput(pending.sectionKey, pending.parentId, pending.body, pending.quote, viewer.display_name),
          this.inviteToken,
        );
        this.state.comments = [...this.state.comments, res.comment];
        this.state.replyToId = null;
        if (pending.parentId) this.state.draftReplyBody = "";
        else this.state.draftCommentBody = "";
        if (pending.quote) {
          this.state.selectedQuote = null;
          this.state.activeHighlightCommentId = res.comment.id;
        }
      }
      return true;
    } catch (err) {
      this.applyError(err);
      return false;
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }

  /** `displayName`: the name typed beside the first comment, saved before the comment goes (the same two calls as the
   *  name prompt); without it a reviewer with no name gets the prompt, the comment kept for after. */
  async submitComment(sectionKey: string, body: string, parentId: string | null, displayName?: string): Promise<boolean> {
    const trimmed = body.trim();
    if (!trimmed || this.state.busy || this.state.review?.locked) return false;
    const quote = !parentId && this.state.selectedQuote?.sectionKey === sectionKey ? this.state.selectedQuote : null;
    if (!this.state.viewer.has_name) {
      const pending = { sectionKey, parentId, body: trimmed, quote };
      if (displayName?.trim()) {
        this.state.nicknamePrompt = { open: false, pendingSubmit: pending };
        return this.saveNickname(displayName);
      }
      this.openNicknameModal(pending);
      return false;
    }
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      const res = await createPublicComment(
        this.token,
        buildCommentInput(sectionKey, parentId, trimmed, quote),
        this.inviteToken,
      );
      this.state.viewer = res.viewer;
      this.state.comments = [...this.state.comments, res.comment];
      this.state.replyToId = null;
      if (parentId) this.state.draftReplyBody = "";
      else this.state.draftCommentBody = "";
      if (quote) {
        this.state.selectedQuote = null;
        this.state.activeHighlightCommentId = res.comment.id;
      }
      return true;
    } catch (err) {
      if (err instanceof ReviewApiError && err.code === "display_name_required") {
        this.openNicknameModal({ sectionKey, parentId, body: trimmed, quote });
      } else if (err instanceof ReviewApiError && err.code === "locked") {
        if (this.state.review) this.state.review = { ...this.state.review, locked: true };
        this.state.errorCode = "locked";
      } else {
        this.applyError(err);
      }
      return false;
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }
}

export interface CommentThreadNode {
  comment: ReviewCommentItem;
  replies: ReviewCommentItem[];
}

/** Groups comments for a given section into chronological top-level threads + replies. */
export function threadsForSection(comments: ReviewCommentItem[], sectionKey: string): CommentThreadNode[] {
  const bySection = comments.filter((c) => c.section_key === sectionKey);
  const byId = new Map<string, ReviewCommentItem>();
  for (const c of bySection) byId.set(c.id, c);

  const rootOf = (c: ReviewCommentItem): string => {
    let cur: ReviewCommentItem | undefined = c;
    const seen = new Set<string>();
    while (cur?.parent_id && byId.has(cur.parent_id) && !seen.has(cur.id)) {
      seen.add(cur.id);
      cur = byId.get(cur.parent_id);
    }
    return cur?.id ?? c.id;
  };

  const roots: CommentThreadNode[] = [];
  const rootMap = new Map<string, CommentThreadNode>();
  for (const c of bySection) {
    if (!c.parent_id || !byId.has(c.parent_id)) {
      const node: CommentThreadNode = { comment: c, replies: [] };
      roots.push(node);
      rootMap.set(c.id, node);
    }
  }
  for (const c of bySection) {
    if (c.parent_id && byId.has(c.parent_id)) {
      const rId = rootOf(c);
      rootMap.get(rId)?.replies.push(c);
    }
  }
  return roots;
}
