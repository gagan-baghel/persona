// The topic tree Labs switch as the knowledge views read it: topics under their parent topics on the knowledge map,
// subtopics at any depth on a topic page. This browser only (localStorage), off by default, like the sidebar's
// keep-place lab. Settings › Labs writes it (lib/labs-kb-topic-tree.ts) and sends a storage event, which reaches the
// views here as another tab's change does. Kept out of lib/labs.ts, which the first screen loads, and out of the Labs
// source's imports: a module the knowledge views and Settings both import is a chunk of its own, whose name the first
// screen's preload map carries (FIRST_SCREEN_BUDGET).
export const KB_TOPIC_TREE_KEY = "persona.labs.kb_topic_tree";

/** Whether the topic tree is on in this browser; an unreadable store reads as off. */
export function kbTopicTree(): boolean {
  try {
    return localStorage.getItem(KB_TOPIC_TREE_KEY) === "1";
  } catch {
    return false;
  }
}

/** Called when the switch may have changed: in Settings › Labs here, or in another tab of this browser. */
export function subscribeKbTopicTree(l: () => void): () => void {
  const storage = (e: StorageEvent) => {
    if (e.key === null || e.key === KB_TOPIC_TREE_KEY) l();
  };
  window.addEventListener("storage", storage);
  return () => window.removeEventListener("storage", storage);
}
