// @vitest-environment jsdom
// #2528: the fallback card says what the record says and, after a restore, only that the next message goes back,
// never that it runs; the refusal notice is a line of its own with the record verbatim in an Agents chat; the
// missing-fallback turn error offers no "Continue". In a Persona conversation (#23233) the card is ErrorNotice's quiet
// card: one plain sentence, why, "Switch back to <model>", Details with three plain lines and the record under
// Original; the refusal notice is the chat's model divider with its reason. A terminal session (#24276) gets the same
// card with the /model step in words instead of a button, and the same divider.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";
import { chatLines } from "../../lib/turns";
import type { Item, Session } from "../../lib/types";
import { RefusalNotice } from "./RefusalNotice";
import { ModelFallbackCard } from "./ModelFallbackCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const fallback = { subtype: "model_refusal_fallback", original_model: "primary-model", fallback_model: "fallback-model", scope: "session" };
const base = { machine_id: "m", session_id: "s", state: "idle", model_fallback: fallback } as unknown as Session;
const pending = { model_restore: { state: "next_start", to: "configured-model", at: "2026-11-09T00:00:00Z" } } as Partial<Session>;
const claude = { model_fallback: { ...fallback, original_model: "claude-opus-5-5", fallback_model: "claude-opus-5", category: "frontier_llm", explanation: "This request was blocked.", text: "Opus 5.5's safeguards flagged this session." } } as Partial<Session>;

const card = (extra: Partial<Session> = {}, headless = true, onNewMain?: () => void) =>
  renderToStaticMarkup(<ModelFallbackCard session={{ ...base, ...extra } as Session} headless={headless} onNewMain={onNewMain} />);
const buttons = (html: string) => [...html.matchAll(/<button[^>]*>(.*?)<\/button>/g)].map((m) => m[1].replace(/<[^>]+>/g, ""));
const roots: Root[] = [];

afterEach(() => {
  act(() => {
    for (const root of roots.splice(0)) root.unmount();
  });
  document.body.innerHTML = "";
  localStorage.clear();
});
function mount(extra: Partial<Session> = {}, headless = true) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<ModelFallbackCard session={{ ...base, ...extra } as Session} headless={headless} />));
  const press = (name: string) => act(() => [...host.querySelectorAll("button")].find((b) => b.textContent === name)!.click());
  return { host, root, press };
}

