// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { publicPage } from "./api";
import { createTranslator, resolveLanguage } from "./i18n";
import { edgeLoaderView, footerView, headerView, jumpControlsView, messageAnchorId, messageView, parseMessageHash, speakerLabel, speakerLabels, workSummaryLabel } from "./render";
import type { PublicSharePage } from "./types";
import shareTokens from "../src/ui/share-tokens.css?raw";

const en = createTranslator("en");
const zh = createTranslator("zh-Hans");
const ja = createTranslator("ja");

describe("public message rendering", () => {
  it("keeps hostile raw HTML inert across message text, tool calls, and agent reports", () => {
    const hostile = '<img src=x onerror="window.hit=1"><a href="https://example.test">raw</a><script>window.hit=2</script>';
    const view = messageView(
      {
        message_id: "m-1",
        role: "assistant",
        text: hostile,
        execution: [
          {
            kind: "tool",
            tool_id: "w-1",
            name: "<b>tool</b>",
            arguments: "<iframe src=x>",
            results: [{ text: "<svg onload=alert(1)>" }],
          },
          { kind: "agent", tool_id: "w-2", text: "<video src=x>" },
        ],
      },
      en,
      { highlight: false },
    );
    document.body.replaceChildren(view);
    expect(document.querySelector("img,script,iframe,video,b")).toBeNull();
    // Only the internal per-message anchor link exists; raw HTML <a> is kept as text.
    const links = [...view.querySelectorAll("a")];
    expect(links.every((a) => a.classList.contains("share-anchor"))).toBe(true);
    expect(view.textContent).toContain("<iframe src=x>");
    expect(view.textContent).toContain("<svg onload=alert(1)>");
    expect(view.textContent).toContain("<video src=x>");
    expect((window as unknown as { hit?: number }).hit).toBeUndefined();
  });

  it("renders user messages in right-aligned bubbles and assistant turns as full-width prose with anchors", () => {
    const userEl = messageView({ message_id: "u-1", role: "user", text: "Hello there" }, en, { highlight: false });
    expect(userEl.id).toBe(messageAnchorId("u-1"));
    expect(userEl.querySelector(".share-user-bubble")).not.toBeNull();
    expect(userEl.querySelector("details")).toBeNull();
    expect(userEl.querySelector<HTMLAnchorElement>("a.share-anchor")?.getAttribute("href")).toBe("#msg-u-1");

    const assistantEl = messageView({ message_id: "a-1", role: "assistant", text: "Here is the answer." }, en, { highlight: false });
    expect(assistantEl.id).toBe(messageAnchorId("a-1"));
    expect(assistantEl.querySelector(".share-user-bubble")).toBeNull();
    expect(assistantEl.querySelector(".share-assistant-turn")).not.toBeNull();
    expect(assistantEl.querySelector<HTMLAnchorElement>("a.share-anchor")?.getAttribute("href")).toBe("#msg-a-1");
  });

  it("shows the owner's words exactly as typed, never as Markdown, while assistant turns keep Markdown", () => {
    const typed = "Run these two commands verbatim:\n1) find ~/project -maxdepth 3 -not -path '*/.*' | sort\n2) du -sh ~/project/* 2>/dev/null\nThen summarize **briefly** in `one` line.";
    const userEl = messageView({ message_id: "u-md", role: "user", text: typed }, en, { highlight: false });
    const words = userEl.querySelector<HTMLElement>(".share-user-bubble .share-plain-text")!;
    expect(words.textContent).toBe(typed);
    expect(words.children).toHaveLength(0);
    expect(userEl.querySelector(".share-user-bubble ol, .share-user-bubble em, .share-user-bubble strong, .share-user-bubble code")).toBeNull();

    const assistantEl = messageView({ message_id: "a-md", role: "assistant", text: "1) one\n2) **two**" }, en, { highlight: false });
    expect(assistantEl.querySelector(".share-prose-assistant ol")).not.toBeNull();
    expect(assistantEl.querySelector(".share-prose-assistant strong")?.textContent).toBe("two");
  });

  it("ignores unknown internal markers without rendering provenance, interrupted, or omission labels", () => {
    const userWithExtra = { message_id: "u-extra", role: "user" as const, text: "Hi", unverified_source: true, omitted_messages: 3 };
    const userEl = messageView(userWithExtra, en, { highlight: false });
    expect(userEl.textContent).not.toMatch(/unverified|omitted/i);

    const assistantWithExtra = { message_id: "a-extra", role: "assistant" as const, text: "Done", interrupted: true };
    const assistantEl = messageView(assistantWithExtra, en, { highlight: false });
    expect(assistantEl.textContent).not.toMatch(/interrupted|omitted/i);
  });

  it("collapses tool calls by default, formats counts across locales, and truncates long results with the shared fold's Show full text", () => {
    const longOutput = Array.from({ length: 15 }, (_, i) => `line-${i + 1}: synthetic output payload`).join("\n");
    const execution = [
      { kind: "text" as const, text: "Inspecting files first." },
      { kind: "tool" as const, tool_id: "t-1", name: "read_file", arguments: '{"path":"main.go"}', results: [{ text: longOutput }] },
      { kind: "tool" as const, tool_id: "t-2", name: "run_tests", arguments: '{"pkg":"./..."}', results: [{ text: "ok" }] },
      { kind: "tool" as const, tool_id: "t-3", name: "grep", arguments: '{"q":"rate"}', results: [{ text: "match" }] },
    ];

    expect(workSummaryLabel(execution, en)).toBe("Used 3 tools");
    expect(workSummaryLabel(execution.slice(1, 2), en)).toBe("Used 1 tool");
    expect(workSummaryLabel(execution, zh)).toBe("使用了 3 个工具");
    expect(workSummaryLabel(execution, ja)).toBe("3 個のツールを使用");
    expect(workSummaryLabel([{ kind: "text", text: "Thinking" }], en)).toBe("1 intermediate step");

    const onToggleWork = vi.fn();
    const message = { message_id: "m-2", role: "assistant" as const, text: "Done.", execution };
    const collapsed = messageView(message, en, { open: false, onToggleWork, highlight: false });
    const details = collapsed.querySelector("details")!;
    expect(details.open).toBe(false);
    const summary = details.querySelector("summary")!;
    expect(summary.textContent).toContain("Used 3 tools");
    expect(summary.getAttribute("role")).toBe("button");
    expect(summary.getAttribute("aria-expanded")).toBe("false");

    const expanded = messageView(message, en, { open: true, highlight: false });
    expect(expanded.querySelector("details")?.open).toBe(true);
    expect(expanded.querySelector("summary.share-work-summary")?.getAttribute("aria-expanded")).toBe("true");
    // Readable action summary instead of raw JSON arguments
    const firstTool = expanded.querySelector(".share-work-tool")!;
    expect(firstTool.querySelector(".share-tool-verb")?.textContent).toBe("Read");
    expect(firstTool.querySelector(".share-tool-target")?.textContent).toBe("main.go");
    // Tool output stays collapsed by default behind a nested disclosure
    const outputDetails = firstTool.querySelector<HTMLDetailsElement>("details.share-tool-details")!;
    expect(outputDetails.open).toBe(false);
    expect(outputDetails.querySelector("summary")?.getAttribute("role")).toBe("button");
    expect(outputDetails.querySelector("summary")?.textContent).toContain("Show output");

    // Truncated output with the shared fold's Show full text / Show less toggle
    const toggle = expanded.querySelector<HTMLButtonElement>(".share-tool-toggle")!;
    expect(toggle.textContent).toBe("Show full text");
    const codeEl = toggle.previousElementSibling!.querySelector("code")!;
    expect(codeEl.textContent).not.toContain("line-15");

    toggle.click();
    expect(toggle.textContent).toBe("Show less");
    expect(codeEl.textContent).toContain("line-15");

    toggle.click();
    expect(toggle.textContent).toBe("Show full text");
    expect(codeEl.textContent).not.toContain("line-15");
  });

  it("highlights failed tool calls and preserves secret redaction markers", () => {
    const view = messageView(
      {
        message_id: "m-fail",
        role: "assistant",
        text: "Command failed.",
        execution: [
          {
            kind: "tool",
            tool_id: "t-err",
            name: "Bash",
            arguments: JSON.stringify({ command: "curl -H 'Authorization: Bearer [REDACTED]' https://example.com" }),
            results: [{ text: "Error: permission denied\nexit status 1" }],
          },
        ],
      },
      en,
      { open: true, highlight: false },
    );
    const tool = view.querySelector(".share-work-tool")!;
    expect(tool.classList.contains("is-error")).toBe(true);
    expect(tool.querySelector(".share-tool-target")?.textContent).toContain("[REDACTED]");
    expect(tool.querySelector(".share-tool-error-badge")?.textContent).toBe("Failed");
    expect(tool.querySelector(".share-tool-error-line")?.textContent).toContain("permission denied");
  });

  it("renders a result-less tool as unfinished with a localized badge and never drops the page", () => {
    // End-to-end shape: the raw server payload omits "results" on the pending
    // tool (Go omitempty), exactly what used to make publicPage() reject the
    // whole page and main.ts show the error state.
    const rawPayload = {
      revision: 1,
      content_version: 1,
      publication_status: "frozen",
      poll_after_seconds: 30,
      open_at: "start",
      messages: [
        {
          message_id: "m-unfinished",
          role: "assistant",
          text: "The test run is still in progress.",
          execution: [
            { kind: "tool", tool_id: "t-pending", name: "Bash", arguments: JSON.stringify({ command: "npm test -- --run" }) },
          ],
        },
      ],
      next_cursor: null,
    };
    const page = publicPage(rawPayload);
    expect(page.messages).toHaveLength(1);

    for (const [lang, label] of [
      [en, "Not finished"],
      [zh, "未完成"],
      [ja, "未完了"],
    ] as const) {
      const view = messageView(page.messages[0], lang, { open: true, highlight: false });
      const tool = view.querySelector(".share-work-tool")!;
      expect(tool.classList.contains("is-unfinished"), lang === en ? "en entry class" : "").toBe(true);
      expect(tool.querySelector(".share-tool-dot.is-pending")).not.toBeNull();
      const badge = tool.querySelector(".share-tool-unfinished-badge");
      expect(badge?.textContent).toBe(label);
      // The readable action and its arguments still render like every other tool.
      expect(tool.querySelector(".share-tool-verb")?.textContent).toBe(lang === zh ? "运行了" : lang === ja ? "実行" : "Ran");
      expect(tool.querySelector(".share-tool-target")?.textContent).toBe("npm test -- --run");
      // No failure styling for a call that simply has no result yet.
      expect(tool.classList.contains("is-error")).toBe(false);
      expect(tool.querySelector(".share-tool-error-badge")).toBeNull();
    }

    // Collapsed by default, the summary still counts the pending call as a tool.
    const collapsed = messageView(page.messages[0], en, { open: false, highlight: false });
    expect(collapsed.querySelector(".share-work-summary")?.textContent).toContain("Used 1 tool");
  });

  it("distinguishes a pending tool (no result entries) from a completed tool whose result has no text", () => {
    // Server contract after the Codex fix: a completed image-only/empty-content
    // MCP result is published as one empty-text result entry, while a call with
    // no result record has zero entries (wire: omitted/null/[]). Only the latter
    // may carry the unfinished marker.
    const pageFor = (execution: unknown) =>
      publicPage({
        revision: 1,
        content_version: 1,
        publication_status: "frozen",
        poll_after_seconds: 30,
        open_at: "start",
        messages: [{ message_id: "m-1", role: "assistant", text: "Done.", execution: [execution] }],
        next_cursor: null,
      });

    const pendingMissing = pageFor({ kind: "tool", tool_id: "t-missing", name: "MCP", arguments: "{}" });
    const pendingNull = pageFor({ kind: "tool", tool_id: "t-null", name: "MCP", arguments: "{}", results: null });
    const completedImageOnly = pageFor({
      kind: "tool",
      tool_id: "t-image",
      name: "mcp__example__frame",
      arguments: "{}",
      results: [{ text: "" }],
    });

    for (const page of [pendingMissing, pendingNull]) {
      const view = messageView(page.messages[0], en, { open: true, highlight: false });
      const tool = view.querySelector(".share-work-tool")!;
      expect(tool.classList.contains("is-unfinished")).toBe(true);
      expect(tool.querySelector(".share-tool-dot.is-pending")).not.toBeNull();
      expect(tool.querySelector(".share-tool-unfinished-badge")?.textContent).toBe("Not finished");
    }

    const doneView = messageView(completedImageOnly.messages[0], en, { open: true, highlight: false });
    const doneTool = doneView.querySelector(".share-work-tool")!;
    expect(doneTool.classList.contains("is-unfinished")).toBe(false);
    expect(doneTool.querySelector(".share-tool-dot.is-pending")).toBeNull();
    expect(doneTool.querySelector(".share-tool-unfinished-badge")).toBeNull();
    // The completed call still renders its readable row and tool label.
    expect(doneTool.querySelector(".share-tool-label")?.textContent).toBe("example · frame");
  });
});

