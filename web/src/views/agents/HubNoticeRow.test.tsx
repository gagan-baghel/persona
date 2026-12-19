// The hub line's buttons (#2897): each kind shows only its own, all on one line.
import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  const kept = new Map<string, string>();
  g.localStorage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
});

import HubNoticeView from "./HubNoticeView";
import type { HubNotice } from "../../lib/hub-update";

const noop = () => {};
const draw = (notice: HubNotice) => renderToStaticMarkup(<HubNoticeView notice={notice} onStatus={noop} onDismiss={noop} />);
const ids = (html: string) => [...html.matchAll(/data-testid="(hub-notice-[a-z-]+)"/g)].map((m) => m[1]);

describe("the hub line", () => {
  it("has 关闭 and 知道了 for auto-update, nothing to close", () => {
    const html = draw({ kind: "auto_on" });
    expect(ids(html)).toEqual(["hub-notice-auto-off", "hub-notice-seen"]);
    expect(html).toContain("空闲时自动更新");
  });
  it("has 更新 and × for a newer release version", () => {
    const html = draw({ kind: "available", version: "v2", build: 2 });
    expect(ids(html)).toEqual(["hub-notice-update", "hub-notice-dismiss"]);
    expect(html).toContain("新版本 v2");
    expect(html).toContain('title="Persona 服务器有新版本 v2 · 打开设置 › Persona 服务器"');
  });
  it("shows concise dev copy for web-dev builds while keeping the full version in tooltip and aria-label", () => {
    const version = "web-dev-1bb7070166b2-202612120419";
    const html = draw({ kind: "available", version, build: 202612120419 });
    expect(ids(html)).toEqual(["hub-notice-update", "hub-notice-dismiss"]);
    expect(html).toContain(">开发版有更新<");
    expect(html).not.toContain(`>${version}<`);
    const full = `Persona 服务器有新版本 ${version} · 打开设置 › Persona 服务器`;
    expect(html).toContain(`title="${full}"`);
    expect(html).toContain(`aria-label="${full}"`);
  });
  it("only closes a rollback or a new image", () => {
    expect(ids(draw({ kind: "rolled_back", why: "x", build: 2 }))).toEqual(["hub-notice-dismiss"]);
    expect(ids(draw({ kind: "new_image", version: "0.3.1" }))).toEqual(["hub-notice-dismiss"]);
  });
  it("has no buttons while it updates", () => {
    expect(ids(draw({ kind: "updating", what: "下载中" }))).toEqual([]);
  });
  it("stays strictly single-line with truncated text and single-line action labels", () => {
    const html = draw({ kind: "available", version: "web-dev-1bb7070166b2-202612120419", build: 202612120419 });
    expect(html).toContain("flex-nowrap");
    expect(html).not.toContain("flex-wrap");
    expect(html).toContain("truncate");
    expect(html).not.toContain("wrap-anywhere");
    expect(html.match(/<button [^>]*data-testid="hub-notice-update"[^>]*>/)?.[0]).toContain("whitespace-nowrap");
    const autoHtml = draw({ kind: "auto_on" });
    for (const b of autoHtml.match(/<button [^>]*data-testid="hub-notice-(auto-off|seen)"[^>]*>/g)!) expect(b).toContain("whitespace-nowrap");
  });
  it("shows a single-line Review button and dismiss button when auto-update is paused for incompatible clients", () => {
    const html = draw({ kind: "client_compat_paused", version: "v2", build: 2, count: 2, candidateId: "c1" });
    expect(ids(html)).toEqual(["hub-notice-review", "hub-notice-dismiss"]);
    expect(html).toContain("自动更新已暂停 · 2 台设备需更新 App");
    expect(html).toContain("flex-nowrap");
    expect(html.match(/<button [^>]*data-testid="hub-notice-review"[^>]*>/)?.[0]).toContain("whitespace-nowrap");
  });
});
