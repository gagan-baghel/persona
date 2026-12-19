// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ExtensionThemePicker, ExtensionThemeProvider } from "../ui/ExtensionThemePicker";
import type { ExtensionTheme } from "../ui/extension-theme";
import { api, ApiError } from "./api";
import { useDeclaredResult, useQuickPrompts } from "./extension-declared";
import { EXTENSIONS_CHANGED } from "./extension-prompts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const state = {
  conn: "online", features: ["extensions"], restored: false,
  assistant: null as { manager?: string; settings_v2?: boolean } | null,
};
const hello = new Set<() => void>();
const themeStorageKey = "persona.extension-theme";
const forest: ExtensionTheme = {
  extension: "example-kit", extension_name: "Example Kit", id: "forest", name: "Forest",
  light: { accent: "#2E7D32" }, dark: { accent: "#81C784" },
};
const forestKey = "example-kit/forest";
const content = {
  extension: forest.extension, extension_name: "Example Kit", id: forest.id, name: "Forest Paper",
  tokens: { radii: { panel: 6, bubble: 8 } },
};
const contentKey = `tokens:${forestKey}`;
const tokenPath = "/extensions/-/theme-tokens";
const contentStyle = () => document.head.querySelector("style[data-extension-theme-tokens]");
let gate: Promise<void>;
let openGate: () => void;
let host: HTMLDivElement;
let root: Root;

vi.mock("./first-screen-gate", () => ({ afterFirstMessages: () => gate }));
vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: vi.fn() }));
vi.mock("./store", () => ({
  getState: () => state,
  hubHas: (features: string[], feature: string) => features.includes(feature),
  liveAssistantProfile: () => state.restored ? null : state.assistant,
  useStore: (select: (s: typeof state) => unknown) => select(state),
  onHubEvent: (_event: string, fn: () => void) => {
    hello.add(fn);
    return () => hello.delete(fn);
  },
}));

function Prompts({ need = false }: { need?: boolean }) {
  useQuickPrompts(need);
  return null;
}

