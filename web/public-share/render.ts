// DOM builders for the public read-only conversation share page.
// Zero raw HTML strings, zero inline styles, fully CSP-compliant.
import type { PublicLang, Translator } from "./i18n";
import { arrowToBottomIcon, arrowToTopIcon, brandMarkIcon, checkIcon, chevronIcon, linkIcon, toolsIcon } from "./icons";
import { renderMarkdown } from "./markdown";
import { formatToolSummary } from "./tool-format";
import type { Execution, PublicShareMessage, PublicSharePage } from "./types";

const AGENT_LABELS: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  agy: "Antigravity",
  opencode: "OpenCode",
  pi: "pi",
};

const TRUNCATE_LINES = 8;
const TRUNCATE_CHARS = 480;

export function element<K extends keyof HTMLElementTagNameMap>(tag: K, value?: string, className?: string): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  if (value !== undefined) el.textContent = value;
  if (className) el.className = className;
  return el;
}

export function messageAnchorId(messageId: string): string {
  return `msg-${messageId.replace(/[^A-Za-z0-9_-]/g, "_")}`;
}

export function parseMessageHash(hash: string): string | null {
  const raw = hash.startsWith("#") ? hash.slice(1) : hash;
  if (!raw.startsWith("msg-")) return null;
  const id = raw.slice(4).trim();
  return id || null;
}

/** The source name without the model suffix — the name part of the header badge. */
export function formatAgentName(page: Pick<PublicSharePage, "agent" | "agent_label">): string {
  return page.agent_label?.trim()
    || (page.agent ? AGENT_LABELS[page.agent.trim().toLowerCase()] ?? page.agent.trim() : "");
}

export function formatAgentDisplay(page: Pick<PublicSharePage, "agent" | "agent_label" | "model">): string | null {
  const label = formatAgentName(page);
  const model = page.model?.trim() || "";
  if (label && model) return `${label} · ${model}`;
  return label || model || null;
}

/**
 * The visible speaker name for one message.
 *
 * The server sends the authoritative `target_kind`. An assistant-conversation share
 * is named with the same header name (`agent_label`, mapped runtime, then the brand
 * "Persona"). An Agent-session share keeps the generic role word ("Agent" and its
 * translations), even when the header names the runtime ("Claude Code · …").
 *
 * Older hubs omit `target_kind`. Absence of the runtime `agent` id is not evidence of
 * an assistant share: Agent shares created before metadata existed, or whose session
 * metadata was unavailable, also lack it — and an Agent share may carry `agent_label`
 * without `agent`. So with no explicit assistant kind we fail safe to the generic word.
 * The owner's messages are always "You".
 */
export function speakerLabel(
  page: Pick<PublicSharePage, "agent" | "agent_label" | "target_kind"> | null | undefined,
  role: PublicShareMessage["role"],
  t: Translator,
): string {
  if (role === "user") return t("public-share.user");
  if (page?.target_kind === "assistant") return formatAgentName(page) || t("public-share.brand");
  return t("public-share.assistant");
}

/** The per-message speaker labels for a whole page, resolved once for the thread. */
export function speakerLabels(page: PublicSharePage, t: Translator): { user: string; assistant: string } {
  return { user: t("public-share.user"), assistant: speakerLabel(page, "assistant", t) };
}

function formatDate(iso: string, lang: PublicLang): string {
  try {
    return new Intl.DateTimeFormat(lang, { dateStyle: "medium" }).format(new Date(iso));
  } catch {
    return iso;
  }
}

/**
 * Items in a row with a "·" between each two (style.css `.share-dots`). Each item after the first draws its own dot, so
 * only items that are there get one, and the box the row sits in clips the dot of whichever item starts a line: a
 * wrapped line neither ends nor starts with a dot. Each item is wrapped, so a pill's dot is drawn outside the pill.
 */
export function dottedRow(items: HTMLElement[], className = ""): HTMLElement {
  const row = element("div", undefined, className ? `share-dots ${className}` : "share-dots");
  for (const item of items) {
    const cell = element("span", undefined, "share-dot-item");
    cell.append(item);
    row.append(cell);
  }
  return row;
}

