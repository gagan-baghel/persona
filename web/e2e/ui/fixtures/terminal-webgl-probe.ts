import { expect, type Locator, type Page } from "@playwright/test";

interface ContextSample {
  id: number;
  lost: boolean;
  releases: number;
}

interface WebglSample {
  contexts: ContextSample[];
  peak: number;
  requests: number;
}

declare global {
  interface Window {
    terminalWebglProbe: {
      sample(): WebglSample;
      failNewContexts: boolean;
      lose(canvas: Element): void;
      id(canvas: Element): number | undefined;
    };
  }
}

/** Observes allocation and release while leaving all successful contexts, canvases and draws to Chromium. */
export async function installWebglProbe(page: Page, unavailable = false): Promise<void> {
  await page.addInitScript((webglUnavailable) => {
    const original = HTMLCanvasElement.prototype.getContext;
    const entries = new Map<HTMLCanvasElement, { id: number; gl: WebGL2RenderingContext; releases: number; lose(): void }>();
    let peak = 0;
    let requests = 0;
    window.terminalWebglProbe = {
      sample: () => ({
        contexts: [...entries.values()].map(({ id, gl, releases }) => ({ id, lost: gl.isContextLost(), releases })),
        peak, requests,
      }),
      failNewContexts: false,
      lose(canvas) {
        const entry = entries.get(canvas as HTMLCanvasElement);
        if (!entry) throw new Error("Expected a real WebGL2 terminal canvas");
        entry.lose();
      },
      id: (canvas) => entries.get(canvas as HTMLCanvasElement)?.id,
    };
    HTMLCanvasElement.prototype.getContext = function (this: HTMLCanvasElement, type: string, ...args: unknown[]) {
      if (type === "webgl2") {
        requests++;
        if (webglUnavailable) return null;
      }
      const context = Reflect.apply(original, this, [type, ...args]);
      if (type !== "webgl2" || !context || entries.has(this)) return context;

      const gl = context as WebGL2RenderingContext;
      const extension = gl.getExtension("WEBGL_lose_context");
      if (!extension) throw new Error("Chromium WebGL2 is missing WEBGL_lose_context");
      const lose = extension.loseContext.bind(extension);
      const entry = { id: entries.size + 1, gl, releases: 0, lose };
      entries.set(this, entry);
      extension.loseContext = () => {
        entry.releases++;
        lose();
      };
      peak = Math.max(peak, [...entries.values()].filter((item) => !item.gl.isContextLost()).length);
      if (window.terminalWebglProbe.failNewContexts) setTimeout(lose, 0);
      return context;
    } as typeof original;
  }, unavailable);
}

export function sampleWebgl(page: Page): Promise<WebglSample> {
  return page.evaluate(() => window.terminalWebglProbe.sample());
}

export function terminalCanvas(terminal: Locator): Locator {
  return terminal.locator(".xterm-screen > canvas").filter({ visible: true });
}

/** The WebGL addon also installs a 2D link canvas. Identify the actual GPU renderer for this terminal. */
export async function activeWebglId(terminal: Locator): Promise<number | undefined> {
  return terminalCanvas(terminal).evaluateAll((canvases) => {
    const probe = window.terminalWebglProbe;
    const active = probe.sample().contexts.filter(({ lost }) => !lost);
    return canvases.map((canvas) => probe.id(canvas)).find((id) => active.some((context) => context.id === id));
  });
}

export async function expectWebgl(terminal: Locator): Promise<number> {
  let id = 0;
  await expect.poll(async () => {
    id = (await activeWebglId(terminal)) ?? 0;
    return id;
  }).toBeGreaterThan(0);
  return id;
}

/** Captures DOM renderer text during handover, before the addon can be reattached. */
export async function loseWebgl(terminal: Locator, expectedText: string, failNewContexts = false): Promise<string> {
  return terminal.evaluate((element, { expected, fail }) => new Promise<string>((resolve, reject) => {
    const probe = window.terminalWebglProbe;
    probe.failNewContexts = fail;
    const canvas = [...element.querySelectorAll(".xterm-screen > canvas")].find((node) => probe.id(node) !== undefined);
    if (!canvas) throw new Error("No WebGL renderer to lose");

    const watch = new MutationObserver(() => {
      const text = element.querySelector(".xterm-rows")?.textContent;
      if (!text?.includes(expected)) return;
      watch.disconnect();
      clearTimeout(timeout);
      resolve(text);
    });
    watch.observe(element, { childList: true, subtree: true, characterData: true });
    const timeout = setTimeout(() => {
      watch.disconnect();
      reject(new Error("WebGL loss did not restore the text in the DOM renderer promptly"));
    }, 1500);
    probe.lose(canvas);
  }), { expected: expectedText, fail: failNewContexts });
}
