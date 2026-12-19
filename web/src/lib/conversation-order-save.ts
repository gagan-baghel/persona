// Optimistic hub write shared by the sidebar and All chats. The caller reports errors; a refresh reconciles a failed
// write with the hub and with any newer local move instead of blindly restoring an older snapshot.
import { api } from "./api";
import { getState, patchAssistant, refreshAssistant } from "./store";
import type { AssistantInfo } from "./types";

let writes: Promise<unknown> = Promise.resolve();
let pending = 0;
let latest = 0;
let confirmed: string[] | undefined;
let confirmedManager: string | undefined;
const same = (a: readonly string[] | undefined, b: readonly string[]) => !!a && a.length === b.length && a.every((id, i) => id === b[i]);

export async function saveConversationOrder(order: string[]): Promise<void> {
  const assistant = getState().assistant;
  const manager = assistant?.manager;
  if (pending === 0 || confirmedManager !== manager) {
    confirmed = assistant?.conversation_order;
    confirmedManager = manager;
  }
  const seq = ++latest;
  pending++;
  patchAssistant({ conversation_order: order });
  // Keep rapid drags in their invocation order. An older response must not overwrite a newer optimistic move.
  const write = writes.then(async () => {
    try {
      const answer = await api<AssistantInfo>("/assistant", { method: "PUT", json: { conversation_order: order } });
      // Empty order is omitted by the new hub; a non-empty write must be acknowledged, not mistaken for a reset by an old hub.
      if (answer.conversation_order == null && order.length) throw new Error("hub does not support conversation ordering");
      const saved = answer.conversation_order ?? [];
      if (confirmedManager === manager) confirmed = saved;
      const cur = getState().assistant;
      if (seq === latest && cur?.manager === manager && same(cur?.conversation_order, order)) {
        patchAssistant({ conversation_order: saved });
      }
    } catch (error) {
      const cur = getState().assistant;
      if (seq === latest && cur?.manager === manager && same(cur?.conversation_order, order)) {
        patchAssistant({ conversation_order: confirmedManager === manager ? confirmed : undefined });
        await refreshAssistant().catch(() => {});
      }
      throw error;
    } finally {
      pending--;
    }
  });
  writes = write.catch(() => {});
  return write;
}
