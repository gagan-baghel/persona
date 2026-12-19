// @vitest-environment jsdom
// "Desktop" on a Linux computer's page (#18142): the iOS app's rules, and the reported port.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { t } from "../../i18n";
import { DesktopSection } from "./DesktopSection";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("DesktopSection", () => {
  it("opens the live screen for VNC that answered, with the port it greeted on", () => {
    act(() => root.render(<DesktopSection mid="box" desktop={{ vnc: true, port: 5901, version: "RFB 003.008", security_types: [2] }} online screenModule />));
    const link = host.querySelector<HTMLAnchorElement>("a");
    expect(link?.getAttribute("href")).toMatch(/\/screen\/box$/);
    expect(host.textContent).toContain(t("machines-desktopsection.vnc_detail", { port: "5901", version: "RFB 003.008" }));
  });

  it("says how to set up a server, and why a sign-in can't be used, with no way in", () => {
    act(() => root.render(<DesktopSection mid="box" desktop={{ vnc: false }} online screenModule />));
    expect(host.textContent).toContain(t("machines-desktopsection.no_server"));
    expect(host.querySelector("a")).toBeNull();
    act(() => root.render(<DesktopSection mid="box" desktop={{ vnc: true, security_types: [18] }} online screenModule />));
    expect(host.textContent).toContain(t("machines-desktopsection.unsupported"));
    act(() => root.render(<DesktopSection mid="box" desktop={{ vnc: true, security_types: [22, 2] }} online screenModule />));
    expect(host.textContent).toContain(t("machines-desktopsection.unsupported"));
    expect(host.querySelector("a")).toBeNull();
  });

  it("shows nothing offline or with the live screen off", () => {
    act(() => root.render(<DesktopSection mid="box" desktop={{ vnc: true }} online={false} screenModule />));
    expect(host.querySelector('[data-testid="desktop-section"]')).toBeNull();
    act(() => root.render(<DesktopSection mid="box" desktop={{ vnc: true }} online screenModule={false} />));
    expect(host.querySelector('[data-testid="desktop-section"]')).toBeNull();
  });
});