describe("ModelFallbackCard in a Persona conversation", () => {
  it("is a quiet notice: one plain sentence with short names, why, Switch back, Details and ✕, no model id", () => {
    const html = card(claude);
    expect(html).toContain("data-error-notice");
    expect(html).not.toContain("bg-orange-tint");
    expect(html).toContain("这段对话暂时由 Opus 5 回复");
    expect(html).toContain("Opus 5.5 拒绝了上一条请求，已自动换用 Opus 5。");
    expect(buttons(html)).toEqual(["换回 Opus 5.5", "详情", ""]);
    expect(html).toContain('aria-label="关闭提示"');
    expect(html).not.toContain("claude-opus");
    expect(html).not.toContain("<details");
  });
  it("Details: three plain label · value lines, then the record folded under Original with Copy", () => {
    const { host, press } = mount({ ...claude, turn_error: "API Error: 404 claude-opus-5 is not available" });
    expect(host.querySelector("[data-testid=model-fallback-details]")).toBeNull();
    press("详情");
    const details = host.querySelector("[data-testid=model-fallback-details]")!;
    expect(details.textContent).toContain("原来的模型Opus 5.5");
    expect(details.textContent).toContain("现在回复的Opus 5");
    expect(details.textContent).toContain("会怎样系统不会重发任何消息");
    expect(details.textContent).not.toContain("claude-opus");
    expect(details.querySelector("pre")).toBeNull();
    press("原文");
    const raw = details.querySelector("pre")!.textContent;
    expect(raw).toBe("类别：frontier_llm\nThis request was blocked.\nOpus 5.5's safeguards flagged this session.\n后续错误：API Error: 404 claude-opus-5 is not available");
    expect(details.querySelector("[data-copy-original]")).not.toBeNull();
  });
  it("pending: says only that the next message goes back, with no Switch back and no claim it runs", () => {
    const html = card({ ...claude, model_restore: { state: "next_start", to: "claude-opus-5-5", at: "2026-11-09T00:00:00Z" } } as Partial<Session>);
    expect(html).toContain("下一条消息会换回 Opus 5.5");
    expect(buttons(html)).toEqual(["详情", ""]);
    const { press, host } = mount(pending);
    press("详情");
    expect(host.textContent).toContain("实际使用的模型需待本会话下一次回复后才能确认。");
  });
  it("is disabled while the session works, and offers New main chat only when given", () => {
    expect(card({ state: "working" } as Partial<Session>)).toMatch(/<button[^>]*disabled/);
    expect(card()).not.toContain("新建主对话");
    expect(card({}, true, () => {})).toContain("新建主对话");
    expect(card(pending, true, () => {})).toContain("新建主对话"); // the way out stays while a restore is pending
  });
  it("names the cause the node's recovery gives, and falls back to the configured-model wording without an original", () => {
    expect(card({ model_fallback: { ...fallback, category: "rate_limited" } })).toContain("已自动从 Primary Model 换用 Fallback Model（触发限流）。");
    const unknown = card({ model_fallback: { ...fallback, original_model: undefined } } as Partial<Session>);
    expect(unknown).toContain("上一条请求被拒绝了，已自动换用 Fallback Model。");
    expect(buttons(unknown)[0]).toBe("恢复已配置模型");
  });
  it("once a probe was answered: the model is available again and the next message goes back by itself", () => {
    const html = card({ model_fallback: { ...fallback, original_model: "claude-opus-5-5", recovery_returning: true } });
    expect(html).toContain("Opus 5.5 恢复可用了");
    expect(html).toContain("下一条消息会自动换回 Opus 5.5。");
    expect(html).toMatch(/data-testid="model-fallback-returning"/);
    expect(buttons(html)).not.toContain("换回 Opus 5.5");
    expect(card()).not.toContain("恢复可用");
  });
  it("✕ puts it away in this browser until the fallback says something new", () => {
    const { host, press, root } = mount(claude);
    act(() => host.querySelector<HTMLButtonElement>("[data-error-dismiss]")!.click());
    expect(host.querySelector("[data-testid=model-fallback]")).toBeNull();
    act(() => root.render(<ModelFallbackCard session={{ ...base, ...claude } as Session} headless />));
    expect(host.querySelector("[data-testid=model-fallback]")).toBeNull();
    // the model coming back is news: the card shows again
    const back = { model_fallback: { ...claude.model_fallback!, recovery_returning: true } } as Partial<Session>;
    act(() => root.render(<ModelFallbackCard session={{ ...base, ...back } as Session} headless />));
    expect(host.textContent).toContain("Opus 5.5 恢复可用了");
    void press;
  });
  it("nothing without an active fallback, nor for an exhausted chain, whose failure card carries the recovery", () => {
    expect(card({ model_fallback: undefined })).toBe("");
    expect(card({ model_fallback: { ...fallback, fallback_model: "", recovery_exhausted: true } })).toBe("");
  });
});

