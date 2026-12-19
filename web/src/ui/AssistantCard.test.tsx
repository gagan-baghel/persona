import { renderToStaticMarkup } from "react-dom/server";
import { beforeAll, beforeEach, describe, expect, it } from "vitest";
import { CardConversation, CardItem, LiveCard, VIEWS_FEATURE } from "./AssistantCard";
import { applyAction, applyBlock, applySnapshot, applyView, resetCards, updateDraft } from "../lib/assistant-views";
import { getState } from "../lib/store";
import { Markdown } from "./Markdown";
import { UserBubble } from "../views/chat/SegmentView";
import type { AssistantView } from "../lib/extension-wire";
import { loadPages } from "../lib/lazy-page";

// The cards draw the renderer through a lazy chunk (#3614); these tests draw without waiting for it.
beforeAll(() => loadPages(), 60_000);

const EXAMPLES = import.meta.glob("../../../schema/extension/examples/assistant/*.json", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const example = (name: string) => JSON.parse(Object.entries(EXAMPLES).find(([p]) => p.endsWith(`/${name}.json`))![1]);

const decision = example("decision");
const form = example("form");
const fence = (v: unknown) => "```persona-view\n" + JSON.stringify(v) + "\n```\n";

function draw(text: string, o: { conversation?: string; item?: string; streaming?: boolean } = {}) {
  const item = o.item === undefined ? "item-1" : o.item;
  return renderToStaticMarkup(
    <CardConversation.Provider value={o.conversation ?? "c1"}>
      <CardItem.Provider value={item ? { id: item, text } : null}>
        <Markdown text={text} streaming={o.streaming} />
      </CardItem.Provider>
    </CardConversation.Provider>,
  );
}

const enabledButtons = (html: string) => [...html.matchAll(/<button(?![^>]*disabled)[^>]*>/g)].length;

beforeEach(() => {
  resetCards("hub-a");
  Object.assign(getState(), { features: [VIEWS_FEATURE] });
});

describe("正文卡片", () => {
  it("draws the card with its actions, but only answers once the hub registered the block", () => {
    const text = "结论\n" + fence(decision);
    const before = draw(text);
    expect(before).toContain('data-card-key="item-1/0"');
    expect(before).toContain("待回复完成并经 Persona 服务器确认后即可回复");
    applyBlock("c1", "item-1/0");
    const after = draw(text);
    expect(after).not.toContain("待回复完成并经 Persona 服务器确认后即可回复");
    expect(enabledButtons(after)).toBeGreaterThan(enabledButtons(before));
  });

  it("unlocks an Antigravity reply when the feed acknowledges its exported item ID", () => {
    const conversation = "agy-fixture";
    const item = "8@0123456789abcdef0123#1";
    const previous = "8@abcdef0123456789abcd#0/0";
    const text = fence(decision);
    applySnapshot(conversation, { view_blocks: [previous] });
    applySnapshot("other-conversation", { view_blocks: [`${item}/0`] });
    const before = draw(text, { conversation, item });
    expect(before).toContain(`data-card-key="${item}/0"`);
    expect(before).toContain("待回复完成并经 Persona 服务器确认后即可回复");

    applySnapshot(conversation, { view_blocks: [previous, `${item}/0`] });
    const after = draw(text, { conversation, item });
    expect(after).not.toContain("待回复完成并经 Persona 服务器确认后即可回复");
    expect(enabledButtons(after)).toBeGreaterThan(enabledButtons(before));
  });

  it("a hub without assistant_views takes no answer", () => {
    Object.assign(getState(), { features: ["lark"] });
    applyBlock("c1", "item-1/0");
    expect(draw(fence(decision))).toContain("当前 Persona 服务器暂不支持在卡片上直接回复");
  });

  it("an agent's chat (no assistant conversation) draws the card, nothing answers", () => {
    const html = draw(fence(decision), { conversation: "" });
    expect(html).toContain("data-assistant-card=\"persona-view\"");
    expect(html).not.toContain("data-card-key");
  });

  it("keys follow the shared numbering: the bad block before it counts", () => {
    const text = "```persona-view\ninvalid\n```\n" + fence(decision);
    expect(draw(text)).toContain('data-card-key="item-1/1"');
  });

  it("past the third block, and a block never closed, show the fallback only", () => {
    const many = [0, 1, 2, 3].map((i) => fence({ ...decision, fallback: `第${i}张` })).join("");
    const html = draw(many);
    expect(html).toContain('data-card-key="item-1/2"');
    expect(html).not.toContain('data-card-key="item-1/3"');
    expect(html).toContain("第3张");
  });

  it("an answered card marks the choice and shows the hub's values, locked", () => {
    const text = fence(form);
    applyBlock("c1", "item-1/0");
    applyAction("c1", { key: "item-1/0", action: "submit", values: { task: "整理笔记", priority: "high", notify: "false" }, client_msg_id: "x", status: "sent", revision: 2, at: "2026-11-05T00:00:00Z" });
    const html = draw(text);
    expect(html).toContain('value="整理笔记"');
    expect(html).toContain("已发送");
    expect(html).toMatch(/<input[^>]*disabled/);
  });

  it("a card with html shows its fallback in the assistant's frame; nothing runs", () => {
    const html = draw(fence(example("html")));
    expect(html).toContain('data-assistant-card="html-fallback"');
    expect(html).toContain("助手生成的页面");
    expect(html).toContain(example("html").fallback);
    expect(html).not.toMatch(/<iframe|<script|onclick=/i);
  });

  it("a card with html runs it where the hub has the bridge and the card is kept: no fallback, the card's body instead", () => {
    applyBlock("c1", "m-html/0");
    Object.assign(getState(), { features: [VIEWS_FEATURE, "assistant_html_bridge"] });
    const text = fence(example("html"));
    const html = draw(text, { item: "m-html" });
    expect(html).not.toContain('data-assistant-card="html-fallback"');
    expect(html).toContain('data-assistant-card="persona-view"');
    // without the bridge, or outside an assistant conversation (an agent's chat: no card to keep), its words as before
    Object.assign(getState(), { features: [VIEWS_FEATURE] });
    expect(draw(text, { item: "m-html" })).toContain('data-assistant-card="html-fallback"');
    Object.assign(getState(), { features: [VIEWS_FEATURE, "assistant_html_bridge"] });
    expect(draw(text, { conversation: "", item: "m-html" })).toContain('data-assistant-card="html-fallback"');
  });

  it("a card with a component the web does not draw shows its fallback, not an empty or partial card", () => {
    const future = { title: "T", fallback: "未来组件的文字", sections: [{ items: [{ type: "metric", label: "a", value: "1" }, { type: "timeline" }] }] };
    const html = draw(fence(future));
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).toContain("未来组件的文字");
    expect(html).not.toContain('data-assistant-card="persona-view"');
    // the same in a named page and in a one-component card; an html component keeps its own frame
    const paged = { ...decision, pages: { more: { sections: [{ items: [{ type: "timeline" }] }] } } };
    expect(draw(fence(paged))).toContain('data-assistant-card="fallback"');
    expect(draw(fence({ type: "timeline", fallback: "单个未来组件" }))).toContain("单个未来组件");
    expect(draw(fence(example("html")))).toContain('data-assistant-card="html-fallback"');
  });

  it("a card without the exact fallback stays code", () => {
    const html = draw(fence({ Fallback: "x", sections: [] }));
    expect(html).not.toContain("data-assistant-card");
  });

  it("gives oversized view and legacy cards readable fallbacks without rendering their payload", () => {
    const payload = "payload-marker".repeat(5_000);
    for (const language of ["persona-view", "persona-card"]) {
      const recovered = draw(`~~~${language}\n{"fallback":"Recovered summary","image":"${payload}\n~~~`);
      expect(recovered).toContain('data-assistant-card="fallback"');
      expect(recovered).toContain("Recovered summary");
      expect(recovered).not.toContain("payload-marker");

      const unavailable = draw(`~~~${language}\n{"image":"${payload}\n~~~`);
      expect(unavailable).toContain('data-assistant-card="fallback"');
      expect(unavailable).toContain("无法显示此卡片。");
      expect(unavailable).not.toContain("payload-marker");
    }
  });

  it("keeps rich prose, safe code and Hub card keys in a reply longer than 250,000 characters", () => {
    const payload = "payload-marker".repeat(5_000);
    const code = "const exampleValue = 1;\n".repeat(5_000);
    const text = [
      "### Summary\n\n**Highlighted prose**\n\n- First detail\n- Second detail",
      `~~~persona-view\n{"image":"${payload}\n~~~`,
      "[Read the docs][docs]",
      `~~~PERSONA-CARD\n{"fallback":"Recovered summary","image":"${payload}"}\n~~~`,
      `~~~js\n${code}~~~`,
      fence(decision),
      fence(decision),
      "[docs]: https://example.com/guide",
    ].join("\n\n");
    expect(text.length).toBeGreaterThan(250_000);
    applyBlock("c1", "item-1/1");
    applyBlock("c1", "item-1/2");
    const html = draw(text);
    expect(html).toContain("<h3>Summary</h3>");
    expect(html).toContain("<strong>Highlighted prose</strong>");
    expect(html).toContain("<li>First detail</li>");
    expect(html).toContain('href="https://example.com/guide"');
    expect(html).toContain("无法显示此卡片。");
    expect(html).toContain("Recovered summary");
    expect(html).not.toContain("payload-marker");
    expect(html).toContain("const exampleValue = 1;");
    expect(html).toContain("data-code-copy");
    expect(html).toContain("data-code-wrap");
    expect(html).not.toContain("hljs-");
    expect(html).toContain('data-card-key="item-1/1"');
    expect(html).toContain('data-card-key="item-1/2"');
    expect(html).not.toContain('data-card-key="item-1/0"');
  });

  it("keeps a structurally valid card with an unfinished fence inert in a long reply", () => {
    const text = `${"x".repeat(250_001)}\n\n~~~persona-view\n${JSON.stringify(decision)}`;
    applyBlock("c1", "item-1/0");
    const html = draw(text);
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).toContain(decision.fallback);
    expect(html).not.toContain("data-card-key");
  });
});

