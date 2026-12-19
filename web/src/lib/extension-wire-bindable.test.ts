import { expect, it } from "vitest";
import type { BindableString } from "./extension-wire";
import { literalAction, literalString } from "./extension-wire-bindable";

const expression = { $expr: ["get", "batch"] } satisfies BindableString;

it("keeps literal strings and omits unresolved bindings", () => {
  expect(literalString("32")).toBe("32");
  expect(literalString("")).toBe("");
  expect(literalString(expression)).toBeUndefined();
  expect(literalString(undefined)).toBeUndefined();
});

it("keeps the action and its literal values while omitting bound entries", () => {
  const action = { id: "apply", submit: true, values: { batch: expression, mode: "fast", note: "" } };
  expect(literalAction(action)).toStrictEqual({ id: "apply", submit: true, values: { mode: "fast", note: "" } });
  expect(action.values.batch).toBe(expression);
  expect(literalAction({ id: "apply" })).toStrictEqual({ id: "apply" });
  expect(literalAction({ id: "apply", values: {} })).toStrictEqual({ id: "apply", values: {} });
});
