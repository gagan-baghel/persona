// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { navigate, readAdminAssistant, searchForPage, setAdminAssistant, useAdminAssistant, usePage } from "./router";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

function Probe() {
  const page = usePage();
  const assistant = useAdminAssistant();
  return <div data-page={page} data-assistant={assistant === undefined ? "<undefined>" : JSON.stringify(assistant)} />;
}

beforeEach(() => {
  history.replaceState(null, "", "/admin/extensions");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  history.replaceState(null, "", "/");
});

describe("admin router query & assistant scope", () => {
  it("parses ?assistant= strictly without falling back on empty or repeated values", () => {
    expect(readAdminAssistant("")).toBeUndefined();
    expect(readAdminAssistant("?mock=app")).toBeUndefined();
    expect(readAdminAssistant("?assistant=work")).toBe("work");
    expect(readAdminAssistant("?assistant=")).toBe("");
    expect(readAdminAssistant("?assistant=a&assistant=b")).toBe("a,b");
  });

  it("updates ?assistant=, clears stale extension and #network, and notifies useAdminAssistant", () => {
    history.replaceState(null, "", "/admin/extensions?mock=app&extension=rsshub&assistant=a&assistant=b#network");
    act(() => root.render(<Probe />));
    const el = () => host.firstElementChild as HTMLElement;
    expect(el().dataset.assistant).toBe('"a,b"');

    act(() => setAdminAssistant("work-mac"));
    expect(location.pathname).toBe("/admin/extensions");
    expect(location.search).toBe("?mock=app&assistant=work-mac");
    expect(location.hash).toBe("");
    expect(el().dataset.assistant).toBe('"work-mac"');

    act(() => setAdminAssistant(undefined));
    expect(location.search).toBe("?mock=app");
    expect(el().dataset.assistant).toBe("<undefined>");
  });

  it("reacts to popstate when moving across history entries", () => {
    history.replaceState(null, "", "/admin/extensions");
    act(() => root.render(<Probe />));
    const el = () => host.firstElementChild as HTMLElement;
    expect(el().dataset.assistant).toBe("<undefined>");

    act(() => setAdminAssistant("work-mac"));
    expect(el().dataset.assistant).toBe('"work-mac"');

    history.replaceState(null, "", "/admin/extensions?assistant=lab");
    act(() => {
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(el().dataset.assistant).toBe('"lab"');
  });

  it("strips extension-private params when navigating away from Extensions while keeping dev params", () => {
    expect(searchForPage("machines", "?mock=app&theme=dark&extension=rsshub&assistant=work")).toBe("?mock=app&theme=dark");
    expect(searchForPage("network", "?extension=rsshub&assistant=work")).toBe("");
    expect(searchForPage("extensions", "?mock=app&extension=rsshub&assistant=work")).toBe("?mock=app&extension=rsshub&assistant=work");

    history.replaceState(null, "", "/admin/extensions?mock=app&extension=rsshub&assistant=work#network");
    act(() => root.render(<Probe />));
    const el = () => host.firstElementChild as HTMLElement;
    expect(el().dataset.page).toBe("extensions");
    expect(el().dataset.assistant).toBe('"work"');

    act(() => navigate("machines"));
    expect(location.pathname).toBe("/admin/machines");
    expect(location.search).toBe("?mock=app");
    expect(location.hash).toBe("");
    expect(el().dataset.page).toBe("machines");
    expect(el().dataset.assistant).toBe("<undefined>");
  });
});
