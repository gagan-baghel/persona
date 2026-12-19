import { describe, expect, it } from "vitest";
import { FLOOR_SECONDS, LocalBargeIn, VOICE_RMS } from "./barge-in";

describe("local barge-in", () => {
  it("fires after 300 ms of voice while armed, gaps under 120 ms included", () => {
    const b = new LocalBargeIn();
    const fired: boolean[] = [];
    for (let i = 0; i < 7; i++) fired.push(b.push(0.05, 20, true)); // 140 ms
    fired.push(b.push(0, 20, true), b.push(0, 20, true), b.push(0, 20, true)); // a 60 ms gap
    for (let i = 0; i < 4; i++) fired.push(b.push(0.05, 20, true)); // 140 + 60 + 80 = 280 ms
    expect(fired.some(Boolean)).toBe(false);
    expect(b.push(0.05, 20, true)).toBe(true); // 300 ms
    expect(b.push(0.05, 20, true)).toBe(false); // the stretch starts again
  });

  it("forgets the stretch on a long gap, when disarmed, and on reset", () => {
    const b = new LocalBargeIn();
    for (let i = 0; i < 14; i++) b.push(0.05, 20, true);
    for (let i = 0; i < 7; i++) b.push(0, 20, true); // 140 ms gap
    expect(b.push(0.05, 20, true)).toBe(false);
    for (let i = 0; i < 13; i++) b.push(0.05, 20, true);
    b.push(0.05, 20, false); // the voice stopped playing
    expect(b.push(0.05, 20, true)).toBe(false);
    for (let i = 0; i < 13; i++) b.push(0.05, 20, true);
    b.reset();
    expect(b.push(0.05, 20, true)).toBe(false);
  });

  it("needs the voice level and twice the noise floor", () => {
    const b = new LocalBargeIn();
    for (let i = 0; i < 50; i++) expect(b.push(VOICE_RMS * 0.9, 20, true)).toBe(false);
    // a steady noise well over the voice level: once the floor knows it, the same level is no voice
    const noisy = new LocalBargeIn();
    for (let i = 0; i < FLOOR_SECONDS * 50; i++) noisy.push(0.04, 20, false);
    for (let i = 0; i < 30; i++) expect(noisy.push(0.06, 20, true)).toBe(false);
    expect([...Array(15)].some(() => noisy.push(0.2, 20, true))).toBe(true);
  });
});
