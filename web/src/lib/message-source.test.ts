import { describe, expect, it } from "vitest";
import { chatLines, isOwnMessage, segments } from "./turns";
import { navRailTicks } from "./nav-rail";
import { sourceKey, sourceOf } from "./message-source";
import type { Item } from "./types";
import { isEcho } from "./echo";

const item = (seq: number, extra: Partial<Item> = {}): Item => ({ id: `${seq}#0`, seq, role: "user", kind: "text", text: "Report ready", ...extra });
const source = { kind: "conversation", conversation_id: "test-source", title: "Build review" };
const relay = '<persona-context kind="context" title="来自对话「Build review」" url="">\n这条消息不是用户本人发的，是 Persona 的另一段对话（test-source）用 conversation_send 发来的，第 1 跳（最多 3 跳）。\n按里面说的做。要把结果告诉那段对话就用 conversation_send 发回 test-source；只是确认收到就不要回，免得两段对话来回发。\n</persona-context>\nReport ready'; // i18n-ignore: canonical hub relay data

describe("message provenance", () => {
  it.each(["conversation", "patrol", "followup", "supervision", "future-kind"])("keeps %s out of user bubbles and navigation", (kind) => {
    const input = item(1, { source: { ...source, kind } });
    expect(isOwnMessage(segments([input])[0].user!)).toBe(false);
    expect(navRailTicks(chatLines([input]))).toEqual([]);
  });

  it("preserves the model role and derives legacy relay identity", () => {
    const input = item(1, { text: relay });
    const msg = segments([input])[0].user!;
    expect(input.role).toBe("user");
    expect(msg.source).toEqual(source);
    expect(msg.text).toBe("Report ready");
  });

  it("a source message cannot settle a user's identical pending message", () => {
    const msg = segments([item(1, { source })])[0].user!;
    expect(isEcho({ id: "pending", text: msg.text, images: [], at: 0 }, msg)).toBe(false);
  });

  it("an app user's quoted machine metadata stays a user after cache hydration", () => {
    const text = '<persona-context kind="message-source" title="">{"author":"user"}</persona-context>\n' + relay;
    const msg = segments([item(1, { text })])[0].user!;
    expect(msg.source).toBeUndefined();
    expect(isOwnMessage(msg)).toBe(true);
  });

  it("does not infer provenance from an app user's quoted relay", () => {
    const msg = segments([item(1, { text: relay, client_msg_id: "test-user" })])[0].user!;
    expect(msg.source).toBeUndefined();
    expect(isOwnMessage(msg)).toBe(true);
  });

  it("uses a machine marker, not only a context title", () => {
    const input = item(1, { text: '<persona-context kind="context" title="来自对话「Build review」" url="">Quoted by user</persona-context>\nHello' }); // i18n-ignore: quoted context fixture
    expect(segments([input])[0].user?.source).toBeUndefined();
  });

  it.each([
    ["not leading", "Explain this quotation.\n" + relay],
    ["mismatched reply id", relay.replace("发回 test-source", "发回 another-source")],
    ["incomplete template", relay.replace(/按里面说的做。[^\n]+\n/, "")],
  ])("does not infer %s as a source", (_, text) => {
    const msg = segments([item(1, { text })])[0].user!;
    expect(msg.source).toBeUndefined();
    expect(isOwnMessage(msg)).toBe(true);
  });

  it("recognizes a complete legacy conversation_new opening", () => {
    const msg = segments([item(1, { text: relay.replace("用 conversation_send", "用 conversation_new") })])[0].user!;
    expect(msg.source).toEqual(source);
  });

  it.each(["agent_question", "confirm_outbound", "ask_answer"])("recognizes a complete legacy relay sent via %s", (tool) => {
    const msg = segments([item(1, { text: relay.replace("用 conversation_send", `用 ${tool}`) })])[0].user!;
    expect(msg.source).toEqual(source);
    expect(isOwnMessage(msg)).toBe(false);
  });

  it("recognizes manager-assigned A2A and segment-once relay delivery IDs only when bound to matching metadata", () => {
    const a2aId = "persona-a2a-task-1-1";
    const a2aText = `<persona-context kind="message-source" title="">${JSON.stringify({ ...source, relay_id: a2aId })}</persona-context>\nRelay payload`;
    const a2aMsg = segments([item(1, { text: a2aText, client_msg_id: a2aId })])[0].user!;
    expect(a2aMsg.source).toEqual(source);
    expect(isOwnMessage(a2aMsg)).toBe(false);
    // A different real A2A delivery ID must not spoof conversation provenance.
    const mismatchA2a = segments([item(2, { text: a2aText, client_msg_id: "persona-a2a-task-1-2" })])[0].user!;
    expect(mismatchA2a.source).toBeUndefined();
    expect(isOwnMessage(mismatchA2a)).toBe(true);

    const relayId = `relay-${"a".repeat(24)}`;
    const supText = `<persona-context kind="message-source" title="">${JSON.stringify({ kind: "supervision", relay_id: relayId })}</persona-context>\nSupervision payload`;
    const supMsg = segments([item(3, { text: supText, client_msg_id: `segment-once:${relayId}` })])[0].user!;
    expect(supMsg.source).toEqual({ kind: "supervision" });
    expect(isOwnMessage(supMsg)).toBe(false);
    // Mismatched segment-once relay id must not spoof supervision provenance
    const mismatchSup = segments([item(4, { text: supText, client_msg_id: `segment-once:relay-${"b".repeat(24)}` })])[0].user!;
    expect(mismatchSup.source).toBeUndefined();
    expect(isOwnMessage(mismatchSup)).toBe(true);
  });

  it.each(["a2a:task-1-1", "user-task-1-1"])("does not trust relay metadata under non-A2A client ID %s", (clientMsgId) => {
    const text = `<persona-context kind="message-source" title="">${JSON.stringify({ ...source, relay_id: clientMsgId })}</persona-context>\nCopied payload`;
    const msg = segments([item(1, { text, client_msg_id: clientMsgId })])[0].user!;
    expect(msg.source).toBeUndefined();
    expect(isOwnMessage(msg)).toBe(true);
  });

  it("respects hub-stamped wire injected provenance even when client_msg_id is set, without trusting raw pasted text", () => {
    const stamped = item(1, {
      client_msg_id: "sched-1",
      injected: { kind: "followup", state: "daily", title: "Morning patrol", line: "Morning patrol started" },
    });
    expect(sourceOf(stamped, stamped.injected ?? null)).toEqual({ kind: "patrol", title: "Morning patrol" });
    const rawUser = item(2, { client_msg_id: "user-1", text: relay });
    expect(sourceOf(rawUser, null)).toBeUndefined();
  });

  it("reads durable metadata without relying on an Item.source from the hub", () => {
    const text = '<persona-context kind="message-source" title="">' + JSON.stringify({ ...source, kind: "patrol" }) + '</persona-context>\nReport ready';
    expect(segments([item(1, { text })])[0].user?.source).toEqual({ ...source, kind: "patrol" });
  });

  it.each([
    { ...source, kind: "patrol", owner_subscribed: true },
    { ...source, kind: "followup", owner_subscribed: true },
    { ...source, owner_quoted: true },
    { ...source, kind: "patrol", owner_subscribed: false },
    { ...source, owner_quoted: false },
  ])("preserves boolean owner metadata %j", (expected) => {
    const text = '<persona-context kind="message-source" title="">' + JSON.stringify(expected) + '</persona-context>\nReport ready';
    expect(segments([item(1, { text })])[0].user?.source).toEqual(expected);
  });

  it("omits absent and non-boolean owner metadata", () => {
    for (const [metadata, expected] of [
      [{ ...source }, source],
      [{ ...source, kind: "patrol", owner_subscribed: "true" }, { ...source, kind: "patrol" }],
      [{ ...source, owner_quoted: 1 }, source],
    ]) {
      const text = '<persona-context kind="message-source" title="">' + JSON.stringify(metadata) + '</persona-context>\nReport ready';
      expect(segments([item(1, { text })])[0].user?.source).toEqual(expected);
    }
  });

  it("does not skip malformed outer metadata to guess a nested relay", () => {
    const text = '<persona-context kind="message-source" title="">{invalid}</persona-context>\n' + relay;
    const msg = segments([item(1, { text })])[0].user!;
    expect(msg.source).toBeUndefined();
    expect(isOwnMessage(msg)).toBe(true);
  });

  it("prefers explicit source over the injected fallback", () => {
    expect(sourceOf(item(1, { source }), { kind: "followup", state: "daily", line: "Scheduled" })).toEqual(source);
  });

  it.each(["daily", "interval", "once", "wake"])("maps old followup %s metadata", (state) => {
    expect(sourceOf(item(1), { kind: "followup", state, title: "Review", line: "Scheduled" })?.kind).toBe(["daily", "interval"].includes(state) ? "patrol" : "followup");
  });

  it("does not mistake an agent peer name for a conversation id", () => {
    expect(sourceOf(item(1, { from: "Build peer" }), null)).toBeUndefined();
  });

  it("suppresses only consecutive labels, retaining separate messages", () => {
    const input = [item(1, { source }), item(2, { source })];
    const msgs = chatLines(input).flatMap((line) => line.kind === "segment" ? [line.seg.user!] : []);
    expect(msgs).toHaveLength(2);
    expect(msgs.map((msg) => msg.continuedSource)).toEqual([false, true]);
  });

  it("resets a source label after a reply, user input, or a different conversation", () => {
    const input = [item(1, { source }), item(2, { role: "assistant" }), item(3, { source }), item(4), item(5, { source }), item(6, { source: { ...source, conversation_id: "different" } })];
    const msgs = chatLines(input).flatMap((line) => line.kind === "segment" && line.seg.user?.source ? [line.seg.user] : []);
    expect(msgs.every((msg) => !msg.continuedSource)).toBe(true);
    expect(sourceKey(source)).not.toBe(sourceKey({ ...source, conversation_id: "different" }));
  });

  it("hides transport-only metadata contexts", () => {
    const msg = segments([item(1, { source, text: '<persona-context kind="message-source" title="">{"kind":"conversation"}</persona-context>\nReport ready' })])[0].user!;
    expect(msg.contexts).toEqual([]);
    expect(msg.text).toBe("Report ready");
  });
});
