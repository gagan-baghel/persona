// WebSocket subprotocol auth for `/api/v1/ws` (keeps the long-lived device token off the WebSocket URL).
// Kept React-free so entry modules (`standalone.ts`, `store.ts`) can import it without pulling in React hooks.
const WS_SUBPROTOCOL = "persona";
const WS_AUTH_PREFIX = "persona-auth.";

function toBase64Url(text: string): string {
  const bytes = new TextEncoder().encode(text);
  let binary = "";
  for (let i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/** WebSocket subprotocols carrying auth off the URL for `/api/v1/ws` (`Sec-WebSocket-Protocol`). */
export function wsAuthProtocols(token: string): string[] | undefined {
  if (!token) return undefined;
  return [WS_SUBPROTOCOL, `${WS_AUTH_PREFIX}${toBase64Url(token)}`];
}
