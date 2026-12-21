// Which transcript entry a user input is, in a module of its own so that the first screen's reader (the chat view)
// does not load the index readers in user-input-index.ts with it; that module re-exports these.
import type { Item } from "./types";
import type { UserInputPosition } from "./user-input-index";

export const inputEntry = (id: string) => id.split("#")[0];

export function containsInput(items: Item[], input: UserInputPosition): boolean {
  return items.some((item) => item.seq === input.seq && inputEntry(item.id) === inputEntry(input.id));
}
