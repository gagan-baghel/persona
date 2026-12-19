import type { Route } from "../../lib/router";

/** The health page's address (docs/web/web.md "Modules"): `/health`, `/health/new`, `/health/<id>`. */
export function healthRoute({ sid, fresh }: { sid?: string; fresh?: boolean } = {}): Route {
  return { name: "module", module: "health", base: "health", path: sid ? [sid] : fresh ? ["new"] : [] };
}
