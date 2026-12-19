import { describe, expect, it } from "vitest";
import { notifyUserCard, notifyUserCards } from "./notify-user";
import { estimateTurnToolViews } from "./turn-tool-view-estimate";
import type { Step } from "./turns";
import type { Item } from "./types";

function notificationStep(toolName: string, tool_input: Record<string, unknown>, receipt: "success" | "error" | "running" = "success"): Step {
  const use: Item = { id: `use:${toolName}`, seq: 2, role: "assistant", kind: "tool_use", tool_use_id: `call:${toolName}`, tool_name: toolName, tool_input };
  const result: Item | undefined = receipt === "running" ? undefined : {
    id: `result:${toolName}`,
    seq: 3,
    role: "user",
    kind: "tool_result",
    tool_use_id: use.tool_use_id,
    text: receipt === "error" ? "Delivery failed" : "Notification recorded",
    is_error: receipt === "error",
  };
  return { kind: "tool", id: use.id, use, result, images: [] };
}

describe("notify_user cards", () => {
  it.each([
    "notify_user",
    "mcp__persona__notify_user",
    "mcp_persona_notify_user",
    "mcp_persona_0c671287_notify_user",
    "mcp__plugin_persona__notify_user",
  ])("extracts the title and body after a successful %s call", (name) => {
    const step = notificationStep(name, { title: "  Release ready  ", body: "**All checks passed.**\nOpen the report." });
    expect(notifyUserCard(step)).toEqual({
      title: "Release ready",
      body: "**All checks passed.**\nOpen the report.",
    });
    expect(notifyUserCards([step])[0]?.id).toBe(`notify-user:call:${name}`);
    expect(estimateTurnToolViews([step])).toBe(1);
  });

  it.each([
    [{ title: "Status", body: "Canonical body", message: "Legacy message" }, "Canonical body"],
    [{ title: "Status", message: "Legacy message" }, "Legacy message"],
    [{ title: "Status", text: "Adapted text" }, "Adapted text"],
    [{ title: "Title only" }, ""],
  ])("reads the supported payload fields", (input, body) => {
    expect(notifyUserCard(notificationStep("notify_user", input))?.body).toBe(body);
  });

  it.each(["persona_call", "mcp__persona__persona_tool_call"])("estimates and renders a notification dispatched by %s", (wrapper) => {
    const args = { title: "Release ready", body: "All checks passed." };
    const step = notificationStep(wrapper, { name: "notify_user", arguments: args });
    expect(estimateTurnToolViews([step])).toBe(1);
    expect(notifyUserCard(step)).toEqual(args);
  });

  it("does not turn failed, running, empty, unrelated, or other-server calls into notifications", () => {
    const steps = [
      notificationStep("notify_user", { title: "Failed", body: "Do not show as a success" }, "error"),
      notificationStep("mcp__persona__notify_user", { title: "Running", body: "No receipt yet" }, "running"),
      notificationStep("mcp__example__notify_user", { title: "Other server", body: "Not Persona" }),
      notificationStep("Read", { title: "Other tool", body: "Not a notification" }),
      notificationStep("notify_user", { title: "  ", body: "\n" }),
    ];
    expect(notifyUserCards(steps)).toEqual([]);
    // The empty successful Persona call is a candidate. Payload checks in the lazy renderer draw no card for it.
    expect(estimateTurnToolViews(steps)).toBe(1);
  });
});
