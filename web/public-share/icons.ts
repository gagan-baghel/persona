// Small vector icons built via createElementNS (no raw HTML, no inline styles, CSP img-src 'none' safe).
const SVG_NS = "http://www.w3.org/2000/svg";

type SvgNodeSpec =
  | { tag: "path"; d: string }
  | { tag: "rect"; x: number; y: number; width: number; height: number; rx?: number }
  | { tag: "circle"; cx: number; cy: number; r: number }
  | { tag: "polyline"; points: string }
  | { tag: "line"; x1: number; y1: number; x2: number; y2: number };

function svgIcon(viewBox: string, nodes: SvgNodeSpec[], className: string): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("viewBox", viewBox);
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.75");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", className);
  for (const spec of nodes) {
    const el = document.createElementNS(SVG_NS, spec.tag);
    for (const [k, v] of Object.entries(spec)) {
      if (k === "tag" || v === undefined) continue;
      el.setAttribute(k, String(v));
    }
    svg.append(el);
  }
  return svg;
}

export function chevronIcon(className = "share-icon share-work-chevron"): SVGSVGElement {
  return svgIcon("0 0 16 16", [{ tag: "polyline", points: "6 4 10 8 6 12" }], className);
}

export function toolsIcon(className = "share-icon"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "path", d: "M9.9 2.6a3.2 3.2 0 0 0-3.8 4.2L2.8 10.1a1.3 1.3 0 1 0 1.8 1.8l3.3-3.3a3.2 3.2 0 0 0 4.2-3.8l-1.9 1.9-1.5-1.5 1.9-1.9Z" },
    ],
    className,
  );
}

export function copyIcon(className = "share-icon"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "rect", x: 5.5, y: 5.5, width: 8, height: 8, rx: 1.5 },
      { tag: "path", d: "M3.5 10.5H3a1.5 1.5 0 0 1-1.5-1.5V3A1.5 1.5 0 0 1 3 1.5h6A1.5 1.5 0 0 1 10.5 3v.5" },
    ],
    className,
  );
}

export function checkIcon(className = "share-icon"): SVGSVGElement {
  return svgIcon("0 0 16 16", [{ tag: "polyline", points: "3.2 8.4 6.5 11.7 12.8 4.5" }], className);
}

export function linkIcon(className = "share-icon"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "path", d: "M6.5 9.5a3 3 0 0 0 4.2.2l2-2a3 3 0 0 0-4.2-4.2L7.4 4.6" },
      { tag: "path", d: "M9.5 6.5a3 3 0 0 0-4.2-.2l-2 2a3 3 0 0 0 4.2 4.2l1.1-1.1" },
    ],
    className,
  );
}

export function imageLinkIcon(className = "share-icon md-image-icon"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "rect", x: 2, y: 2.5, width: 12, height: 11, rx: 1.8 },
      { tag: "circle", cx: 5.6, cy: 6, r: 1.1 },
      { tag: "path", d: "M14 10.5 10.6 7.4 6.2 11.8 4.6 10.2 2 12.8" },
    ],
    className,
  );
}

export function arrowToTopIcon(className = "share-icon"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "line", x1: 3.5, y1: 2.75, x2: 12.5, y2: 2.75 },
      { tag: "line", x1: 8, y1: 13.25, x2: 8, y2: 5.25 },
      { tag: "polyline", points: "4.5 8.5 8 5 11.5 8.5" },
    ],
    className,
  );
}

export function arrowToBottomIcon(className = "share-icon"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "line", x1: 3.5, y1: 13.25, x2: 12.5, y2: 13.25 },
      { tag: "line", x1: 8, y1: 2.75, x2: 8, y2: 10.75 },
      { tag: "polyline", points: "4.5 7.5 8 11 11.5 7.5" },
    ],
    className,
  );
}

export function brandMarkIcon(className = "share-brand-mark"): SVGSVGElement {
  return svgIcon(
    "0 0 16 16",
    [
      { tag: "circle", cx: 8, cy: 8, r: 6 },
      { tag: "circle", cx: 6, cy: 7.2, r: 0.7 },
      { tag: "circle", cx: 10, cy: 7.2, r: 0.7 },
      { tag: "path", d: "M6 10c.55.65 1.25 1 2 1s1.45-.35 2-1" },
    ],
    className,
  );
}
