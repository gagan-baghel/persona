import type { Interaction } from "../../lib/types";
import { OutboundSenderPicker, useOutboundSenderSelection, type OutboundToneAdaptState } from "./outbound-sender";

export interface PermissionSenderOptions {
  busy?: boolean;
}

/** In-card single-select sender switcher for manager-prepared outbound approval cards.
 *  Wraps the shared lazy `useOutboundSenderSelection` / `OutboundSenderPicker` primitive while keeping
 *  PermissionCard's exact approval-card semantics (`actionTone="allow"`, always-expanded radio list,
 *  and `data-permission-sender` marker). */
export function usePermissionSender(ix: Interaction, options: PermissionSenderOptions = {}) {
  const { busy = false } = options;
  const scopeKey = `${ix.id}\0${ix.created_at ?? ""}`;
  const selection = useOutboundSenderSelection({
    scopeKey,
    options: ix.sender_options,
    defaultSender: ix.default_sender,
    busy,
  });

  const renderPicker = (tone?: OutboundToneAdaptState) => (selection.hasOptions ? (
    <OutboundSenderPicker
      selection={selection}
      variant="cards"
      actionTone="allow"
      compactSingle={false}
      permissionMarker
      tone={tone}
    />
  ) : null);

  return {
    scopeKey,
    selection,
    picker: renderPicker(),
    renderPicker,
    hasOptions: selection.hasOptions,
    selectedKey: selection.selectedKey,
    selected: selection.selected,
    canAllow: selection.canSend,
    payload: selection.payload,
    reviewToken: selection.reviewToken,
  };
}
