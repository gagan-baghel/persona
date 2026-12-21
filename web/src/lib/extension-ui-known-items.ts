// The item names shared by the cold assistant-card check and the lazy extension renderer. Keep this list in its own
// module: reading it through extension-ui.ts puts the whole renderer and its static dependencies in app-first.
export const KNOWN_ITEMS: readonly string[] = [
  "text", "metric", "progress", "row", "button", "link", "field", "divider", "chart", "stat_grid", "segmented",
  "markdown", "table", "empty", "loading", // UI version 3
  "header", "breadcrumb", "file_tree", "code", "diff", "comment_thread", "composer", // UI version 4
  "image", "grid", "carousel", // UI version 6
  "graph", // UI version 10
  "scene", // UI version 11
  "map", // UI version 12
  "cell_strip", "matrix_grid", "diagram", "formula", "control_bar", // UI version 14
];
