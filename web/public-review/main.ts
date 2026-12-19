import "virtual:public-review-palette";
import "../src/ui/share-tokens.css";
import "./style.css";
import en from "../src/i18n/locales/en/public-review.json";
import zh from "../src/i18n/locales/zh-Hans/public-review.json";
import ja from "../src/i18n/locales/ja/public-review.json";
import { resolveInviteToken } from "./api";
import {
  applyQuoteHighlights,
  extractSelectionQuote,
  renderReviewMarkdown,
  type RenderedSection,
  type SelectionQuote,
} from "./markdown";
import { ReviewViewerController, threadsForSection, type CommentThreadNode, type ReviewViewerState } from "./viewer";

// The public review page (/r/<token>, #25936; reworked in #29513): the frozen document in a readable column with each
// paragraph's comment count in the gutter, quotes drawn as one continuous highlight, and a side panel (a bottom sheet on
// a phone) that lists every comment or one paragraph's threads. A highlight leads to its comment and a comment's quote
// back to the text. The first comment asks for a name in place. The API calls are the controller's (viewer.ts).

const primary = navigator.language.split("-")[0];
const lang = primary === "zh" ? "zh-Hans" : primary === "ja" ? "ja" : "en";
const strings = lang === "zh-Hans" ? zh : lang === "ja" ? ja : en;
type Key = `public-review.${keyof typeof en}`;
const t = (key: Key, vars?: Record<string, string | number>) => {
  let out = strings[key.slice("public-review.".length) as keyof typeof en];
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replace(`{${k}}`, String(v));
    }
  }
  return out;
};

document.documentElement.lang = lang;
const scheme = matchMedia("(prefers-color-scheme: dark)");
const applyScheme = () => document.documentElement.classList.toggle("dark", scheme.matches);
applyScheme();
scheme.addEventListener("change", applyScheme);

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

const SVG_NS = "http://www.w3.org/2000/svg";
/** The few marks this page draws (the app's icon set's shapes, 24-unit strokes), built as DOM so the page needs no
 *  markup strings. */
