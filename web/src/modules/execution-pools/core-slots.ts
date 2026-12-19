// Built-in core execution pool binding slots registered lazily when the execution-pools module opens.
import {
  poolBindingSlot,
  purposePoolSlot,
  registerPoolBindingSlot,
  registerPoolSlotGroup,
  type PoolBindingSlot,
  type PoolSlotGroup,
} from "./pool-slots";

export const ASSISTANT_SLOT_GROUP: PoolSlotGroup = {
  id: "assistant",
  labelKey: "execution-pools.pool_group_assistant",
  order: 10,
  defaultOpen: true,
};

export const BACKGROUND_SLOT_GROUP: PoolSlotGroup = {
  id: "background",
  labelKey: "execution-pools.pool_group_background",
  order: 20,
  defaultOpen: true,
};

export const CORE_POOL_SLOTS: readonly PoolBindingSlot[] = [
  purposePoolSlot({
    id: "chat",
    group: "assistant",
    order: 10,
    labelKey: "execution-pools.pool_slot_chat",
    hintKey: "execution-pools.pool_slot_chat_hint",
    purposeIds: ["assistant.main"],
    requiredKind: "node",
  }),
  purposePoolSlot({
    id: "agent",
    group: "assistant",
    order: 20,
    labelKey: "execution-pools.pool_slot_agent",
    hintKey: "execution-pools.pool_slot_agent_hint",
    inheritKey: "execution-pools.pool_slot_follow_main",
    inheritFrom: "chat",
    purposeIds: ["agent.new"],
    requiredKind: "node",
  }),
  purposePoolSlot({
    id: "supervise",
    group: "background",
    order: 10,
    labelKey: "execution-pools.pool_slot_supervise",
    hintKey: "execution-pools.pool_slot_supervise_hint",
    inheritKey: "execution-pools.pool_slot_follow_main",
    inheritFrom: "chat",
    purposeIds: ["assistant.supervise"],
    requiredKind: "node",
  }),
];

/** Idempotently registers the built-in groups and core purpose slots. */
export function ensureCorePoolSlots(): void {
  for (const g of [ASSISTANT_SLOT_GROUP, BACKGROUND_SLOT_GROUP]) {
    try {
      registerPoolSlotGroup(g);
    } catch {
      // already registered
    }
  }
  for (const s of CORE_POOL_SLOTS) {
    if (!poolBindingSlot(s.id)) {
      registerPoolBindingSlot(s);
    }
  }
}
