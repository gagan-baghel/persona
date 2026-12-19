import { afterEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { adminCatalog } from "./catalog";
import { addUsageSource, attributeSessionOwner, bindManagerOwner, createOwnerSubject, editUsageSource, enrollDeviceOwner, getAdminManagers, getAdminSessions, getDeviceOwner, getManagerOwner, getOwnerSubjects, getOwnerSubjectsOverview, getUsageSources, inspectSessionOwnership, removeUsageSource, renameOwnerSubject, revokeAdminShare, saveUsageSettings, testUsageSource, unbindManagerOwner, addLinkMachine, addServiceMachine, adminApi, AdminError, errorText, handleLoginRequired, getExtensions, getMarkets, installExtension, linkPair, previewExtension, repairConnector, resetExtensionRoot, setCenter, setCsrf, setTransport, uninstallExtension, uploadExtension, withdrawDeviceOwner } from "./api";

type Call = { url: string; init: RequestInit };

function stub(status: number, body: unknown, headers: Record<string, string> = {}) {
  const calls: Call[] = [];
  setTransport(async (url, init) => {
    calls.push({ url, init });
    return new Response(typeof body === "string" ? body : JSON.stringify(body), { status, headers });
  });
  return calls;
}

afterEach(() => {
  resetExtensionRoot();
  setCsrf("");
  handleLoginRequired(() => {});
});

describe("adminApi", () => {
  it("reads without a body or CSRF header", async () => {
    setCsrf("tok");
    const calls = stub(200, { ok: true });
    expect(await adminApi("/overview")).toEqual({ ok: true });
    expect(calls[0].url).toBe("/api/v1/admin/overview");
    expect(calls[0].init.method).toBe("GET");
    expect(calls[0].init.body).toBeUndefined();
    expect(calls[0].init.credentials).toBe("same-origin");
    expect((calls[0].init.headers as Record<string, string>)["X-Persona-CSRF"]).toBeUndefined();
  });

  it("sends JSON and the CSRF token on writes, {} when there is nothing to send", async () => {
    setCsrf("tok");
    const calls = stub(200, {});
    await adminApi("/logout", "POST");
    await adminApi("/hub", "PUT", { name: "x" });
    const h0 = calls[0].init.headers as Record<string, string>;
    expect(h0["Content-Type"]).toBe("application/json");
    expect(h0["X-Persona-CSRF"]).toBe("tok");
    expect(calls[0].init.body).toBe("{}");
    expect(calls[1].init.body).toBe('{"name":"x"}');
  });

  it("drops the CSRF token and calls back on login_required", async () => {
    setCsrf("tok");
    const gone = vi.fn();
    handleLoginRequired(gone);
    stub(401, { error: "login required", code: "login_required" });
    await expect(adminApi("/overview")).rejects.toBeInstanceOf(AdminError);
    expect(gone).toHaveBeenCalledOnce();
    const calls = stub(200, {});
    await adminApi("/logout", "POST");
    expect((calls[0].init.headers as Record<string, string>)["X-Persona-CSRF"]).toBeUndefined();
  });

  it("does not treat a wrong password as a lost session", async () => {
    const gone = vi.fn();
    handleLoginRequired(gone);
    stub(401, { error: "bad password", code: "bad_password" });
    const err = (await adminApi("/login", "POST", { password: "x" }).catch((e) => e)) as AdminError;
    expect(err.code).toBe("bad_password");
    expect(errorText(err)).toBe("密码错误");
    expect(gone).not.toHaveBeenCalled();
  });

  it("reports how long to wait when rate limited", async () => {
    stub(429, { error: "too many", code: "rate_limited", retry_after: 30 });
    expect(errorText(await adminApi("/login", "POST").catch((e) => e))).toBe("尝试次数过多，请在 30 秒后重试。");
    stub(429, { error: "too many", code: "rate_limited" }, { "Retry-After": "12" });
    expect(errorText(await adminApi("/login", "POST").catch((e) => e))).toBe("尝试次数过多，请在 12 秒后重试。");
  });

  it("explains the setup code errors", async () => {
    stub(401, { error: "bad setup code", code: "bad_setup_code" });
    expect(errorText(await adminApi("/setup", "POST").catch((e) => e))).toContain("personad hub admin setup-code");
    stub(403, { error: "setup code required", code: "setup_code_required" });
    expect(errorText(await adminApi("/setup", "POST").catch((e) => e))).toBe("请先输入设置码");
  });

  it("keeps a non-JSON error readable", async () => {
    stub(502, "Bad Gateway");
    const err = (await adminApi("/overview").catch((e) => e)) as AdminError;
    expect(err.status).toBe(502);
    expect(errorText(err)).toBe("Bad Gateway");
  });
});

describe("the center and connectors", () => {
  const body = (c: Call) => JSON.parse(String(c.init.body));

  it("sets a center, with confirm only when asked to", async () => {
    setCsrf("tok");
    const calls = stub(200, { role: "center" });
    await setCenter("hub/1");
    await setCenter("hub/1", true);
    expect(calls[0].url).toBe("/api/v1/admin/peers/hub%2F1/center");
    expect(calls[0].init.method).toBe("POST");
    expect(body(calls[0])).toEqual({ confirm: false });
    expect(body(calls[1])).toEqual({ confirm: true });
  });

  it("adds a computer either way", async () => {
    const calls = stub(200, { machine: {}, restart: { required: false, reasons: [] } });
    await addLinkMachine({ id: "air", name: "Air", icon: "laptop" });
    await addServiceMachine({ id: "example-workstation", name: "开发机", icon: "server", pair_link: "persona://connector?fp=f&code=c", proxy: "socks5://192.0.2.5:1080" });
    expect(body(calls[0])).toEqual({ kind: "link", id: "air", name: "Air", icon: "laptop" });
    expect(body(calls[1])).toEqual({ kind: "service", id: "example-workstation", name: "开发机", icon: "server", pair_link: "persona://connector?fp=f&code=c", proxy: "socks5://192.0.2.5:1080" });
    await linkPair("air");
    expect(calls[2].url).toBe("/api/v1/admin/machines/air/link-pair");
    await repairConnector("example-workstation", "persona://connector?fp=f&code=c", "");
    expect(calls[3].url).toBe("/api/v1/admin/machines/example-workstation/connector");
    expect(body(calls[3])).toEqual({ pair_link: "persona://connector?fp=f&code=c" });
  });

  it("shows the hub's own words for a failed pairing and a member's refusal", async () => {
    stub(502, { error: "连不上那台电脑的连接器：192.0.2.30:18663：connection refused", code: "pair_failed" });
    expect(errorText(await addServiceMachine({ id: "d", name: "d", icon: "server", pair_link: "x" }).catch((e) => e))).toBe("连不上那台电脑的连接器：192.0.2.30:18663：connection refused");
    stub(409, { error: "这台 Persona 服务器是组里的成员，设备由中心服务器「书房」管理：到它的管理界面去", code: "member_hub" });
    expect(errorText(await adminApi("/devices").catch((e) => e))).toContain("中心服务器「书房」");
    stub(400, { error: "no ssh", code: "ssh_unsupported" });
    expect(errorText(await addLinkMachine({ id: "a", name: "a", icon: "laptop" }).catch((e) => e))).toContain("电脑主动连接");
  });
});

describe("extensions", () => {
  it("returns every uninstall warning without changing the successful result", async () => {
    const warnings = ["清理 /tmp/example-one", "清理 /tmp/example-two", "清理 /tmp/example-one"];
    stub(200, { ok: true, warnings });
    expect(await uninstallExtension("example", false)).toEqual({ ok: true, warnings });
  });
  it("uploads the package as it is, with the CSRF token and its name in the query", async () => {
    setCsrf("tok");
    const calls = stub(200, { preview_id: "p" });
    const file = new File([new Uint8Array([1, 2, 3])], "notes 1.0.tar.gz");
    await uploadExtension(file, "example-notes");
    // the first call finds out which routes the hub has (the list)
    expect(calls[0].url).toBe("/api/v1/admin/extensions");
    expect(calls[1].url).toBe("/api/v1/admin/extensions/upload?name=notes+1.0.tar.gz&upgrade=example-notes");
    const h = calls[1].init.headers as Record<string, string>;
    expect(h["Content-Type"]).toBe("application/octet-stream");
    expect(h["X-Persona-CSRF"]).toBe("tok");
    expect(calls[1].init.body).toBe(file);
    await uploadExtension(file);
    expect(calls[2].url).toBe("/api/v1/admin/extensions/upload?name=notes+1.0.tar.gz");
  });

  it("installs what was previewed, with its digest", async () => {
    const calls = stub(200, {});
    await previewExtension("dir:/opt/p");
    await installExtension({ preview_id: "p1", permissions_digest: "d1", manifest: { id: "x", name: "X", version: "1" }, permissions: [], expires_at: "" });
    await uninstallExtension("x", true);
    expect(calls[1].init.body).toBe('{"source":"dir:/opt/p"}');
    expect(calls[2].init.body).toBe('{"preview_id":"p1","permissions_digest":"d1"}');
    expect(calls[3].url).toBe("/api/v1/admin/extensions/x");
    expect(calls[3].init.method).toBe("DELETE");
    expect(calls[3].init.body).toBe('{"keep_data":true}');
  });

  it("reads the list once to find the routes, and uses a hub's old ones before #1844", async () => {
    let calls = stub(200, { extensions: [{ id: "a" }], can_install: true, upload_most: 1 });
    expect((await getExtensions()).extensions.map((e) => e.id)).toEqual(["a"]);
    expect(calls.map((c) => c.url)).toEqual(["/api/v1/admin/extensions"]);

    resetExtensionRoot();
    calls = [];
    setTransport(async (url, init) => {
      calls.push({ url, init });
      if (url.startsWith("/api/v1/admin/extensions")) return new Response(JSON.stringify({ error: "not found" }), { status: 404 });
      if (url.endsWith("/markets")) return new Response(JSON.stringify({ markets: [{ id: "m1", plugins: 2 }] }));
      return new Response(JSON.stringify({ plugins: [{ id: "b" }], can_install: true, upload_most: 1 }));
    });
    expect((await getExtensions()).extensions.map((e) => e.id)).toEqual(["b"]);
    expect((await getMarkets()).map((m) => m.extensions)).toEqual([2]);
    expect(calls.map((c) => c.url)).toEqual(["/api/v1/admin/extensions", "/api/v1/admin/plugins", "/api/v1/admin/plugins/-/markets"]);
  });

  it("loads the admin assistant roster and degrades cleanly on older hubs returning 404", async () => {
    setCsrf("tok");
    const calls = stub(200, {
      managers: [{ id: "assistant", name: "Persona", online: true, default: true, builtin: true }],
      default: "assistant",
    });
    expect(await getAdminManagers()).toEqual({
      managers: [{ id: "assistant", name: "Persona", online: true, default: true, builtin: true }],
      default: "assistant",
    });
    expect(calls[0].url).toBe("/api/v1/admin/managers");
    expect(calls[0].init.method).toBe("GET");
    const headers = calls[0].init.headers as Record<string, string>;
    expect(headers["X-Persona-Manager"]).toBeUndefined();
    expect(headers["X-Persona-CSRF"]).toBeUndefined();

    stub(404, { error: "not found" });
    expect(await getAdminManagers()).toBeNull();

    stub(503, { error: "store unavailable" });
    await expect(getAdminManagers()).rejects.toMatchObject({ status: 503 });
  });

  it.each([
    { lang: "en", offline: "currently offline", unknown: "No assistant with this ID", invalid: "isn't valid" },
    { lang: "zh-Hans", offline: "当前离线", unknown: "找不到该助手", invalid: "助手参数无效" },
    { lang: "ja", offline: "オフラインです", unknown: "アシスタントが見つかりません", invalid: "アシスタント指定が正しくありません" },
  ])("maps assistant routing error codes to plain language in $lang", async ({ lang, offline, unknown, invalid }) => {
    await initI18n(lang, adminCatalog);
    try {
      expect(errorText(new AdminError(503, "raw", { code: "assistant_offline" }))).toContain(offline);
      expect(errorText(new AdminError(404, "raw", { code: "no_manager" }))).toContain(unknown);
      expect(errorText(new AdminError(400, "raw", { code: "invalid_manager" }))).toContain(invalid);
    } finally {
      await initI18n("zh-Hans", adminCatalog);
    }
  });
});

describe("usage sources (docs/server/usage-windows.md「Account-pool gateways」)", () => {
  it("reads, saves, edits, tests and removes through /usage-sources, with the CSRF token on writes", async () => {
    setCsrf("tok");
    const calls = stub(200, { source: { id: "s1" }, sources: [] });
    await getUsageSources();
    await saveUsageSettings({ enabled: false, poll_minutes: 15 });
    await addUsageSource({ type: "relay", url: "https://gateway.example.com", key: "k" });
    await editUsageSource("a/b", { enabled: false });
    await testUsageSource({ id: "s1", type: "generic", url: "https://gateway.example.com/u", clear_key: true });
    await removeUsageSource("s1");
    expect(calls.map((c) => `${c.init.method} ${c.url.replace("/api/v1/admin", "")}`)).toEqual([
      "GET /usage-sources",
      "PUT /usage-sources",
      "POST /usage-sources",
      "PUT /usage-sources/a%2Fb",
      "POST /usage-sources/test",
      "DELETE /usage-sources/s1",
    ]);
    expect(JSON.parse(String(calls[1].init.body))).toEqual({ enabled: false, poll_minutes: 15 });
    expect(JSON.parse(String(calls[4].init.body))).toEqual({ id: "s1", type: "generic", url: "https://gateway.example.com/u", clear_key: true });
    for (const c of calls.slice(1)) expect((c.init.headers as Record<string, string>)["X-Persona-CSRF"]).toBe("tok");
  });
});

describe("trusted sharing ownership (docs/server/agent-sharing.md「Trusted ownership」)", () => {
  it("lists, creates, reads, enrolls and withdraws with CSRF on every write", async () => {
    setCsrf("tok");
    const calls = stub(200, { subjects: [] });
    await getOwnerSubjects();
    await createOwnerSubject("Me", "Created from admin");
    await getDeviceOwner("dev/1");
    await enrollDeviceOwner("dev/1", "sub-1", 0, "Enrolled");
    await withdrawDeviceOwner("dev/1", 1, "Withdrawn");
    expect(calls.map((c) => `${c.init.method} ${c.url.replace("/api/v1/admin", "")}`)).toEqual([
      "GET /owner-subjects",
      "POST /owner-subjects",
      "GET /devices/dev%2F1/owner",
      "PUT /devices/dev%2F1/owner",
      "DELETE /devices/dev%2F1/owner",
    ]);
    expect(JSON.parse(String(calls[1].init.body))).toEqual({ label: "Me", reason: "Created from admin" });
    expect(JSON.parse(String(calls[3].init.body))).toEqual({ owner_subject: "sub-1", expected_revision: 0, reason: "Enrolled" });
    expect(JSON.parse(String(calls[4].init.body))).toEqual({ expected_revision: 1, reason: "Withdrawn" });
    for (const c of [calls[1], calls[3], calls[4]]) {
      expect((c.init.headers as Record<string, string>)["X-Persona-CSRF"]).toBe("tok");
    }
  });

  it("loads owner overview, renames owners, lists machine sessions, inspects and attributes with CSRF on writes", async () => {
    setCsrf("tok");
    const calls = stub(200, { subjects: [], sessions: [], total: 0 });
    await getOwnerSubjectsOverview();
    await renameOwnerSubject("sub/1", "Alice", 1, "Renamed");
    await getAdminSessions("box/1", "legacy");
    await inspectSessionOwnership("box/1", "sess/1");
    await attributeSessionOwner("box/1", "sess/1", {
      verification_id: "ver-1",
      verification_version: "v-1",
      owner_subject: "sub/1",
      expected_owner_revision: 0,
      confirmed: true,
      reason: "Claimed",
    });
    expect(calls.map((c) => `${c.init.method} ${c.url.replace("/api/v1/admin", "")}`)).toEqual([
      "GET /owner-subjects/overview",
      "PUT /owner-subjects/sub%2F1",
      "GET /sessions?machine_id=box%2F1&q=legacy",
      "GET /sessions/box%2F1/sess%2F1/ownership-inspection",
      "POST /sessions/box%2F1/sess%2F1/owner",
    ]);
    expect(JSON.parse(String(calls[1].init.body))).toEqual({ label: "Alice", expected_revision: 1, reason: "Renamed" });
    expect(JSON.parse(String(calls[4].init.body))).toEqual({
      verification_id: "ver-1",
      verification_version: "v-1",
      owner_subject: "sub/1",
      expected_owner_revision: 0,
      confirmed: true,
      reason: "Claimed",
    });
    for (const c of [calls[1], calls[4]]) {
      expect((c.init.headers as Record<string, string>)["X-Persona-CSRF"]).toBe("tok");
    }
  });

  it.each([
    {
      lang: "zh-Hans",
      unsupported: "这类会话不支持分享",
      outdated: "这台电脑上的 Persona 需要更新",
      offline: "电脑当前不可用",
      mesh: "通过其他 Persona 服务器连接的电脑暂不支持分享",
    },
    {
      lang: "en",
      unsupported: "This kind of conversation can't be shared",
      outdated: "Persona on this computer needs an update",
      offline: "This computer is currently unavailable",
      mesh: "connected through another Persona server",
    },
    {
      lang: "ja",
      unsupported: "この種類の会話は共有できません",
      outdated: "このコンピューターの Persona の更新が必要です",
      offline: "コンピューターは現在利用できません",
      mesh: "別の Persona サーバー経由で接続されたコンピューター",
    },
  ])("maps sharing error codes to plain language in $lang", async ({ lang, unsupported, outdated, offline, mesh }) => {
    await initI18n(lang, adminCatalog);
    try {
      expect(errorText(new AdminError(409, "raw", { code: "source_unsupported" }))).toContain(unsupported);
      expect(errorText(new AdminError(409, "raw", { code: "source_incomplete" }))).toContain(unsupported);
      expect(errorText(new AdminError(409, "raw", { code: "node_outdated" }))).toContain(outdated);
      expect(errorText(new AdminError(503, "raw", { code: "machine_offline" }))).toContain(offline);
      expect(errorText(new AdminError(409, "raw", { code: "mesh_machine_unsupported" }))).toContain(mesh);
    } finally {
      await initI18n("zh-Hans", adminCatalog);
    }
  });

  it("binds/unbinds assistant managers and revokes any share with CSRF and audit reason", async () => {
    setCsrf("tok");
    const calls = stub(200, { share_id: "sh-1", revision: 2, status: "revoked", target_kind: "assistant", owner_subject: "sub-1", manager_id: "assistant", audit_id: "aud-1", notified_credentials: 2 });
    await getManagerOwner("assistant/1");
    await bindManagerOwner("assistant/1", "sub-1", 0, "Bind assistant to owner");
    await unbindManagerOwner("assistant/1", 1, "Unbind assistant");
    await revokeAdminShare("sh/1", { manager_id: "assistant", expected_revision: 1, reason: "Contains accidental secret" });
    expect(calls.map((c) => `${c.init.method} ${c.url.replace("/api/v1/admin", "")}`)).toEqual([
      "GET /managers/assistant%2F1/owner",
      "PUT /managers/assistant%2F1/owner",
      "DELETE /managers/assistant%2F1/owner",
      "DELETE /shares/sh%2F1",
    ]);
    expect(JSON.parse(String(calls[1].init.body))).toEqual({ owner_subject: "sub-1", expected_revision: 0, reason: "Bind assistant to owner" });
    expect(JSON.parse(String(calls[2].init.body))).toEqual({ expected_revision: 1, reason: "Unbind assistant" });
    expect(JSON.parse(String(calls[3].init.body))).toEqual({ manager_id: "assistant", expected_revision: 1, reason: "Contains accidental secret" });
    for (const c of [calls[1], calls[2], calls[3]]) {
      expect((c.init.headers as Record<string, string>)["X-Persona-CSRF"]).toBe("tok");
    }
  });
});