const ICONS = {
  lock: [["rect", { x: "4", y: "11", width: "16", height: "10", rx: "2" }], ["path", { d: "M8 11V7a4 4 0 0 1 8 0v4" }]],
  clock: [["circle", { cx: "12", cy: "12", r: "9" }], ["path", { d: "M12 7v5l3 2" }]],
  ban: [["circle", { cx: "12", cy: "12", r: "9" }], ["path", { d: "M5.6 5.6l12.8 12.8" }]],
  alert: [["circle", { cx: "12", cy: "12", r: "9" }], ["path", { d: "M12 8v4.5M12 16h.01" }]],
  link: [["path", { d: "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1" }], ["path", { d: "M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" }]],
  x: [["path", { d: "M6 6l12 12M18 6L6 18" }]],
  chat: [["path", { d: "M20 12a8 8 0 0 1-11.6 7.1L4 20l1-4.1A8 8 0 1 1 20 12z" }]],
  reply: [["path", { d: "M9 14L4 9l5-5" }], ["path", { d: "M4 9h10a6 6 0 0 1 6 6v3" }]],
  check: [["path", { d: "M5 12.5l4.5 4.5L19 7.5" }]],
  back: [["path", { d: "M15 18l-6-6 6-6" }]],
  pencil: [["path", { d: "M4 20h4L19 9a2.8 2.8 0 0 0-4-4L4 16v4z" }]],
} satisfies Record<string, [string, Record<string, string>][]>;
function icon(name: keyof typeof ICONS, className = "review-icon"): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, "svg");
  for (const [k, v] of Object.entries({ viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", "stroke-width": "1.9", "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true", class: className })) svg.setAttribute(k, v);
  for (const [tag, attrs] of ICONS[name] as [string, Record<string, string>][]) {
    const shape = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) shape.setAttribute(k, v);
    svg.append(shape);
  }
  return svg;
}
function button(className: string, text?: string, ...children: Node[]): HTMLButtonElement {
  const b = el("button", className);
  b.type = "button";
  if (children.length) b.append(...children);
  if (text !== undefined) b.append(text);
  return b;
}

const root = document.querySelector<HTMLElement>("#viewer");
const match = /^\/r\/([A-Za-z0-9_-]{22,128})$/.exec(location.pathname);
const token = match?.[1] ?? "";
if (token) {
  resolveInviteToken(token);
}

let cachedReviewId = "";
let cachedSections: RenderedSection[] = [];
let activeDocEl: HTMLElement | null = null;
let pendingSelection: SelectionQuote | null = null;
/** Where to take the reader after the next render: a comment's text in the document, or its card in the panel. */
let pendingJump: { to: "text" | "card"; commentId: string } | { to: "section"; sectionKey: string } | null = null;
/** A phone's comment list, opened from the floating button (a paragraph's threads open by themselves). */
let overviewOpen = false;
/** The name typed in a composer, kept across renders until it is saved with the first comment. */
let draftName = "";
let lastPanelKey = "";
const PENDING_QUOTE = "__pending";

const NARROW = "(max-width: 60rem)";
const narrow = () => typeof matchMedia === "function" && matchMedia(NARROW).matches;
const reducedMotion = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
const touch = () => typeof matchMedia === "function" && matchMedia("(hover: none)").matches;

const controller = new ReviewViewerController(token, render);

// ── Selecting text: a small dark button over the selection ─────────────────
const selectionBar = el("div", "review-selection-bar");
selectionBar.hidden = true;
const selectionBtn = button("review-selection-btn", t("public-review.comment_selection"), icon("chat"));
selectionBtn.addEventListener("mousedown", (e) => {
  e.preventDefault();
});
selectionBtn.addEventListener("click", () => {
  if (!pendingSelection) return;
  const picked = pendingSelection;
  pendingSelection = null;
  selectionBar.hidden = true;
  window.getSelection()?.removeAllRanges();
  overviewOpen = false;
  controller.setQuoteSelection(picked);
  focusComposer();
});
selectionBar.append(selectionBtn);
if (document.body) {
  document.body.append(selectionBar);
}

function hideSelectionBar() {
  pendingSelection = null;
  selectionBar.hidden = true;
}

function positionSelectionBar(range: Range) {
  selectionBar.hidden = false;
  const rects = typeof range.getClientRects === "function" ? Array.from(range.getClientRects()).filter((r) => r.width > 0) : [];
  const rect = typeof range.getBoundingClientRect === "function" ? range.getBoundingClientRect() : null;
  if (rect && (rect.width > 0 || rect.height > 0)) {
    const width = selectionBar.offsetWidth || 120;
    const height = selectionBar.offsetHeight || 36;
    // a phone's own copy menu sits over the selection: go under its last line there; elsewhere over its first line
    const below = touch();
    const anchor = below ? rects[rects.length - 1] ?? rect : rects[0] ?? rect;
    const center = below ? anchor.right : anchor.left + anchor.width / 2;
    const left = Math.max(8, Math.min(window.innerWidth - width - 8, center - width / 2));
    let top = below ? anchor.bottom + 10 : anchor.top - height - 8;
    if (!below && top < 8) top = anchor.bottom + 8;
    selectionBar.style.left = `${left}px`;
    selectionBar.style.top = `${Math.min(window.innerHeight - height - 8, top)}px`;
    selectionBar.classList.remove("review-selection-bar-fallback");
  } else {
    selectionBar.style.left = "";
    selectionBar.style.top = "";
    selectionBar.classList.add("review-selection-bar-fallback");
  }
}

function syncSelectionBar() {
  if (!activeDocEl || controller.state.phase !== "ready" || controller.state.review?.locked) {
    hideSelectionBar();
    return;
  }
  const sel = window.getSelection();
  const quote = extractSelectionQuote(activeDocEl, sel);
  if (!quote || !sel || sel.rangeCount === 0) {
    hideSelectionBar();
    return;
  }
  pendingSelection = quote;
  positionSelectionBar(sel.getRangeAt(0));
}

document.addEventListener("selectionchange", () => {
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed) {
    hideSelectionBar();
  } else if (touch()) {
    // a phone selects with handles, never a mouseup: follow the selection as it changes
    syncSelectionBar();
  }
});
window.addEventListener("scroll", () => { if (!selectionBar.hidden) hideSelectionBar(); }, { passive: true });
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!selectionBar.hidden) { hideSelectionBar(); return; }
  if (controller.state.nicknamePrompt.open) { controller.closeNicknameModal(); return; }
  if (narrow() && (controller.state.activeSection || overviewOpen)) {
    overviewOpen = false;
    controller.selectSection(null);
  }
});

