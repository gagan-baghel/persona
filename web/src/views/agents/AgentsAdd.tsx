import { useMemo, useState } from "react";
import { t } from "../../i18n";
import { navigate } from "../../lib/router";
import { useHomeShells } from "../../lib/shell-entry";
import { useStore } from "../../lib/store";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { PHONE, useMedia } from "../../lib/viewport";
import { IconButton, Menu, useMenu, type MenuItem } from "../../ui/atoms";
import { SectionAdd } from "../SectionAdd";
import { lazyDialog } from "../LazyOverlay";
import {
  AGENTS_DIR_NEW_AGENT,
  AGENTS_DIR_NEW_TERMINAL,
  AGENTS_DIR_SHELL,
  projectAgentsDirectory,
} from "./agents-directory-placements";
const NewTerminal = lazyDialog(() => import("../terminal/NewTerminalDialog").then(m => m.NewTerminalDialog));

/** Agent and shell creation share the section's +; the terminal inventory is an explicit destination. `className`: the
 *  section's + (SectionAdd's), not the header's. */
export function AgentsAdd({ onNewAgent, onNavigate, header = false, className, placementId }: { onNewAgent: () => void; onNavigate?: () => void; header?: boolean; className?: string; placementId?: string }) {
  const menu = useMenu();
  const [terminal, setTerminal] = useState(false);
  const panes = useStore(s => s.features.includes("terminal_panes"));
  const home = useHomeShells();
  const publicPlacements = usePublicUIPlacements();
  const formFactor = useMedia(PHONE) ? "compact" : "regular";
  const projected = useMemo(() => projectAgentsDirectory(publicPlacements, formFactor), [publicPlacements, formFactor]);

  const items = useMemo<MenuItem[]>(() => {
    const out: MenuItem[] = [];
    for (const id of projected.addMenuOrder) {
      if (id === AGENTS_DIR_NEW_AGENT) {
        out.push(
          // projected core/agents.directory-new-agent menu row
          { key: "agent", label: t("sidebar.new_agent"), icon: "plus", onSelect: onNewAgent },
        );
      } else if (id === AGENTS_DIR_NEW_TERMINAL && panes) {
        out.push(
          // projected core/agents.directory-new-terminal menu row
          { key: "terminal", label: t("terminal-terminalpage.new_terminal"), icon: "terminal", onSelect: () => setTerminal(true) },
        );
      } else if (id === AGENTS_DIR_SHELL && panes) {
        out.push(
          // the Terminal page where the hub opens My terminals (lib/shell-entry.ts), else the tabs browser
          home
            ? (
                // projected core/agents.directory-shell menu row
                { key: "shell", label: t("sidebar.nav_shell"), icon: "terminal", onSelect: () => { navigate({ name: "shell" }); onNavigate?.(); } }
              )
            : (
                // projected core/agents.directory-shell fallback row
                { key: "terminals", label: t("session-history.open_terminals"), icon: "list", onSelect: () => { navigate({ name: "terminal", view: "terminals" }); onNavigate?.(); } }
              ),
        );
      }
    }
    return out;
  }, [projected.addMenuOrder, onNewAgent, panes, home, onNavigate]);

  return <>
    {items.length > 0 && (header
      ? (
          /* trigger for projected core/agents.directory-actions add menu */
          <IconButton icon="plus" label={t("sidebar.new_agent")} onClick={menu.open} />
        )
      : <SectionAdd label={t("sidebar.new_agent")} onClick={menu.open} className={className} placementId={placementId} />)}
    {menu.anchor && items.length > 0 && (
      /* menu for projected core/agents.directory-actions add entries */
      <Menu anchor={menu.anchor} align="right" onClose={menu.close} items={items} />
    )}
    <NewTerminal open={terminal} onClose={() => setTerminal(false)} onOpened={onNavigate} />
  </>;
}
