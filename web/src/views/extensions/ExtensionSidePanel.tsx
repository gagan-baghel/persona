// An extension's side panel page (placement side_panel, docs/extensions/extensions.md "Side panel pages") in the
// page's right-hand panel (lib/panel.ts kind "extension"). It is drawn by the same declarative View renderer as a
// nav_page, with the same actions and state, beside whatever page is open. The panel stays open while the user moves
// between pages (lib/panel-memory.ts keeps it, like a link), so the view and its state stay mounted; the page's last
// state is also remembered in this browser (`remember`), so closing and opening it again carries on where it was.
// A page pushed inside the panel stays in the panel's own stack and never moves the browser's history: Back belongs to
// the page beside it.
import { Suspense, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, subscribeCredentialOwner } from "../../lib/api";
import { useExtensionPlaceLookup } from "../../lib/extension-slots";
import type { Panel } from "../../lib/panel";
import { IconButton, Loading } from "../../ui/atoms";
import { PanelHeader } from "../../ui/PanelHeader";
import { ExtensionUI, nameBesideTitle } from "./ExtensionSlots";

export function ExtensionSidePanel({ panel, onClose }: { panel: Extract<Panel, { kind: "extension" }>; onClose: () => void }) {
  const { extension, ui, manager } = panel;
  const place = useExtensionPlaceLookup(manager)(extension, ui);
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "offline");
  const [n, setN] = useState(0);
  const title = place?.title || ui;
  return (
    <div className="flex min-h-0 flex-1 flex-col" data-extension-side-panel={`${extension}/${ui}`}>
      <PanelHeader
        icon="extension"
        title={title}
        subtitle={nameBesideTitle(place?.extension_name, title)}
        onClose={onClose}
        actions={<IconButton icon="retry" label={t("extensions-extensionslots.redraw")} onClick={() => setN((x) => x + 1)} />}
      />
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="flex flex-col px-3 py-4">
          <Suspense fallback={<Loading />}>
            <ExtensionUI
              key={JSON.stringify([extension, ui, manager ?? "", owner, n])}
              manager={manager}
              extension={extension}
              ui={ui}
              title={title}
              bare
              remember
              history={false}
            />
          </Suspense>
        </div>
      </div>
    </div>
  );
}