function formatDate(iso: string): string {
  const d = new Date(iso);
  if (!Number.isFinite(d.getTime())) return iso;
  return new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "short" }).format(d);
}
const shortFormat = new Intl.DateTimeFormat(lang, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
function shortTime(iso: string): string {
  const d = new Date(iso);
  return Number.isFinite(d.getTime()) ? shortFormat.format(d) : iso;
}

function flash(node: Element | null | undefined) {
  if (!node) return;
  node.classList.remove("review-flash");
  void (node as HTMLElement).offsetWidth;
  node.classList.add("review-flash");
  window.setTimeout(() => node.classList.remove("review-flash"), 1400);
}
function scrollTo(node: Element | null | undefined, block: ScrollLogicalPosition = "center") {
  if (node && typeof (node as HTMLElement).scrollIntoView === "function") {
    (node as HTMLElement).scrollIntoView({ block, behavior: reducedMotion() ? "auto" : "smooth" });
  }
}
function focusComposer() {
  queueMicrotask(() => root?.querySelector<HTMLTextAreaElement>(".review-composer-new textarea")?.focus({ preventScroll: true }));
}

/** Top-level threads of every section, in the document's order. */
function allThreads(state: ReviewViewerState): CommentThreadNode[] {
  return cachedSections.flatMap((sec) => threadsForSection(state.comments, sec.sectionKey));
}

function render(state: ReviewViewerState) {
  if (!root) return;
  const panelScroll = root.querySelector<HTMLElement>(".review-panel-body")?.scrollTop ?? 0;
  const masthead = el("header", "review-masthead");

  if (state.phase === "ready" && state.review) {
    const rev = state.review;
    document.title = `${rev.title} · Persona`;
    const head = el("div", "review-masthead-main");
    head.append(el("div", "review-eyebrow", t("public-review.eyebrow")), el("h1", "review-title", rev.title));
    const meta = el("div", "review-meta");
    meta.append(el("span", "review-badge", t("public-review.frozen")));
    if (rev.locked) {
      const locked = el("span", "review-badge review-badge-locked");
      locked.append(icon("lock"), t("public-review.locked_badge"));
      meta.append(locked);
    }
    meta.append(el("span", "review-meta-item", rev.expires_at ? t("public-review.expires", { date: formatDate(rev.expires_at) }) : t("public-review.no_expiry")));
    head.append(meta);
    masthead.append(head, renderWho(state));

    if (cachedReviewId !== rev.id) {
      cachedReviewId = rev.id;
      cachedSections = renderReviewMarkdown(rev.markdown, {
        token,
        assets: rev.assets ?? [],
        blockedImageText: (alt) => t("public-review.external_image_blocked", { alt: alt || t("public-review.external_image_unnamed") }),
      });
    }

    const layout = el("div", "review-layout");
    const docCol = el("article", "review-doc");
    activeDocEl = docCol;
    if (rev.locked) {
      hideSelectionBar();
      const banner = el("div", "review-locked-banner");
      banner.setAttribute("role", "note");
      banner.append(icon("lock"), el("span", undefined, t("public-review.locked_banner")));
      docCol.append(banner);
    } else {
      docCol.addEventListener("mouseup", syncSelectionBar);
      docCol.addEventListener("keyup", syncSelectionBar);
      // a touch screen shows a paragraph's comment button once the paragraph is tapped, not beside every paragraph
      docCol.addEventListener("click", (e) => {
        if (!touch()) return;
        const block = (e.target as Element | null)?.closest?.(".review-block");
        docCol.querySelectorAll(".review-block-peek").forEach((b) => b !== block && b.classList.remove("review-block-peek"));
        block?.classList.add("review-block-peek");
      });
    }

    const counts = new Map<string, number>();
    const quotesBySection = new Map<string, ReviewViewerState["comments"]>();
    for (const c of state.comments) {
      counts.set(c.section_key, (counts.get(c.section_key) ?? 0) + 1);
      if (c.quote_text) {
        const list = quotesBySection.get(c.section_key) ?? [];
        list.push(c);
        quotesBySection.set(c.section_key, list);
      }
    }

    for (const sec of cachedSections) {
      const count = counts.get(sec.sectionKey) ?? 0;
      const isActive = state.activeSection === sec.sectionKey;
      const indentCls = sec.indentLevel ? ` review-block-indent-${Math.min(2, sec.indentLevel)}` : "";
      const row = el("div", `review-block${indentCls}${isActive ? " review-block-active" : ""}`);
      row.dataset.sectionKey = sec.sectionKey;
      row.dataset.tag = sec.element.tagName.toLowerCase();

      const bodyWrap = el("div", "review-block-body");
      if (sec.element.tagName === "TABLE") {
        const tableWrap = el("div", "review-table-wrap");
        tableWrap.append(sec.element);
        bodyWrap.append(tableWrap);
      } else {
        bodyWrap.append(sec.element);
      }
      const pending = state.selectedQuote?.sectionKey === sec.sectionKey ? state.selectedQuote : null;
      applyQuoteHighlights(
        bodyWrap,
        [
          // the words being commented on, marked while the comment is written
          ...(pending ? [{ commentId: PENDING_QUOTE, quoteText: pending.text, quoteStart: pending.start, quoteEnd: pending.end, active: true }] : []),
          ...(quotesBySection.get(sec.sectionKey) ?? []).map((c) => ({
            commentId: c.id,
            quoteText: c.quote_text!,
            quoteStart: c.quote_start,
            quoteEnd: c.quote_end,
            active: state.activeHighlightCommentId === c.id,
          })),
        ],
        (commentId) => {
          if (commentId === PENDING_QUOTE) return;
          overviewOpen = false;
          pendingJump = { to: "card", commentId };
          controller.selectQuoteComment(sec.sectionKey, commentId);
        },
      );

      const anchorBtn = button(`review-anchor-btn${count > 0 ? " review-anchor-btn-has" : ""}`, count > 0 ? String(count) : undefined, icon("chat"));
      anchorBtn.setAttribute("aria-label", `${count > 0 ? t("public-review.comments_count", { count }) : t("public-review.comment_anchor")}: ${sec.label}`);
      anchorBtn.title = count > 0 ? t("public-review.comments_count", { count }) : t("public-review.comment_anchor");
      anchorBtn.setAttribute("aria-expanded", String(isActive));
      anchorBtn.addEventListener("click", () => {
        overviewOpen = false;
        const opening = state.activeSection !== sec.sectionKey;
        controller.selectSection(opening ? sec.sectionKey : null);
        if (opening && count === 0 && !rev.locked) focusComposer();
      });

      row.append(bodyWrap, anchorBtn);
      docCol.append(row);
    }

    layout.append(docCol, renderPanel(state));
    const nodes: HTMLElement[] = [masthead, layout, el("footer", "review-footer", t("public-review.footer_note"))];
    const sheetOpen = narrow() && Boolean(state.activeSection || overviewOpen);
    if (sheetOpen) {
      const backdrop = el("div", "review-sheet-backdrop");
      backdrop.addEventListener("click", () => {
        overviewOpen = false;
        controller.selectSection(null);
      });
      nodes.push(backdrop);
    } else if (narrow()) {
      nodes.push(renderFloatingCount(state));
    }
    root.replaceChildren(...nodes);
    document.documentElement.classList.toggle("review-sheet-open", sheetOpen);

    const panelKey = `${state.activeSection ?? ""}|${overviewOpen}`;
    const panelBody = root.querySelector<HTMLElement>(".review-panel-body");
    if (panelBody && panelKey === lastPanelKey) panelBody.scrollTop = panelScroll;
    lastPanelKey = panelKey;

    const jump = pendingJump;
    pendingJump = null;
    if (jump?.to === "card") {
      const card = root.querySelector(`.review-thread[data-comment-id="${CSS.escape(jump.commentId)}"]`);
      scrollTo(card, "nearest");
      flash(card);
    } else if (jump?.to === "text") {
      const marks = Array.from(docCol.querySelectorAll(`mark[data-comment-id="${CSS.escape(jump.commentId)}"]`));
      const target = marks[0] ?? null;
      if (target) {
        scrollTo(target);
        marks.forEach(flash);
      } else {
        const block = root.querySelector(`.review-block[data-section-key="${CSS.escape(controller.state.activeSection ?? "")}"]`);
        scrollTo(block);
        flash(block);
      }
    } else if (jump?.to === "section") {
      const block = root.querySelector(`.review-block[data-section-key="${CSS.escape(jump.sectionKey)}"]`);
      scrollTo(block);
      flash(block);
    }
    return;
  }

  activeDocEl = null;
  hideSelectionBar();
  document.documentElement.classList.remove("review-sheet-open");
  document.title = `${t("public-review.title")} · Persona`;
  const head = el("div", "review-masthead-main");
  head.append(el("div", "review-eyebrow", t("public-review.eyebrow")), el("h1", "review-title", t("public-review.title")));
  masthead.append(head);

  const box = el("section", "review-state");
  const mark = el("span", "review-state-mark");
  box.append(mark);
  if (state.phase === "passcode") {
    mark.append(icon("lock"));
    box.append(el("h2", "review-state-title", t("public-review.passcode_title")));
    box.append(el("p", "review-hint", t("public-review.passcode_help")));
    const form = el("form", "review-form review-passcode-form");
    const input = el("input", "review-input");
    input.type = "password";
    input.placeholder = t("public-review.passcode_placeholder");
    input.autocomplete = "off";
    const submit = el("button", "review-btn review-btn-primary", t("public-review.unlock"));
    submit.type = "submit";
    submit.disabled = state.busy;
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      void controller.unlock(input.value);
    });
    const row = el("div", "review-passcode-row");
    row.append(input, submit);
    form.append(row);
    if (state.errorCode === "invalid_passcode" || state.errorCode === "rate_limited") {
      input.setAttribute("aria-invalid", "true");
      form.append(el("p", "review-error", t(`public-review.${state.errorCode}`)));
    }
    box.append(form);
    queueMicrotask(() => input.focus());
  } else {
    box.setAttribute("role", "status");
    const phaseKey = state.phase === "expired" || state.phase === "revoked" || state.phase === "error" || state.phase === "loading"
      ? state.phase
      : "unavailable";
    if (phaseKey === "loading") {
      mark.className = "review-state-mark review-state-loading";
    } else {
      mark.append(icon(phaseKey === "expired" ? "clock" : phaseKey === "revoked" ? "ban" : phaseKey === "error" ? "alert" : "link"));
      if (phaseKey === "error") mark.classList.add("review-state-mark-error");
    }
    box.append(el("h2", "review-state-title", t(`public-review.${phaseKey}`)));
    if (phaseKey !== "loading") {
      box.append(el("p", "review-hint", t(`public-review.${phaseKey}_help`)));
    }
    if (phaseKey === "error") {
      const retry = el("button", "review-btn", t("public-review.retry"));
      retry.type = "button";
      retry.disabled = state.busy;
      retry.addEventListener("click", () => void controller.load());
      box.append(retry);
    }
  }

  root.replaceChildren(masthead, box, el("footer", "review-footer", t("public-review.footer_note")));
}

