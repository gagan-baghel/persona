// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { api, ApiError } from "../../lib/api";
import { HubErrorSummaryDialog } from "./HubErrorSummaryDialog";

vi.mock("../../lib/api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/api")>(),
  api: vi.fn(),
}));

vi.hoisted(() => {
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.matchMedia ??= (q: string) => ({
    matches: false, media: q, addEventListener() {}, removeEventListener() {},
  } as unknown as MediaQueryList);
});

const apiMock = vi.mocked(api);
const lastAt = "2026-11-30T09:00:00Z";
let host: HTMLElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  apiMock.mockReset();
});

async function render(open = true) {
  await act(async () => root.render(<HubErrorSummaryDialog open={open} onClose={() => {}} errors={3} hours={24} />));
  return document.querySelector("[role='dialog']");
}

describe("HubErrorSummaryDialog", () => {
  it("only reads while open and shows the current total and sanitized groups", async () => {
    apiMock.mockResolvedValue({ errors: 7, errors_hours: 24, buckets: [
      { category: "http_5xx", route: "GET /api/v1/sessions/{mid}/{sid}/items", status: 502, count: 5, last_at: lastAt },
      { category: "relay", route: "", count: 2, last_at: lastAt },
    ] });
    expect(await render(false)).toBeNull();
    expect(apiMock).not.toHaveBeenCalled();
    const dialog = await render();
    expect(apiMock).toHaveBeenCalledTimes(1);
    expect(apiMock).toHaveBeenCalledWith("/hub/errors/summary", { signal: expect.any(AbortSignal) });
    expect(dialog?.textContent).toContain(t("overview-morning.hub_errors", { count: 7, hours: 24 }));
    expect(dialog?.textContent).toContain(t("overview-morning.hub_error_http_5xx"));
    expect(dialog?.textContent).toContain("GET /api/v1/sessions/{mid}/{sid}/items");
    expect(dialog?.textContent).toContain("502");
    expect(dialog?.textContent).toContain(t("overview-morning.hub_error_occurrences", { count: 5 }));
    expect(dialog?.textContent).toContain(t("overview-morning.hub_error_relay"));
    expect(dialog?.textContent).toContain(t("overview-morning.hub_error_redacted"));
    expect(dialog?.querySelector("time")?.dateTime).toBe(lastAt);
  });

  it("shows the known count and a quiet fallback for an older Hub", async () => {
    apiMock.mockRejectedValue(new ApiError(404, "fixture server response", {}));
    const dialog = await render();
    expect(dialog?.textContent).toContain(t("overview-morning.hub_errors", { count: 3, hours: 24 }));
    expect(dialog?.textContent).toContain(t("overview-morning.hub_error_unavailable"));
    expect(dialog?.textContent).not.toContain("fixture server response");
  });

  it.each([undefined, { errors: 0, errors_hours: 24, buckets: [] }])("handles an empty summary (%j)", async (summary) => {
    apiMock.mockResolvedValue(summary);
    expect((await render())?.textContent).toContain(t("overview-morning.hub_error_empty"));
  });
});
