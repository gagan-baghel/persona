import type { UIAction } from "./extension-ui";
import type { Action, ExprCall } from "./extension-wire";

/** Read a literal string at a wire boundary that does not evaluate bindings. */
export function literalString<T extends string>(value: T | ExprCall | undefined): T | undefined {
  return typeof value === "string" ? value : undefined;
}

/** Keep the wire action's shape for native callback matching, omitting any bound values. */
export function literalAction({ values, ...action }: Action): UIAction {
  if (values === undefined) return action;
  return {
    ...action,
    values: Object.fromEntries(Object.entries(values).filter((entry): entry is [string, string] =>
      literalString(entry[1]) !== undefined)),
  };
}