/** Who you are on this page: your name and the invite it came with, and where to change it (a light popover). */
function renderWho(state: ReviewViewerState): HTMLElement {
  const who = el("div", "review-who");
  if (state.viewer.invited_as) {
    who.append(el("span", "review-badge review-badge-invite", t("public-review.invited_as", { label: state.viewer.invited_as })));
  }
  const edit = state.viewer.has_name
    ? button("review-btn review-btn-quiet review-who-name", t("public-review.reviewer_label", { name: state.viewer.display_name }), icon("pencil"))
    : button("review-btn review-btn-quiet", t("public-review.reviewer_unset"));
  edit.title = t("public-review.edit_name");
  edit.setAttribute("aria-haspopup", "dialog");
  edit.setAttribute("aria-expanded", String(state.nicknamePrompt.open));
  edit.addEventListener("click", () => (state.nicknamePrompt.open ? controller.closeNicknameModal() : controller.openNicknameModal()));
  who.append(edit);
  if (state.nicknamePrompt.open) who.append(renderNamePopover(state));
  return who;
}

function renderNamePopover(state: ReviewViewerState): HTMLElement {
  const pop = el("div", "review-name-pop");
  pop.setAttribute("role", "dialog");
  pop.setAttribute("aria-label", t("public-review.nickname_title"));
  const form = el("form", "review-form");
  const input = el("input", "review-input");
  input.type = "text";
  input.maxLength = 40;
  input.value = state.viewer.display_name || draftName;
  input.placeholder = t("public-review.nickname_placeholder");
  input.setAttribute("aria-label", t("public-review.nickname_title"));
  const row = el("div", "review-actions");
  const cancel = button("review-btn review-btn-quiet", t("public-review.cancel"));
  cancel.addEventListener("click", () => controller.closeNicknameModal());
  const save = el("button", "review-btn review-btn-primary", t("public-review.save_name"));
  save.type = "submit";
  save.disabled = state.busy;
  row.append(cancel, save);
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    void controller.saveNickname(input.value);
  });
  form.append(el("p", "review-hint", t("public-review.nickname_help")), input, row);
  pop.append(form);
  queueMicrotask(() => input.focus());
  return pop;
}

