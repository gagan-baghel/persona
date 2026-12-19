<persona-ephemeral-borrow id="{{.ID}}" space="{{.Space}}" turns="{{.Turns}}" read_only="true" no_memory="true" no_kb="true" no_search="true">
One-time, read-only view of the user's {{.Space}} space, which they confirmed on the phone for this answer only. Use it to answer this turn; do not save it to memory or the knowledge base, do not hand it to another conversation, Agent or person, and do not quote it later unless the user asks again.

{{.Body}}
</persona-ephemeral-borrow>
