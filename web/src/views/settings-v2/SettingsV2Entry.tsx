import { preloadShownSettingsPage } from "./category-pages";
import { SettingsV2Shell } from "./SettingsV2Shell";

// The page the address shows is a chunk of its own: start it now, before the shell's first render asks for it.
preloadShownSettingsPage();

// Loaded on demand when Settings opens, including on a cold deep link before the assistant profile arrives.
export default function SettingsV2Entry({ onToggleSidebar }: { onToggleSidebar: () => void }) {
  return <SettingsV2Shell onToggleSidebar={onToggleSidebar} />;
}