export function headerView(page: PublicSharePage | null, lang: PublicLang, t: Translator): HTMLElement {
  const header = element("header", undefined, "share-header");
  const inner = element("div", undefined, "share-header-inner");
  const titleText = page?.title?.trim() || t("public-share.title");
  inner.append(element("h1", titleText, "share-title"));

  if (page) {
    const meta = element("div", undefined, "share-header-meta");
    const items: HTMLElement[] = [];

    const agentModel = formatAgentDisplay(page);
    const sourceBadge = element("span", undefined, "share-meta-badge");
    sourceBadge.append(brandMarkIcon("share-brand-mark share-meta-brand-mark"), element("span", agentModel || t("public-share.brand")));
    items.push(sourceBadge);
    if (page.created_at) {
      const timeEl = element("time", formatDate(page.created_at, lang), "share-meta-item");
      timeEl.dateTime = page.created_at;
      items.push(timeEl);
    }
    const count = page.total_messages ?? page.messages.length;
    items.push(element("span", t("public-share.messages", { count }), "share-meta-item"));

    meta.append(dottedRow(items));
    inner.append(meta);
  }

  header.append(inner);
  return header;
}

export function edgeLoaderView(
  direction: "older" | "newer",
  loading: boolean,
  disabled: boolean,
  t: Translator,
  onClick: () => void,
): HTMLElement {
  const wrap = element("div", undefined, `share-edge-loader share-edge-${direction}`);
  const labelKey =
    direction === "older"
      ? loading
        ? "public-share.loading_older"
        : "public-share.load_older"
      : loading
        ? "public-share.loading_newer"
        : "public-share.load_newer";
  const btn = element("button", t(labelKey), "share-edge-btn");
  btn.type = "button";
  btn.disabled = loading || disabled;
  if (loading) {
    btn.setAttribute("aria-busy", "true");
  }
  btn.addEventListener("click", onClick);
  wrap.append(btn);
  return wrap;
}

export interface JumpControls {
  nav: HTMLElement;
  startBtn: HTMLButtonElement;
  latestBtn: HTMLButtonElement;
}

export function jumpControlsView(
  t: Translator,
  onJumpStart: () => void,
  onJumpLatest: () => void,
): JumpControls {
  const nav = element("nav", undefined, "share-jump-nav");
  nav.setAttribute("aria-label", `${t("public-share.jump_to_start")} / ${t("public-share.jump_to_latest")}`);

  const startBtn = element("button", undefined, "share-jump-btn share-jump-start");
  startBtn.type = "button";
  startBtn.setAttribute("aria-label", t("public-share.jump_to_start"));
  startBtn.title = t("public-share.jump_to_start");
  startBtn.append(arrowToTopIcon(), element("span", t("public-share.jump_to_start"), "share-jump-label"));
  startBtn.addEventListener("click", onJumpStart);

  const latestBtn = element("button", undefined, "share-jump-btn share-jump-latest");
  latestBtn.type = "button";
  latestBtn.setAttribute("aria-label", t("public-share.jump_to_latest"));
  latestBtn.title = t("public-share.jump_to_latest");
  latestBtn.append(arrowToBottomIcon(), element("span", t("public-share.jump_to_latest"), "share-jump-label"));
  latestBtn.addEventListener("click", onJumpLatest);

  nav.append(startBtn, latestBtn);
  return { nav, startBtn, latestBtn };
}

/**
 * The page's footer: the brand, "Read-only snapshot" and the expiry when the link has one, in a dotted row. Its class
 * names are its own (`share-page-footer…`): the Share dialog's `.share-footer` rules come in with share-tokens.css and
 * must not lay it out.
 */
