// The token count's format (lib/tokens.ts): the chat's workflow card and the compaction line show counts on every
// first screen. Its own file because the rest of tokens.ts (the usage API's shapes and what the usage charts draw)
// loads with those charts and panels.

/** Token counts, the one formatter every token display on the web uses (docs/design/DESIGN_SYSTEM.md "Token counts",
 *  #19300): K / M / B / T with three significant digits and no trailing zeros (1,250 → 1.25K, 2,960,000 → 2.96M,
 *  178,000,000 → 178M, 1,250,000,000,000 → 1.25T); under 1,000 the number itself. Rounding that reaches 1,000 of a unit
 *  moves up a unit (999,500 → 1M, not 1000K). The same in every language, never 万 / 亿 / 億;
 *  spec/fixtures/token-count pins it for the hub, the web and the apps. */
export function formatTokens(n: number): string {
  const sign = n < 0 ? "-" : "";
  const v = Math.abs(Math.round(n));
  if (v < 1000) return sign + String(v);
  const units: [number, string][] = [[1e3, "K"], [1e6, "M"], [1e9, "B"], [1e12, "T"]];
  let i = units.findLastIndex(([size]) => v >= size);
  for (;;) {
    const x = v / units[i][0];
    const digits = x >= 100 ? 0 : x >= 10 ? 1 : 2;
    const scale = 10 ** digits;
    const rounded = Math.round(x * scale) / scale;
    if (rounded >= 1000 && i + 1 < units.length) {
      i++;
      continue;
    }
    return sign + String(Number(rounded.toFixed(digits))) + units[i][1];
  }
}