describe("public header and footer content", () => {
  const samplePage: PublicSharePage = {
    revision: 1,
    content_version: 1,
    title: "Rate limiter redesign",
    agent: "claude",
    agent_label: "Claude Code",
    model: "sonnet-4.6",
    created_at: "2026-12-07T09:30:00Z",
    expires_at: "2026-12-14T09:30:00Z",
    total_messages: 12,
    open_at: "start",
    publication_status: "live",
    poll_after_seconds: 15,
    messages: [{ message_id: "m-1", role: "user", text: "Hi" }],
    next_cursor: null,
    before_cursor: null,
    after_cursor: null,
    has_older: false,
    has_newer: false,
  };

  it("shows display title, agent/model, shared date, and message count without warnings or internal jargon", () => {
    const header = headerView(samplePage, "en", en);
    expect(header.querySelector("h1")?.textContent).toBe("Rate limiter redesign");
    expect(header.textContent).toContain("Claude Code · sonnet-4.6");
    expect(header.textContent).toContain("12 messages");
    expect(header.querySelector("time")?.getAttribute("datetime")).toBe("2026-12-07T09:30:00Z");
    expect(header.textContent).not.toMatch(/sensitive|New messages included|Expires/i);

    const fallbackHeader = headerView({ ...samplePage, title: undefined, agent: undefined, agent_label: undefined, model: undefined, total_messages: 1 }, "en", en);
    expect(fallbackHeader.querySelector("h1")?.textContent).toBe("Shared conversation");
    expect(fallbackHeader.querySelector(".share-meta-badge")?.textContent).toBe("Persona");
    expect(fallbackHeader.textContent).toContain("1 message");
  });

  it("renders a slim footer with branding, read-only snapshot note only when a page is loaded, and expiry when present", () => {
    const withExpiry = footerView(samplePage, "en", en);
    expect(withExpiry.textContent).toContain("Persona");
    expect(withExpiry.textContent).toContain("Read-only snapshot");
    expect(withExpiry.textContent).toContain("Expires");

    const withoutExpiry = footerView({ ...samplePage, expires_at: undefined }, "en", en);
    expect(withoutExpiry.textContent).toContain("Persona");
    expect(withoutExpiry.textContent).toContain("Read-only snapshot");
    expect(withoutExpiry.textContent).not.toContain("Expires");

    const unavailableFooter = footerView(null, "en", en);
    expect(unavailableFooter.textContent).toContain("Persona");
    expect(unavailableFooter.textContent).not.toContain("Read-only snapshot");
    expect(unavailableFooter.classList.contains("share-page-footer-minimal")).toBe(true);
  });

  it("puts separators only between the footer items that are there, drawn by the items so none is left at a line end", () => {
    const items = (page: PublicSharePage | null) => [...footerView(page, "en", en).querySelectorAll(".share-page-footer-items > *")];
    expect(items(samplePage).map((el) => el.textContent)).toEqual(["Persona", "Read-only snapshot", "Expires Dec 14, 2026"]);
    expect(items({ ...samplePage, expires_at: undefined })).toHaveLength(2);
    expect(items(null)).toHaveLength(1);
    // No separator elements of its own: each item draws its dot (style.css), so a missing item leaves none behind.
    const footer = footerView(samplePage, "en", en);
    expect(footer.querySelector(".share-meta-sep")).toBeNull();
    expect(footer.textContent).not.toContain("·");
    expect(items(samplePage).every((el) => el.classList.contains("share-dot-item"))).toBe(true);
  });

  it("draws the header's separators the same way, outside the source pill", () => {
    const header = headerView(samplePage, "en", en);
    const cells = [...header.querySelectorAll(".share-header-meta > .share-dots > *")];
    expect(cells.every((el) => el.classList.contains("share-dot-item"))).toBe(true);
    expect(cells.map((el) => el.textContent)).toHaveLength(3);
    expect(cells[0].firstElementChild?.classList.contains("share-meta-badge")).toBe(true);
    expect(header.textContent).not.toContain("·" + "Dec");
    expect(header.querySelector(".share-meta-sep")).toBeNull();
  });

  it("gives the footer class names the Share dialog's shared stylesheet does not style", () => {
    const footer = footerView(samplePage, "en", en);
    const names = new Set([footer, ...footer.querySelectorAll("*")].flatMap((el) => [...el.classList]));
    for (const name of names) expect(shareTokens, name).not.toMatch(new RegExp(`\\.${name}(?![\\w-])`));
  });
});

