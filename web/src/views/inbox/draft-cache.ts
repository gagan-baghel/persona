/** Untouched automatic generations, kept only so closing and reopening the editor does not draft again. Unlike
 *  unsentReplies these never overlay a newer AI draft on its card, and never mark that card as edited. */
export const generatedReplies = new Map<string, string>();
