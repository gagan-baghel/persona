// A page about one computer names it in the tab title (#34991).
import { describe, expect, it } from "vitest";
import { onMachineTitle, tabTitle } from "./attention-reads";

describe("onMachineTitle", () => {
  it("adds the computer's name after the page's label", () => {
    expect(onMachineTitle("Main", "Studio Desktop")).toBe("Main · Studio Desktop");
    expect(tabTitle(onMachineTitle("My terminals", "Studio Desktop"), 0)).toBe("My terminals · Studio Desktop · Persona");
  });

  it("is the label alone while the name is unknown, or when it is the label", () => {
    expect(onMachineTitle("Main", "")).toBe("Main");
    expect(onMachineTitle("Studio Desktop", "Studio Desktop")).toBe("Studio Desktop");
  });
});