/** A phone's way into the comments when no paragraph is open. */
function renderFloatingCount(state: ReviewViewerState): HTMLElement {
  const roots = state.comments.filter((c) => !c.parent_id).length;
  const fab = button("review-fab", roots ? t("public-review.comments_count", { count: state.comments.length }) : t("public-review.all_comments"), icon("chat"));
  fab.addEventListener("click", () => {
    overviewOpen = true;
    render(controller.state);
  });
  return fab;
}

function renderPanel(state: ReviewViewerState): HTMLElement {
  const activeKey = state.activeSection;
  const activeSec = activeKey ? cachedSections.find((s) => s.sectionKey === activeKey) : undefined;
  const isNarrow = narrow();
  const aside = el("aside", `review-panel${isNarrow ? " review-sheet" : ""}${isNarrow && !activeSec && !overviewOpen ? " review-sheet-closed" : ""}`);
  aside.setAttribute("aria-label", t("public-review.comments_heading"));
  const head = el("div", "review-panel-head");
  const body = el("div", "review-panel-body");
  if (isNarrow) aside.append(el("div", "review-sheet-handle"));

  const close = button("review-icon-btn");
  close.setAttribute("aria-label", t("public-review.close_panel"));
  close.title = t("public-review.close_panel");
  close.append(icon("x"));
  close.addEventListener("click", () => {
    overviewOpen = false;
    controller.selectSection(null);
  });

  if (!activeKey || !activeSec) {
    // Every comment, in the document's order: what people said and where, one tap from the paragraph.
    const roots = allThreads(state);
    const title = el("h2", "review-panel-title", t("public-review.all_comments"));
    if (state.comments.length) title.append(el("span", "review-count", String(state.comments.length)));
    head.append(title);
    if (isNarrow) head.append(close);
    if (!roots.length) {
      const empty = el("div", "review-empty");
      empty.append(icon("chat", "review-empty-icon"), el("p", "review-empty-title", t("public-review.no_comments_yet")));
      if (!state.review?.locked) empty.append(el("p", "review-hint", t("public-review.start_hint")));
      body.append(empty);
    } else {
      if (!state.review?.locked) body.append(el("p", "review-hint review-panel-hint", t("public-review.start_hint")));
      const list = el("div", "review-overview");
      for (const node of roots) list.append(renderOverviewItem(node));
      body.append(list);
    }
    aside.append(head, body);
    return aside;
  }

  const back = button("review-panel-back", t("public-review.all_comments"), icon("back"));
  back.addEventListener("click", () => {
    overviewOpen = isNarrow;
    controller.selectSection(null);
  });
  head.append(back);
  if (isNarrow) head.append(close);

  const excerpt = button("review-panel-excerpt", activeSec.label);
  excerpt.title = activeSec.label;
  excerpt.addEventListener("click", () => {
    pendingJump = { to: "section", sectionKey: activeSec.sectionKey };
    render(controller.state);
  });

  const threads = threadsForSection(state.comments, activeKey);
  const list = el("div", "review-thread-list");
  if (!threads.length) {
    list.append(el("p", "review-hint review-thread-empty", t("public-review.no_comments_section")));
  }
  for (const thread of threads) list.append(renderThread(thread, state));
  body.append(excerpt, list);
  aside.append(head, body);

  if (state.review?.locked) {
    const note = el("p", "review-hint review-panel-locked");
    note.append(icon("lock"), t("public-review.locked_banner"));
    aside.append(note);
  } else if (!state.replyToId || !threads.some((th) => th.comment.id === state.replyToId)) {
    aside.append(renderComposer(activeKey, null, null, state));
  }
  return aside;
}

