// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import enQuality from "../../i18n/locales/en/settings-memory-quality.json";
import jaQuality from "../../i18n/locales/ja/settings-memory-quality.json";
import zhQuality from "../../i18n/locales/zh-Hans/settings-memory-quality.json";
import { startupMatcher } from "../../i18n/startup-keys";
import startupNamespaces from "../../i18n/startup-namespaces.json";
import { credentialOwner, setToken } from "../../lib/api";
import {
  DEFAULT_MEMORY_QUALITY_SETTINGS,
  type MemoryQualityReportResponse,
  type MemoryQualitySettings,
} from "../../lib/memory-quality";
import { MemoryQualityControls } from "./MemoryQualityControls";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));

import { toast } from "../../ui/atoms";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const SETTINGS_PATH = "/api/v1/assistant/memory/settings";
const REPORT_PATH = "/api/v1/assistant/memory/quality-report";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

async function flush(times = 8) {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

const SAMPLE_REPORT: MemoryQualityReportResponse = {
  enabled: true,
  report: {
    schema_version: 1,
    total_injections: 25,
    labeled_injections: 20,
    unlabeled_injections: 5,
    useful: 16,
    unused: 3,
    wrong: 1,
    contradictory: 0,
    total_injection_bytes: 8192,
    label_coverage: 0.8,
    hit_rate: 0.8,
    unused_rate: 0.15,
    pollution_rate: 0.05,
    bytes_per_useful: 512,
    outcome_tasks: 10,
    outcome_successful: 9,
    outcome_proxy: 0.9,
  },
};

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-quality-user");
  vi.mocked(toast).mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setToken("");
  vi.unstubAllGlobals();
});

function switchByRow(anchor: string): HTMLButtonElement {
  const el = host.querySelector<HTMLButtonElement>(`[data-settings-row="${anchor}"] [role="switch"]`);
  if (!el) throw new Error(`Missing switch for ${anchor}`);
  return el;
}

function buttonWithText(text: string): HTMLButtonElement {
  const el = [...host.querySelectorAll<HTMLButtonElement>("button")].find((btn) =>
    btn.textContent?.includes(text),
  );
  if (!el) throw new Error(`Missing button containing "${text}"`);
  return el;
}