describe("streaming card fences", () => {
  const view = {
    fallback: "View pending",
    sections: [{ title: "TRUE_VIEW", items: [{ type: "markdown", text: "TRUE_VIEW_BODY" }] }],
  };
  const legacy = { type: "stat", title: "Pending steps", value: 8432, unit: "steps" };
  const samples = {
    "persona-view": { payload: view, shown: "TRUE_VIEW_BODY" },
    "persona-card": { payload: legacy, shown: "8,432" },
  } as const;
  const languages = ["persona-view", "persona-card"] as const;
  const cardFence = (language: string, payload: unknown) => `\`\`\`${language}\n${JSON.stringify(payload)}\n\`\`\``;

  it.each([
    { language: "persona-view", partial: '{"title":"RAW_VIEW","sections":[', raw: "RAW_VIEW" },
    { language: "persona-card", partial: '{"type":"stat","title":"RAW_LEGACY","value":', raw: "RAW_LEGACY" },
  ])("shows a fallback instead of raw JSON while $language is incomplete", ({ language, partial, raw }) => {
    const html = draw(`\`\`\`${language}\n${partial}`, { item: "", streaming: true });
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).not.toContain(raw);
    expect(html).not.toContain(`language-${language}`);
  });

  it.each(languages)("waits for the closing fence even when the %s JSON is complete", (language) => {
    const html = draw(`\`\`\`${language}\n${JSON.stringify(samples[language].payload)}`, { item: "", streaming: true });
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).not.toContain(samples[language].shown);
    expect(html).not.toContain(`language-${language}`);
  });

  it("recognizes an uppercase tilde fence with CRLF while it is incomplete", () => {
    const html = draw(`~~~PERSONA-VIEW\r\n${JSON.stringify(view)}`, { item: "", streaming: true });
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).not.toContain("TRUE_VIEW_BODY");
  });

  it.each(languages)("draws the real %s card after its fence closes", (language) => {
    const html = draw(cardFence(language, samples[language].payload), { item: "", streaming: true });
    expect(html).toContain(`data-assistant-card="${language}"`);
    expect(html).toContain(samples[language].shown);
    expect(html).not.toContain(`language-${language}`);
  });

  it.each([
    { separator: "\n", label: "the same chunk" },
    { separator: "\n\n", label: "separate chunks" },
  ])("keeps an earlier closed card real in $label while the next card is incomplete", ({ separator }) => {
    const text = `${cardFence("persona-view", view)}${separator}\`\`\`persona-card\n{"type":"stat","title":"RAW_LEGACY","value":`;
    const html = draw(text, { item: "", streaming: true });
    expect(html).toContain("TRUE_VIEW_BODY");
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).not.toContain("RAW_LEGACY");
  });

  it.each(languages)("keeps closed invalid %s JSON as code", (language) => {
    const html = draw(`\`\`\`${language}\nnot JSON\n\`\`\``, { item: "", streaming: true });
    expect(html).toContain(`language-${language}`);
    expect(html).not.toContain("data-assistant-card");
  });

  it("leaves an ordinary unclosed code fence alone", () => {
    const html = draw("```ts\nconst answer = ", { item: "", streaming: true });
    expect(html).toContain("language-ts");
    expect(html).toContain("const answer =");
    expect(html).not.toContain("data-assistant-card");
  });

  it.each(languages)("keeps an oversized streaming %s card behind its fallback", (language) => {
    const payload = "payload-marker".repeat(5_000);
    const html = draw(`~~~${language}\n{"image":"${payload}`, { item: "", streaming: true });
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).not.toContain("payload-marker");
  });
});

