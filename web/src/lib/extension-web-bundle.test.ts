import { afterEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import * as hub from "./api";
import { uiPlaces } from "./extension-ui-slots";
import { stampedHeaders } from "./manager-choice";
import { ACTION_BYTES_MOST, BUNDLE_PAYLOAD_BYTES_MOST, QUERY_REQUEST_BYTES_MOST, QUERY_RESPONSE_BYTES_MOST } from "./html-runtime/limits";
import {
  buildWebBundleReviewPrompt,
  createHubWebBundleClient,
  isWebBundleEnabled,
  isWebBundleUseRejected,
  formatByteSize,
  highestFindingSeverity,
  partitionWebBundleActions,
  summarizeBundleFiles,
  webBundleRoot,
  type WebBundlePageStatus,
} from "./extension-web-bundle";

afterEach(() => vi.restoreAllMocks());

describe("extension Web bundle fail-closed authorization gate", () => {
  it("advertises the Web bundle renderer without dropping the discovery manager", async () => {
    const request = vi.spyOn(hub, "api").mockResolvedValue({ ui: [] });
    await uiPlaces("nav_page", undefined, undefined, "work");
    expect(request).toHaveBeenCalledWith(expect.stringContaining("/-/ui?"), expect.objectContaining({
      headers: { ...stampedHeaders("work"), "X-Persona-UI-Capabilities": "web_bundle" },
    }));
  });

  it("summarizes bundle files, upgrade diffs, static scan severities, and Hub paths", () => {
    const summary = summarizeBundleFiles([
      { path: "index.html", sha256: "aaa", bytes: 1000, diff: "modified" },
      { path: "assets/new.png", sha256: "bbb", bytes: 500, diff: "added" },
      { path: "assets/old.png", sha256: "ccc", bytes: 9999, diff: "removed" },
      { path: "style.css", sha256: "ddd", bytes: 250, diff: "unchanged" },
    ]);
    expect(summary).toEqual({ totalFiles: 3, totalBytes: 1750, added: 1, modified: 1, removed: 1 });
    expect(highestFindingSeverity([])).toBeNull();
    expect(highestFindingSeverity([
      { id: "1", code: "A", severity: "info", summary: "info" },
      { id: "2", code: "B", severity: "high", summary: "high" },
      { id: "3", code: "C", severity: "warning", summary: "warn" },
    ])).toBe("high");
    expect(formatByteSize(512)).toBe("512 B");
    expect(formatByteSize(2048)).toBe("2.0 KB");
    expect(formatByteSize(2 * 1024 * 1024)).toBe("2.00 MB");
    expect(webBundleRoot("steam", "mahjong")).toContain("/steam/-/web-bundles/mahjong");
  });
});

describe("extension Web bundle Hub control endpoints", () => {
  const digest = "a".repeat(64);
  const pageRevision = "sample-page-revision";
  const activation = "sample-activation";
  const initial = {
    identity: { extension_id: "fixture-web", page_id: "example", owner: "fixture-owner" },
    entry: "index.html",
    tier: "privileged",
    state: "reviewed_pending_owner",
    activation_id: activation,
    page_revision: pageRevision,
    digest,
    publisher: "unsigned",
    files: [{ path: "index.html", sha256: digest, bytes: 20 }],
    upgrade_diff: [{ path: "index.html", before: "b".repeat(64), after: digest }],
    static_scan_summary: { findings: ["script_element (index.html)"] },
    action_contract: { allowed_actions: ["preview", "reset"], confirm_actions: ["preview"], destructive_actions: ["reset"],
      biometric_actions: ["reset"], biometric_or_confirm_actions: ["preview"] },
    allowed_queries: ["read", 1],
    backend_artifact_digest: "c".repeat(64),
  };
  const grant = { id: "grant", digest, page_revision: pageRevision, granted_at: "2026-12-04T12:00:00Z" };
  const binding = { digest, page_revision: pageRevision, activation_id: activation, grant_id: grant.id, backend_artifact_digest: initial.backend_artifact_digest };

  it("pins read-only queries to the grant and bounds both encoded directions independently", async () => {
    const client = createHubWebBundleClient();
    const signal = new AbortController().signal;
    const data = { rows: ["a".repeat(20000)] };
    const body = JSON.stringify({ data }).padEnd(QUERY_RESPONSE_BYTES_MOST);
    const read = (value: string) => new Response(value, { headers: { "Content-Type": "application/json" } });
    const request = vi.spyOn(hub, "apiBlob").mockImplementation(async (_, init) => init!.readBlob!(read(body), init!.signal));
    const params = { filter: "a".repeat(QUERY_REQUEST_BYTES_MOST - JSON.stringify({ ...binding, params: { filter: "" } }).length) };
    await expect(client.queryData("fixture-web", "example", "read", { ...binding, params, signal })).resolves.toEqual({ data });
    expect(request).toHaveBeenCalledWith("/extensions/fixture-web/web-bundles/example/queries/read", expect.objectContaining({
      method: "POST", json: { ...binding, params }, signal,
    }));
    await expect(client.queryData("fixture-web", "example", "read", { ...binding, params: { filter: params.filter + "é" }, signal })).rejects.toThrow();
    expect(request).toHaveBeenCalledTimes(1);
    request.mockImplementationOnce(async (_, init) => init!.readBlob!(read(body + " ")));
    await expect(client.queryData("fixture-web", "example", "read", { ...binding, signal })).rejects.toThrow("exceeds blob limit");
  });

  it("preserves legacy action values, structured params and the confirmed gesture within the action budget", async () => {
    const client = createHubWebBundleClient();
    const signal = new AbortController().signal;
    const reply = { toast: "OK", state: "saved", data: { count: 2 } };
    const request = vi.spyOn(hub, "apiBlob").mockResolvedValue(new Blob([JSON.stringify(reply)]));
    for (const input of [{ payload: { key: "value" } }, { params: { rows: [1, 2] } }]) {
      const intent = { ...binding, ...input, confirmed: true };
      await expect(client.invokeAction("fixture-web", "example", "reset", { ...intent, signal })).resolves.toEqual(reply);
      expect(request).toHaveBeenLastCalledWith("/extensions/fixture-web/web-bundles/example/actions/reset", expect.objectContaining({
        method: "POST", json: { ...intent, user_gesture: true }, signal,
      }));
    }
    await expect(client.invokeAction("fixture-web", "example", "reset", {
      ...binding, params: "é".repeat(ACTION_BYTES_MOST / 2), confirmed: true, signal,
    })).rejects.toThrow();
    expect(request).toHaveBeenCalledTimes(2);
  });

  it("distinguishes lost authority from query failures", () => {
    expect(isWebBundleUseRejected(new hub.ApiError(409, "", { code: "web_bundle_stale" }))).toBe(true);
    expect(isWebBundleUseRejected(new hub.ApiError(403, "", { code: "web_bundle_grant_revoked" }))).toBe(true);
    expect(isWebBundleUseRejected(new hub.ApiError(403, "", { code: "web_bundle_query_forbidden" }))).toBe(false);
  });

  it("sends the host method and consumes the reference with only the same instance and manager", async () => {
    const client = createHubWebBundleClient();
    const signal = new AbortController().signal;
    const instance = { ...binding, manager: "assistant", signal };
    const reference = { ref: "opaque", expires_at: "2026-12-01T12:00:30Z", clear_after_seconds: 30 };
    const delivery = { text: "fixture", sensitive: true, clear_after_seconds: 30 };
    const request = vi.spyOn(hub, "apiBlob")
      .mockResolvedValueOnce(new Blob([JSON.stringify({ protected_copy: reference })]))
      .mockResolvedValueOnce(new Blob([JSON.stringify(delivery)]));
    const result = await client.invokeAction("fixture-web", "example", "preview", { ...instance, confirmed: true, verification_method: "owner_confirm" });
    expect(result.protected_copy).toEqual(reference);
    expect(request.mock.calls[0][1]?.json).toEqual({ ...binding, user_gesture: true, confirmed: true, verification_method: "owner_confirm" });
    expect(await client.consumeCopyRef("fixture-web", "example", reference.ref, instance)).toEqual(delivery);
    expect(request).toHaveBeenLastCalledWith("/extensions/fixture-web/web-bundles/example/copy-refs/opaque/consume", expect.objectContaining({
      method: "POST", signal, json: binding, headers: request.mock.calls[0][1]?.headers,
    }));
  });

  it("reads a large sealed page through the bounded JSON reader, not the action budget", async () => {
    const client = createHubWebBundleClient();
    const script = "x".repeat(1024 * 1024);
    const body = JSON.stringify({ digest, revision: pageRevision, entry: "index.html", html: "", assets: {}, resources: { scripts: { "assets/main.js": script } } });
    const request = vi.spyOn(hub, "apiBlob").mockImplementation(async (_, init) =>
      init!.readBlob!(new Response(body, { headers: { "Content-Type": "application/json; charset=utf-8" } })));
    const payload = await client.loadBundle("fixture-web", "example", { digest });
    expect(payload.resources?.scripts?.["assets/main.js"]).toBe(script);
    expect(body.length).toBeGreaterThan(ACTION_BYTES_MOST);
    request.mockImplementationOnce(async (_, init) => init!.readBlob!(new Response(body, {
      headers: { "Content-Type": "application/json", "Content-Length": String(BUNDLE_PAYLOAD_BYTES_MOST + 1) },
    })));
    await expect(client.loadBundle("fixture-web", "example", { digest })).rejects.toThrow();
  });

  it("accepts the exact encoded limit and refuses one extra streamed byte without a length header", async () => {
    const client = createHubWebBundleClient();
    const body = JSON.stringify({ digest, revision: pageRevision, entry: "index.html", html: "", assets: {} });
    const padded = body.padEnd(BUNDLE_PAYLOAD_BYTES_MOST, " ");
    const read = (text: string) => new Response(text, { headers: { "Content-Type": "application/json" } });
    const request = vi.spyOn(hub, "apiBlob").mockImplementation(async (_, init) => init!.readBlob!(read(padded)));
    await expect(client.loadBundle("fixture-web", "example", { digest })).resolves.toMatchObject({ digest });
    request.mockImplementationOnce(async (_, init) => init!.readBlob!(read(padded + " ")));
    await expect(client.loadBundle("fixture-web", "example", { digest })).rejects.toThrow("exceeds blob limit");
  });

  it("only sends bound owner decisions and projects the current capabilities", async () => {
    const request = vi.spyOn(hub, "api")
      .mockResolvedValueOnce(initial)
      .mockResolvedValueOnce({ ...initial, state: "enabled", grant })
      .mockResolvedValueOnce({ ...initial, revoked: true, page_revision: "revision-after-revoke" });
    const client = createHubWebBundleClient();
    const path = "/extensions/fixture-web/-/web-bundles/example";
    const opts = { digest, revision: pageRevision };

    const status = await client.getStatus("fixture-web", "example");
    expect(status.files[0]).toMatchObject({ diff: "modified", previous_sha256: "b".repeat(64) });
    expect(status.static_findings).toMatchObject([{ summary: "script_element (index.html)" }]);
    expect(status.publisher.verified).toBe(false);
    expect(status.allowed_actions).toEqual(["preview", "reset"]);
    expect(status.allowed_queries).toEqual(["read"]);
    expect(status.confirm_actions).toEqual(["preview"]);
    expect(status.destructive_actions).toEqual(["reset"]);
    expect(status.biometric_actions).toEqual(["reset"]);
    expect(status.biometric_or_confirm_actions).toEqual(["preview"]);
    expect(isWebBundleEnabled(await client.authorize("fixture-web", "example", opts))).toBe(true);
    const revoked = await client.revoke("fixture-web", "example", opts);
    expect(revoked.revision).toBe("revision-after-revoke");
    expect(revoked.state).toBe("reviewed_pending_owner");
    expect(revoked.revoked).toBe(true);

    const intent = { digest, page_revision: pageRevision };
    expect(request.mock.calls.map(([url, args]) => [url, args?.json])).toEqual([
      [path, undefined],
      [path + "/authorize", intent],
      [path + "/revoke", intent],
    ]);
  });

  it.each(["official_signed", "third_party_signed", "unsigned"])("opens a receipt-free %s grant and projects its source", async (provenance) => {
    vi.spyOn(hub, "api").mockResolvedValueOnce({ ...initial, publisher: "fixture-key", provenance, state: "enabled", grant });
    const status = await createHubWebBundleClient().getStatus("fixture-web", "example");
    expect(status.provenance).toBe(provenance);
    expect(status.publisher.verified).toBe(provenance !== "unsigned");
    expect(status.authorized_at).toBe(grant.granted_at);
    expect(status.grant_id).toBe(grant.id);
    expect(isWebBundleEnabled(status)).toBe(true);
  });

  it.each([{ id: "" }, { granted_at: "" }, { digest: "old" }, { page_revision: "old" }])("rejects malformed or stale grants: %o", async (change) => {
    vi.spyOn(hub, "api").mockResolvedValueOnce({ ...initial, state: "enabled", grant: { ...grant, ...change } });
    await expect(createHubWebBundleClient().getStatus("fixture-web", "example")).rejects.toThrow();
  });

  it("never infers source or active authority from a publisher or stray grant", async () => {
    vi.spyOn(hub, "api").mockResolvedValueOnce({ ...initial, provenance: "unknown", publisher: "official_signed", grant });
    const status = await createHubWebBundleClient().getStatus("fixture-web", "example");
    expect(status.provenance).toBeUndefined();
    expect(status.publisher.verified).toBe(false);
    expect(status.grant_id).toBeUndefined();
    expect(isWebBundleEnabled(status)).toBe(false);
  });

  it("passes through optional extension_version and package_dir when present and leaves them undefined on older servers", async () => {
    const client = createHubWebBundleClient();
    vi.spyOn(hub, "api")
      .mockResolvedValueOnce({ ...initial, extension_version: "1.4.2", package_dir: "/var/lib/persona/extensions/installed/fixture-web" })
      .mockResolvedValueOnce(initial);

    const modern = await client.getStatus("fixture-web", "example");
    expect(modern.extension_version).toBe("1.4.2");
    expect(modern.package_dir).toBe("/var/lib/persona/extensions/installed/fixture-web");

    const legacy = await client.getStatus("fixture-web", "example");
    expect(legacy.extension_version).toBeUndefined();
    expect(legacy.package_dir).toBeUndefined();
  });
});

describe("partitionWebBundleActions and buildWebBundleReviewPrompt", () => {
  const sampleStatus = (overrides: Partial<WebBundlePageStatus> = {}): WebBundlePageStatus => ({
    extension_id: "personal-vault",
    extension_name: "Personal Archive",
    extension_version: "0.9.1",
    package_dir: "/home/user/.persona/extensions/installed/personal-vault",
    page_id: "vault",
    page_title: "Personal Archive",
    provenance: "unsigned",
    publisher: { verified: false },
    tier: "privileged",
    entry: "index.html",
    state: "reviewed_pending_owner",
    digest: "a".repeat(64),
    revision: "rev-1",
    allowed_actions: ["save_record", "copy_field", "delete_record", "delete_subject", "export_zip"],
    allowed_queries: ["list_records", "get_record"],
    confirm_actions: ["delete_record", "delete_subject", "copy_field", "export_zip"],
    destructive_actions: ["delete_record", "delete_subject"],
    biometric_actions: ["delete_subject"],
    biometric_or_confirm_actions: ["copy_field"],
    files: [
      { path: "index.html", sha256: "1111", bytes: 2048, diff: "unchanged" },
      { path: "app.js", sha256: "2222", bytes: 12288, diff: "modified", previous_sha256: "0000" },
      { path: "old.js", sha256: "3333", bytes: 0, diff: "removed", previous_sha256: "3333" },
    ],
    static_findings: [],
    ...overrides,
  });

  it("deduplicates destructive and sensitive actions out of otherConfirm", () => {
    const groups = partitionWebBundleActions(sampleStatus());
    expect(groups.destructive).toEqual(["delete_record", "delete_subject"]);
    expect(groups.sensitive).toEqual(["delete_subject", "copy_field"]);
    expect(groups.otherConfirm).toEqual(["export_zip"]);
    expect(groups.routine).toEqual(["save_record"]);
    expect(groups.queries).toEqual(["list_records", "get_record"]);
  });

  it("builds a localized read-only security review prompt in zh-Hans, en, and ja", async () => {
    try {
      await initI18n("zh-Hans");
      const zh = buildWebBundleReviewPrompt(sampleStatus());
      expect(zh).toContain("Personal Archive (personal-vault, v0.9.1)");
      expect(zh).toContain("/home/user/.persona/extensions/installed/personal-vault");
      expect(zh).toContain("index.html (2.0 KB)");
      expect(zh).toContain("app.js (12 KB)");
      expect(zh).not.toContain("old.js");
      expect(zh).toContain("delete_record, delete_subject");
      expect(zh).toContain("copy_field");
      expect(zh).toContain("list_records, get_record");
      expect(zh).toContain("严禁修改任何文件");

      await initI18n("en");
      const en = buildWebBundleReviewPrompt(sampleStatus({ package_dir: undefined, extension_version: undefined }));
      expect(en).toContain("Personal Archive (personal-vault)");
      expect(en).not.toContain("v0.9.1");
      expect(en).toContain("~/.persona/extensions/installed/personal-vault/");
      expect(en).toContain("Do not modify any files");

      await initI18n("ja");
      const ja = buildWebBundleReviewPrompt(sampleStatus({
        tier: "static",
        allowed_actions: [],
        allowed_queries: [],
        confirm_actions: [],
        destructive_actions: [],
        biometric_actions: [],
        biometric_or_confirm_actions: [],
      }));
      expect(ja).toContain("オフライン静的ページ");
      expect(ja).toContain("ファイルは一切変更しないでください");
    } finally {
      await initI18n("en");
    }
  });
});
