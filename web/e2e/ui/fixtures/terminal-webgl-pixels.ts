import type { Locator, Page } from "@playwright/test";

type TextureUploads = WeakMap<HTMLCanvasElement, Set<number>>;

declare global {
  interface Window {
    terminalTextureUploads: TextureUploads;
  }
}

/** Observe real texture uploads. A shared atlas uploads the same source canvas to both render contexts. */
export async function observeAtlasUploads(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const atlases: TextureUploads = new WeakMap();
    const sources = new WeakMap<HTMLCanvasElement, number>();
    let nextSource = 0;
    window.terminalTextureUploads = atlases;

    const upload = WebGL2RenderingContext.prototype.texImage2D;
    WebGL2RenderingContext.prototype.texImage2D = function (this: WebGL2RenderingContext, ...args: unknown[]) {
      const source = args[5];
      if (source instanceof HTMLCanvasElement && this.canvas instanceof HTMLCanvasElement) {
        if (!sources.has(source)) sources.set(source, ++nextSource);
        let uploaded = atlases.get(this.canvas);
        if (!uploaded) atlases.set(this.canvas, uploaded = new Set());
        uploaded.add(sources.get(source)!);
      }
      Reflect.apply(upload, this, args);
    };
  });
}

export function atlasPages(terminal: Locator): Promise<number[]> {
  return terminal.evaluate((element) => {
    const observed = window.terminalTextureUploads;
    return [...element.querySelectorAll(".xterm-screen > canvas")].flatMap((canvas) =>
      [...(observed.get(canvas as HTMLCanvasElement) ?? [])]);
  });
}

/** Read only the terminal content, avoiding browser-dependent toolbar and focus effects. */
export async function terminalPixels(screen: Locator, width: number, height: number): Promise<Buffer> {
  const box = await screen.boundingBox();
  if (!box || box.width < width || box.height < height) throw new Error("Terminal capture extends outside the screen");
  return screen.page().screenshot({ clip: { x: box.x, y: box.y, width, height }, animations: "disabled" });
}

/** Decode the composited browser screenshot with the browser's own PNG decoder. */
export async function tablePixels(page: Page, screenshot: Buffer) {
  return page.evaluate(async (png) => {
    const img = new Image();
    img.src = `data:image/png;base64,${png}`;
    await img.decode();
    const canvas = document.createElement("canvas");
    const width = canvas.width = img.naturalWidth;
    const height = canvas.height = img.naturalHeight;
    const ctx = canvas.getContext("2d")!;
    ctx.drawImage(img, 0, 0);
    const { data } = ctx.getImageData(0, 0, width, height);
    const bg = [...data.slice(width * 4 - 4, width * 4 - 1)];
    // Thin DOM borders can land between pixels at fractional DPR and be antialiased into either theme's background.
    const red = (r: number, g: number, b: number) => r - g > 45 && r - b > 45;
    const cyan = (r: number, g: number, b: number) => r < 70 && g > 130 && b > 130;
    const magenta = (r: number, g: number, b: number) => r > 175 && g < 75 && b > 150;
    const ink = (r: number, g: number, b: number) => Math.abs(r - bg[0]!) + Math.abs(g - bg[1]!) + Math.abs(b - bg[2]!) > 105;
    const matches = (x: number, y: number, rgb: typeof red) => {
      const i = (y * width + x) * 4;
      return rgb(data[i]!, data[i + 1]!, data[i + 2]!);
    };
    const groups = (indices: number[]) => {
      const clusters: number[][] = [];
      for (const i of indices) {
        const last = clusters.at(-1);
        if (last && i === last.at(-1)! + 1) last.push(i);
        else clusters.push([i]);
      }
      return clusters.map((cluster) => (cluster[0]! + cluster.at(-1)!) / 2);
    };
    let stale = 0;
    const horizontal: number[] = [];
    for (let y = 0; y < height; y++) {
      let blue = 0;
      for (let x = 0; x < width; x++) {
        if (matches(x, y, cyan)) blue++;
        if (matches(x, y, magenta)) stale++;
      }
      if (blue > width / 4) horizontal.push(y);
    }
    const dpr = window.devicePixelRatio;
    const edges = groups(horizontal);
    const rowHeight = (edges.at(-1)! - edges[0]!) / 5;
    const rows = [1, 2, 3, 4].map((row) => {
      const center = edges[0]! + row * rowHeight;
      const columns: number[] = [];
      let innerInk = 0;
      for (let x = 0; x < width; x++) {
        let hasRed = false;
        for (let y = Math.ceil(center - rowHeight / 3); y <= center + rowHeight / 3; y++) {
          if (matches(x, y, red)) hasRed = true;
          if (x > 10 * dpr && x < 185 * dpr && matches(x, y, ink)) innerInk++;
        }
        if (hasRed && (x < 10 * dpr || x > 160 * dpr)) columns.push(x);
      }
      return { borders: groups(columns).map((x) => x / dpr), ink: innerInk / (dpr * dpr) };
    });
    return { edges: edges.map((y) => y / dpr), rows, stale, brightness: (bg[0]! + bg[1]! + bg[2]!) / 3 };
  }, screenshot.toString("base64"));
}