describe("public-share language selection", () => {
  it("selects en, ja, or zh-Hans from browser preferences with en fallback", () => {
    expect(resolveLanguage(["zh-CN", "en-US"])).toBe("zh-Hans");
    expect(resolveLanguage(["zh-Hant-TW"])).toBe("zh-Hans");
    expect(resolveLanguage(["ja-JP", "en"])).toBe("ja");
    expect(resolveLanguage(["en-GB", "zh-CN"])).toBe("en");
    expect(resolveLanguage(["fr-FR", "ja-JP"])).toBe("ja");
    expect(resolveLanguage(["de-DE", "es-ES"])).toBe("en");
    expect(resolveLanguage([])).toBe("en");
    expect(resolveLanguage(undefined)).toBe("en");
  });

  it("translates core UI strings across all three locales", () => {
    expect(en("public-share.readonly_snapshot")).toBe("Read-only snapshot");
    expect(zh("public-share.readonly_snapshot")).toBe("只读快照");
    expect(ja("public-share.readonly_snapshot")).toBe("読み取り専用スナップショット");
    expect(en("public-share.messages", { count: 1 })).toBe("1 message");
    expect(en("public-share.messages", { count: 5 })).toBe("5 messages");
    expect(zh("public-share.messages", { count: 5 })).toBe("5 条消息");
    expect(ja("public-share.messages", { count: 5 })).toBe("5 件のメッセージ");
    expect(en("public-share.jump_to_start")).toBe("Jump to start");
    expect(zh("public-share.jump_to_start")).toBe("跳到开头");
    expect(ja("public-share.jump_to_start")).toBe("最初へ");
    expect(en("public-share.jump_to_latest")).toBe("Jump to latest");
    expect(zh("public-share.jump_to_latest")).toBe("跳到最新");
    expect(ja("public-share.jump_to_latest")).toBe("最新へ");
  });

  it("parses #msg-* deep links and builds jump controls and edge loaders without inline styles", () => {
    expect(parseMessageHash("#msg-abc_123")).toBe("abc_123");
    expect(parseMessageHash("msg-m-42")).toBe("m-42");
    expect(parseMessageHash("#other")).toBeNull();
    expect(parseMessageHash("#msg-")).toBeNull();

    const onStart = vi.fn();
    const onLatest = vi.fn();
    const controls = jumpControlsView(en, onStart, onLatest);
    controls.startBtn.click();
    controls.latestBtn.click();
    expect(onStart).toHaveBeenCalledTimes(1);
    expect(onLatest).toHaveBeenCalledTimes(1);
    expect(controls.nav.querySelector("[style]")).toBeNull();

    const onLoadOlder = vi.fn();
    const loader = edgeLoaderView("older", false, false, en, onLoadOlder);
    const btn = loader.querySelector("button")!;
    expect(btn.textContent).toBe("Load earlier messages");
    btn.click();
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    const busyLoader = edgeLoaderView("newer", true, true, zh, vi.fn());
    expect(busyLoader.querySelector("button")?.textContent).toBe("正在加载更新的消息…");
    expect(busyLoader.querySelector("button")?.disabled).toBe(true);
  });
});

