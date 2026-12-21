// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../../i18n";
import type { SpeechSetupOffer } from "../../../lib/speech-setup";
import { VoiceUnavailableDialog } from "./VoiceCall";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const CALLS_OFFER: SpeechSetupOffer = {
  extension: "volc" as SpeechSetupOffer["extension"],
  name: "Volcengine Speech",
  title: "Call Persona with Volcengine",
  summary: "Add one key to enable calls.",
  steps: [
    { title: "Open console", description: "Turn on speech.", url: "https://console.example.com/speech", link_label: "Open" },
    { title: "Paste key", description: "Paste and save." },
  ],
  action: "Add API Key",
  asks_key: true,
  key_title: "API Key",
  note: "Call audio goes to the service.",
};

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  window.history.replaceState(null, "", "/persona");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("VoiceUnavailableDialog speech setup offer escape hatch", () => {
  it("keeps the recommended offer primary and offers a secondary button to open Integrations settings", async () => {
    const onClose = vi.fn();
    await act(async () => {
      root.render(
        <VoiceUnavailableDialog
          open
          why={{
            availability: { kind: "needsSetup", extensionID: "volc", reasons: [], offer: CALLS_OFFER },
            https: null,
          }}
          onClose={onClose}
        />,
      );
    });

    expect(document.querySelector('[data-testid="speech-setup-offer"]')).not.toBeNull();
    expect(document.querySelector('[data-testid="speech-setup-action"]')?.textContent).toContain("Add API Key");

    const otherBtn = document.querySelector('[data-testid="speech-setup-other-service"]') as HTMLButtonElement | null;
    expect(otherBtn).not.toBeNull();
    expect(otherBtn!.textContent).toContain("Configure another service");

    await act(async () => {
      otherBtn!.click();
    });

    expect(onClose).toHaveBeenCalledOnce();
    expect(window.location.pathname + window.location.search).toBe("/settings?tab=integrations");
  });
});