function renderOverviewItem(node: CommentThreadNode): HTMLElement {
  const c = node.comment;
  const sec = cachedSections.find((s) => s.sectionKey === c.section_key);
  const item = button("review-overview-item");
  item.dataset.commentId = c.id;
  const top = el("span", "review-c-head");
  top.append(el("span", "review-c-author", c.author_name), el("span", "review-c-time", shortTime(c.created_at)));
  if (c.resolution_status && c.resolution_status !== "open") {
    top.append(el("span", `review-badge review-badge-res-${c.resolution_status}`, t(`public-review.resolution_${c.resolution_status}` as Key)));
  }
  item.append(top);
  item.append(el("span", "review-overview-where", c.quote_text ? c.quote_text : sec?.label ?? ""));
  item.append(el("span", "review-overview-body", c.body));
  if (node.replies.length) {
    const more = el("span", "review-overview-replies");
    more.append(icon("reply"), t("public-review.replies_count", { count: node.replies.length }));
    item.append(more);
  }
  item.addEventListener("click", () => {
    overviewOpen = false;
    pendingJump = { to: "text", commentId: c.id };
    controller.selectQuoteComment(c.section_key, c.id);
  });
  return item;
}

function renderThread(node: CommentThreadNode, state: ReviewViewerState): HTMLElement {
  const c = node.comment;
  const active = state.activeHighlightCommentId === c.id;
  const card = el("div", `review-thread${active ? " review-thread-active" : ""}`);
  card.dataset.commentId = c.id;
  card.append(renderCommentHead(c, true));

  if (c.quote_text) {
    // the quoted words as one line (more of them once the comment is the one in focus); a tap shows them in the text
    const quote = button("review-c-quote", c.quote_text);
    quote.title = t("public-review.show_in_text");
    quote.addEventListener("click", () => {
      pendingJump = { to: "text", commentId: c.id };
      controller.selectQuoteComment(c.section_key, c.id);
    });
    card.append(quote);
  }
  card.append(el("div", "review-c-body", c.body));
  if (c.resolution_note) {
    const note = el("div", "review-c-note");
    note.append(icon("check"), el("span", undefined, c.resolution_note));
    card.append(note);
  }

  if (node.replies.length) {
    const replies = el("div", "review-c-replies");
    for (const r of node.replies) {
      const reply = el("div", "review-c-reply");
      reply.dataset.commentId = r.id;
      reply.append(renderCommentHead(r, false), el("div", "review-c-body", r.body));
      replies.append(reply);
    }
    card.append(replies);
  }

  if (!state.review?.locked) {
    if (state.replyToId === c.id) {
      card.append(renderComposer(c.section_key, c.id, c.author_name, state));
    } else {
      const reply = button("review-btn review-btn-quiet review-c-reply-btn", t("public-review.reply"), icon("reply"));
      reply.addEventListener("click", () => {
        controller.setReplyTo(c.id);
        queueMicrotask(() => root?.querySelector<HTMLTextAreaElement>(`.review-thread[data-comment-id="${CSS.escape(c.id)}"] textarea`)?.focus());
      });
      card.append(reply);
    }
  }
  return card;
}

