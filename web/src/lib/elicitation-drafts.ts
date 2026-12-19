// What an MCP elicitation card has typed and opened so far (lib/elicitation.ts saveElicitationDraft keeps it). Its own
// module so the store, which drops a draft when its interaction ends, does not bring the form's rules and their words
// into the first screen: the card is a chunk of its own (views/chat/ElicitationCard.tsx).
import type { Values } from "./elicitation";

/**
 * What a card has typed and opened so far, kept while it is pending (Android's RequestDraftJournal): a card that moves
 * on the page is drawn again and picks it up. Secrets are not kept; the store drops a draft when its interaction ends.
 */
export interface ElicitationDraft {
  values: Values;
  opened?: string;
}

export const drafts = new Map<string, ElicitationDraft>();

export function elicitationDraft(id: string): ElicitationDraft | undefined {
  return drafts.get(id);
}

export function dropElicitationDraft(id: string) {
  drafts.delete(id);
}
