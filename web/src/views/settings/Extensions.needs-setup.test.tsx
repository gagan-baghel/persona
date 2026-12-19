// @vitest-environment jsdom
// The detail's setup notice links to a key only if it can be set here.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubExtensionDetail } from "../../lib/extensions";

const hub = vi.hoisted(() => ({ detail: null as unknown }));
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: vi.fn(() => Promise.resolve(hub.detail)),
}));
import { t } from "../../i18n";
import { IntegrationDetail } from "../../test/legacy-integration-detail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const speech = (extra: Partial<HubExtensionDetail> = {}): HubExtensionDetail => ({
  id: "example-speech",
  name: "Example speech",
  kind: "process",
  status: "needs_setup",
  source: "builtin",
  enabled: true,
  needs_setup: ["Example 的 API Key"],
  form: { fields: [{ name: "read_answers", type: "boolean", title: "朗读回答" }] },
  config: {},
  secrets: [{ name: "key", title: "API Key", set: false }],
  ...extra,
});

const open = async () => {
  act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: "example-speech", manager: "assistant" }} />));
  await flush();
};
const needsLine = () => host.querySelector<HTMLElement>("[data-extension-needs-setup]");
const secretInput = () => document.querySelector<HTMLInputElement>('input[aria-label="API Key"]');

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Still needs", () => {
  it("opens the secret it names", async () => {
    hub.detail = speech();
    await open();
    const line = needsLine()!;
    const setup = line.querySelector("button")!;
    expect(setup.textContent).toBe("API Key");
    expect(line.textContent).toContain("Example 的 API Key");
    expect(secretInput()).toBeNull();
    await act(async () => setup.click());
    expect(secretInput()).toBeTruthy();
  });

  it("stays plain text when what it names is not a secret to set here", async () => {
    hub.detail = speech({ needs_setup: ["依赖「Example」还没准备好"], secrets: [{ name: "key", title: "API Key", set: true }] });
    await open();
    expect(needsLine()?.querySelector("button")).toBeNull();
  });

  it("stays plain text where the settings are not changed here", async () => {
    hub.detail = speech({ read_only: true });
    await open();
    expect(needsLine()?.querySelector("button")).toBeNull();
  });
});

it("shows no-configuration status in the hero when there is nothing to edit", async () => {
  hub.detail = speech({ status: "running", needs_setup: [], form: undefined, secrets: [] });
  await open();
  expect(host.textContent).toContain(t("settings-integrations.no_config_inline"));
  expect(needsLine()).toBeNull();
});
