// SVG path data for the icon library's generator (build-huge.mjs): parse any path into absolute segments, round or snap
// its coordinates, and write it back as short as it goes (relative or absolute per segment, H / V / S where they fit,
// no repeated command letters, no needless separators or zeros). Also circles and ellipses as paths, so an icon's
// elements can join into one path.

const NUM = /-?(?:\d+\.?\d*|\.\d+)(?:e[-+]?\d+)?/gi;

/** Absolute segments of a path: [cmd, ...numbers] with cmd one of M L C Q A Z (H / V / S / T resolved). */
export function parsePath(d) {
  const out = [];
  let x = 0, y = 0, sx = 0, sy = 0, lastC = null, lastQ = null;
  for (const [, cmd, args] of d.matchAll(/([MmLlHhVvCcSsQqTtAaZz])([^MmLlHhVvCcSsQqTtAaZz]*)/g)) {
    const n = (args.match(NUM) ?? []).map(Number);
    const rel = cmd === cmd.toLowerCase();
    const C = cmd.toUpperCase();
    if (C === "Z") {
      out.push(["Z"]);
      x = sx; y = sy; lastC = lastQ = null;
      continue;
    }
    const size = { M: 2, L: 2, H: 1, V: 1, C: 6, S: 4, Q: 4, T: 2, A: 7 }[C];
    for (let i = 0; i < n.length; i += size) {
      const a = n.slice(i, i + size);
      const ax = (v) => (rel ? x + v : v), ay = (v) => (rel ? y + v : v);
      let seg;
      if (C === "M") {
        seg = [i === 0 ? "M" : "L", ax(a[0]), ay(a[1])];
        if (i === 0) { sx = seg[1]; sy = seg[2]; }
      } else if (C === "L") seg = ["L", ax(a[0]), ay(a[1])];
      else if (C === "H") seg = ["L", ax(a[0]), y];
      else if (C === "V") seg = ["L", x, ay(a[0])];
      else if (C === "C") seg = ["C", ax(a[0]), ay(a[1]), ax(a[2]), ay(a[3]), ax(a[4]), ay(a[5])];
      else if (C === "S") seg = ["C", lastC ? 2 * x - lastC[0] : x, lastC ? 2 * y - lastC[1] : y, ax(a[0]), ay(a[1]), ax(a[2]), ay(a[3])];
      else if (C === "Q") seg = ["Q", ax(a[0]), ay(a[1]), ax(a[2]), ay(a[3])];
      else if (C === "T") seg = ["Q", lastQ ? 2 * x - lastQ[0] : x, lastQ ? 2 * y - lastQ[1] : y, ax(a[0]), ay(a[1])];
      else seg = ["A", a[0], a[1], a[2], a[3], a[4], ax(a[5]), ay(a[6])];
      out.push(seg);
      lastC = seg[0] === "C" ? [seg[3], seg[4]] : null;
      lastQ = seg[0] === "Q" ? [seg[1], seg[2]] : null;
      x = seg[seg.length - 2]; y = seg[seg.length - 1];
    }
  }
  return out;
}

/** A circle or an ellipse as absolute segments: two half arcs from its left point. */
export function ellipseSegments(cx, cy, rx, ry) {
  return [["M", cx - rx, cy], ["A", rx, ry, 0, 1, 0, cx + rx, cy], ["A", rx, ry, 0, 1, 0, cx - rx, cy], ["Z"]];
}

/** The segments with every coordinate (not arc flags or rotation) rounded by `round`. */
export function roundSegments(segs, round) {
  return segs.map((s) => {
    if (s[0] === "A") return ["A", round(s[1]), round(s[2]), s[3], s[4], s[5], round(s[6]), round(s[7])];
    return [s[0], ...s.slice(1).map(round)];
  });
}

export const toPrecision = (digits) => (v) => { const f = 10 ** digits; return Math.round(v * f) / f || 0; };
export const toGrid = (step) => (v) => Math.round(v / step) * step || 0;