export function footerView(page: PublicSharePage | null, lang: PublicLang, t: Translator): HTMLElement {
  const footer = element("footer", undefined, page ? "share-page-footer" : "share-page-footer share-page-footer-minimal");
  const brand = element("span", undefined, "share-page-footer-brand");
  brand.append(brandMarkIcon(), element("span", t("public-share.brand")));
  const items: HTMLElement[] = [brand];
  if (page) {
    items.push(element("span", t("public-share.readonly_snapshot")));
    if (page.expires_at) {
      items.push(element("span", t("public-share.expires", { date: formatDate(page.expires_at, lang) }), "share-page-footer-expiry"));
    }
  }
  footer.append(dottedRow(items, "share-page-footer-items"));
  return footer;
}

function truncateText(raw: string): { preview: string; truncated: boolean } {
  const lines = raw.split("\n");
  const overLines = lines.length > TRUNCATE_LINES;
  const overChars = raw.length > TRUNCATE_CHARS;
  if (!overLines && !overChars) {
    return { preview: raw, truncated: false };
  }
  let preview = overLines ? lines.slice(0, TRUNCATE_LINES).join("\n") : raw;
  if (preview.length > TRUNCATE_CHARS) {
    preview = preview.slice(0, TRUNCATE_CHARS);
  }
  return { preview: `${preview.trimEnd()}…`, truncated: true };
}

function truncatedCodeBlock(raw: string, t: Translator): HTMLElement {
  const wrap = element("div", undefined, "share-tool-code-wrap");
  const pre = element("pre", undefined, "share-tool-pre");
  const code = element("code");
  const { preview, truncated } = truncateText(raw);
  code.textContent = preview;
  pre.append(code);
  wrap.append(pre);

  if (truncated) {
    let expanded = false;
    const toggle = element("button", t("ui-disclosure.full_text"), "share-tool-toggle");
    toggle.type = "button";
    toggle.setAttribute("aria-expanded", "false");
    toggle.addEventListener("click", () => {
      expanded = !expanded;
      code.textContent = expanded ? raw : preview;
      toggle.textContent = expanded ? t("ui-disclosure.show_less") : t("ui-disclosure.full_text");
      toggle.setAttribute("aria-expanded", String(expanded));
      wrap.classList.toggle("is-expanded", expanded);
    });
    wrap.append(toggle);
  }
  return wrap;
}

export function workSummaryLabel(execution: readonly Execution[], t: Translator): string {
  const toolCount = execution.filter((item) => item.kind === "tool").length;
  if (toolCount > 0) {
    return t("public-share.used_tools", { count: toolCount });
  }
  return t("public-share.work_steps", { count: execution.length });
}

