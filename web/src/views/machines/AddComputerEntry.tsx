// "Add computer" from a page that is not "Machines" (docs/assistant/onboarding.md 4.5 "Rewriting empty states"): the Agents page and "New agent" with no
// computer open the machines page's own flow (AddComputer) where the hub has it (feature machines_add), else the plain
// how-to, like the machines page's empty state; and the empty state those pages show.
import { useMemo, useState } from "react";
import { t } from "../../i18n";
import { canAddComputer } from "../../lib/computer-reads";
import { readinessChanged } from "../../lib/readiness";
import { useStore } from "../../lib/store";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { Button, IconButton, Menu, useMenu } from "../../ui/atoms";
import { NARROW, useMedia } from "../../ui/media-query";
import { Empty } from "../assistant/parts";
import { HelpDialog } from "../assistant/Readiness";
import { lazyDialog } from "../LazyOverlay";
import { DEVICES_ADD_COMPUTER, projectDevicesActions } from "./devices-actions-placements";

// the dialog loads on its first open: the sidebar and New agent draw without it
const AddComputer = lazyDialog(() => import("./AddComputer").then((m) => m.AddComputer));

/** `open` starts adding a computer; `dialog` is rendered once beside the button (outside any other dialog). */
export function useAddComputer(): { open: () => void; dialog: React.ReactNode } {
  const canAdd = useStore((s) => canAddComputer(s.features));
  const [adding, setAdding] = useState(false);
  const [helping, setHelping] = useState(false);
  return {
    open: () => (canAdd ? setAdding(true) : setHelping(true)),
    dialog: (
      <>
        <AddComputer
          open={adding}
          onClose={() => {
            setAdding(false);
            void readinessChanged(); // the main conversation's card follows a computer added here
          }}
        />
        {helping && <HelpDialog topic="add_computer" machine="" step={null} onClose={() => setHelping(false)} />}
      </>
    ),
  };
}

/** "No computers yet" + "Add computer", the machines page's empty state, for a page that needs a computer to show anything. */
export function NoComputers({ body, onAdd }: { body: string; onAdd: () => void }) {
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const addVis = useMemo(
    () => projectDevicesActions(publicPlacements, narrow ? "compact" : "regular").visibility[DEVICES_ADD_COMPUTER],
    [publicPlacements, narrow],
  );
  const moreMenu = useMenu();
  const action = addVis === "pinned" ? (
    <span data-ui-placement={DEVICES_ADD_COMPUTER} className="inline-flex">
      {/* projected add-computer action */}
      <Button tone="primary" icon="plus" onClick={onAdd}>
        {t("machines.add")}
      </Button>
    </span>
  ) : addVis === "more" ? (
    <span data-ui-placement={DEVICES_ADD_COMPUTER} className="inline-flex">
      {/* overflow menu trigger for tucked add-computer action */}
      <IconButton icon="more" label={t("machines.add")} active={Boolean(moreMenu.anchor)} onClick={moreMenu.open} />
      {moreMenu.anchor && (
        /* overflow menu for projected add-computer action */
        <Menu
          anchor={moreMenu.anchor}
          onClose={moreMenu.close}
          align="right"
          items={[
            // overflow row for projected add-computer action
            { key: "add-computer", label: t("machines.add"), icon: "plus", onSelect: onAdd },
          ]}
        />
      )}
    </span>
  ) : undefined;
  return (
    <div data-testid="no-computers">
      <Empty
        icon="machine"
        title={t("machines.empty_title")}
        action={action}
      >
        {body}
      </Empty>
    </div>
  );
}
