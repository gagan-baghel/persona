// Pure geometry and state helpers for the in-page selection button and comment popover.

export const VIEWPORT_MARGIN = 12;

/**
 * Computes viewport-clamped fixed coordinates for a floating panel anchored to a selection rect.
 * Prefers placing the panel below the selection, flipping above when near the bottom edge.
 */
export function computeFloatingPosition({
  rect,
  panelWidth,
  panelHeight,
  viewportWidth,
  viewportHeight,
  gap = 8,
  margin = VIEWPORT_MARGIN,
}) {
  const safeLeft = Number.isFinite(rect?.left) ? rect.left : margin;
  const safeTop = Number.isFinite(rect?.top) ? rect.top : margin;
  const safeBottom = Number.isFinite(rect?.bottom) ? rect.bottom : safeTop;
  const safeWidth = Number.isFinite(rect?.width) ? rect.width : 0;

  let left = safeLeft + safeWidth / 2 - panelWidth / 2;
  const maxLeft = Math.max(margin, viewportWidth - panelWidth - margin);
  left = Math.min(Math.max(left, margin), maxLeft);

  let top = safeBottom + gap;
  if (top + panelHeight + margin > viewportHeight) {
    const above = safeTop - panelHeight - gap;
    if (above >= margin) {
      top = above;
    } else {
      top = Math.max(margin, viewportHeight - panelHeight - margin);
    }
  }
  return { left: Math.round(left), top: Math.round(top) };
}

/**
 * Decides whether a retry reuses the previous idempotency ID (uncertain network/5xx failure)
 * or mints a new ID (explicit refusal or fresh attempt).
 */
export function resolveAttemptId({ currentId = "", preserveOpId = false, makeId }) {
  if (preserveOpId && currentId) return currentId;
  return makeId();
}

/** Builds a compact preview string for the popover quote card. */
export function selectionPreview(raw, maxChars = 240) {
  const normalized = String(raw ?? "").replace(/\s+/g, " ").trim();
  const chars = [...normalized];
  if (chars.length <= maxChars) return normalized;
  return `${chars.slice(0, maxChars).join("")}…`;
}