describe("活卡片", () => {
  const live = (version: number, title: string): AssistantView => ({
    id: "view_1", conversation: "c1", version, created_at: "", updated_at: "",
    view: { ...form, title } as unknown as AssistantView["view"],
  });

  it("draws the newest version in place and keeps what was typed", () => {
    updateDraft("c1", "view_1", (d) => ({ ...d, values: { task: "我在写" } }));
    applyView("c1", live(2, "第二版"));
    const html = renderToStaticMarkup(<LiveCard conversation="c1" id="view_1" first={live(1, "第一版")} />);
    expect(html).toContain("第二版");
    expect(html).toContain('data-card-version="2"');
    expect(html).toContain('value="我在写"');
    // an older event never brings the old one back
    applyView("c1", live(1, "第一版"));
    expect(renderToStaticMarkup(<LiveCard conversation="c1" id="view_1" first={live(1, "第一版")} />)).toContain("第二版");
  });

  it("a version with a component the web does not draw shows its fallback", () => {
    const future = { ...decision, fallback: "新版本的文字", sections: [{ items: [{ type: "timeline" }] }] };
    applyView("c1", { id: "view_3", conversation: "c1", version: 2, created_at: "", updated_at: "", view: future as unknown as AssistantView["view"] });
    const html = renderToStaticMarkup(<LiveCard conversation="c1" id="view_3" />);
    expect(html).toContain('data-assistant-card="fallback"');
    expect(html).toContain("新版本的文字");
  });

  it("a page taken away by an update leaves the stack at what still reads", () => {
    const paged = { ...decision, pages: { detail: { title: "详情", sections: [{ items: [{ type: "text", text: "细节" }] }] } } };
    applyView("c1", { id: "view_2", conversation: "c1", version: 1, created_at: "", updated_at: "", view: paged as unknown as AssistantView["view"] });
    updateDraft("c1", "view_2", (d) => ({ ...d, stack: ["detail"] }));
    expect(renderToStaticMarkup(<LiveCard conversation="c1" id="view_2" />)).toContain("细节");
    applyView("c1", { id: "view_2", conversation: "c1", version: 2, created_at: "", updated_at: "", view: decision as unknown as AssistantView["view"] });
    const html = renderToStaticMarkup(<LiveCard conversation="c1" id="view_2" />);
    expect(html).not.toContain("细节");
    expect(html).toContain(decision.title);
  });
});