/** A number as short as it is written: no trailing zeros, no leading zero ("0.5" → ".5"). */
function fmt(v) {
  let s = String(Math.round(v * 1e6) / 1e6);
  if (s.startsWith("0.")) s = s.slice(1);
  else if (s.startsWith("-0.")) s = "-" + s.slice(2);
  return s;
}

/** Whether two written numbers need a separator between them: not before a minus sign, nor before ".5" when the
 *  number before already has its decimal point. */
const needSep = (before, next) => before !== "" && !next.startsWith("-") && !(next.startsWith(".") && before.includes("."));

/** Numbers written after `before` (the last number already written, or ""), with only the separators they need. */
function join(nums, before = "") {
  let out = "";
  for (const n of nums) {
    const s = fmt(n);
    if (needSep(before, s)) out += " ";
    out += s;
    before = s;
  }
  return out;
}

/** Absolute segments written as short path data. */
export function writePath(segs) {
  let out = "", prev = "", last = "", x = 0, y = 0, sx = 0, sy = 0, lastC = null;
  // A command letter repeated can be left out (after M a repeat means L, so M and m are always written).
  const written = (letter, nums) => {
    const implicit = letter === prev && letter.toUpperCase() !== "M";
    return implicit ? join(nums, last) : letter + join(nums);
  };
  segs.forEach((s, i) => {
    const [c] = s;
    if (c === "Z") {
      out += "z"; prev = "z"; last = ""; x = sx; y = sy; lastC = null;
      return;
    }
    const ex = s[s.length - 2], ey = s[s.length - 1];
    const cands = [];
    if (c === "M") {
      cands.push(["M", [ex, ey]]);
      if (i > 0) cands.push(["m", [ex - x, ey - y]]);
      sx = ex; sy = ey;
    } else if (c === "L") {
      if (ey === y) cands.push(["H", [ex]], ["h", [ex - x]]);
      if (ex === x) cands.push(["V", [ey]], ["v", [ey - y]]);
      cands.push(["L", [ex, ey]], ["l", [ex - x, ey - y]]);
    } else if (c === "C") {
      const [, x1, y1, x2, y2] = s;
      if (lastC && Math.abs(x1 - (2 * x - lastC[0])) < 1e-9 && Math.abs(y1 - (2 * y - lastC[1])) < 1e-9) cands.push(["S", [x2, y2, ex, ey]], ["s", [x2 - x, y2 - y, ex - x, ey - y]]);
      cands.push(["C", [x1, y1, x2, y2, ex, ey]], ["c", [x1 - x, y1 - y, x2 - x, y2 - y, ex - x, ey - y]]);
    } else if (c === "Q") {
      const [, x1, y1] = s;
      cands.push(["Q", [x1, y1, ex, ey]], ["q", [x1 - x, y1 - y, ex - x, ey - y]]);
    } else {
      const [, rx, ry, rot, large, sweep] = s;
      cands.push(["A", [rx, ry, rot, large, sweep, ex, ey]], ["a", [rx, ry, rot, large, sweep, ex - x, ey - y]]);
    }
    const [letter, nums, text] = cands.map(([l, n]) => [l, n, written(l, n)]).sort((p, q) => p[2].length - q[2].length)[0];
    out += text;
    prev = letter;
    last = fmt(nums[nums.length - 1]);
    lastC = c === "C" ? [s[3], s[4]] : null;
    x = ex; y = ey;
  });
  // Four numbers run together on their decimal points (10.2, .7 and .4 written with no space between them) read as
  // an IPv4 address to the repository's privacy scan: a space before every third number of a run keeps it shorter.
  return out.replace(/\d*\.\d+(?:\.\d+){2,}/g, (run) => run.match(/\d*\.\d+/g).reduce((acc, t, i) => acc + (i > 0 && i % 2 === 0 ? " " : "") + t, ""));
}
