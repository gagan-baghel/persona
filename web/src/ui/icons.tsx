// The web's icons are the icon library's (ui/icon-library: Hugeicons' free icons, converted at build time, drawn with
// one stroke of 2 at every size). This module keeps the earlier entry point: every earlier name still draws, as an alias of its canonical
// icon. Four earlier names are now another icon's canonical name; here they keep the meaning they had.
import type { ComponentProps } from "react";
import { Icon as LibraryIcon, canonicalIcon, type IconName as LibraryName } from "./icon-library/Icon";

export { iconStroke, canonicalIcon, type CanonicalIconName } from "./icon-library/Icon";

/** Earlier names that are now another icon's canonical name: what they drew here. */
const EARLIER = {
  pencil: "pencil-line",
  hand: "check-line",
  phone: "smartphone",
  terminal: "square-terminal",
} as const satisfies Partial<Record<LibraryName, LibraryName>>;

/** A canonical name or an earlier one. Any string still type-checks, as the earlier `keyof Record<string, …>` did:
 *  a name the library does not have draws an empty icon, as before (selfcheck lists the call sites that do so). */
export type IconName = LibraryName | (string & {});

/** Capability checks must not confuse an empty SVG with a supported native icon. */
export const supportsIcon = (name: string): boolean => canonicalIcon(name) !== undefined;

export function Icon(props: Omit<ComponentProps<typeof LibraryIcon>, "name"> & { name: IconName }) {
  const earlier = (EARLIER as Partial<Record<string, LibraryName>>)[props.name];
  return <LibraryIcon {...props} name={(earlier ?? props.name) as LibraryName} />;
}
