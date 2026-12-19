import type { MermaidFrameRender, MermaidFrameWindow } from "./mermaid-frame";

type Mermaid = (typeof import("mermaid"))["default"];

let loader: Promise<Mermaid> | null = null;
let theme: "dark" | "default" | null = null;

const FONT = `-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Noto Sans CJK SC",sans-serif`;

function load(signal: AbortSignal): Promise<Mermaid> {
  if (loader) return loader;
  const pending = import("mermaid").then((m) => m.default);
  loader = pending;
  const reset = () => { if (loader === pending) loader = null; };
  signal.addEventListener("abort", reset, { once: true });
  void pending.then(
    () => signal.removeEventListener("abort", reset),
    () => { reset(); signal.removeEventListener("abort", reset); },
  );
  return pending;
}

const render: MermaidFrameRender = async (id, code, dark, signal, chartColors) => {
  signal.throwIfAborted();
  const m = await load(signal);
  signal.throwIfAborted();
  const want = dark ? "dark" : "default";
  if (theme !== want) {
    m.initialize({ startOnLoad: false, securityLevel: "strict", theme: want, fontFamily: FONT, suppressErrorRendering: true, themeVariables: chartColors });
    theme = want;
  }
  try {
    await m.parse(code);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    if (/parse error|syntax|expecting|lexical|no diagram type detected/i.test(message)) {
      throw Object.assign(new Error(message), { name: "MermaidSyntaxError" });
    }
    throw error;
  }
  signal.throwIfAborted();
  const scratch = document.createElement("div");
  document.body.append(scratch);
  try {
    const { svg } = await m.render(id, code, scratch);
    signal.throwIfAborted();
    // Mermaid can emit absolute marker URLs. Keep them local to the returned SVG and independent of the frame URL.
    return svg.replace(/(\bmarker-(?:start|mid|end)="url\()about\\?:(?:\\?\/\\?\/)?blank(?=#[\w-]+\)")/g, "$1");
  } finally {
    scratch.remove();
  }
};

(window as MermaidFrameWindow).personaMermaidRender = render;