describe("speaker labels by share kind", () => {
  const basePage = {
    revision: 1, content_version: 1, open_at: "start" as const, publication_status: "live" as const, poll_after_seconds: 15,
    model: "seed-lite", messages: [], next_cursor: null,
    before_cursor: null, after_cursor: null, has_older: false, has_newer: false,
  };
  const assistantPage: PublicSharePage = {
    ...basePage, target_kind: "assistant", agent_label: "Persona",
  };
  const renamedAssistantPage: PublicSharePage = {
    ...basePage, target_kind: "assistant", agent_label: "Nova",
  };
  const unnamedAssistantPage: PublicSharePage = { ...assistantPage, agent_label: undefined };
  const agentPage: PublicSharePage = {
    ...basePage, target_kind: "agent", agent: "claude", agent_label: "Claude Code", model: "claude-sonnet-5",
  };
  // Legacy Agent shares from before metadata/target_kind existed: no kind and no metadata.
  const legacyAgentNoMeta: PublicSharePage = { ...basePage };
  // A newer Agent share whose runtime label was captured but not its id.
  const legacyAgentLabelOnly: PublicSharePage = { ...basePage, agent_label: "Claude Code" };

  it("names the Persona assistant with the header name on an assistant-conversation share", () => {
    expect(speakerLabel(assistantPage, "assistant", en)).toBe("Persona");
    expect(speakerLabel(unnamedAssistantPage, "assistant", en)).toBe("Persona");
    expect(speakerLabel(null, "assistant", en)).toBe("Agent");
    expect(speakerLabel(assistantPage, "user", en)).toBe("You");
  });

  it("uses a non-Persona assistant snapshot name (renamed assistant), not a hard-coded brand", () => {
    expect(speakerLabel(renamedAssistantPage, "assistant", en)).toBe("Nova");
  });

  it("keeps the generic Agent word on an Agent-session share", () => {
    expect(speakerLabel(agentPage, "assistant", en)).toBe("Agent");
    expect(speakerLabel(agentPage, "user", en)).toBe("You");
  });

  it("fails safe to Agent for old servers that omit target_kind, including metadata-less or label-only Agent shares", () => {
    expect(speakerLabel(legacyAgentNoMeta, "assistant", en)).toBe("Agent");
    expect(speakerLabel(legacyAgentLabelOnly, "assistant", en)).toBe("Agent");
    // Even an explicit runtime label without the kind must not become the speaker name.
    expect(speakerLabel(legacyAgentLabelOnly, "assistant", ja)).toBe("エージェント");
  });

  it("keeps the role words localized while the assistant name stays the snapshot brand", () => {
    expect(speakerLabel(assistantPage, "assistant", ja)).toBe("Persona");
    expect(speakerLabel(agentPage, "assistant", ja)).toBe("エージェント");
    expect(speakerLabel(assistantPage, "assistant", zh)).toBe("Persona");
    expect(speakerLabel(agentPage, "assistant", zh)).toBe("助手");
    expect(speakerLabel(agentPage, "user", zh)).toBe("用户");
  });

  it("resolves one label set per page for the thread", () => {
    expect(speakerLabels(assistantPage, en)).toEqual({ user: "You", assistant: "Persona" });
    expect(speakerLabels(agentPage, en)).toEqual({ user: "You", assistant: "Agent" });
    expect(speakerLabels(legacyAgentNoMeta, en)).toEqual({ user: "You", assistant: "Agent" });
  });

  it("renders the resolved speaker name as the visible heading of each message", () => {
    const labels = speakerLabels(assistantPage, en);
    const assistant = messageView({ message_id: "a-1", role: "assistant", text: "I use seed-lite." }, en, { labels });
    const heading = assistant.querySelector("h2.share-speaker")!;
    expect(heading.textContent).toBe("Persona");
    expect(heading.className).toContain("share-speaker-assistant");
    expect(heading.classList.contains("sr-only")).toBe(false);

    const user = messageView({ message_id: "u-1", role: "user", text: "Which model?" }, en, { labels });
    expect(user.querySelector("h2.share-speaker")?.textContent).toBe("You");
  });

  it("defaults to the generic role word when no page labels are supplied", () => {
    const assistant = messageView({ message_id: "a-1", role: "assistant", text: "Done." }, en);
    expect(assistant.querySelector("h2")?.textContent).toBe("Agent");
  });

  it("parses the authoritative target_kind and drops unknown values", () => {
    const base = {
      revision: 1, content_version: 1, open_at: "start", publication_status: "live", poll_after_seconds: 15,
      messages: [], next_cursor: null,
    };
    expect(publicPage({ ...base, target_kind: "assistant" }).target_kind).toBe("assistant");
    expect(publicPage({ ...base, target_kind: "agent" }).target_kind).toBe("agent");
    expect(publicPage({ ...base }).target_kind).toBeUndefined();
    expect(publicPage({ ...base, target_kind: "something-new" }).target_kind).toBeUndefined();
  });
});
