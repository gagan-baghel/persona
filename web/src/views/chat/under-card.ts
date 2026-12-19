// What is drawn right under an interaction card (views/chat/Interactions.tsx InteractionCard): views/assistant/Tasks
// puts the suggested rule's line here (#5802), whose code loads with the first card that carries one. A slot, not an
// import, and a file of its own: Tasks is on the first screen and the cards are not.
import type { Interaction } from "../../lib/types";

export const underCard: {
  line?: (ix: Interaction & { disabled?: boolean }) => React.ReactNode;
  /** The cards (by id) Always was answered on: their line stays to say what was made. */
  made?: Set<string>;
} = {};
