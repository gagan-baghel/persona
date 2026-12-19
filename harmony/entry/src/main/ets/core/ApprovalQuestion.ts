// "Have a question" on an assistant-owned approval card (web/src/lib/approval-question.ts; docs/protocol/protocol.md,
// `can_clarify`): the owner's question goes to the conversation that asked, and the card stays pending. A question is
// not a resolution: no Allow or Deny goes with it.

export const APPROVAL_QUESTION_MAX: number = 1000;

/** A card the manager prepared for questions (`can_clarify`, additive: absent on older managers). */
export function approvalCanClarify(raw: Record<string, Object>): boolean {
  if (raw['can_clarify'] === true) return true;
  const nested = raw['interaction'];
  return !!nested && typeof nested === 'object' && (nested as Record<string, Object>)['can_clarify'] === true;
}

export function approvalQuestionLength(text: string): number {
  return Array.from(text.trim()).length;
}

/** Something to ask, and no more than the hub takes (1,000 Unicode code points once trimmed). */
export function approvalQuestionReady(text: string): boolean {
  const n = approvalQuestionLength(text);
  return n > 0 && n <= APPROVAL_QUESTION_MAX;
}

/** `POST /api/v1/interactions/{id}/clarify`'s body: the verbatim question and its message id, nothing else. */
export function approvalQuestionBody(text: string, clientMsgId: string): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['text'] = text;
  body['client_msg_id'] = clientMsgId;
  return body;
}