function executionDisclosure(
  execution: readonly Execution[],
  t: Translator,
  open: boolean,
  onToggle?: (isOpen: boolean) => void,
  highlight?: boolean,
): HTMLDetailsElement {
  const details = element("details", undefined, "share-work");
  details.open = open;

  const summary = element("summary", undefined, "share-work-summary");
  summary.setAttribute("role", "button");
  summary.setAttribute("aria-expanded", String(open));
  summary.append(chevronIcon(), toolsIcon("share-icon share-work-icon"), element("span", workSummaryLabel(execution, t), "share-work-label"));
  details.append(summary);

  details.addEventListener("toggle", () => {
    summary.setAttribute("aria-expanded", String(details.open));
    onToggle?.(details.open);
  });

  const list = element("div", undefined, "share-work-list");
  for (const item of execution) {
    if (item.kind === "tool") {
      const summaryInfo = formatToolSummary(item, t);
      const entryClasses = ["share-work-entry", "share-work-tool"];
      if (summaryInfo.failed) entryClasses.push("is-error");
      if (summaryInfo.unfinished) entryClasses.push("is-unfinished");
      const entry = element("section", undefined, entryClasses.join(" "));

      const head = element("div", undefined, "share-tool-row-head");
      const dotClasses = ["share-tool-dot"];
      if (summaryInfo.failed) {
        dotClasses.push("is-error");
      } else if (summaryInfo.unfinished) {
        dotClasses.push("is-pending");
      }
      const dot = element("span", undefined, dotClasses.join(" "));
      dot.setAttribute("aria-hidden", "true");
      head.append(dot);

      head.append(element("span", summaryInfo.verb, "share-tool-verb"));
      if (summaryInfo.toolLabel) {
        head.append(element("span", summaryInfo.toolLabel, "share-tool-label"));
      }
      if (summaryInfo.target) {
        head.append(element("code", summaryInfo.target, "share-tool-target"));
      }
      if (summaryInfo.failed) {
        head.append(element("span", t("public-share.tool_failed"), "share-tool-error-badge"));
      }
      if (summaryInfo.unfinished) {
        head.append(element("span", t("public-share.tool_unfinished"), "share-tool-unfinished-badge"));
      }
      entry.append(head);

      if (summaryInfo.note) {
        entry.append(element("p", summaryInfo.note, "share-tool-note"));
      }
      if (summaryInfo.failed && summaryInfo.failureSummary) {
        entry.append(element("p", summaryInfo.failureSummary, "share-tool-error-line"));
      }

      const hasExtraArgs = Boolean(summaryInfo.extraArgs);
      const hasOutputs = summaryInfo.outputs.length > 0;
      if (hasExtraArgs || hasOutputs) {
        const toolDetails = element("details", undefined, "share-tool-details");
        const toolSummary = element("summary", undefined, "share-tool-details-summary");
        toolSummary.setAttribute("role", "button");
        toolSummary.setAttribute("aria-expanded", "false");
        const disclosureLabel = hasOutputs ? t("public-share.show_output") : t("ui-disclosure.details");
        toolSummary.append(chevronIcon("share-icon share-tool-details-chevron"), element("span", disclosureLabel));
        toolDetails.append(toolSummary);
        toolDetails.addEventListener("toggle", () => {
          toolSummary.setAttribute("aria-expanded", String(toolDetails.open));
        });

        const detailBody = element("div", undefined, "share-tool-details-body");
        if (summaryInfo.extraArgs) {
          const argBlock = element("div", undefined, "share-work-field");
          argBlock.append(element("div", t("public-share.arguments"), "share-work-field-label"), truncatedCodeBlock(summaryInfo.extraArgs, t));
          detailBody.append(argBlock);
        }
        if (hasOutputs) {
          const resBlock = element("div", undefined, "share-work-field");
          resBlock.append(element("div", t("public-share.tool_output"), "share-work-field-label"));
          for (const out of summaryInfo.outputs) {
            resBlock.append(truncatedCodeBlock(out, t));
          }
          detailBody.append(resBlock);
        }
        toolDetails.append(detailBody);
        entry.append(toolDetails);
      }
      list.append(entry);
    } else if (item.kind === "agent") {
      const entry = element("section", undefined, "share-work-entry share-work-agent");
      entry.append(element("div", t("public-share.report"), "share-work-field-label"));
      const body = element("div", undefined, "share-work-prose share-prose");
      body.append(renderMarkdown(item.text, t, { highlight }));
      entry.append(body);
      list.append(entry);
    } else {
      const entry = element("section", undefined, "share-work-entry share-work-note");
      const body = element("div", undefined, "share-work-prose share-prose");
      body.append(renderMarkdown(item.text, t, { highlight }));
      entry.append(body);
      list.append(entry);
    }
  }
  details.append(list);
  return details;
}

function copyAnchorUrl(hash: string): Promise<boolean> {
  if (typeof window === "undefined" || !navigator.clipboard?.writeText) return Promise.resolve(false);
  const url = `${window.location.origin}${window.location.pathname}${window.location.search}${hash}`;
  return navigator.clipboard.writeText(url).then(() => true, () => false);
}