describe("ModelFallbackCard in a terminal session (#24276)", () => {
  it("is the same quiet notice: one plain sentence, why, the /model step in words, Details and ✕, no button to switch back", () => {
    const html = card(claude, false);
    expect(html).toContain("data-error-notice");
    expect(html).not.toContain("bg-orange-tint");
    expect(html).toContain("这段对话暂时由 Opus 5 回复");
    expect(html).toContain("Opus 5.5 拒绝了上一条请求，已自动换用 Opus 5。");
    expect(html).toMatch(/data-testid="model-fallback-step">要换回 Opus 5.5，请在 Claude Code 里输入 <code[^>]*>\/model<\/code> 选择它。这可能同时改掉新会话的默认模型。/);
    expect(buttons(html)).toEqual(["详情", ""]);
    expect(html).toContain('aria-label="关闭提示"');
  });
  it("keeps model ids and the English record off its first layer", () => {
    const html = card({ ...claude, turn_error: "API Error: 404 claude-opus-5 is not available" }, false);
    for (const hidden of ["claude-opus", "frontier_llm", "This request was blocked.", "safeguards flagged", "API Error", "<details", "<pre"]) {
      expect(html).not.toContain(hidden);
    }
  });
  it("Details: plain facts with what happens in a terminal, then the record under Original with Copy", () => {
    const { host, press } = mount({ ...claude, turn_error: "API Error: 404 claude-opus-5 is not available" }, false);
    expect(host.querySelector("[data-testid=model-fallback-details]")).toBeNull();
    press("详情");
    const details = host.querySelector("[data-testid=model-fallback-details]")!;
    expect(details.textContent).toContain("原来的模型Opus 5.5");
    expect(details.textContent).toContain("现在回复的Opus 5");
    expect(details.textContent).toContain("会怎样换回之前，回复会继续由 Opus 5 来写；换回后，同样的请求仍可能再次被拒绝。");
    expect(details.textContent).not.toContain("系统不会重发任何消息");
    expect(details.textContent).not.toContain("claude-opus");
    expect(details.querySelector("pre")).toBeNull();
    press("原文");
    expect(details.querySelector("pre")!.textContent).toBe("类别：frontier_llm\nThis request was blocked.\nOpus 5.5's safeguards flagged this session.\n后续错误：API Error: 404 claude-opus-5 is not available");
    expect(details.querySelector("[data-copy-original]")).not.toBeNull();
  });
  it("names no model it does not know, and drops the step once the model comes back by itself", () => {
    const unknown = card({ model_fallback: { ...fallback, original_model: undefined } } as Partial<Session>, false);
    expect(unknown).toContain("上一条请求被拒绝了，已自动换用 Fallback Model。");
    expect(unknown).toContain("要换回原来的模型，请在 Claude Code 里输入");
    const back = card({ model_fallback: { ...fallback, original_model: "claude-opus-5-5", recovery_returning: true } }, false);
    expect(back).toContain("Opus 5.5 恢复可用了");
    expect(back).not.toContain("model-fallback-step");
    expect(buttons(back)).toEqual(["详情", ""]);
  });
  it("✕ puts it away in this browser until the fallback says something new", () => {
    const { host, root } = mount(claude, false);
    act(() => host.querySelector<HTMLButtonElement>("[data-error-dismiss]")!.click());
    expect(host.querySelector("[data-testid=model-fallback]")).toBeNull();
    act(() => root.render(<ModelFallbackCard session={{ ...base, ...claude } as Session} headless={false} />));
    expect(host.querySelector("[data-testid=model-fallback]")).toBeNull();
  });
});

