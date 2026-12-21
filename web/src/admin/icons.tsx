// The admin pages' icons are the icon library's too (ui/icon-library). This module keeps the earlier entry point;
// two of its earlier names are now another icon's canonical name, and keep the meaning they had here.
import type { ComponentProps } from "react";
import { Icon as LibraryIcon, type IconName } from "../ui/icon-library/Icon";
import type { IconName as AnyIconName } from "../ui/icons";

const EARLIER = {
  shield: "shield-check",
  phone: "smartphone",
} as const satisfies Partial<Record<IconName, IconName>>;

export type AdminIconName = AnyIconName;

export function AdminIcon(props: Omit<ComponentProps<typeof LibraryIcon>, "name"> & { name: AdminIconName }) {
  const earlier = (EARLIER as Partial<Record<string, IconName>>)[props.name];
  return <LibraryIcon {...props} name={(earlier ?? props.name) as IconName} />;
}
