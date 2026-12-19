// @vitest-environment jsdom
// A finger sliding along a chart's days on a phone reads them; it does not pull the sidebar drawer out.
import { describe, expect, it } from "vitest";
import { yields } from "./drawer";

describe("a drag that starts on a chart's plot", () => {
  it("stays the chart's, at any depth under the page", () => {
    const root = document.createElement("div");
    root.innerHTML = `<p id="text">words</p><div><svg><g><rect id="hit" data-chart-hit></rect></g><text id="label">12/06</text></svg></div>`;
    document.body.append(root);
    expect(yields(root.querySelector("#hit")!, root, 40)).toBe(true);
    expect(yields(root.querySelector("#hit")!, root, -40)).toBe(true);
    // the page's text and a chart's own labels outside the plot still open the drawer
    expect(yields(root.querySelector("#text")!, root, 40)).toBe(false);
    expect(yields(root.querySelector("#label")!, root, 40)).toBe(false);
    root.remove();
  });
});
