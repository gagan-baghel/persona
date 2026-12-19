import { t } from "../i18n";
import { credentialOwner, pastHub, sessionPath } from "./api";
import { managerHeaderFor } from "./manager-choice";
import { stopMessageFeedback } from "./message-send";
import { apiOp } from "./ops";

/** What the hub answered a Stop: a settled turn ends now; "cancelling" means a slow conversation is unwinding in the
 *  background and its next session status ends the wait. Older hubs answer neither. */
export interface InterruptAck {
  settled?: boolean;
  state?: string;
}

const pendingInterrupts = new Map<string, Promise<InterruptAck>>();

/** The row and chat can interrupt the same turn while its first request is still in flight. The hub and node decide
 *  whether this Agent can be stopped: a message or a turn that already ended is refused there, not re-read here. */
export function interruptAgent(mid: string, sid: string): Promise<InterruptAck> {
  const path = `${sessionPath(mid, sid)}/interrupt`;
  const requestKey = () => JSON.stringify([credentialOwner(), managerHeaderFor(path), path]);
  const key = requestKey();
  const pending = pendingInterrupts.get(key);
  if (pending) return pending;
  const current = () => requestKey() === key;
  async function send() {
    const result = await apiOp<InterruptAck>(path, { method: "POST", timeout: pastHub(90_000), isAuthContextCurrent: current });
    if (!current()) throw new DOMException("Retired interrupt", "AbortError");
    if (result.state === "unknown") throw new Error(t("lib-new-agent.outcome_unknown"));
    stopMessageFeedback(mid, sid);
    return result;
  }
  const request = send().finally(() => pendingInterrupts.delete(key));
  pendingInterrupts.set(key, request);
  return request;
}
