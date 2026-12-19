import { lazyPage } from "../../lib/lazy-page";

export const LazySourcesUI = lazyPage(() => import("./SourcesUI").then((m) => m.SourcesUI));
