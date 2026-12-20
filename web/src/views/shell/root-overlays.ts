// Static registry. Keep the lazy bindings in the chunk that owns each anchor. Whole surfaces
// have no visibility leaf. Usage and task controls keep their own placement projections.
import type { ComponentProps } from "react";
import type { ShellHost } from "../../core/ui-contracts";
import type { LazyPageComponent } from "../../lib/lazy-page";

type Views = {
  "core/shell.side-panel": typeof import("./overlays/SidePanel").SidePanel;
  "core/shell.split-stage": typeof import("./overlays/SplitStage").SplitStage;
  "core/shell.assistant-tray": typeof import("./overlays/AssistantTrayContents").AssistantTrayContents;
  "core/shell.usage-popover": typeof import("../UsagePopover").UsagePopover;
  "core/shell.search-and-command-palette": typeof import("./overlays/Palette").Palette;
};

// These mounts have no independent placement. Their openers are owned by Shell.
type Globals = {
  SidebarPeek: typeof import("./overlays/SidebarPeek").default;
  ToastLift: typeof import("../../ui/toast-lift").ToastLift;
  ShortcutHelpDialog: typeof import("./overlays/ShortcutHelp").ShortcutHelp;
  NewAgent: typeof import("../NewAgent").NewAgent;
};

type Region = Extract<ShellHost, { role: "root-overlay" }>["region"];
type Entry = Region | keyof Globals;
export type RootOverlayProps<R extends Entry> = NonNullable<ComponentProps<(Views & Globals)[R]>>;
export type RootOverlay<R extends Entry> = LazyPageComponent<RootOverlayProps<R>>;
