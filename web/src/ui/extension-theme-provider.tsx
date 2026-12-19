import { createContext, useState, type ReactNode } from "react";
import { onDemand } from "../lib/on-demand";
import { safeUiPage } from "../lib/settings/safe-ui";
import type { ThemeCatalog } from "./extension-theme-runtime";

export const EXTENSION_THEME_KEY = "persona.extension-theme";
const runtime = onDemand(() => import("./extension-theme-runtime"));
const emptyCatalog: ThemeCatalog = { available: [], content: [] };
interface PaletteState extends ThemeCatalog {
  selected: string;
  select: (id: string) => void;
  want: (picker: HTMLDivElement | null) => void;
}
export const PaletteContext = createContext<PaletteState>({ ...emptyCatalog, selected: "", select: () => {}, want: () => {} });

export function ExtensionThemeProvider({ children }: { children: ReactNode }) {
  const [selected, select] = useState(() => {
    if (safeUiPage) return "";
    try { return localStorage.getItem(EXTENSION_THEME_KEY) ?? ""; } catch { return ""; }
  });
  const [picker, want] = useState<HTMLDivElement | null>(null);
  const [catalog, publish] = useState(emptyCatalog);
  const module = runtime.useModule(!safeUiPage && (!!picker || !!selected));
  return <PaletteContext.Provider value={{ ...catalog, selected, select, want }}>
    {children}
    {!safeUiPage && module && <module.ExtensionThemeRuntime picker={picker} selected={selected} select={select} publish={publish} />}
  </PaletteContext.Provider>;
}
