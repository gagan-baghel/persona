# Delivering kept relays

`conversation_send` defaults to `wake: true`: an idle recipient wakes; a busy recipient queues the message behind its active turn without interruption. Use this default for requests needing a reply or action. `wake: false` is only for acknowledgements and information needing neither: it never wakes an idle recipient. Use `wake_by` for a deadline fallback.

The Web queue summary offers **Deliver now** when quiet or deferred messages are waiting and the owner can edit, is online, and the conversation is not compacting. The button submits no message text and does not manufacture an owner message. It has an in-flight guard and reports queue admission or failure; failure leaves the messages visible. A late response from a different conversation cannot show a toast in the current conversation.

`POST /api/v1/assistant/conversations/{id}/relays/deliver` is a full-access owner action, not an extension or scoped write. Its `queued_count` counts kept messages admitted for delivery, not model turns or completed work. The manager verifies the target, rejects overlap with an active/reserved carry, drops expired rows, and atomically commits the relay queue plus removal of the kept rows with a row-revision check. A failed transaction keeps both stores unchanged. The original sender and text remain in the existing kept-relay provenance block; the content does not become the owner's words.

The existing relay drain wakes idle receivers and waits behind busy turns. Its durable queue and delivery identity retain retry/restart behavior. Promoted deferred sends cancel their `wake_by` waits; a timer racing the promotion sees no remaining matching kept row. Empty/repeated delivery requests are harmless.

Web parses both `（不唤醒）` and `（稍后唤醒）` queue labels. iOS and Android queue-strip controls are follow-up work tracked by #28393 in `spec/cross-client-tracking.yaml`; both can use the same owner endpoint. No mobile runtime behavior or default wake behavior changes in this implementation. <!-- i18n-ignore: queue labels match the hub wire text -->

Verification lives in `server/internal/assistant/keptwatch/integration/deliver_test.go`, `server/internal/db/assistant_relay_promote_test.go`, `web/src/lib/queue-relayed.test.ts` and `web/src/views/chat/QueuePanel.interact.test.tsx`.
