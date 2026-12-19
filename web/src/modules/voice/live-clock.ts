// A live call's length as a clock (#20622, #20700): the live strip, the tab title and the picture-in-picture window.

/** 03:12, then 1:03:12 past an hour. */
export function liveClock(ms: number): string {
  const all = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(all / 3600);
  const two = (n: number) => String(n).padStart(2, "0");
  const rest = `${two(Math.floor((all % 3600) / 60))}:${two(all % 60)}`;
  return h ? `${h}:${rest}` : rest;
}
