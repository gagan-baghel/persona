import { BASE } from "./base";

export type MermaidFrameRender = (id: string, code: string, dark: boolean, signal: AbortSignal, chartColors: Record<string, string>) => Promise<string>;

export type MermaidFrameWindow = Window & { personaMermaidRender?: MermaidFrameRender };

// Mermaid has its own queue and global state. Use a separate document so a timed-out call cannot block or mutate
// the next renderer. Its layout must stay available for SVG and text measurements while drawing.
export function openMermaidFrame() {
  const frame = document.createElement("iframe");
  frame.setAttribute("aria-hidden", "true");
  frame.tabIndex = -1;
  Object.assign(frame.style, { position: "fixed", inset: "0", width: "100%", height: "100%", visibility: "hidden", border: "0" });
  // Keep the empty document local. Loading another HTML page here would let older service workers mistake it
  // for the app shell. The root script revalidates like the shell and loads Mermaid in this document's module map.
  document.body.append(frame);
  const ready = new Promise<MermaidFrameRender>((resolve, reject) => {
    const doc = frame.contentDocument;
    if (!doc) throw new Error("Mermaid frame did not initialize");
    const script = doc.createElement("script");
    script.type = "module";
    script.src = BASE + (import.meta.env.DEV ? "/src/lib/mermaid-render-frame.ts" : "/mermaid-frame.js");
    script.onload = () => {
      const render = (frame.contentWindow as MermaidFrameWindow | null)?.personaMermaidRender;
      if (render) resolve(render);
      else reject(new Error("Mermaid frame did not initialize"));
    };
    script.onerror = () => reject(new Error("Mermaid frame could not load"));
    doc.head.append(script);
  });
  return { ready, dispose: () => frame.remove() };
}
