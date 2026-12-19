/** The attribute that gives an element one scheme's tokens whatever the page's (the terminal's screen, and where its colors are read).
 *  Its own module so the first screen's theme code (ui/look.ts, ui/extension-theme.ts) need not load lib/terminal-appearance.ts. */
export const SCHEME_ATTR = "data-terminal-scheme";