beforeEach(() => {
  gate = new Promise<void>((resolve) => { openGate = resolve; });
  state.features = ["extensions"];
  state.assistant = null;
  state.restored = false;
  vi.mocked(api).mockReset().mockResolvedValue({ prompts: [] });
  vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.removeItem(themeStorageKey);
  history.replaceState(null, "", "/");
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it("folds startup refresh hints into one prompts read and keeps later refreshes", async () => {
  const triggers = [
    () => hello.forEach((fn) => fn()),
    () => window.dispatchEvent(new Event(EXTENSIONS_CHANGED)),
    () => document.dispatchEvent(new Event("visibilitychange")),
  ];
  await act(async () => root.render(<Prompts />));
  expect(api).not.toHaveBeenCalled();
  for (const trigger of triggers) {
    await act(async () => { trigger(); });
    expect(api).not.toHaveBeenCalled();
  }

  await act(async () => openGate());
  expect(api).toHaveBeenCalledExactlyOnceWith("/extensions/-/prompts");
  for (const [index, trigger] of triggers.entries()) {
    await act(async () => { trigger(); });
    expect(api).toHaveBeenCalledTimes(index + 2);
  }
});

it("reads prompts on demand once even if the query closes before first messages", async () => {
  await act(async () => root.render(<Prompts />));
  await act(async () => root.render(<Prompts need />));
  expect(api).toHaveBeenCalledExactlyOnceWith("/extensions/-/prompts");
  await act(async () => root.render(<Prompts />));
  await act(async () => root.render(<Prompts need />));
  await act(async () => openGate());
  expect(api).toHaveBeenCalledTimes(1);
});

it("reads again when re-enabled after an on-demand read", async () => {
  await act(async () => root.render(<Prompts need />));
  state.features = [];
  await act(async () => root.render(<Prompts />));
  state.features = ["extensions"];
  await act(async () => root.render(<Prompts />));
  expect(api).toHaveBeenCalledTimes(2);
  await act(async () => openGate());
  expect(api).toHaveBeenCalledTimes(2);
});

it("still reads other declared lists on mount", async () => {
  function Themes() {
    useDeclaredResult("themes", "themes");
    return null;
  }
  await act(async () => root.render(<Themes />));
  expect(api).toHaveBeenCalledExactlyOnceWith("/extensions/-/themes");
});

it.each(["unmounts", "is disabled"])("discards a waiting prompts read when it %s", async (action) => {
  await act(async () => root.render(<Prompts />));
  if (action === "is disabled") state.features = [];
  await act(async () => root.render(action === "unmounts" ? null : <Prompts />));
  await act(async () => openGate());
  expect(api).not.toHaveBeenCalled();
});

it("keeps the result pending until the first answer", async () => {
  let answer!: (value: { prompts: string[] }) => void;
  vi.mocked(api).mockReturnValueOnce(new Promise((resolve) => { answer = resolve; }));
  function Result() {
    const { loaded, items } = useDeclaredResult<string>("prompts", "prompts", 0, { need: false });
    return loaded ? items.join(", ") : "Loading";
  }
  await act(async () => root.render(<Result />));
  expect(host.textContent).toBe("Loading");
  await act(async () => openGate());
  expect(host.textContent).toBe("Loading");
  await act(async () => answer({ prompts: ["Review"] }));
  expect(host.textContent).toBe("Review");
});

it("leaves a skipped catalog unloaded even when the hub is online", async () => {
  function Themes() {
    const { loaded } = useDeclaredResult("themes", "themes", 0, { skip: true });
    return loaded ? "Loaded" : "Waiting";
  }
  await act(async () => root.render(<Themes />));
  expect(host.textContent).toBe("Waiting");
});

async function renderThemes(open = false) {
  await act(async () => root.render(<ExtensionThemeProvider>{open && <ExtensionThemePicker />}</ExtensionThemeProvider>));
  await act(async () => { await vi.dynamicImportSettled(); });
}

it("reads themes only when the picker mounts and applies the selection", async () => {
  vi.mocked(api).mockResolvedValue({ themes: [forest] });
  await renderThemes();
  await act(async () => {
    hello.forEach((fn) => fn());
    window.dispatchEvent(new Event(EXTENSIONS_CHANGED));
    document.dispatchEvent(new Event("visibilitychange"));
  });
  expect(api).not.toHaveBeenCalled();

  await renderThemes(true);
  expect(api).toHaveBeenCalledExactlyOnceWith("/extensions/-/themes");
  const picker = host.querySelector("select")!;
  expect(picker.options[1]?.textContent).toBe("Forest · Example Kit");
  await act(async () => {
    picker.value = forestKey;
    picker.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(localStorage.getItem(themeStorageKey)).toBe(forestKey);
  expect(document.documentElement.style.getPropertyValue("--accent")).toBe(forest.light.accent);
});

it("keeps refreshing a requested theme catalog after the picker closes", async () => {
  vi.mocked(api).mockResolvedValue({ themes: [forest] });
  await renderThemes(true);
  expect(host.querySelector("select")).not.toBeNull();

  vi.mocked(api).mockResolvedValue({ themes: [] });
  await act(async () => { window.dispatchEvent(new Event(EXTENSIONS_CHANGED)); });
  expect(host.querySelector("select")).toBeNull();

  state.features = [];
  await renderThemes(true);
  expect(api).toHaveBeenCalledTimes(2);
  state.features = ["extensions"];
  vi.mocked(api).mockResolvedValue({ themes: [forest] });
  await renderThemes(true);
  expect(host.querySelector("select")?.options[1]?.value).toBe(forestKey);
  expect(api).toHaveBeenCalledTimes(3);

  await renderThemes();
  await act(async () => { window.dispatchEvent(new Event(EXTENSIONS_CHANGED)); });
  expect(api).toHaveBeenCalledTimes(4);
});

it("reads a saved theme at mount and checks availability every 30 seconds", async () => {
  vi.useFakeTimers();
  localStorage.setItem(themeStorageKey, forestKey);
  vi.mocked(api).mockResolvedValue({ themes: [forest] });
  await renderThemes();
  expect(api).toHaveBeenCalledExactlyOnceWith("/extensions/-/themes");
  expect(document.documentElement.style.getPropertyValue("--accent")).toBe(forest.light.accent);

  await act(async () => { await vi.advanceTimersByTimeAsync(29_999); });
  expect(api).toHaveBeenCalledTimes(1);
  await act(async () => { await vi.advanceTimersByTimeAsync(1); });
  expect(api).toHaveBeenCalledTimes(2);
});

it("keeps a saved theme until the catalog answers that it is gone", async () => {
  let answer!: (value: { themes: ExtensionTheme[] }) => void;
  vi.mocked(api).mockReturnValueOnce(new Promise((resolve) => { answer = resolve; }));
  localStorage.setItem(themeStorageKey, forestKey);
  await renderThemes();
  expect(localStorage.getItem(themeStorageKey)).toBe(forestKey);

  await act(async () => answer({ themes: [] }));
  expect(localStorage.getItem(themeStorageKey)).toBeNull();
});

async function pick(key: string) {
  await act(async () => {
    const picker = host.querySelector("select")!;
    picker.value = key;
    picker.dispatchEvent(new Event("change", { bubbles: true }));
  });
}

const tokensRequested = () => vi.mocked(api).mock.calls.filter(([path]) => path === tokenPath);
const refresh = () => act(async () => { window.dispatchEvent(new Event(EXTENSIONS_CHANGED)); });

function serveThemes() {
  vi.mocked(api).mockImplementation(async (path) => ({ themes: path === tokenPath ? [content] : [forest] }));
}

it.each([undefined, false])("discovers content themes on demand with a legacy preview value of %s", async (settings_v2) => {
  serveThemes();
  state.assistant = { manager: "assistant-a", settings_v2 };
  await renderThemes();
  await refresh();
  expect(tokensRequested()).toHaveLength(0);

  await renderThemes(true);
  expect(tokensRequested()).toEqual([[tokenPath, { headers: { "X-Persona-Manager": "assistant-a" } }]]);
  expect(host.querySelectorAll("optgroup")).toHaveLength(2);

  await renderThemes();
  await refresh();
  expect(tokensRequested()).toHaveLength(1);
});

it("does not request the content catalog for a saved palette with the picker closed", async () => {
  serveThemes();
  state.assistant = {};
  localStorage.setItem(themeStorageKey, forestKey);
  await renderThemes();
  expect(api).toHaveBeenCalledExactlyOnceWith("/extensions/-/themes");
});

it("waits for the live assistant profile when a display snapshot is available", async () => {
  serveThemes();
  state.assistant = {};
  state.restored = true;
  localStorage.setItem(themeStorageKey, contentKey);
  await renderThemes();
  expect(tokensRequested()).toHaveLength(0);
  expect(contentStyle()).toBeNull();

  state.restored = false;
  await renderThemes();
  expect(tokensRequested()).toHaveLength(1);
  expect(contentStyle()).not.toBeNull();
});

it("uses one active theme and can reset, even when the two catalogs contain the same ID", async () => {
  serveThemes();
  state.assistant = {};
  await renderThemes(true);
  const html = document.documentElement;

  await pick(forestKey);
  expect(html.dataset.extensionTheme).toBe(forestKey);
  expect(contentStyle()).toBeNull();
  await pick(contentKey);
  expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);
  expect(html.dataset.extensionTheme).toBeUndefined();
  expect(html.style.getPropertyValue("--accent")).toBe("");
  expect(contentStyle()).not.toBeNull();
  await pick(forestKey);
  expect(contentStyle()).toBeNull();
  expect(html.dataset.extensionTheme).toBe(forestKey);
  await pick("");
  expect(html.dataset.extensionTheme).toBeUndefined();
  expect(contentStyle()).toBeNull();
  expect(localStorage.getItem(themeStorageKey)).toBeNull();
});

it.each(["empty", "invalid", "404"])("keeps the chosen theme on transient failures and resets after %s without settings_v2", async (loss) => {
  serveThemes();
  state.assistant = { manager: "assistant-a" };
  localStorage.setItem(themeStorageKey, contentKey);
  await renderThemes();
  expect(tokensRequested()).toHaveLength(1);
  expect(contentStyle()).not.toBeNull();

  for (const error of [new ApiError(503, "Unavailable", {}), new TypeError("Failed to fetch")]) {
    vi.mocked(api).mockRejectedValue(error);
    await refresh();
    expect(contentStyle()).not.toBeNull();
    expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);
  }

  if (loss === "404") vi.mocked(api).mockRejectedValue(new ApiError(404, "Not found", {}));
  else vi.mocked(api).mockResolvedValue({ themes: loss === "invalid" ? [{ ...content, tokens: {} }] : [] });
  await refresh();
  expect(contentStyle()).toBeNull();
  expect(localStorage.getItem(themeStorageKey)).toBeNull();
});

it("keeps a saved choice until a cold catalog read gives a definitive answer", async () => {
  state.assistant = {};
  localStorage.setItem(themeStorageKey, contentKey);
  vi.mocked(api).mockRejectedValue(new ApiError(503, "Unavailable", {}));

  await renderThemes();
  expect(tokensRequested()).toHaveLength(1);
  expect(contentStyle()).toBeNull();
  expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);

  vi.mocked(api).mockResolvedValue({});
  await refresh();
  expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);

  serveThemes();
  await refresh();
  expect(contentStyle()).not.toBeNull();
});

