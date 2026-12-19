// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { ARTIFACT_PREVIEW_READY_EVENT, ArtifactPreviewFrame } from "./ArtifactPreviewFrame";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("ArtifactPreviewFrame", () => {
  it("keeps the preview iframe mounted when the preview runtime posts the ready message from its origin", () => {
    act(() => {
      root.render(
        <ArtifactPreviewFrame
          previewUrl="https://pages.example.com/p/tok_ok/"
          title="Demo"
          allowDownloads={false}
        />,
      );
    });

    const iframe = host.querySelector<HTMLIFrameElement>('iframe[data-artifact-preview-frame]')!;
    expect(iframe).not.toBeNull();

    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          origin: "https://pages.example.com",
          data: { type: ARTIFACT_PREVIEW_READY_EVENT },
          source: iframe.contentWindow,
        }),
      );
      iframe.dispatchEvent(new Event("load"));
      vi.advanceTimersByTime(11_000);
    });

    expect(host.querySelector('[data-preview-error]')).toBeNull();
    expect(host.querySelector('iframe[data-artifact-preview-frame]')).not.toBeNull();
  });

  it("shows a clear fallback with Open in new tab and Retry when the preview fails to load (G6)", () => {
    act(() => {
      root.render(
        <ArtifactPreviewFrame
          previewUrl="https://pages.example.com/p/tok_fail/"
          title="Broken Preview"
          allowDownloads={false}
        />,
      );
    });

    const iframe = host.querySelector<HTMLIFrameElement>('iframe[data-artifact-preview-frame]')!;
    // Spoofed ready message from another origin must be ignored.
    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          origin: "https://evil.example.com",
          data: { type: ARTIFACT_PREVIEW_READY_EVENT },
        }),
      );
      iframe.dispatchEvent(new Event("load"));
      vi.advanceTimersByTime(500);
    });

    const errBox = host.querySelector('[data-preview-error]');
    expect(errBox).not.toBeNull();
    expect(errBox?.textContent).toContain(t("artifacts.preview_load_failed_title"));
    const openLink = errBox?.querySelector<HTMLAnchorElement>('[data-testid="open-preview-new-tab"]');
    expect(openLink?.getAttribute("href")).toBe("https://pages.example.com/p/tok_fail/");
    expect(host.querySelector('iframe[data-artifact-preview-frame]')).toBeNull();

    // Clicking Retry remounts the iframe cleanly.
    const retryBtn = errBox?.querySelector<HTMLButtonElement>('[data-action="retry-preview"]')!;
    act(() => retryBtn.click());
    expect(host.querySelector('[data-preview-error]')).toBeNull();
    expect(host.querySelector('iframe[data-artifact-preview-frame]')).not.toBeNull();
  });

  it("auto-retries once when returning to the tab after clicking Open in new tab", () => {
    act(() => {
      root.render(
        <ArtifactPreviewFrame
          previewUrl="https://pages.example.com/p/tok_cert/"
          title="Cert Preview"
          allowDownloads={false}
        />,
      );
    });

    const iframe = host.querySelector<HTMLIFrameElement>('iframe[data-artifact-preview-frame]')!;
    act(() => {
      iframe.dispatchEvent(new Event("error"));
    });
    expect(host.querySelector('[data-preview-error]')).not.toBeNull();

    const openLink = host.querySelector<HTMLAnchorElement>('[data-testid="open-preview-new-tab"]')!;
    act(() => {
      openLink.addEventListener("click", (e) => e.preventDefault());
      openLink.click();
    });
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    expect(host.querySelector('[data-preview-error]')).toBeNull();
    expect(host.querySelector('iframe[data-artifact-preview-frame]')).not.toBeNull();
  });

  it("ignores ready messages with a null source or from a sibling frame while in error state (#28320)", () => {
    act(() => {
      root.render(
        <ArtifactPreviewFrame
          previewUrl="https://pages.example.com/p/tok_isolated/"
          title="Isolated Preview"
          allowDownloads={false}
        />,
      );
    });

    const iframe = host.querySelector<HTMLIFrameElement>('iframe[data-artifact-preview-frame]')!;
    expect(iframe).not.toBeNull();

    // A null-source message on the publishing origin must not satisfy the handshake.
    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          origin: "https://pages.example.com",
          data: { type: ARTIFACT_PREVIEW_READY_EVENT },
          source: null,
        }),
      );
      iframe.dispatchEvent(new Event("load"));
      vi.advanceTimersByTime(500);
    });

    expect(host.querySelector('[data-preview-error]')).not.toBeNull();
    expect(host.querySelector('iframe[data-artifact-preview-frame]')).toBeNull();

    // While unmounted in error state, another frame on the shared publishing origin must not dismiss the error fallback.
    const sibling = document.createElement("iframe");
    document.body.append(sibling);
    try {
      act(() => {
        window.dispatchEvent(
          new MessageEvent("message", {
            origin: "https://pages.example.com",
            data: { type: ARTIFACT_PREVIEW_READY_EVENT },
            source: sibling.contentWindow,
          }),
        );
      });
    } finally {
      sibling.remove();
    }

    expect(host.querySelector('[data-preview-error]')).not.toBeNull();
    expect(host.querySelector('iframe[data-artifact-preview-frame]')).toBeNull();
  });
});