describe("来自卡片的消息", () => {
  const msg = { text: '选 B：队列加去重\n<persona-action view="view_1" action="b">{"values":{}}</persona-action>', images: [], contexts: [], ts: "2026-11-05T00:00:00Z" };

  it("shows the reply without the tag, marked 来自卡片, in an assistant conversation", () => {
    const html = renderToStaticMarkup(
      <CardConversation.Provider value="c1">
        <UserBubble msg={msg as never} mid="m" sid="c1" pending />
      </CardConversation.Provider>,
    );
    expect(html).toContain("来自卡片");
    expect(html).toContain("选 B：队列加去重");
    expect(html).not.toContain("persona-action");
  });

  it("elsewhere it is the message as written", () => {
    const html = renderToStaticMarkup(<UserBubble msg={msg as never} mid="m" sid="s" pending />);
    expect(html).not.toContain("来自卡片");
    expect(html).toContain("persona-action");
  });
});

describe("persona-card 照旧", () => {
  it("still draws, nothing acts", () => {
    const html = draw("```persona-card\n" + JSON.stringify({ type: "stat", title: "步数", value: 8432 }) + "\n```\n");
    expect(html).toContain('data-assistant-card="persona-card"');
    expect(html).toContain("8,432");
  });
});

describe("HTML 的回答", () => {
  it("an html reply locks the card's replies without marking one of its actions", () => {
    applyBlock("c1", "item-1/0");
    applyAction("c1", { key: "item-1/0", kind: "html", action: "guide", text: "继续", values: {}, client_msg_id: "h", status: "sent", revision: 1, at: "2026-11-05T00:00:00Z" });
    const html = draw(fence(decision));
    expect(html).toContain("已发送");
    expect(html).not.toContain("bg-accent-tint");
    expect(enabledButtons(html)).toBe(0);
  });
});
