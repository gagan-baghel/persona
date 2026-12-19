// The tones an extension may give what it shows, read on every first screen (the sidebar's extension rows, the views'
// readers in extension-ui.ts). The rest of the extension views' helpers are in extension-ui-presentation.ts, which loads
// with those views.
import type { UITone } from "./extension-ui-slots";

export const TONES: readonly string[] = ["neutral", "positive", "caution", "danger"];

/** A tone the web knows, else neutral. */
export const toneOf = (t?: string): UITone => (t && TONES.includes(t) ? (t as UITone) : "neutral");
