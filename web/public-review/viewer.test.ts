import { afterEach, describe, expect, it, vi } from "vitest";
import {
  extractInviteToken,
  fetchPublicAsset,
  resolveInviteToken,
  reviewAssetFetchInit,
  reviewInviteHeaders,
} from "./api";
import { ReviewViewerController, threadsForSection } from "./viewer";

function jsonResponse(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

describe("public-review viewer controller", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("handles passcode gate, unlock, nickname prompt, comment creation, and threaded replies", async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "passcode_required",
        requires_passcode: true,
        unlocked: false,
        viewer: { display_name: "", has_name: false },
      }))
      .mockResolvedValueOnce(jsonResponse(403, { code: "invalid_passcode", error: "Incorrect passcode" }))
      .mockResolvedValueOnce(jsonResponse(200, { unlocked: true }))
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "active",
        requires_passcode: true,
        unlocked: true,
        locked: false,
        review: {
          id: "snap-1",
          title: "Spec",
          markdown: "# Heading\n\nParagraph",
          locked: false,
          expires_at: null,
          created_at: "2026-12-04T09:00:00Z",
          assets: [],
        },
        comments: [],
        viewer: { display_name: "", has_name: false },
      }))
      .mockResolvedValueOnce(jsonResponse(200, { viewer: { display_name: "Alice", has_name: true } }))
      .mockResolvedValueOnce(jsonResponse(201, {
        comment: {
          id: "c1",
          parent_id: null,
          section_key: "sec-1",
          author_name: "Alice",
          body: "Needs detail",
          is_mine: true,
          created_at: "2026-12-04T09:05:00Z",
        },
        viewer: { display_name: "Alice", has_name: true },
      }));

    vi.stubGlobal("fetch", fetchMock);
    const states: string[] = [];
    const ctrl = new ReviewViewerController("tok12345678901234567890", (s) => states.push(s.phase));

    await ctrl.load();
    expect(ctrl.state.phase).toBe("passcode");

    await ctrl.unlock("wrong");
    expect(ctrl.state.phase).toBe("passcode");
    expect(ctrl.state.errorCode).toBe("invalid_passcode");

    await ctrl.unlock("right-pass");
    expect(ctrl.state.phase).toBe("ready");
    expect(ctrl.state.review?.title).toBe("Spec");

    // Submitting comment without nickname opens nickname modal and stores pending comment
    const ok = await ctrl.submitComment("sec-1", "Needs detail", null);
    expect(ok).toBe(false);
    expect(ctrl.state.nicknamePrompt.open).toBe(true);

    // Saving nickname posts the pending comment automatically
    await ctrl.saveNickname("Alice");
    expect(ctrl.state.viewer.display_name).toBe("Alice");
    expect(ctrl.state.comments).toHaveLength(1);
    expect(ctrl.state.comments[0].body).toBe("Needs detail");
  });

  it("handles expired and revoked statuses cleanly", async () => {
    vi.stubGlobal("fetch", vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(410, { code: "expired", error: "expired" }))
      .mockResolvedValueOnce(jsonResponse(410, { code: "revoked", error: "revoked" })));

    const ctrl = new ReviewViewerController("tok12345678901234567890", () => {});
    await ctrl.load();
    expect(ctrl.state.phase).toBe("expired");
    await ctrl.load();
    expect(ctrl.state.phase).toBe("revoked");
  });

  it("groups floor-within-floor threaded replies chronologically", () => {
    const threads = threadsForSection([
      { id: "c1", parent_id: null, section_key: "sec-1", author_name: "A", body: "root 1", is_mine: false, created_at: "2026-12-04T09:00:00Z" },
      { id: "c2", parent_id: "c1", section_key: "sec-1", author_name: "B", body: "reply 1", is_mine: false, created_at: "2026-12-04T09:01:00Z" },
      { id: "c3", parent_id: "c2", section_key: "sec-1", author_name: "A", body: "nested reply", is_mine: true, created_at: "2026-12-04T09:02:00Z" },
      { id: "c4", parent_id: null, section_key: "sec-2", author_name: "C", body: "other sec", is_mine: false, created_at: "2026-12-04T09:03:00Z" },
    ], "sec-1");

    expect(threads).toHaveLength(1);
    expect(threads[0].comment.id).toBe("c1");
    expect(threads[0].replies.map((r) => r.id)).toEqual(["c2", "c3"]);
  });

  it("validates, persists, and forwards X-Review-Invite across all API and asset fetch helpers", async () => {
    expect(extractInviteToken("?inv=signed_invite.v1_abc123")).toBe("signed_invite.v1_abc123");
    expect(extractInviteToken("?inv=bad%20token")).toBe("");
    expect(extractInviteToken("?inv=%3Cscript%3E")).toBe("");
    expect(extractInviteToken("?inv=short")).toBe("");

    const store = new Map<string, string>();
    vi.stubGlobal("sessionStorage", {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => { store.set(k, v); },
    });

    const snapA = "tokAAAAAAAAAAAAAAAAAAAAA";
    const snapB = "tokBBBBBBBBBBBBBBBBBBBBB";
    expect(resolveInviteToken(snapA, "?inv=inv_alpha_12345")).toBe("inv_alpha_12345");
    // Reload without ?inv= falls back to sessionStorage scoped by capability token prefix.
    expect(resolveInviteToken(snapA, "")).toBe("inv_alpha_12345");
    expect(resolveInviteToken(snapB, "")).toBe("");
    expect(reviewInviteHeaders(snapA)).toEqual({ "X-Review-Invite": "inv_alpha_12345" });

    const assetInit = reviewAssetFetchInit(snapA);
    expect(assetInit.credentials).toBe("same-origin");
    expect((assetInit.headers as Record<string, string>)["X-Review-Invite"]).toBe("inv_alpha_12345");

    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "active",
        requires_passcode: true,
        unlocked: true,
        review: {
          id: "snap-1",
          title: "Spec",
          markdown: "# Heading\n\nParagraph text here",
          locked: false,
          expires_at: null,
          created_at: "2026-12-04T09:00:00Z",
          assets: [],
        },
        comments: [],
        viewer: { display_name: "Bob (Security)", has_name: true, invited_as: "Security Lead" },
      }))
      .mockResolvedValueOnce(jsonResponse(201, {
        comment: {
          id: "c1",
          parent_id: null,
          section_key: "sec-2",
          author_name: "Bob (Security)",
          body: "Looks good",
          is_mine: true,
          created_at: "2026-12-04T09:05:00Z",
          invite_label: "Security Lead",
        },
        viewer: { display_name: "Bob (Security)", has_name: true, invited_as: "Security Lead" },
      }))
      .mockResolvedValueOnce(new Response("ok", { status: 200 }));

    vi.stubGlobal("fetch", fetchMock);
    const ctrl = new ReviewViewerController(snapA, () => {});
    await ctrl.load();

    expect(ctrl.state.phase).toBe("ready");
    expect(ctrl.state.viewer.invited_as).toBe("Security Lead");
    expect(ctrl.state.viewer.has_name).toBe(true);

    // Submitting skips nickname prompt since invite already granted display_name.
    const submitted = await ctrl.submitComment("sec-2", "Looks good", null);
    expect(submitted).toBe(true);
    expect(ctrl.state.nicknamePrompt.open).toBe(false);

    await fetchPublicAsset(snapA, "asset-1");

    expect(fetchMock).toHaveBeenCalledTimes(3);
    for (const [, init] of fetchMock.mock.calls) {
      expect(init?.credentials).toBe("same-origin");
      expect((init?.headers as Record<string, string>)["X-Review-Invite"]).toBe("inv_alpha_12345");
    }
  });

  it("preserves selected quote across nickname prompt and resets on submit/clear", async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "active",
        requires_passcode: false,
        unlocked: true,
        review: {
          id: "snap-1",
          title: "Spec",
          markdown: "# Heading\n\nTarget sentence in section two.",
          locked: false,
          expires_at: null,
          created_at: "2026-12-04T09:00:00Z",
          assets: [],
        },
        comments: [],
        viewer: { display_name: "", has_name: false },
      }))
      .mockResolvedValueOnce(jsonResponse(200, { viewer: { display_name: "Carol", has_name: true } }))
      .mockResolvedValueOnce(jsonResponse(201, {
        comment: {
          id: "c-q1",
          parent_id: null,
          section_key: "sec-2",
          author_name: "Carol",
          body: "Clarify target",
          is_mine: true,
          created_at: "2026-12-04T09:10:00Z",
          quote_text: "Target sentence",
          quote_prefix: "",
          quote_suffix: " in section two.",
          quote_start: 0,
          quote_end: 15,
        },
        viewer: { display_name: "Carol", has_name: true },
      }));

    vi.stubGlobal("fetch", fetchMock);
    const ctrl = new ReviewViewerController("tok12345678901234567890", () => {}, "invite_tok_999");
    await ctrl.load();

    ctrl.setQuoteSelection({
      sectionKey: "sec-2",
      text: "Target sentence",
      prefix: "",
      suffix: " in section two.",
      start: 0,
      end: 15,
    });
    expect(ctrl.state.activeSection).toBe("sec-2");
    expect(ctrl.state.selectedQuote?.text).toBe("Target sentence");

    const ok = await ctrl.submitComment("sec-2", "Clarify target", null);
    expect(ok).toBe(false);
    expect(ctrl.state.nicknamePrompt.open).toBe(true);
    expect(ctrl.state.nicknamePrompt.pendingSubmit?.quote?.text).toBe("Target sentence");

    ctrl.setDraftBody(null, "Clarify target");
    await ctrl.saveNickname("Carol");
    expect(ctrl.state.draftCommentBody).toBe("");
    expect(ctrl.state.selectedQuote).toBeNull();
    expect(ctrl.state.activeHighlightCommentId).toBe("c-q1");
    expect(ctrl.state.comments).toHaveLength(1);
    expect(ctrl.state.comments[0].quote_text).toBe("Target sentence");

    const createCallInit = fetchMock.mock.calls[2][1];
    expect((createCallInit?.headers as Record<string, string>)["X-Review-Invite"]).toBe("invite_tok_999");
    expect(JSON.parse(String(createCallInit?.body))).toEqual({
      section_key: "sec-2",
      parent_id: null,
      body: "Clarify target",
      display_name: "Carol",
      quote_text: "Target sentence",
      quote_prefix: "",
      quote_suffix: " in section two.",
      quote_start: 0,
      quote_end: 15,
    });

    ctrl.setQuoteSelection({ sectionKey: "sec-2", text: "section two" });
    ctrl.clearQuoteSelection();
    expect(ctrl.state.selectedQuote).toBeNull();

    ctrl.selectQuoteComment("sec-2", "c-q1");
    expect(ctrl.state.activeSection).toBe("sec-2");
    expect(ctrl.state.activeHighlightCommentId).toBe("c-q1");
  });
  it("saves a name typed beside the first comment, then posts the comment, with no prompt", async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "active",
        requires_passcode: false,
        unlocked: true,
        review: { id: "r1", title: "Doc", markdown: "# Doc", locked: false, expires_at: null, created_at: "2026-12-11T00:00:00Z", assets: [] },
        comments: [{ id: "c0", parent_id: null, section_key: "sec-1", author_name: "Ann", body: "Earlier", is_mine: false, created_at: "2026-12-11T01:00:00Z" }],
        viewer: { display_name: "", has_name: false },
      }))
      .mockResolvedValueOnce(jsonResponse(200, { viewer: { display_name: "Dee", has_name: true } }))
      .mockResolvedValueOnce(jsonResponse(201, {
        comment: { id: "c1", parent_id: null, section_key: "sec-1", author_name: "Dee", body: "Looks good", is_mine: true, created_at: "2026-12-11T02:00:00Z" },
        viewer: { display_name: "Dee", has_name: true },
      }));
    vi.stubGlobal("fetch", fetchMock);
    const ctrl = new ReviewViewerController("tok12345678901234567890", () => {});
    await ctrl.load();
    // the page opens on every comment, not on the first one's paragraph
    expect(ctrl.state.activeSection).toBeNull();

    ctrl.setDraftBody(null, "Looks good");
    const ok = await ctrl.submitComment("sec-1", "Looks good", null, "  Dee ");
    expect(ok).toBe(true);
    expect(ctrl.state.nicknamePrompt.open).toBe(false);
    expect(ctrl.state.viewer.display_name).toBe("Dee");
    expect(ctrl.state.comments.map((c) => c.id)).toEqual(["c0", "c1"]);
    expect(ctrl.state.draftCommentBody).toBe("");
    expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({ display_name: "Dee" });
    expect(JSON.parse(String(fetchMock.mock.calls[2][1]?.body))).toMatchObject({ section_key: "sec-1", body: "Looks good", display_name: "Dee" });
  });
});
