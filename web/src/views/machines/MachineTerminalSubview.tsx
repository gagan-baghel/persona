// A computer's terminal subview (/machines/<id>/terminal, #16741): the address an extension's
// persona://terminal/<machine_id> link opens after the owner confirms. The computer's shells already have a page of
// their own, the Terminal page (/shell/<id>, docs/web/web.md "Terminal"), so this subview hands over to it in place
// rather than drawing a second terminal UI. What the owner may open there, and from which device, stays that page's.
import { useEffect } from "react";
import { navigate } from "../../lib/router";
import type { Machine } from "../../lib/types";
import { Loading } from "../../ui/atoms";

export function MachineTerminalSubview({ machine }: { machine: Machine }) {
  useEffect(() => {
    navigate({ name: "shell", mid: machine.id }, true);
  }, [machine.id]);
  return <Loading />;
}
