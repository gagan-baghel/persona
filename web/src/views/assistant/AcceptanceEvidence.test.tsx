// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { setToken } from "../../lib/api";
import type { Todo } from "../../lib/todos";
import { machineID } from "../../lib/ids-wire";
import { resetSignedURLCache } from "../../lib/url-sign";
import { mockUrlSignFetch } from "../../test/url-sign-fixture";
import { AcceptanceEvidence, evidenceURL } from "./AcceptanceEvidence";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const todo: Todo = { id: "demo", title: "Preview export", created_at: "", updated_at: "" };
describe("criterion evidence", () => {
  it("shows a merged observation beside an old waiting claim", () => {
    const html = renderToStaticMarkup(<AcceptanceEvidence todo={{ ...todo, pr_status: {
      url: "https://github.com/example/demo/pull/12", title: "Export preview", state: "merged", draft: false,
      review: "approved", checks: "success", conflicts: false, checked_at: new Date().toISOString(),
    } }} entry={{ criterion: "PR delivered", mark: "met", evidence: "Waiting for https://github.com/example/demo/pull/12", by: "agent:demo/worker" }} />);
    expect(html).toContain('data-testid="acceptance-pr"');
    expect(html).toContain("已合入");
  });
  it("does not present old observations as current", () => {
    const html = renderToStaticMarkup(<AcceptanceEvidence todo={{ ...todo, pr_status: {
      url: "https://github.com/example/demo/pull/12", state: "open", draft: false,
      review: "approved", checks: "success", conflicts: false, checked_at: "2000-01-01T00:00:00Z",
    } }} entry={{ criterion: "PR delivered", mark: "met", evidence: "https://github.com/example/demo/pull/12" }} />);
    expect(html).toContain("状态未知");
    expect(html).not.toContain("已合入");
  });
  it("previews images only on a linked computer", () => {
    const entry = { criterion: "Preview", mark: "met" as const, artifacts: [{ kind: "image" as const, machine_id: machineID("demo"), path: "/tmp/example.png", label: "Preview" }] };
    expect(renderToStaticMarkup(<AcceptanceEvidence todo={todo} entry={entry} />)).not.toContain("<img");
    expect(renderToStaticMarkup(<AcceptanceEvidence todo={{ ...todo, agents: [{ machine_id:"demo", session_id: "worker", linked_at: "" }] }} entry={entry} />)).toContain("<img");
  });
  it("retains structured PR links with unknown observations and labels both builds", () => {
    const html = renderToStaticMarkup(<AcceptanceEvidence todo={todo} entry={{ criterion: "Delivery", mark: "stale", artifacts: [
      { kind: "pr", url: "https://github.com/example/demo/pull/12" },
      { kind: "deploy", build: "build-1", current_build: "build-2", stale: true, observed_at: new Date().toISOString() },
    ] }} />);
    expect(html).toContain('href="https://github.com/example/demo/pull/12"');
    expect(html).toContain("状态未知");
    expect(html).toContain("核对时 build");
    expect(html).toContain("build-1");
    expect(html).toContain("build-2");
  });
  it("retains terminal merged artifact observations regardless of age", () => {
    const artifact = { kind: "pr" as const, url: "https://github.com/example/demo/pull/12", observed_state: "merged" as const, observed_at: "2000-01-01T00:00:00Z" };
    const old = renderToStaticMarkup(<AcceptanceEvidence todo={todo} entry={{ criterion: "Delivery", mark: "met", artifacts: [artifact] }} />);
    expect(old).toContain("已合入");
    expect(old).not.toContain("状态未知");
    const fresh = renderToStaticMarkup(<AcceptanceEvidence todo={todo} entry={{ criterion: "Delivery", mark: "met", artifacts: [{ ...artifact, observed_at: new Date().toISOString() }] }} />);
    expect(fresh).toContain("已合入");
  });
  it("rejects unsafe evidence links", () => {
    expect(evidenceURL("javascript:alert(1)")).toBeUndefined();
    expect(evidenceURL("https://user:secret@example.com")).toBeUndefined();
    expect(evidenceURL("https://example.com/result")).toBe("https://example.com/result");
  });
});

