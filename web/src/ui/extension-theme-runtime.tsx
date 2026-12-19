import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api } from "../lib/api";
import { useDeclaredResult, watchDeclaredList } from "../lib/extension-declared";
import { stampedHeaders } from "../lib/manager-choice";
import { onDemand } from "../lib/on-demand";
import { liveAssistantProfile, useStore } from "../lib/store";
import type { ContentTheme } from "./extension-content-theme";
import type { ExtensionTheme } from "./extension-theme";
import { CONTENT_THEME_PREFIX, contentThemeKey, themeKey } from "./extension-theme-choice";
import { EXTENSION_THEME_KEY } from "./extension-theme-provider";

export interface ThemeCatalog {
  available: ExtensionTheme[];
  content: ContentTheme[];
}

interface Props {
  picker: HTMLDivElement | null;
  selected: string;
  select: (id: string) => void;
  publish: (catalog: ThemeCatalog) => void;
}

const AVAILABILITY_CHECK_MS = 30_000;
const palettePainter = onDemand(() => import("./apply-extension-theme"));
const contentPainter = onDemand(() => import("./extension-content-theme"));
const contentPath = "/extensions/-/theme-tokens";
type ThemeResponse = { themes: unknown[] };

function useContentCatalog(manager: string | null, selected: boolean, picker: HTMLDivElement | null) {
  const [answer, setAnswer] = useState<{ manager: string; items: unknown[] }>();
  // While the theme is selected it has its own refresh cycle, independent of the picker.
  const trigger = selected ? null : picker;
  const requested = manager !== null && (selected || !!trigger);
  useEffect(() => {
    if (!requested || manager === null) { setAnswer(undefined); return; }
    const headers = stampedHeaders(manager);
    return watchDeclaredList(
      () => headers ? api<ThemeResponse>(contentPath, { headers }) : api<ThemeResponse>(contentPath),
      "themes", selected ? AVAILABILITY_CHECK_MS : 0,
      (items) => setAnswer({ manager, items }),
      // A route change can detach the picker before this effect observes the updated ref.
      () => selected || trigger?.isConnected === true,
    );
  }, [manager, requested, selected, trigger]);
  return requested && answer?.manager === manager ? answer.items : undefined;
}

export function ExtensionThemeRuntime({ picker, selected, select, publish }: Props) {
  const selectedContent = selected.startsWith(CONTENT_THEME_PREFIX);
  const selectedPalette = !!selected && !selectedContent;
  const [legacyRequested, setLegacyRequested] = useState(!!picker || selectedPalette);
  const wantContent = !!picker || selectedContent;
  const manager = useStore((s) => {
    if (!wantContent || !s.features.includes("extensions")) return null;
    const profile = liveAssistantProfile();
    return profile ? profile.manager ?? "" : null;
  });
  const painter = contentPainter.useModule(manager !== null);
  const legacy = palettePainter.useModule(legacyRequested);
  const declarations = useContentCatalog(manager, selectedContent, picker);

  // Keep the palette catalog warm after first use, as before. Content themes are read only while needed.
  useLayoutEffect(() => {
    if (picker || selectedPalette) setLegacyRequested(true);
  }, [picker, selectedPalette]);
  const palettes = useDeclaredResult<ExtensionTheme>("themes", "themes", selectedPalette ? AVAILABILITY_CHECK_MS : 0, { skip: !legacyRequested });
  const available = useMemo(() => legacy ? palettes.items.filter(legacy.allowedTheme) : [], [legacy, palettes.items]);
  const content = useMemo(() => painter && declarations ? declarations.filter(painter.allowedContentTheme) : [], [painter, declarations]);

  const palette = available.find((theme) => themeKey(theme) === selected);
  const token = content.find((theme) => contentThemeKey(theme) === selected);
  const previous = useRef(selected);
  useLayoutEffect(() => {
    if (previous.current === selected) return;
    previous.current = selected;
    try {
      if (selected) localStorage.setItem(EXTENSION_THEME_KEY, selected);
      else localStorage.removeItem(EXTENSION_THEME_KEY);
    } catch { /* storage blocked or full: keep selection for this page only */ }
  }, [selected]);
  useLayoutEffect(() => { publish({ available, content }); }, [available, content, publish]);
  useLayoutEffect(() => {
    if (palette && legacy) return legacy.applyExtensionTheme(palette);
    if (token && painter) return painter.applyContentTheme(token.tokens);
  }, [palette, token, painter, legacy]);
  useLayoutEffect(() => {
    if ((selectedPalette && legacy && palettes.loaded && !palette) ||
        (selectedContent && painter && declarations && !token)) select("");
  }, [selectedPalette, legacy, palettes.loaded, palette, selectedContent, painter, declarations, token, select]);
  return null;
}