it("clears styles while the Hub does not advertise extensions and rechecks the saved choice when it does", async () => {
  serveThemes();
  state.assistant = {};
  localStorage.setItem(themeStorageKey, contentKey);
  await renderThemes();
  expect(contentStyle()).not.toBeNull();

  state.features = [];
  await renderThemes();
  expect(contentStyle()).toBeNull();
  await refresh();
  expect(tokensRequested()).toHaveLength(1);
  expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);

  state.features = ["extensions"];
  await renderThemes();
  expect(tokensRequested()).toHaveLength(2);
  expect(contentStyle()).not.toBeNull();
});

it("does not use the previous assistant's content catalog while reading the new one", async () => {
  serveThemes();
  state.assistant = { manager: "assistant-a" };
  localStorage.setItem(themeStorageKey, contentKey);
  await renderThemes();
  expect(contentStyle()).not.toBeNull();

  let answer!: (value: { themes: typeof content[] }) => void;
  vi.mocked(api).mockReturnValueOnce(new Promise((resolve) => { answer = resolve; }));
  state.assistant.manager = "assistant-b";
  await renderThemes();
  expect(tokensRequested().at(-1)).toEqual([tokenPath, { headers: { "X-Persona-Manager": "assistant-b" } }]);
  expect(contentStyle()).toBeNull();
  expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);
  await act(async () => answer({ themes: [content] }));
  expect(contentStyle()).not.toBeNull();
});

it("skips extension styling and preserves the saved theme for the next normal visit in Safe UI", async () => {
  history.replaceState(null, "", "/?safe_ui=1");
  vi.resetModules();
  const { ExtensionThemeProvider: SafeProvider, ExtensionThemePicker: SafePicker } = await import("../ui/ExtensionThemePicker");
  state.assistant = {};
  localStorage.setItem(themeStorageKey, contentKey);
  serveThemes();

  await act(async () => root.render(<SafeProvider><SafePicker /></SafeProvider>));
  await act(async () => { await vi.dynamicImportSettled(); });
  expect(api).not.toHaveBeenCalled();
  expect(contentStyle()).toBeNull();
  expect(localStorage.getItem(themeStorageKey)).toBe(contentKey);
});
