// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../i18n";
import { resetManagerChoice } from "../../../lib/manager-choice";
import { resetRoster, setRoster } from "../../../lib/managers";
import { Button, Pill, Switch } from "../../../ui/atoms";
import { Row } from "../SettingsParts";
import {
  CrossAssistantBanner, DangerZone, DisclosureRow, IntegrationHero, ReadOnlyBanner, SectionHeading,
} from "./primitives";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  resetManagerChoice();
  setRoster({
    default: "assistant",
    managers: [
      { id: "assistant", name: "Default", builtin: true, online: true },
      { id: "work", name: "Work", builtin: false, online: true },
    ],
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetRoster();
  resetManagerChoice();
});

describe("integrations v2 shared primitives (#18077)", () => {
  it("renders IntegrationHero with top-right primary control and conditional body/actionStrip", () => {
    const onToggle = vi.fn();
    act(() => {
      root.render(
        <IntegrationHero
          mark={<span data-mark>M</span>}
          title="arXiv"
          badge="Extension"
          status={<span>Running · No setup needed</span>}
          control={<Switch on label="Enabled" onChange={onToggle} />}
        />,
      );
    });

    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.querySelector("[data-group]")).not.toBeNull();
    expect(hero.querySelector("h1")?.textContent).toBe("arXiv");
    expect(hero.textContent).toContain("Extension");
    expect(hero.textContent).toContain("Running · No setup needed");
    expect(hero.querySelector("[data-integration-hero-actions]")).toBeNull();
    const sw = hero.querySelector<HTMLButtonElement>('[data-integration-hero-control] [role="switch"]')!;
    expect(sw.getAttribute("aria-checked")).toBe("true");
    act(() => sw.click());
    expect(onToggle).toHaveBeenCalledWith(false);

    act(() => {
      root.render(
        <IntegrationHero
          title="Steam"
          status={<span>Signed out</span>}
          body={<p>Browse your library.</p>}
          actionTone="caution"
          actionStrip={<Button tone="accent" size="sm">Sign in</Button>}
        />,
      );
    });
    expect(host.querySelector("[data-integration-hero-actions]")?.className).toContain("bg-orange-tint");
    expect(host.querySelector("[data-integration-hero-actions]")?.textContent).toContain("Sign in");
  });

  it("renders SectionHeading with consistent semantic hierarchy and optional trailing content", () => {
    act(() => {
      root.render(<SectionHeading title="Account & connection" right={<span data-right>1</span>} />);
    });
    const heading = host.querySelector("h2")!;
    expect(heading.textContent).toBe("Account & connection");
    expect(heading.className).toContain("text-meta");
    expect(heading.className).toContain("font-semibold");
    expect(heading.className).toContain("text-ink");
    expect(host.querySelector("[data-right]")?.textContent).toBe("1");
  });

  it("toggles DisclosureRow, supports lazy mounting, and auto-opens once on anomaly", () => {
    function Harness() {
      const [alert, setAlert] = useState(false);
      return (
        <>
          <button type="button" data-trigger onClick={() => setAlert(true)}>Trigger alert</button>
          <DisclosureRow
            icon="lock"
            anchor="sandbox"
            title="Isolation"
            summary={alert ? "Isolated · 1 blocked" : "Isolated · No blocks"}
            badge={alert ? <Pill tone="orange">1 blocked</Pill> : undefined}
            tone={alert ? "caution" : "positive"}
            autoOpen={alert}
          >
            <div data-body>Sandbox details</div>
          </DisclosureRow>
          <DisclosureRow icon="sliders" anchor="lazy-row" title="Advanced" summary="2 settings" lazy>
            <div data-lazy-body>Lazy body</div>
          </DisclosureRow>
        </>
      );
    }

    act(() => root.render(<Harness />));
    const sandboxBtn = host.querySelector<HTMLButtonElement>('[data-disclosure-row="sandbox"] > button')!;
    const lazyBtn = host.querySelector<HTMLButtonElement>('[data-disclosure-row="lazy-row"] > button')!;

    expect(sandboxBtn.getAttribute("aria-expanded")).toBe("false");
    expect(sandboxBtn.textContent).toContain("Isolated · No blocks");
    expect(lazyBtn.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("[data-lazy-body]")).toBeNull();

    // Opening lazy row mounts body.
    act(() => lazyBtn.click());
    expect(lazyBtn.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("[data-lazy-body]")?.textContent).toBe("Lazy body");

    // Flipping autoOpen opens the sandbox row automatically and shows the highlight badge.
    act(() => host.querySelector<HTMLButtonElement>("[data-trigger]")!.click());
    expect(sandboxBtn.getAttribute("aria-expanded")).toBe("true");
    expect(sandboxBtn.textContent).toContain("1 blocked");

    // User can still collapse it manually afterward.
    act(() => sandboxBtn.click());
    expect(sandboxBtn.getAttribute("aria-expanded")).toBe("false");
  });

  it("renders DangerZone, CrossAssistantBanner, and ReadOnlyBanner cleanly", () => {
    const onSwitch = vi.fn();
    act(() => {
      root.render(
        <>
          <CrossAssistantBanner manager="work" ownerName="Work" onSwitchAssistant={onSwitch} />
          <ReadOnlyBanner
            reason="Managed in manager.json"
            action={<Button tone="secondary" size="sm">Admin page</Button>}
          />
          <DangerZone footer="Can be reinstalled later.">
            <Row label="Uninstall">
              <Button tone="danger">Uninstall</Button>
            </Row>
          </DangerZone>
        </>,
      );
    });

    const cross = host.querySelector('[data-integration-cross-assistant="work"]')!;
    expect(cross.querySelector('[data-owner-mark="work"]')).not.toBeNull();
    const switchBtn = cross.querySelector<HTMLButtonElement>('[data-testid="integration-detail-switch-assistant"]')!;
    expect(switchBtn.textContent).toContain(t("settings-integrations.switch_assistant_integrations", { name: "Work" }));
    act(() => switchBtn.click());
    expect(onSwitch).toHaveBeenCalledOnce();

    const ro = host.querySelector("[data-integration-readonly-banner]")!;
    expect(ro.textContent).toContain("Managed in manager.json");
    expect(ro.textContent).toContain("Admin page");

    const danger = host.querySelector("[data-integration-danger]")!;
    expect(danger.querySelector("[data-group]")).not.toBeNull();
    expect(danger.querySelector("h3")?.textContent).toBe(t("settings-extensions.danger_title"));
    expect(danger.textContent).toContain("Uninstall");
    expect(danger.textContent).toContain("Can be reinstalled later.");
  });
});
