// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import type { InboxItem } from "../../lib/inbox";
import { handoffContent, keepHandoffMail } from "./handoff-content";

vi.mock("../../lib/mail", () => ({ mailReading: () => ({ kind: "full" }) }));

const mail: InboxItem = {
  id: "mail:example", account: "one", account_name: "Mail", source: "mail", kind: "mail",
  title: "The release", count: 1, preview: "First part", version: "current",
  mail: { account_id: "one", uids: [1, 2], mailbox: "Archive" },
};

afterEach(() => vi.unstubAllGlobals());

describe("the handoff's Inbox context", () => {
  it("uses the full detail already on screen without a read", async () => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    const page = { ...mail, context: "First and last parts", mail_body_truncated: false };
    await expect(handoffContent(mail, page)).resolves.toEqual(page);
    expect(fetch).not.toHaveBeenCalled();
  });

  it("keeps the stored context and adds the rest from the matching open email", async () => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    const release = keepHandoffMail(mail, { text: "The last part" });
    try {
      const page = { ...mail, context: "Earlier messages and first part", mail_body_truncated: true };
      await expect(handoffContent(mail, page)).resolves.toMatchObject({ context: "Earlier messages and first part\n\nThe last part" });
      expect(fetch).not.toHaveBeenCalled();
    } finally { release(); }
  });

  it("reads the current detail and fetches the full body when no matching snapshot exists", async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...mail, context: "First part", mail_body_truncated: true })))
      .mockResolvedValueOnce(new Response(JSON.stringify({ message: { text: "Complete body" } })));
    vi.stubGlobal("fetch", fetch);
    const page = { ...mail, version: "previous", context: "Previous conversation" };
    await expect(handoffContent(mail, page)).resolves.toMatchObject({ context: "First part\n\nComplete body" });
    expect(fetch.mock.calls.map(([url]) => url)).toEqual(["/api/v1/inbox/mail:example", "/api/v1/mail/messages/one/2?mailbox=Archive"]);
  });
});