describe("MemoryQualityControls", () => {
  it("loads default off settings, toggles switches with full snapshot PUT, loads replay summary, and restores defaults", async () => {
    let stored: MemoryQualitySettings = { ...DEFAULT_MEMORY_QUALITY_SETTINGS };
    const puts: MemoryQualitySettings[] = [];
    let reportCalls = 0;
    const onSettingsChanged = vi.fn();

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        expect(new Headers(init?.headers).get("X-Persona-Manager")).toBe("primary");
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(SETTINGS_PATH) && method === "GET") return json(stored);
        if (url.endsWith(SETTINGS_PATH) && method === "PUT") {
          const body = JSON.parse(String(init?.body ?? "{}")) as MemoryQualitySettings;
          puts.push(body);
          stored = { ...body };
          return json(stored);
        }
        if (url.endsWith(REPORT_PATH) && method === "GET") {
          reportCalls += 1;
          return json(stored.quality_report ? SAMPLE_REPORT : { enabled: false });
        }
        throw new Error(`Unexpected request: ${method} ${url}`);
      }),
    );

    await act(async () =>
      root.render(
        <MemoryQualityControls
          manager="primary"
          owner={credentialOwner()}
          readOnly={false}
          onSettingsChanged={onSettingsChanged}
        />,
      ),
    );
    await flush();

    // Primary 4 switches start off; secondary switches stay folded until opened.
    expect(host.textContent).toContain("Long-term memory quality");
    expect(host.textContent).toContain("Default");
    expect(switchByRow("memory-quality-repeat-memory-cooldown").getAttribute("aria-checked")).toBe("false");
    expect(switchByRow("memory-quality-preference-source-evidence").getAttribute("aria-checked")).toBe("false");
    expect(switchByRow("memory-quality-task-outcome-evidence").getAttribute("aria-checked")).toBe("false");
    expect(switchByRow("memory-quality-style-regression-gate").getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('[data-settings-row="memory-quality-quality-report"]')).toBeNull();
    expect(reportCalls).toBe(0);

    // Toggle a primary switch ON -> full 8-field snapshot sent via PUT.
    await act(async () => {
      switchByRow("memory-quality-repeat-memory-cooldown").click();
    });
    await flush();
    expect(puts).toHaveLength(1);
    expect(puts[0]).toEqual({ ...DEFAULT_MEMORY_QUALITY_SETTINGS, repeat_memory_cooldown: true });
    expect(switchByRow("memory-quality-repeat-memory-cooldown").getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).toContain("1 on");
    expect(onSettingsChanged).toHaveBeenCalledTimes(1);

    // Expand secondary switches and turn on quality_report -> automatically fetches live replay summary.
    await act(async () => {
      buttonWithText("More recall and summary options").click();
    });
    await flush();
    await act(async () => {
      switchByRow("memory-quality-quality-report").click();
    });
    await flush();
    expect(puts).toHaveLength(2);
    expect(puts[1]).toEqual({
      ...DEFAULT_MEMORY_QUALITY_SETTINGS,
      repeat_memory_cooldown: true,
      quality_report: true,
    });
    expect(reportCalls).toBe(1);
    const reportPanel = host.querySelector('[data-testid="memory-quality-report"]')!;
    expect(reportPanel.textContent).toContain("Memory replay summary");
    expect(reportPanel.textContent).toContain("80%");
    expect(reportPanel.textContent).toContain("15%");
    expect(reportPanel.textContent).toContain("5%");
    expect(reportPanel.textContent).toContain("90%");
    expect(reportPanel.textContent).toContain("512 B");
    expect(reportPanel.textContent).toContain("Aggregate counts only");

    // Manual Refresh re-queries the replay summary endpoint.
    await act(async () => {
      buttonWithText("Refresh").click();
    });
    await flush();
    expect(reportCalls).toBe(2);

    // One-click Restore defaults resets all 8 booleans to false and hides the replay summary.
    await act(async () => {
      buttonWithText("Restore defaults").click();
    });
    await flush();
    expect(puts).toHaveLength(3);
    expect(puts[2]).toEqual(DEFAULT_MEMORY_QUALITY_SETTINGS);
    expect(host.textContent).toContain("Default");
    expect(host.querySelector('[data-testid="memory-quality-report"]')).toBeNull();
  });

  it.each([
    ["HTTP 404", () => json({ error: "not found" }, 404)],
    ["empty legacy object", () => json({})],
  ])("hides silently on older hubs (%s)", async (_label, respond) => {
    vi.stubGlobal("fetch", vi.fn(async () => respond()));
    await act(async () =>
      root.render(
        <MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />,
      ),
    );
    await flush();
    expect(host.textContent).toBe("");
  });

  it("shows an honest read-only state when GET returns HTTP 403 for answer-only credentials", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ error: "answer-only" }, 403)));
    await act(async () =>
      root.render(
        <MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />,
      ),
    );
    await flush();
    const box = host.querySelector('[data-testid="memory-quality-readonly"]')!;
    expect(box.textContent).toContain("read-only access");
    expect(host.textContent).toContain("Read-only");
    expect(host.querySelector('[role="switch"]')).toBeNull();
  });

  it("rolls back and locks controls read-only when PUT returns HTTP 403, and prevents rapid double-clicks", async () => {
    let putCalls = 0;
    let releasePut!: (res: Response) => void;
    let nextPutMode: "hold" | "forbid" | "unconfirmed" = "hold";

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(SETTINGS_PATH) && method === "GET") return json(DEFAULT_MEMORY_QUALITY_SETTINGS);
        if (url.endsWith(SETTINGS_PATH) && method === "PUT") {
          putCalls += 1;
          if (nextPutMode === "hold") {
            return new Promise<Response>((resolve) => {
              releasePut = resolve;
            });
          }
          if (nextPutMode === "unconfirmed") {
            return json(DEFAULT_MEMORY_QUALITY_SETTINGS);
          }
          return json({ error: "answer-only" }, 403);
        }
        throw new Error(`Unexpected request: ${method} ${url}`);
      }),
    );

    await act(async () =>
      root.render(
        <MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />,
      ),
    );
    await flush();

    // Rapid double-click sends only 1 PUT while in flight.
    const sw = switchByRow("memory-quality-task-outcome-evidence");
    await act(async () => {
      sw.click();
      sw.click();
    });
    expect(putCalls).toBe(1);
    expect(sw.disabled).toBe(true);

    // Server 503 rolls back to false and notifies via toast.
    await act(async () => {
      releasePut(json({ error: "store unavailable" }, 503));
    });
    await flush();
    expect(sw.getAttribute("aria-checked")).toBe("false");
    expect(sw.disabled).toBe(false);
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("store unavailable"), "error");

    // Unconfirmed echo rolls back to false.
    vi.mocked(toast).mockClear();
    nextPutMode = "unconfirmed";
    await act(async () => {
      sw.click();
    });
    await flush();
    expect(sw.getAttribute("aria-checked")).toBe("false");
    expect(toast).toHaveBeenCalled();

    // 403 on PUT rolls back and switches controls into honest read-only mode.
    vi.mocked(toast).mockClear();
    nextPutMode = "forbid";
    await act(async () => {
      sw.click();
    });
    await flush();
    expect(sw.getAttribute("aria-checked")).toBe("false");
    expect(sw.disabled).toBe(true);
    expect(host.querySelector('[data-testid="memory-quality-readonly-notice"]')?.textContent).toContain("read-only");
    expect(host.textContent).toContain("Read-only");
  });

  it("waits for the replay summary setting to save before loading the report", async () => {
    let stored: MemoryQualitySettings = { ...DEFAULT_MEMORY_QUALITY_SETTINGS };
    let pending: MemoryQualitySettings | undefined;
    let releasePut!: () => void;
    let reportCalls = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(SETTINGS_PATH) && method === "GET") return json(stored);
        if (url.endsWith(SETTINGS_PATH) && method === "PUT") {
          pending = JSON.parse(String(init?.body ?? "{}")) as MemoryQualitySettings;
          return new Promise<Response>((resolve) => {
            releasePut = () => {
              stored = pending!;
              resolve(json(stored));
            };
          });
        }
        if (url.endsWith(REPORT_PATH) && method === "GET") {
          reportCalls += 1;
          return json(stored.quality_report ? SAMPLE_REPORT : { enabled: false });
        }
        throw new Error(`Unexpected request: ${method} ${url}`);
      }),
    );

    await act(async () =>
      root.render(<MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />),
    );
    await flush();
    await act(async () => buttonWithText("More recall and summary options").click());
    await act(async () => switchByRow("memory-quality-quality-report").click());
    await flush();

    expect(switchByRow("memory-quality-quality-report").getAttribute("aria-checked")).toBe("true");
    expect(reportCalls).toBe(0);

    await act(async () => releasePut());
    await flush();
    expect(reportCalls).toBe(1);
    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).toContain("80%");
  });

  it("ignores stale ABA responses across manager switches and suppresses late updates after unmount", async () => {
    const alphaResolvers: Array<(res: Response) => void> = [];
    const alphaOn: MemoryQualitySettings = {
      ...DEFAULT_MEMORY_QUALITY_SETTINGS,
      preference_source_evidence: true,
    };
    const betaOn: MemoryQualitySettings = {
      ...DEFAULT_MEMORY_QUALITY_SETTINGS,
      style_regression_gate: true,
    };
    let alphaCalls = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
        const manager = new Headers(init?.headers).get("X-Persona-Manager");
        if (manager === "alpha") {
          alphaCalls += 1;
          if (alphaCalls === 1) {
            return new Promise<Response>((resolve) => {
              alphaResolvers.push(resolve);
            });
          }
          return json(DEFAULT_MEMORY_QUALITY_SETTINGS);
        }
        if (manager === "beta") return json(betaOn);
        return json(DEFAULT_MEMORY_QUALITY_SETTINGS);
      }),
    );

    const owner = credentialOwner();
    // 1. Mount manager alpha (slow GET stays pending).
    await act(async () =>
      root.render(<MemoryQualityControls manager="alpha" owner={owner} readOnly={false} />),
    );
    // 2. Switch to beta (resolves quickly with style_regression_gate = true).
    await act(async () =>
      root.render(<MemoryQualityControls manager="beta" owner={owner} readOnly={false} />),
    );
    await flush();
    expect(switchByRow("memory-quality-style-regression-gate").getAttribute("aria-checked")).toBe("true");

    // 3. Switch back to alpha (ABA: resolves quickly with all-off settings).
    await act(async () =>
      root.render(<MemoryQualityControls manager="alpha" owner={owner} readOnly={false} />),
    );
    await flush();
    expect(switchByRow("memory-quality-preference-source-evidence").getAttribute("aria-checked")).toBe("false");

    // 4. Late resolution of the first alpha request must NOT overwrite current alpha state.
    await act(async () => {
      alphaResolvers[0]?.(json(alphaOn));
    });
    await flush();
    expect(switchByRow("memory-quality-preference-source-evidence").getAttribute("aria-checked")).toBe("false");

    // 5. Unmount cleanly without errors.
    await act(async () => root.unmount());
  });

  it("handles report 403, 503 retry, and empty observations gracefully", async () => {
    const enabledSettings: MemoryQualitySettings = {
      ...DEFAULT_MEMORY_QUALITY_SETTINGS,
      quality_report: true,
      task_outcome_evidence: true,
    };
    let reportMode: "error" | "forbidden" | "empty" | "unused" = "error";

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith(SETTINGS_PATH)) return json(enabledSettings);
        if (url.endsWith(REPORT_PATH)) {
          if (reportMode === "error") return json({ error: "unavailable" }, 503);
          if (reportMode === "forbidden") return json({ error: "answer-only" }, 403);
          if (reportMode === "unused") {
            return json({
              enabled: true,
              report: {
                schema_version: 1,
                total_injections: 2,
                labeled_injections: 2,
                unlabeled_injections: 0,
                useful: 0,
                unused: 2,
                wrong: 0,
                contradictory: 0,
                total_injection_bytes: 2048,
                label_coverage: 1,
                hit_rate: 0,
                unused_rate: 1,
                pollution_rate: 0,
                bytes_per_useful: 0,
                outcome_tasks: 0,
                outcome_successful: 0,
                outcome_proxy: 0,
              },
            });
          }
          return json({
            enabled: true,
            report: { ...SAMPLE_REPORT.report!, total_injections: 0, outcome_tasks: 0 },
          });
        }
        throw new Error(`Unexpected request: ${url}`);
      }),
    );

    await act(async () =>
      root.render(
        <MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />,
      ),
    );
    await flush();

    // 503 shows Retry button; retrying into empty report shows empty state.
    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).toContain(
      "Couldn’t load the memory replay summary.",
    );
    reportMode = "empty";
    await act(async () => {
      buttonWithText("Retry").click();
    });
    await flush();
    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).toContain(
      "No recalled memories have been observed yet.",
    );

    // With no useful memory, the hub leaves the average size undefined; do not present its zero placeholder as a measurement.
    reportMode = "unused";
    await act(async () => {
      buttonWithText("Refresh").click();
    });
    await flush();
    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).toContain("avg — per useful memory");
    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).not.toContain("avg 0 B");

    // 403 on refresh shows read-only report notice.
    reportMode = "forbidden";
    await act(async () => {
      buttonWithText("Refresh").click();
    });
    await flush();
    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).toContain(
      "read-only access",
    );
  });

  it("shows recall rates as unavailable when no recalled entries have labels", async () => {
    const settings: MemoryQualitySettings = {
      ...DEFAULT_MEMORY_QUALITY_SETTINGS,
      quality_report: true,
      task_outcome_evidence: true,
    };
    const report = {
      ...SAMPLE_REPORT.report!,
      total_injections: 4,
      labeled_injections: 0,
      unlabeled_injections: 4,
      useful: 0,
      unused: 0,
      wrong: 0,
      contradictory: 0,
      total_injection_bytes: 4096,
      label_coverage: 0,
      hit_rate: 0,
      unused_rate: 0,
      pollution_rate: 0,
      bytes_per_useful: 0,
      outcome_tasks: 2,
      outcome_successful: 1,
      outcome_proxy: 0.5,
    };
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith(SETTINGS_PATH)) return json(settings);
      if (url.endsWith(REPORT_PATH)) return json({ enabled: true, report });
      throw new Error(`Unexpected request: ${url}`);
    }));

    await act(async () =>
      root.render(<MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />),
    );
    await flush();

    const panel = host.querySelector('[data-testid="memory-quality-report"]')!;
    const cards = [...panel.querySelectorAll<HTMLDivElement>(".grid > div")];
    expect(cards.map((card) => card.textContent)).toEqual([
      "Useful recall rate—",
      "Unused share—",
      "Wrong or conflicting—",
      "Successful tasks50%",
    ]);
    expect(panel.textContent).toContain("0% checked");
  });

  it.each([
    { recording: false, expected: "Turn on “Verify lessons with task results”" },
    { recording: true, expected: "Metrics will appear after Persona uses memories in tasks." },
  ])("keeps empty report guidance honest when recording is $recording", async ({ recording, expected }) => {
    const settings: MemoryQualitySettings = {
      ...DEFAULT_MEMORY_QUALITY_SETTINGS,
      quality_report: true,
      task_outcome_evidence: recording,
    };
    const report = { ...SAMPLE_REPORT.report!, total_injections: 0, outcome_tasks: 0 };
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith(SETTINGS_PATH)) return json(settings);
      if (url.endsWith(REPORT_PATH)) return json({ enabled: true, report });
      throw new Error(`Unexpected request: ${url}`);
    }));

    await act(async () =>
      root.render(<MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />),
    );
    await flush();

    expect(host.querySelector('[data-testid="memory-quality-report"]')?.textContent).toContain(expected);
  });

  it("keeps settings-memory-quality lazy in all three locales and off startup catalogs", async () => {
    const inStartup = startupMatcher(startupNamespaces);
    for (const key of Object.keys(enQuality)) {
      expect(inStartup(`settings-memory-quality.${key}`), key).toBe(false);
      for (const catalog of [enQuality, zhQuality, jaQuality]) {
        expect(catalog[key as keyof typeof enQuality], key).toMatch(/\S/);
      }
    }

    vi.stubGlobal("fetch", vi.fn(async () => json(DEFAULT_MEMORY_QUALITY_SETTINGS)));
    await initI18n("zh-Hans");
    await act(async () =>
      root.render(
        <MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />,
      ),
    );
    await flush();
    expect(host.textContent).toContain("长期记忆质量增强");
    expect(host.textContent).toContain("减少连续重复提醒");
    expect(host.textContent).toContain("偏好更新需核对原话");

    await initI18n("ja");
    await act(async () =>
      root.render(
        <MemoryQualityControls manager="primary" owner={credentialOwner()} readOnly={false} />,
      ),
    );
    await flush();
    expect(host.textContent).toContain("長期メモリの品質向上");
    expect(host.textContent).toContain("同じメモリの連続表示を抑える");
  });
});
