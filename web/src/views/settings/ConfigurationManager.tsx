import type { ReactNode } from "react";
import { useChosenManager, useKnownDefault } from "../../lib/manager-choice";
import { Loading } from "../../ui/atoms";

/** Keep an editor tied to its assistant, remounting it when the page changes owner. */
export function ConfigurationManager({ children, manager }: { children: (manager: string) => ReactNode; manager?: string }) {
  if (manager) return <div key={manager}>{children(manager)}</div>;
  return <CurrentManager>{children}</CurrentManager>;
}

/** The current assistant's editor: the picked manager, else the roster's default once it is known. */
function CurrentManager({ children }: { children: (manager: string) => ReactNode }) {
  const picked = useChosenManager();
  const knownDefault = useKnownDefault();
  const manager = picked ?? knownDefault;
  if (!manager) return <Loading />;
  return <div key={manager}>{children(manager)}</div>;
}