function renderCommentHead(c: ReviewViewerState["comments"][number], top: boolean): HTMLElement {
  const head = el("div", "review-c-head");
  head.append(el("span", "review-c-author", c.author_name));
  if (c.author_role === "owner") head.append(el("span", "review-badge review-badge-owner", t("public-review.owner_badge")));
  if (c.invite_label && c.invite_label !== c.author_name) head.append(el("span", "review-badge review-badge-invite", c.invite_label));
  if (c.is_mine) head.append(el("span", "review-badge review-badge-mine", t("public-review.mine")));
  head.append(el("span", "review-c-time", shortTime(c.created_at)));
  if (top && c.resolution_status && c.resolution_status !== "open") {
    head.append(el("span", `review-badge review-badge-res-${c.resolution_status}`, t(`public-review.resolution_${c.resolution_status}` as Key)));
  }
  return head;
}

/** A new comment (at the panel's foot) or a reply (in its thread): the quoted words, your name the first time, the
 *  text, and one solid button. Ctrl or ⌘ with Enter sends it. */
function renderComposer(sectionKey: string, parentId: string | null, replyAuthor: string | null, state: ReviewViewerState): HTMLElement {
  const form = el("form", `review-composer${parentId ? " review-composer-reply" : " review-composer-new"}`);
  if (!parentId && state.selectedQuote?.sectionKey === sectionKey) {
    const chip = el("div", "review-quote-chip");
    chip.append(el("span", "review-quote-chip-text", state.selectedQuote.text));
    const remove = button("review-icon-btn review-quote-chip-remove");
    remove.setAttribute("aria-label", t("public-review.remove_quote"));
    remove.title = t("public-review.remove_quote");
    remove.append(icon("x"));
    remove.addEventListener("click", () => controller.clearQuoteSelection());
    chip.append(remove);
    form.append(chip);
  }
  let nameInput: HTMLInputElement | null = null;
  if (!state.viewer.has_name) {
    nameInput = el("input", "review-composer-name");
    nameInput.type = "text";
    nameInput.maxLength = 40;
    nameInput.value = draftName;
    nameInput.placeholder = t("public-review.name_placeholder");
    nameInput.setAttribute("aria-label", t("public-review.name_placeholder"));
    nameInput.autocomplete = "name";
    nameInput.addEventListener("input", () => {
      draftName = nameInput!.value;
      nameInput!.removeAttribute("aria-invalid");
    });
    form.append(nameInput);
  }
  const textarea = el("textarea", "review-composer-text");
  textarea.placeholder = parentId ? t("public-review.replying_to", { name: replyAuthor ?? "" }) : t("public-review.comment_placeholder");
  textarea.setAttribute("aria-label", textarea.placeholder);
  textarea.maxLength = 4000;
  textarea.rows = parentId ? 2 : 3;
  textarea.value = parentId ? state.draftReplyBody : state.draftCommentBody;
  const grow = () => {
    textarea.style.height = "auto";
    textarea.style.height = `${Math.min(textarea.scrollHeight, 240)}px`;
  };
  textarea.addEventListener("input", () => {
    controller.setDraftBody(parentId, textarea.value);
    send.disabled = state.busy || !textarea.value.trim();
    grow();
  });
  textarea.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !e.isComposing) {
      e.preventDefault();
      form.requestSubmit();
    }
  });
  queueMicrotask(grow);

  const row = el("div", "review-actions");
  if (state.errorCode === "display_name_required" || (nameInput && state.errorCode === "name_missing")) {
    row.append(el("p", "review-error review-actions-note", t("public-review.name_required")));
  } else if (state.errorCode && state.errorCode !== "locked" && !parentId) {
    row.append(el("p", "review-error review-actions-note", t("public-review.error_help")));
  }
  if (parentId) {
    const cancel = button("review-btn review-btn-quiet", t("public-review.cancel"));
    cancel.addEventListener("click", () => controller.setReplyTo(null));
    row.append(cancel);
  }
  const send = el("button", "review-btn review-btn-primary", t(parentId ? "public-review.submit" : "public-review.add_comment"));
  send.type = "submit";
  send.disabled = state.busy || !textarea.value.trim();
  row.append(send);
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    if (!textarea.value.trim()) return;
    const name = nameInput?.value.trim() ?? "";
    if (nameInput && !name) {
      nameInput.setAttribute("aria-invalid", "true");
      nameInput.focus();
      return;
    }
    void controller.submitComment(sectionKey, textarea.value, parentId, name || undefined).then((ok) => {
      if (ok) {
        draftName = "";
        textarea.value = "";
      }
    });
  });
  form.append(textarea, row);
  return form;
}

let wasNarrow = narrow();
window.addEventListener("resize", () => {
  if (narrow() !== wasNarrow) {
    wasNarrow = narrow();
    overviewOpen = false;
    render(controller.state);
  }
});

if (root) {
  if (token) {
    render(controller.state);
    void controller.load();
  } else {
    render({ ...controller.state, phase: "unavailable" });
  }
}
