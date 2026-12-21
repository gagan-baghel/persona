# Durable event subscriptions

An extension's events contribution is told about host events while its program runs (`docs/extensions/extensions.md`
"Events"). Those notifications are live: a restart, a reconnect or a stopped process loses them, and an extension reads
the full state again when it starts.

A durable subscription is the opt-in alternative for one events contribution. The host records each matching event for
that subscription before the publisher returns, delivers it from that subscription's own delivery offset, and replays
what was not delivered after a restart. It is off by default, and a subscription that did not opt in keeps exactly the
live behavior and writes nothing.

The schema is `schema/extension/hostmodule/eventbus.schema.json`.

## What a subscription is

- **One events contribution, not an extension.** The `id` names one `contributes.events` entry. Two contributions of
  the same extension have two subscriptions and two offsets.
- **Its own offset.** The delivery offset belongs to one subscription. It is never a cursor shared by an extension, by
  several subscriptions, or by another extension; one subscriber's progress cannot move another's.
- **Host topics only.** This version accepts the host's own event topics (`extension.EventTopics`) and only those the
  contribution already subscribes to. A custom extension topic is not part of it.
- **Explicit.** `durable` must be true. Absent or false is the live behavior, and the manager records nothing.

```json
{
  "version": 1,
  "subscriptions": [
    {"id": "knowledge", "durable": true, "topics": ["kb.changed", "kb.forgotten"]},
    {"id": "todos", "durable": true, "activation": "on_event"}
  ]
}
```

Omitted `topics` means the contribution's whole `subscribe` list. `activation` is `on_startup` by default; `on_event`
lets a waiting event start an idle process before delivery. `queue` bounds the events waiting for a slow subscriber
(256 by default).

## Delivery

1. `Publish` records the event for every durable subscription whose topics match, then returns. A publisher never waits
   for a subscriber to finish delivering.
2. Each subscription has one delivery worker. It sends events in publication order, one at a time, from that
   subscription's offset.
3. An event is acknowledged only after the subscriber's process accepts it. The offset and the waiting events are kept
   with the subscription, so a restart resumes after the last acknowledged event and replays the rest, in order.
4. A slow subscriber has a bounded queue. When it is full the oldest waiting event is dropped, and the subscriber is
   told with `event.gap {from, to, topics?}`: the explicit signal that a range is no longer retained. It then continues
   with the oldest retained event. An offset older than the retained events gets the same signal when the subscription
   starts.

## Authority

Delivery stops instead of continuing with stale authority:

- **Permission revoked.** Before every event the host checks the extension is enabled, the contribution is still on,
  the topic is still the contribution's, and the scope it needs is still granted. A failed check drops the event and
  advances the offset, so it is not delivered after the permission comes back.
- **Extension disabled or uninstalled.** The same check stops delivery; the subscription's retained state stays until
  it is enabled again or removed.
- **Process generation replaced.** Delivery is fenced to the process generation it began under. A restarted or replaced
  process is a new generation, and events meant for the old one are dropped rather than handed to the new process.
- **Idle process.** With `activation: "on_event"`, an event may start the process first. Activation never starts an
  extension that is disabled, incompatible or not set up.

## Storage and default off

The manager keeps durable subscriptions and their offsets in one setting. A manager with no durable subscription never
writes it: `emit` keeps the same `event.<topic>` wire, in the same order, with the same payload, and the store is not
called. The opt-in is per subscription, so enabling one contribution never records another's events.

## What this is not

- It is not a cross-extension read model: one subscription's offset is not visible to, or usable by, another.
- It does not widen consent: it cannot add a topic the manifest did not ask the user to agree to.
- It does not turn events into a queue an extension polls. The host delivers `event.<topic>` as before; the difference
  is that it records the event and resumes from an offset after a restart.
