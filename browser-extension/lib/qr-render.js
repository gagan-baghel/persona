// Renders hub QR rows (`string[]` of "0"/"1") into a crisp SVG string, matching web/src/views/settings/LoginSteps.tsx.

function escapeXmlAttr(value) {
  return String(value ?? "")
    .replace(/&/g, "&amp;")
    .replace(/"/g, "&quot;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

/**
 * Builds an SVG markup string for the hub's QR matrix rows.
 * Returns empty string when rows is empty or malformed.
 */
export function renderQrSvg(rows, { size = 184, label = "QR code" } = {}) {
  if (!Array.isArray(rows) || rows.length === 0) return "";
  const n = rows.length;
  const quiet = 2;
  const cells = [];
  for (let y = 0; y < n; y++) {
    const row = typeof rows[y] === "string" ? rows[y] : "";
    for (let x = 0; x < row.length; x++) {
      if (row[x] === "1") {
        cells.push(`M${x + quiet} ${y + quiet}h1v1h-1z`);
      }
    }
  }
  const viewBox = `0 0 ${n + quiet * 2} ${n + quiet * 2}`;
  return `<svg xmlns="http://www.w3.org/2000/svg" role="img" aria-label="${escapeXmlAttr(label)}" width="${Number(size) || 184}" height="${Number(size) || 184}" viewBox="${viewBox}" shape-rendering="crispEdges"><rect width="100%" height="100%" fill="#ffffff"/><path d="${cells.join("")}" fill="#000000"/></svg>`;
}
