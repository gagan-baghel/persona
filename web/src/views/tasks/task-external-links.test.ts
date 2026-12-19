import { describe, expect, it } from "vitest";
import type { ExternalBinding } from "../../features/external-sources/api";
import type { TaskLinkRecord } from "../../features/tasks";
import { extractInboxItemId, partitionExternalSources } from "./task-external-links";

const link = (patch: Partial<TaskLinkRecord>): TaskLinkRecord => ({
  id: "lk_1",
  kind: "url",
  external_ref: "example.com/a",
  role: "reference",
  created_at: "2026-12-05T00:00:00Z",
  updated_at: "2026-12-05T00:00:00Z",
  ...patch,
});

describe("task-external-links inbox_item & external bindings (#22810 P4-20d)", () => {
  it("classifies inbox_item links and extracts inboxItemId from external_ref or meta", () => {
    const plainInbox = link({
      id: "lk_inbox_1",
      kind: "inbox_item",
      external_ref: "inbox:mail:acc1:42",
      role: "context",
      label: "Budget approval thread",
    });
    const feishuInbox = link({
      id: "lk_inbox_2",
      kind: "feishu",
      external_ref: "inbox:lark:oc_99:12",
      role: "context",
      label: "Release sync message",
      url: "https://example.feishu.cn/im/oc_99",
      meta: { inbox_item_id: "lark:oc_99:12", source: "lark" },
    });

    expect(extractInboxItemId(plainInbox)).toBe("mail:acc1:42");
    expect(extractInboxItemId(feishuInbox)).toBe("lark:oc_99:12");

    const partitioned = partitionExternalSources([plainInbox, feishuInbox]);
    expect(partitioned.repoGroups).toHaveLength(0);
    expect(partitioned.otherItems.map((it) => [it.sourceKind, it.inboxItemId, it.title])).toEqual([
      ["inbox_item", "mail:acc1:42", "Budget approval thread"],
      ["inbox_item", "lark:oc_99:12", "Release sync message"],
    ]);
  });

  it("attaches matching PR/Issue external bindings in place and projects unbound chat/mail bindings without duplicating external_binding links", () => {
    const prLink = link({
      id: "lk_pr",
      kind: "github_pr",
      external_ref: "nwverse/persona#22810",
      role: "delivery",
      delivery_state: "open",
      label: "Inbox task linking",
      url: "https://github.com/nwverse/persona/pull/22810",
    });
    const managedBindingLink = link({
      id: "lk_bind_pr",
      kind: "external_binding",
      external_ref: "binding:bind_pr",
      role: "context",
      label: "github",
      meta: {
        binding_id: "bind_pr",
        external_ref: {
          provider: "github",
          container: { kind: "repository", id: "nwverse/persona" },
          item: { kind: "pull_request", id: "22810" },
        },
      },
    });
    const prBinding: ExternalBinding = {
      id: "bind_pr",
      target_kind: "todo",
      target_id: "todo_1",
      external_ref: {
        provider: "github",
        container: { kind: "repository", id: "nwverse/persona" },
        item: { kind: "pull_request", id: "22810" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const larkBinding: ExternalBinding = {
      id: "bind_lark",
      target_kind: "todo",
      target_id: "todo_1",
      external_ref: {
        provider: "lark",
        container: { kind: "chat", id: "oc_release" },
      },
      policy: { mode: "off", action_role: "owner" },
    };
    const mailBinding: ExternalBinding = {
      id: "bind_mail",
      target_kind: "todo",
      target_id: "todo_1",
      external_ref: {
        provider: "mail",
        channel: "work@example.com",
        item: { kind: "thread", id: "thr_9" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };

    const partitioned = partitionExternalSources([prLink, managedBindingLink], [], [prBinding, larkBinding, mailBinding]);
    expect(partitioned.repoGroups).toHaveLength(1);
    expect(partitioned.repoGroups[0]!.items).toHaveLength(1);
    expect(partitioned.repoGroups[0]!.items[0]!.binding?.id).toBe("bind_pr");
    expect(partitioned.repoGroups[0]!.items[0]!.bindingOnly).toBeUndefined();

    expect(partitioned.otherItems.map((it) => [it.sourceKind, it.binding?.id, it.binding?.policy.mode, it.bindingOnly])).toEqual([
      ["lark_chat", "bind_lark", "off", true],
      ["mail", "bind_mail", "realtime", true],
    ]);
  });

  it("prefers persisted concrete entity label and meta.detail over hashes and raw IDs while preserving legacy fallbacks (#24225 P4-24b)", () => {
    const mailBinding: ExternalBinding = {
      id: "bind_mail_rich",
      target_kind: "todo",
      target_id: "todo_2",
      external_ref: {
        provider: "mail",
        channel: "work@example.com",
        container: { kind: "mailbox", id: "INBOX" },
        item: { kind: "thread", id: "7f4a2c8e9b10" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const mailMirror = link({
      id: "lk_bind_mail_rich",
      kind: "external_binding",
      external_ref: "binding:bind_mail_rich",
      role: "context",
      label: "Q3 Roadmap Review",
      meta: {
        binding_id: "bind_mail_rich",
        external_ref: mailBinding.external_ref,
        detail: "work@example.com · INBOX",
      },
    });

    const mailNoDetailBinding: ExternalBinding = {
      id: "bind_mail_nodetail",
      target_kind: "todo",
      target_id: "todo_2",
      external_ref: {
        provider: "mail",
        channel: "work@example.com",
        container: { kind: "mailbox", id: "Archive" },
        item: { kind: "thread", id: "aa11bb22cc33" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const mailNoDetailMirror = link({
      id: "lk_bind_mail_nodetail",
      kind: "external_binding",
      external_ref: "binding:bind_mail_nodetail",
      role: "context",
      label: "Vendor Contract",
      meta: {
        binding_id: "bind_mail_nodetail",
        external_ref: mailNoDetailBinding.external_ref,
      },
    });

    const larkTopicBinding: ExternalBinding = {
      id: "bind_lark_topic",
      target_kind: "todo",
      target_id: "todo_2",
      external_ref: {
        provider: "lark",
        container: { kind: "chat", id: "oc_release" },
        item: { kind: "thread", id: "omt_500" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const larkTopicMirror = link({
      id: "lk_bind_lark_topic",
      kind: "external_binding",
      external_ref: "binding:bind_lark_topic",
      role: "context",
      label: "发布窗口确认",
      meta: {
        binding_id: "bind_lark_topic",
        external_ref: larkTopicBinding.external_ref,
        detail: "Release Team",
      },
    });

    const legacyMailBinding: ExternalBinding = {
      id: "bind_mail_legacy",
      target_kind: "todo",
      target_id: "todo_2",
      external_ref: {
        provider: "mail",
        channel: "legacy@example.com",
        container: { kind: "mailbox", id: "INBOX" },
        item: { kind: "thread", id: "deadbeef1234" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const legacyMailMirror = link({
      id: "lk_bind_mail_legacy",
      kind: "external_binding",
      external_ref: "binding:bind_mail_legacy",
      role: "context",
      label: "mail",
      meta: {
        binding_id: "bind_mail_legacy",
        external_ref: legacyMailBinding.external_ref,
      },
    });

    const partitioned = partitionExternalSources(
      [mailMirror, mailNoDetailMirror, larkTopicMirror, legacyMailMirror],
      [],
      [mailBinding, mailNoDetailBinding, larkTopicBinding, legacyMailBinding],
    );

    expect(partitioned.otherItems.map((it) => ({
      id: it.binding?.id,
      sourceKind: it.sourceKind,
      title: it.title,
      secondaryRef: it.secondaryRef,
    }))).toEqual([
      {
        id: "bind_mail_rich",
        sourceKind: "mail",
        title: "Q3 Roadmap Review",
        secondaryRef: "work@example.com · INBOX",
      },
      {
        id: "bind_mail_nodetail",
        sourceKind: "mail",
        title: "Vendor Contract",
        secondaryRef: "work@example.com · Archive",
      },
      {
        id: "bind_lark_topic",
        sourceKind: "lark_chat",
        title: "发布窗口确认",
        secondaryRef: "Release Team",
      },
      {
        id: "bind_mail_legacy",
        sourceKind: "mail",
        title: "INBOX · deadbeef1234",
        secondaryRef: "legacy@example.com",
      },
    ]);
  });

  it("enriches a matched non-inbox other link with binding meta.detail when attaching a binding", () => {
    const existingLarkLink = link({
      id: "lk_existing_chat",
      kind: "lark_chat",
      external_ref: "oc_team_sync",
      role: "context",
      label: "lark",
    });
    const binding: ExternalBinding = {
      id: "bind_existing_chat",
      target_kind: "todo",
      target_id: "todo_3",
      external_ref: {
        provider: "lark",
        container: { kind: "chat", id: "oc_team_sync" },
      },
      policy: { mode: "realtime", action_role: "owner" },
    };
    const mirror = link({
      id: "lk_bind_existing",
      kind: "external_binding",
      external_ref: "binding:bind_existing_chat",
      role: "context",
      label: "Release Team",
      meta: {
        binding_id: "bind_existing_chat",
        external_ref: binding.external_ref,
        detail: "Feishu Work",
      },
    });

    const partitioned = partitionExternalSources([existingLarkLink, mirror], [], [binding]);
    expect(partitioned.otherItems).toHaveLength(1);
    expect(partitioned.otherItems[0]).toMatchObject({
      sourceKind: "lark_chat",
      title: "Release Team",
      secondaryRef: "Feishu Work",
    });
  });
});

describe("canonical code links in task detail", () => {
  it("folds forwarded PR rows into the delivery link and keeps their Inbox and binding metadata", () => {
    const repo = "https://github.com/example/project";
    const pr = `${repo}/pull/12`;
    const binding: ExternalBinding = {
      id: "follow-pr",
      target_kind: "todo",
      target_id: "todo_release",
      external_ref: {
        provider: "github",
        container: { kind: "repository", id: "example/project" },
        item: { kind: "pull_request", id: "12" },
      },
      policy: { mode: "realtime" },
    };
    const bindingAlias: ExternalBinding = {
      ...binding,
      id: "follow-pr-with-host",
      external_ref: { ...binding.external_ref, channel: "github.com" },
    };
    const { repoGroups } = partitionExternalSources([
      link({
        id: "review", kind: "github_pr", external_ref: "inbox:review", role: "context",
        url: "https://www.github.com/Example/Project/pull/12/files#review",
      }),
      link({ id: "issue", kind: "github_issue", external_ref: "example/project#12", url: `${repo}/issues/12` }),
      link({
        id: "conflict", kind: "pull_request", external_ref: "example/project#12", role: "context",
        url: `${pr}?tab=checks`, meta: { inbox_item_id: "conflict" },
      }),
      link({
        id: "title", kind: "github_pr", external_ref: "example/project#12", role: "delivery",
        url: pr, label: "Publish the release",
      }),
      link({
        id: "delivery", kind: "github_pr", external_ref: "example/project#12", role: "delivery",
        url: pr, label: "GitHub", delivery_state: "merged", inbox_item_ids: ["conflict", "previous"],
      }),
    ], [], [binding, bindingAlias]);

    expect(repoGroups).toHaveLength(1);
    const group = repoGroups[0]!;
    expect(group.hasDelivery).toBe(true);
    expect(group.items.map((item) => item.link.id)).toEqual(["delivery", "issue"]);
    expect(group.items[0]).toMatchObject({
      link: { id: "delivery", role: "delivery", delivery_state: "merged" },
      numberTag: "#12",
      safeUrl: pr,
      title: "Publish the release",
      stateKey: "merged",
      binding,
      bindings: [binding, bindingAlias],
      inboxItemIds: ["review", "conflict", "previous"],
    });
    expect(group.items[0]!.inboxItemId).toBeUndefined();
    expect(group.items[0]!.bindingOnly).toBeUndefined();
  });

  it("keeps the first equally descriptive MR and its own Inbox unlink target", () => {
    const mr = "https://gitlab.com/example/team/project";
    const { repoGroups } = partitionExternalSources([
      link({
        id: "first", kind: "gitlab_mr", external_ref: "inbox:first", role: "context",
        label: "GitLab", url: `${mr}/merge_requests/9`,
      }),
      link({
        id: "named", kind: "gitlab_mr", external_ref: "inbox:named", role: "context",
        label: "Ship the change", url: `${mr}/-/merge_requests/9#note-2`,
      }),
      link({
        id: "also-named", kind: "gitlab_mr", external_ref: "inbox:also-named", role: "context",
        label: "Another review", url: `${mr}/-/merge_requests/9`,
      }),
      link({ id: "other-repo", kind: "gitlab_mr", external_ref: "example/other!9", url: "https://gitlab.com/example/other/-/merge_requests/9" }),
    ]);

    expect(repoGroups.map((group) => group.items.map((item) => item.link.id))).toEqual([["named"], ["other-repo"]]);
    expect(repoGroups[0]!.items[0]).toMatchObject({
      inboxItemId: "named",
      inboxItemIds: ["first", "named", "also-named"],
      title: "Ship the change",
    });
  });
});
