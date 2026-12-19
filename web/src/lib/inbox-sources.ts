// Whether anything feeds the inbox yet (docs/assistant/onboarding.md 4.5 "Rewriting empty states"): an empty inbox with no source connected says
// "No message sources yet" and lists the sources a few taps connect, not "All caught up". A source is connected when the hub has a mail
// account, Feishu set up (feature lark), or a connector that brings items in and is signed in.
import { useEffect, useState } from "react";
import { t } from "../i18n";
import { api } from "./api";
import { isEnabled, isSignedIn, listConnectors, otherConnectors, signsInHere, storesData, type HubConnector } from "./connectors";
import { loadMailAccounts, useMailboxEnabled } from "./mail";
import { integrationHref } from "./settings-href";
import { itemHeaders, otherManager } from "./manager-choice";
import { larkOn, onHubEvent, useStore } from "./store";
import { INBOX_SOURCE_LABELS_FEATURE } from "./routines";
import type { InboxSourceChoice } from "./inbox-sources-wire";

const noSourceOptions: InboxSourceChoice[] = [];

export function useInboxSourceOptions(manager?: string): InboxSourceChoice[] {
  const offered = useStore((s) => s.features.includes(INBOX_SOURCE_LABELS_FEATURE));
  const [answer, setAnswer] = useState<{ manager?: string; options: InboxSourceChoice[] }>();
  useEffect(() => {
    if (!offered) return;
    let live = true;
    let request = 0;
    const load = async () => {
      const seq = ++request;
      try {
        const result = await api<{ source_options?: InboxSourceChoice[] }>("/inbox/sources", { headers: itemHeaders(manager) });
        if (live && seq === request) setAnswer({ manager, options: result.source_options ?? noSourceOptions });
      } catch {
        // Older or offline managers still have the source choices from their listed items.
      }
    };
    void load();
    const off = onHubEvent("assistant_schedule", () => void load());
    return () => { live = false; off(); };
  }, [offered, manager]);
  return offered && answer?.manager === manager ? answer?.options ?? noSourceOptions : noSourceOptions;
}

/** A source to connect from the empty inbox, and the settings page that does it. */
export interface SourceOffer {
  id: string;
  name: string;
  href: string;
}

export interface SourcesInput {
  /** Mail accounts, or undefined when live mail is unavailable. */
  mail?: number;
  /** Feishu: undefined on a hub without it (feature lark), else whether it is set up. */
  lark?: boolean;
  connectors: HubConnector[];
}

const MAX_CONNECTOR_OFFERS = 3;

/** A connector that brings items in and is switched on and signed in feeds the inbox (its `inbox` switch, when it has one). */
function feeds(c: HubConnector): boolean {
  return isEnabled(c) && isSignedIn(c) && storesData(c) && c.inbox !== false;
}

/** Whether a source is connected, and the few-tap ones to offer: "Mail" first, Lark where the hub has it, then the
 *  connectors that sign in here (a QR code, a device code) and bring items in. */
export function inboxSources(input: SourcesInput): { connected: boolean; offers: SourceOffer[] } {
  const others = otherConnectors(input.connectors, input.lark !== undefined);
  const connected = (input.mail ?? 0) > 0 || input.lark === true || others.some(feeds);
  const offers: SourceOffer[] = input.mail === undefined ? [] : [{ id: "mail", name: t("lib-inbox-sources.mail"), href: integrationHref({ kind: "builtin", id: "mail" }) }];
  if (input.lark === false) offers.push({ id: "lark", name: t("lib-inbox-sources.lark"), href: integrationHref({ kind: "builtin", id: "lark" }) });
  const signIns = others.filter((c) => signsInHere(c) && storesData(c) && !isSignedIn(c)).slice(0, MAX_CONNECTOR_OFFERS);
  for (const c of signIns) offers.push({ id: c.id, name: c.name, href: integrationHref({ kind: "connector", id: c.id }, otherManager(c.manager)) });
  return { connected, offers };
}

/** The sources, read once `on` (an empty inbox); null while unknown or when the hub could not say (the inbox then
 *  keeps its plain "All caught up"). */
export function useInboxSources(on: boolean): { connected: boolean; offers: SourceOffer[] } | null {
  const lark = useStore(larkOn);
  const mailOn = useMailboxEnabled();
  const hasConnectors = useStore((s) => s.features.includes("connectors"));
  const [sources, setSources] = useState<{ connected: boolean; offers: SourceOffer[] } | null>(null);
  useEffect(() => {
    if (!on) return;
    let live = true;
    Promise.all([
      mailOn ? loadMailAccounts() : Promise.resolve(undefined),
      lark ? api<{ configured?: boolean }>("/lark/status").then((s) => !!s.configured) : Promise.resolve(undefined),
      hasConnectors ? listConnectors() : Promise.resolve([] as HubConnector[]),
    ])
      .then(([mail, larkSet, connectors]) => live && setSources(inboxSources({ mail: mail?.length, lark: larkSet, connectors })))
      .catch(() => live && setSources(null));
    return () => {
      live = false;
    };
  }, [on, lark, mailOn, hasConnectors]);
  return on ? sources : null;
}
