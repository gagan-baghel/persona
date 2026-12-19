import type { ComponentProps } from "react";
import { lazyPage } from "../lib/lazy-page";

// A lazyPage, not React.lazy: React holds a suspended lazy's retry back until 300 ms after its fallback showed, and
// the shell's chunk (the pages are chunks of their own, settings-v2/category-pages.ts) now comes in well before that.
const SettingsV2Entry = lazyPage(() => import("./settings-v2/SettingsV2Entry").then((m) => m.default));

export function Settings(props: ComponentProps<typeof SettingsV2Entry>) {
  // Asked for as this renders, as React.lazy would: the page's own request waits for its effects, which a busy start
  // holds back. Loads once; a failure is shown by the page, which asks again.
  void SettingsV2Entry.preload().catch(() => {});
  return <SettingsV2Entry {...props} />;
}
