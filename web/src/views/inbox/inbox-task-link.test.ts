import { describe, expect, it } from "vitest";
import type { InboxExternalEntity, InboxItem } from "../../lib/inbox";
import {
  buildEntityBindingInput,
  entityKindIcon,
  formatEntityDisplay,
  formatInboxSourceDisplay,
} from "./inbox-task-link";

describe("inbox-task-link concrete entity helpers (#24225 P4-24b)", () => {
  it("resolves mail threads to the mail envelope icon before falling back to chat thread icons", () => {
    expect(entityKindIcon("thread", "mail")).toBe("mail");
    expect(entityKindIcon("thread", "MAIL")).toBe("mail");
    expect(entityKindIcon("thread", "email")).toBe("mail");
    expect(entityKindIcon("thread", "lark")).toBe("chat");
    expect(entityKindIcon("chat", "lark")).toBe("chat");
    expect(entityKindIcon("pull_request", "github")).toBe("pullRequest");
    expect(entityKindIcon("pull_request", "gitlab")).toBe("merge");
    expect(entityKindIcon("merge_request", "gitlab")).toBe("merge");
    expect(entityKindIcon("issue", "github")).toBe("target");
    expect(entityKindIcon("doc", "lark")).toBe("file");
    expect(entityKindIcon("repository", "github")).toBe("git");
    expect(entityKindIcon("unknown", "custom")).toBe("link");
  });

  it("formats concrete display info for mail threads, Lark topic/chat pairs, GitHub PRs, and legacy hubs", () => {
    const mailEntity: InboxExternalEntity = {
      ref: {
        provider: "mail",
        channel: "work@example.com",
        container: { kind: "mailbox", id: "INBOX" },
        item: { kind: "thread", id: "7f4a2c8e9b10" },
      },
      kind: "thread",
      label: "邮件会话",
      name: "Q3 Roadmap Review",
      detail: "work@example.com · INBOX",
      default_bind: false,
      delivery_route: "supervisor_first",
    };
    expect(formatEntityDisplay(mailEntity)).toEqual({
      name: "Q3 Roadmap Review",
      label: "邮件会话",
      detail: "work@example.com · INBOX",
      icon: "mail",
      isMailThread: true,
    });

    const larkTopic: InboxExternalEntity = {
      ref: {
        provider: "lark",
        container: { kind: "chat", id: "oc_release" },
        item: { kind: "thread", id: "omt_42" },
      },
      kind: "thread",
      label: "话题",
      name: "发布窗口确认",
      detail: "Release Team",
      default_bind: false,
      delivery_route: "supervisor_first",
    };
    expect(formatEntityDisplay(larkTopic)).toEqual({
      name: "发布窗口确认",
      label: "话题",
      detail: "Release Team",
      icon: "chat",
      isMailThread: false,
    });

    const ghPr: InboxExternalEntity = {
      ref: {
        provider: "github",
        channel: "github.com",
        container: { kind: "repository", id: "nwverse/persona" },
        item: { kind: "pull_request", id: "24194" },
      },
      kind: "pull_request",
      label: "拉取请求 #24194",
      name: "Fix false INCOMPLETE verdicts",
      detail: "nwverse/persona",
      default_bind: true,
      delivery_route: "agent_if_live",
    };
    expect(formatEntityDisplay(ghPr)).toEqual({
      name: "Fix false INCOMPLETE verdicts",
      label: "拉取请求 #24194",
      detail: "nwverse/persona",
      icon: "pullRequest",
      isMailThread: false,
    });

    // Legacy hub omitting name & detail falls back to label without duplicate badge or blank detail
    const legacyMail: InboxExternalEntity = {
      ref: {
        provider: "mail",
        container: { kind: "mailbox", id: "INBOX" },
        item: { kind: "thread", id: "abc123def456" },
      },
      kind: "thread",
      label: "邮件会话",
      default_bind: false,
      delivery_route: "supervisor_first",
    };
    expect(formatEntityDisplay(legacyMail)).toEqual({
      name: "邮件会话",
      icon: "mail",
      isMailThread: true,
    });
  });

  it("builds bindInboxEntityToTask payloads forwarding trimmed name/detail and omitting blank hints", () => {
    const rich: InboxExternalEntity = {
      ref: {
        provider: "mail",
        container: { kind: "mailbox", id: "INBOX" },
        item: { kind: "thread", id: "7f4a2c8e9b10" },
      },
      kind: "thread",
      label: "Email thread",
      name: "  Q3 Roadmap Review  ",
      detail: "  work@example.com · INBOX ",
      default_bind: false,
      delivery_route: "supervisor_first",
    };
    expect(buildEntityBindingInput(rich)).toEqual({
      external_ref: rich.ref,
      label: "Q3 Roadmap Review",
      detail: "work@example.com · INBOX",
    });

    const legacy: InboxExternalEntity = {
      ref: { provider: "lark", container: { kind: "chat", id: "oc_team" } },
      kind: "chat",
      label: "Chat",
      name: "   ",
      detail: "",
      default_bind: false,
      delivery_route: "supervisor_first",
    };
    expect(buildEntityBindingInput(legacy)).toEqual({
      external_ref: legacy.ref,
    });
  });

  it("formats compact source-item display for mail, Lark, and GitHub items", () => {
    const mailItem: InboxItem = {
      id: "mail:work:7f4a2c8e9b10:1",
      source: "mail",
      kind: "mail",
      account: "work",
      account_name: "work@example.com",
      title: "Re: Q3 Roadmap Review",
      sender: "Alice",
      preview: "Updated milestones attached",
      count: 1,
      mail: { account_id: "work", mailbox: "INBOX", uids: [1], from: { name: "Alice Chen", email: "alice@example.com" } },
    };
    expect(formatInboxSourceDisplay(mailItem)).toEqual({
      icon: "mail",
      title: "Re: Q3 Roadmap Review",
      context: "Alice Chen · work@example.com",
    });

    const larkItem: InboxItem = {
      id: "lark:oc_team:42",
      source: "lark",
      kind: "mention",
      account: "feishu",
      account_name: "Lark",
      title: "发布窗口确认",
      where: "Release Team",
      sender: "Bob",
      preview: "Can we ship tomorrow?",
      count: 1,
      lark: { feed_id: "oc_team", is_group: true, is_topic: true },
    };
    expect(formatInboxSourceDisplay(larkItem)).toEqual({
      icon: "chat",
      title: "发布窗口确认",
      context: "Release Team · Bob",
    });
  });
});