describe("a refusal notice", () => {
  const MARKER = "HIDDEN-MARKER-2528-web";
  const words = "Upstream refused <this> request\n  policy & more";
  // what an older hub sent: the record's whole line as the notice's text and as model_refusal.raw
  const line = `{"type":"system","subtype":"model_refusal_fallback","content":"x","syntheticHidden":{"nested":{"deeper":"${MARKER}"}}}`;
  const refusal = { subtype: "model_refusal_fallback", original_model: "primary-x", fallback_model: "fallback-y", category: "cat-z", scope: "session", explanation: "Upstream refused", text: words };
  const items: Item[] = [
    { id: "u1", seq: 1, role: "user", kind: "text", text: "hi" } as Item,
    { id: "t1", seq: 2, role: "assistant", kind: "text", text: "working" } as Item,
    { id: "r1", seq: 3, role: "system", kind: "notice", text: words, model_refusal: refusal } as Item,
    { id: "t2", seq: 4, role: "assistant", kind: "text", text: "answer" } as Item,
  ];
  const legacy = items.map((i) => (i.id === "r1" ? ({ ...i, text: line, model_refusal: { ...refusal, raw: line } } as unknown as Item) : i));
  const render = (its: Item[]) => {
    const line = chatLines(its).find((l) => l.kind === "notice")!;
    return renderToStaticMarkup(<RefusalNotice item={line.item} />);
  };
  const escaped = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  it("is a line of its own, not folded into the work row", () => {
    const n = chatLines(items).find((l) => l.kind === "notice");
    expect(n?.kind === "notice" && n.item.id).toBe("r1");
  });
  it("in every chat, a terminal session's too: the model divider with the reason, short names only, no card and no record", () => {
    const claudeItems = items.map((i) => (i.id === "r1" ? { ...i, model_refusal: { ...refusal, original_model: "claude-opus-5-5", fallback_model: "claude-opus-5" } } : i));
    const html = render(claudeItems);
    expect(html).toContain('role="separator"');
    expect(html).toContain("data-model-refusal");
    expect(html).toContain('aria-label="模型已从 Opus 5.5 切换到 Opus 5 · 被拒绝"');
    expect(html).toContain("Opus 5.5 → Opus 5");
    // the ids only in the chip's hover text, as on every model divider (#5034): never on the line itself
    const shown = html.replace(/ title="[^"]*"/g, "");
    for (const hidden of ["bg-orange-tint", "claude-opus", "cat-z", "Upstream refused", "拒绝原文", "上游"]) expect(shown).not.toContain(hidden);
  });
  it("never shows the record's line an older hub sent, nor its hidden fields", () => {
    for (const its of [items, legacy]) {
      const html = render(its);
      expect(html).toContain("primary-x → fallback-y");
      expect(html).not.toContain(escaped(words));
      expect(html).not.toContain(MARKER);
      expect(html).not.toContain("syntheticHidden");
    }
  });
  it("an unknown or blocked record claims no switch: the quiet refused line, without its words", () => {
    const html = render(items.map((i) => (i.id === "r1" ? { ...i, model_refusal: { subtype: "model_refusal_future", text: "future words" } } : i)));
    expect(html).toContain('data-testid="refusal-notice"');
    expect(html).toContain("这条请求被拒绝了<");
    expect(html).not.toContain("→");
    expect(html).not.toContain("future words");
  });
});

describe("a refusal notice with the node's recovery marker (#7824)", () => {
  const words = "Upstream refused";
  const item = (refusal: Record<string, unknown>): Item[] => [
    { id: "u1", seq: 1, role: "user", kind: "text", text: "hi" } as Item,
    { id: "r1", seq: 2, role: "system", kind: "notice", text: words, model_refusal: refusal } as unknown as Item,
  ];
  const render = (refusal: Record<string, unknown>) => {
    const line = chatLines(item(refusal)).find((l) => l.kind === "notice")!;
    return renderToStaticMarkup(<RefusalNotice item={line.item} />);
  };
  it("says the node's recovery cause as the divider's reason", () => {
    const html = render({
      subtype: "model_refusal_fallback", original_model: "claude-opus-5-5", fallback_model: "claude-sonnet-5-5",
      category: "quota_exhausted", scope: "session",
    });
    expect(html).toContain("Opus 5.5 → Sonnet 5.5");
    expect(html).toContain("额度已用尽");
    expect(html).not.toContain("被拒绝");
  });
  it("says Refused for a runtime-written record", () => {
    const html = render({ subtype: "model_refusal_fallback", original_model: "claude-opus-5-5", fallback_model: "claude-sonnet-5-5", category: "cat-z", scope: "session", text: words });
    expect(html).toContain("被拒绝");
    expect(html).not.toContain("上游");
    expect(html).not.toContain("cat-z");
  });
});