function messageAnchor(anchorId: string, t: Translator): HTMLAnchorElement {
  const hash = `#${anchorId}`;
  const a = element("a", undefined, "share-anchor");
  a.href = hash;
  a.setAttribute("aria-label", t("public-share.copy_link"));
  a.title = t("public-share.copy_link");
  a.append(linkIcon());

  let timer: ReturnType<typeof setTimeout> | undefined;
  a.addEventListener("click", (event) => {
    event.preventDefault();
    if (typeof history !== "undefined" && history.replaceState) {
      history.replaceState(null, "", hash);
    } else if (typeof location !== "undefined") {
      location.hash = hash;
    }
    const target = document.getElementById(anchorId);
    target?.scrollIntoView?.({ behavior: "smooth", block: "start" });
    void copyAnchorUrl(hash).then((ok) => {
      if (!ok) return;
      clearTimeout(timer);
      a.classList.add("is-copied");
      a.setAttribute("aria-label", t("public-share.link_copied"));
      a.title = t("public-share.link_copied");
      a.replaceChildren(checkIcon());
      timer = setTimeout(() => {
        a.classList.remove("is-copied");
        a.setAttribute("aria-label", t("public-share.copy_link"));
        a.title = t("public-share.copy_link");
        a.replaceChildren(linkIcon());
      }, 1600);
    });
  });

  return a;
}

export interface MessageViewOptions {
  open?: boolean;
  onToggleWork?: (isOpen: boolean) => void;
  highlight?: boolean;
  /** Resolved speaker names for this share. Defaults to the generic role words. */
  labels?: { user: string; assistant: string };
}

/** Renders one shared message: the owner's plain words in a right-aligned soft bubble, full-width Markdown prose + collapsed tools for assistant turns. */
export function messageView(m: PublicShareMessage, t: Translator, optionsOrOpen: boolean | MessageViewOptions = false): HTMLElement {
  const opts: MessageViewOptions = typeof optionsOrOpen === "boolean" ? { open: optionsOrOpen } : optionsOrOpen;
  const anchorId = messageAnchorId(m.message_id);
  const article = element("article", undefined, `public-message public-${m.role}`);
  article.id = anchorId;
  article.dataset.messageId = m.message_id;

  const roleText = m.role === "user"
    ? opts.labels?.user ?? t("public-share.user")
    : opts.labels?.assistant ?? t("public-share.assistant");
  article.append(element("h2", roleText, `share-speaker share-speaker-${m.role}`));

  if (m.role === "user") {
    const row = element("div", undefined, "share-user-row");
    const anchor = messageAnchor(anchorId, t);

    // The owner's words as they typed them, as the app's chat bubble shows them: plain text with its line breaks, never
    // read as Markdown (a command's `'*/.*'` keeps its stars, "1) … 2) …" stays two lines of text).
    const bubble = element("div", undefined, "share-user-bubble");
    bubble.append(element("div", m.text, "share-prose share-prose-user share-plain-text"));

    row.append(anchor, bubble);
    article.append(row);
  } else {
    const turn = element("div", undefined, "share-assistant-turn");
    if (m.execution?.length) {
      turn.append(executionDisclosure(m.execution, t, Boolean(opts.open), opts.onToggleWork, opts.highlight));
    }

    const body = element("div", undefined, "share-prose share-prose-assistant");
    body.append(renderMarkdown(m.text, t, { highlight: opts.highlight }));
    turn.append(body);

    const footer = element("div", undefined, "share-assistant-meta");
    footer.append(messageAnchor(anchorId, t));
    turn.append(footer);

    article.append(turn);
  }

  return article;
}

export function stateView(phase: "loading" | "unavailable" | "error", t: Translator, busy: boolean, onRetry?: () => void): HTMLElement {
  const box = element("section", undefined, `share-state share-state-${phase}`);
  box.setAttribute("role", "status");
  box.append(element("h2", t(`public-share.${phase}` as "public-share.loading" | "public-share.unavailable" | "public-share.error")));
  if (phase !== "loading") {
    box.append(element("p", t(phase === "error" ? "public-share.error_help" : "public-share.unavailable_help")));
  }
  if (phase === "error" && onRetry) {
    const retry = element("button", t("public-share.retry"), "share-button");
    retry.type = "button";
    retry.disabled = busy;
    retry.addEventListener("click", onRetry);
    box.append(retry);
  }
  return box;
}