it("renders drive and share evidence from linked Windows nodes", async () => {
  resetSignedURLCache();
  setToken("tok-test");
  vi.stubGlobal("fetch", mockUrlSignFetch());
  try {
    for (const path of [String.raw`C:\reports\preview.png`, "d:/reports/preview.png", String.raw`\\server\share\preview.png`]) {
      const host = document.createElement("div");
      document.body.append(host);
      const root = createRoot(host);
      await act(async () => root.render(<AcceptanceEvidence todo={{ ...todo, agents: [{ machine_id: "demo", session_id: "worker", linked_at: "" }] }} entry={{ criterion: "Preview", mark: "met", artifacts: [{ kind: "image", machine_id: machineID("demo"), path }] }} />));
      for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
      const image = host.querySelector("img");
      expect(image).not.toBeNull();
      expect(image!.getAttribute("alt")).toBe("preview.png");
      expect(image!.getAttribute("src")).toContain("sig=v1.test");
      expect(image!.getAttribute("src")).not.toContain("token=");
      act(() => root.unmount());
      host.remove();
    }
  } finally {
    resetSignedURLCache();
    vi.unstubAllGlobals();
  }
});

 it("retains old forge-confirmed merged delivery facts", () => {
 const html = renderToStaticMarkup(<AcceptanceEvidence todo={{...todo, pr_status: {url:"https://github.com/example/demo/pull/12",state:"merged",draft:false,review:"approved",checks:"success",conflicts:false,checked_at:"2000-01-01T00:00:00Z"}}} entry={{criterion:"Delivery",mark:"met",evidence:"https://github.com/example/demo/pull/12"}} />);
 expect(html).toContain("已合入");
 expect(html).not.toContain("状态未知");
 });

 it("does not let old task facts mask a merged criterion observation", () => {
 const url="https://github.com/example/demo/pull/12";
 const html=renderToStaticMarkup(<AcceptanceEvidence todo={{...todo,other_prs:[{url,state:"open",draft:false,review:"required",checks:"pending",conflicts:false,checked_at:"2000-01-01T00:00:00Z"}]}} entry={{criterion:"Delivery",mark:"met",artifacts:[{kind:"pr",url,observed_state:"merged",observed_at:new Date().toISOString()}]}} />);
 expect(html).toContain("已合入");
 expect(html).not.toContain("状态未知");
 expect(html).not.toContain("待评审");
 });

 it.each([['included','已确认核对时的改动仍在服。'],['unknown','暂无法核实核对时的改动是否仍在服。'],['not_in','已确认核对时的改动不再在服。']] as const)("shows deployment containment %s separately from build identity",(observed_state,label)=>{
 const html=renderToStaticMarkup(<AcceptanceEvidence todo={todo} entry={{criterion:"Deployment",mark:"met",artifacts:[{kind:"deploy",head_oid:"a".repeat(40),build:"old",current_build:"new",observed_at:new Date().toISOString(),observed_state}]}} />);
 expect(html).toContain(label);
 expect(html).toContain("new");
 });

it("shows one latest repository observation when primary and additional facts overlap", () => {
 const url="https://github.com/example/demo/pull/12";
 const old={url,state:"open" as const,draft:false,review:"required" as const,checks:"pending" as const,conflicts:false,checked_at:"2000-01-01T00:00:00Z"};
 const html=renderToStaticMarkup(<AcceptanceEvidence todo={{...todo,pr_status:old,other_prs:[{...old,url:`${url}/#discussion`,state:"merged",checked_at:"2026-12-02T12:00:00Z"}]}} entry={{criterion:"Delivery",mark:"open",artifacts:[{kind:"pr",url}]}}/>);
 expect(html.match(/data-testid="acceptance-pr"/g)).toHaveLength(1);
 expect(html).toContain("已合入");
 expect(html).not.toContain("状态未知");
});

it("keeps screenshot evidence sharp at high display density by loading its original", async () => {
  resetSignedURLCache();
  setToken("tok-test");
  vi.stubGlobal("fetch", mockUrlSignFetch());
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () => root.render(<AcceptanceEvidence todo={{ ...todo, agents: [{ machine_id: "demo", session_id: "worker", linked_at: "" }] }} entry={{ criterion: "Preview", mark: "met", artifacts: [{ kind: "image", machine_id: machineID("demo"), path: "/evidence/preview.png" }] }} />));
    for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
    const image = host.querySelector("img")!;
    expect(image.getAttribute("loading")).toBe("eager");
    const url = new URL(image.src, location.href);
    expect(url.pathname).toBe("/api/v1/machines/demo/file/download");
    expect(url.searchParams.get("path")).toBe("/evidence/preview.png");
    expect(url.searchParams.get("inline")).toBe("1");
    expect(url.searchParams.get("sig")).toBe("v1.test");
    expect(url.searchParams.get("token")).toBeNull();
    expect(image.className).toContain("w-auto");
    expect(image.className).toContain("h-auto");
  } finally {
    act(() => root.unmount());
    host.remove();
    resetSignedURLCache();
    vi.unstubAllGlobals();
  }
});
