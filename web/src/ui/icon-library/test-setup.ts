// Vitest: every icon drawable from the start, as on the page once the first screen has painted (Icon.tsx loads
// nodes-rest.ts then), so a test's markup never depends on when that load lands.
import { loadLaterIcons } from "./Icon";

await loadLaterIcons();
