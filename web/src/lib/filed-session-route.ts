// Where a filed session opens (lib/direction-sessions.ts): the sidebar's direction rows read it on every first screen.
// Its own file because the rest of direction-sessions.ts (filing a session, reading a direction, the filed sessions'
// order, standing and titles) loads with the direction pages and cards.
import { conversationPage } from "./conversation-page";
import type { DirectionFiledSession } from "./direction-tree";
import type { Route } from "./router";
import type { Session } from "./types";

/** Navigation target for a filed session: `/persona/<sid>` for a Persona conversation, `/s/<mid>/<sid>` otherwise. */
export function filedSessionRoute(
  session: Pick<DirectionFiledSession, "machine_id" | "session_id">,
  live?: Session,
  conversations?: readonly Session[],
): Route {
  if (live?.assistant) {
    return conversationPage(live.session_id, live.machine_id, live.manager);
  }
  const conv = conversations?.find((c) => c.session_id === session.session_id);
  if (conv) {
    return conversationPage(conv.session_id, conv.machine_id, conv.manager);
  }
  return { name: "session", mid: session.machine_id, sid: session.session_id };
}
